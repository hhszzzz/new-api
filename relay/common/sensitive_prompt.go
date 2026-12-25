package common

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/MoeForge/moego/regexp"
	hostcommon "github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/requestpatch"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/tidwall/gjson"
)

var ErrSensitivePromptBodyTooLarge = errors.New("sensitive prompt replacement exceeds request body limit")

const (
	maxSensitivePromptRegexMatches      = 100_000
	maxSensitivePromptRegexMatchIndexes = 500_000
)

type sensitivePromptRegexReplacement struct {
	pattern     *regexp.Regexp
	replacement string
}

// ApplyChannelTextTransform is the single host-side text transform used by
// legacy channel replacement settings. It changes only system and developer
// prompt text in the final upstream request. It leaves user content, tools,
// and assistant messages untouched.
func ApplyChannelTextTransform(body []byte, protocol relayconvert.Protocol, settings hostdto.ChannelOtherSettings) ([]byte, error) {
	if len(settings.SensitiveWordsReplace) == 0 && len(settings.SensitivePatternsReplace) == 0 {
		return body, nil
	}

	words := make([]string, 0, len(settings.SensitiveWordsReplace))
	for word := range settings.SensitiveWordsReplace {
		words = append(words, word)
	}
	slices.Sort(words)

	patterns := make([]sensitivePromptRegexReplacement, 0, len(settings.SensitivePatternsReplace))
	for i, rule := range settings.SensitivePatternsReplace {
		pattern, err := regexp.Compile(rule.Pattern)
		if err != nil {
			return nil, fmt.Errorf("sensitive_patterns_replace[%d].pattern: %w", i, err)
		}
		patterns = append(patterns, sensitivePromptRegexReplacement{pattern: pattern, replacement: rule.Replacement})
	}

	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return body, nil
	}
	paths := sensitivePromptTextPaths(root, protocol)
	if len(paths) == 0 {
		return body, nil
	}

	doc := ojson.NewDoc(body)
	changed := false
	maxBodyBytes := requestpatch.MaxBodyBytes()
	availableGrowth := maxBodyBytes - int64(len(body))
	if availableGrowth < 0 {
		availableGrowth = 0
	}
	for _, path := range paths {
		value := doc.Get(path)
		if value.Type != ojson.String {
			continue
		}
		text := value.String()
		originalJSON, err := hostcommon.Marshal(text)
		if err != nil {
			return nil, fmt.Errorf("encode upstream prompt text: %w", err)
		}
		// JSON escaping can expand a byte to six bytes, so leave that headroom
		// while replacing a text node and account for its exact encoded size below.
		maxTextBytes := int64(len(text)) + availableGrowth/6
		transformed, err := replaceSensitivePromptText(text, words, settings.SensitiveWordsReplace, patterns, maxTextBytes)
		if err != nil {
			return nil, err
		}
		if transformed == text {
			continue
		}
		transformedJSON, err := hostcommon.Marshal(transformed)
		if err != nil {
			return nil, fmt.Errorf("encode replaced upstream prompt text: %w", err)
		}
		growth := int64(len(transformedJSON) - len(originalJSON))
		if growth > availableGrowth {
			return nil, ErrSensitivePromptBodyTooLarge
		}
		if growth > 0 {
			availableGrowth -= growth
		}
		if err := doc.Set(path, transformed); err != nil {
			return nil, fmt.Errorf("replace upstream prompt text at %s: %w", path, err)
		}
		changed = true
	}
	if !changed {
		return body, nil
	}
	transformed := doc.Bytes()
	if int64(len(body)) <= maxBodyBytes && int64(len(transformed)) > maxBodyBytes {
		return nil, ErrSensitivePromptBodyTooLarge
	}
	if int64(len(body)) > maxBodyBytes && len(transformed) > len(body) {
		return nil, ErrSensitivePromptBodyTooLarge
	}
	return transformed, nil
}

// ApplySensitivePromptReplacements is kept for callers of the original
// compatibility helper. New request processing code uses
// ApplyChannelTextTransform so channel configuration has one transform entry.
func ApplySensitivePromptReplacements(body []byte, protocol relayconvert.Protocol, settings hostdto.ChannelOtherSettings) ([]byte, error) {
	return ApplyChannelTextTransform(body, protocol, settings)
}

func replaceSensitivePromptText(text string, words []string, replacements map[string]string, patterns []sensitivePromptRegexReplacement, maxBytes int64) (string, error) {
	for _, word := range words {
		replacement := replacements[word]
		matches := int64(strings.Count(text, word))
		growthPerMatch := int64(len(replacement) - len(word))
		if growthPerMatch > 0 && matches > (maxBytes-int64(len(text)))/growthPerMatch {
			return "", ErrSensitivePromptBodyTooLarge
		}
		text = strings.ReplaceAll(text, word, replacement)
		if int64(len(text)) > maxBytes {
			return "", ErrSensitivePromptBodyTooLarge
		}
	}
	for _, rule := range patterns {
		var err error
		text, err = replaceSensitivePromptPattern(text, rule, maxBytes)
		if err != nil {
			return "", err
		}
	}
	return text, nil
}

func replaceSensitivePromptPattern(text string, rule sensitivePromptRegexReplacement, maxBytes int64) (string, error) {
	indexesPerMatch := 2 * (rule.pattern.NumSubexp() + 1)
	matchLimit := min(maxSensitivePromptRegexMatches, maxSensitivePromptRegexMatchIndexes/indexesPerMatch)
	matches := rule.pattern.FindAllStringSubmatchIndex(text, matchLimit+1)
	if len(matches) > matchLimit {
		return "", ErrSensitivePromptBodyTooLarge
	}
	if len(matches) == 0 {
		return text, nil
	}

	var builder strings.Builder
	copiedThrough := 0
	for _, match := range matches {
		start, end := match[0], match[1]
		projectedSize := int64(builder.Len()) + int64(start-copiedThrough) + int64(len(text)-end)
		if !strings.Contains(rule.replacement, "$") {
			projectedSize += int64(len(rule.replacement))
		} else {
			maxCaptureBytes := 0
			for index := 2; index < len(match); index += 2 {
				if match[index] >= 0 && match[index+1] >= match[index] {
					maxCaptureBytes = max(maxCaptureBytes, match[index+1]-match[index])
				}
			}
			captureBound := max(1, maxCaptureBytes)
			if int64(len(rule.replacement)) > (maxBytes-projectedSize)/int64(captureBound) {
				return "", ErrSensitivePromptBodyTooLarge
			}
			projectedSize += int64(len(rule.replacement)) * int64(captureBound)
		}
		if projectedSize > maxBytes {
			return "", ErrSensitivePromptBodyTooLarge
		}
		replacement := rule.pattern.ExpandString(nil, rule.replacement, text, match)
		projectedSize = int64(builder.Len()) + int64(start-copiedThrough) + int64(len(replacement)) + int64(len(text)-end)
		if projectedSize > maxBytes {
			return "", ErrSensitivePromptBodyTooLarge
		}
		builder.WriteString(text[copiedThrough:start])
		_, _ = builder.Write(replacement)
		copiedThrough = end
	}
	builder.WriteString(text[copiedThrough:])
	if int64(builder.Len()) > maxBytes {
		return "", ErrSensitivePromptBodyTooLarge
	}
	return builder.String(), nil
}

func sensitivePromptTextPaths(root gjson.Result, protocol relayconvert.Protocol) []string {
	paths := make([]string, 0)
	switch protocol {
	case relayconvert.ProtocolChat:
		appendSensitivePromptMessagePaths(&paths, root.Get("messages"), "messages")
	case relayconvert.ProtocolMessages:
		appendSensitivePromptContentPaths(&paths, "system", root.Get("system"))
		appendSensitivePromptMessagePaths(&paths, root.Get("messages"), "messages")
	case relayconvert.ProtocolResponses:
		appendSensitivePromptContentPaths(&paths, "instructions", root.Get("instructions"))
		appendSensitivePromptMessagePaths(&paths, root.Get("input"), "input")
	case relayconvert.ProtocolGemini:
		appendGeminiSystemPromptPaths(&paths, root.Get("systemInstruction"), "systemInstruction")
		appendGeminiSystemPromptPaths(&paths, root.Get("system_instruction"), "system_instruction")
	}
	return paths
}

func appendSensitivePromptMessagePaths(paths *[]string, messages gjson.Result, path string) {
	if !messages.IsArray() {
		return
	}
	index := 0
	messages.ForEach(func(_, message gjson.Result) bool {
		messagePath := path + "." + strconv.Itoa(index)
		index++
		role := message.Get("role").String()
		if role != "system" && role != "developer" {
			return true
		}
		appendSensitivePromptContentPaths(paths, messagePath+".content", message.Get("content"))
		return true
	})
}

func appendSensitivePromptContentPaths(paths *[]string, path string, content gjson.Result) {
	if content.Type == gjson.String {
		*paths = append(*paths, path)
		return
	}
	if !content.IsArray() {
		return
	}
	index := 0
	content.ForEach(func(_, part gjson.Result) bool {
		partPath := path + "." + strconv.Itoa(index)
		index++
		if part.Type == gjson.String {
			*paths = append(*paths, partPath)
			return true
		}
		if !part.IsObject() {
			return true
		}
		partType := part.Get("type").String()
		if partType != "" && partType != "text" && partType != "input_text" {
			return true
		}
		if part.Get("text").Type == gjson.String {
			*paths = append(*paths, partPath+".text")
		}
		return true
	})
}

func appendGeminiSystemPromptPaths(paths *[]string, system gjson.Result, path string) {
	if system.Type == gjson.String {
		*paths = append(*paths, path)
		return
	}
	parts := system.Get("parts")
	if !parts.IsArray() {
		return
	}
	index := 0
	parts.ForEach(func(_, part gjson.Result) bool {
		partPath := path + ".parts." + strconv.Itoa(index) + ".text"
		index++
		if part.Get("text").Type == gjson.String {
			*paths = append(*paths, partPath)
		}
		return true
	})
}
