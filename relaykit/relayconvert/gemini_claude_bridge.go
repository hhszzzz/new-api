package relayconvert

// Gemini generateContent → Claude Messages is a composite bridge: it reuses the
// Gemini→Chat and Chat→Claude converters for the envelope and then rebuilds
// content from the Gemini parts directly (thought filtering, cumulative tool
// snapshots). It lives at the registry layer because only this layer may see
// every format; internal/<format> packages deliberately do not import each
// other.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	geminichat "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/gemini_chat"
	oaichat "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oai_chat"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	sharedgemini "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/gemini"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

type geminiToClaudeStreamState struct {
	id              string
	model           string
	started         bool
	textStarted     bool
	textIndex       int
	nextIndex       int
	accumulatedText string
	tools           []geminiToClaudeToolSnapshot
	finishReason    string
	blockedText     string
	chatState       *geminichat.GeminiToChatStreamState
	sentCitations   map[string]struct{}
	seenFileParts   map[string]struct{}
	latestUsage     *dto.Usage
	done            bool
}

type geminiToClaudeToolSnapshot struct {
	id        string
	name      string
	arguments string
}

func convertGeminiChatResponseToClaudeMessages(c context.Context, info convmeta.Meta, response any) (any, *dto.Usage, error) {
	geminiResponse, err := asGeminiChatResponse(response)
	if err != nil {
		return nil, nil, err
	}

	chatValue, usage, err := convertGeminiChatResponseToOAIChat(c, info, geminiResponse)
	if err != nil {
		return nil, nil, err
	}
	claudeValue, _, err := convertOAIChatResponseToClaudeMessages(c, info, chatValue)
	if err != nil {
		return nil, nil, err
	}
	claudeResponse := claudeValue.(*dto.ClaudeResponse)

	if geminiResponseBlockReason(geminiResponse) != "" {
		return claudeResponse, usage, nil
	}
	if len(geminiResponse.Candidates) == 0 {
		return nil, nil, errors.New("Gemini response has no candidates")
	}

	candidate := geminiResponse.Candidates[0]
	content := make([]dto.ClaudeMediaMessage, 0, len(candidate.Content.Parts))
	usedToolIDs := make(map[string]struct{})
	hasToolUse := false
	for partIndex, part := range candidate.Content.Parts {
		if part.Thought {
			continue
		}
		if part.Text != "" {
			content = append(content, dto.ClaudeMediaMessage{Type: "text", Text: kitutil.GetPointer(part.Text)})
			continue
		}
		if part.InlineData != nil {
			if part.InlineData.Data == "" {
				appendGeminiClaudeMediaFallback(c, &content, partIndex, part.InlineData.MimeType, "", "the inline payload is empty")
				continue
			}
			block, reason := sharedclaude.MediaBlock(part.InlineData.Data, part.InlineData.MimeType, true)
			if reason == "" {
				content = append(content, block)
				continue
			}
			appendGeminiClaudeMediaFallback(c, &content, partIndex, part.InlineData.MimeType, part.InlineData.Data, reason)
			continue
		}
		if part.FileData != nil {
			uri := strings.TrimSpace(part.FileData.FileUri)
			mimeType := strings.TrimSpace(part.FileData.MimeType)
			lowerURI := strings.ToLower(uri)
			mediaType, _, _ := strings.Cut(mimeType, ";")
			lowerMIME := strings.ToLower(strings.TrimSpace(mediaType))
			if (strings.HasPrefix(lowerURI, "https://") || strings.HasPrefix(lowerURI, "http://")) && claudeImageMimeType(lowerMIME) {
				content = append(content, dto.ClaudeMediaMessage{
					Type: "image",
					Source: &dto.ClaudeMessageSource{
						Type: "url",
						Url:  uri,
					},
				})
				continue
			}
			appendGeminiClaudeMediaFallback(c, &content, partIndex, mimeType, uri, "Claude Messages cannot directly carry this Gemini file reference")
			continue
		}
		if part.ExecutableCode != nil {
			language := strings.TrimSpace(part.ExecutableCode.Language)
			code := part.ExecutableCode.Code
			fence := "```"
			for strings.Contains(code, fence) {
				fence += "`"
			}
			content = append(content, dto.ClaudeMediaMessage{Type: "text", Text: kitutil.GetPointer(fence + language + "\n" + code + "\n" + fence)})
			continue
		}
		if part.CodeExecutionResult != nil {
			output := part.CodeExecutionResult.Output
			fence := "```"
			for strings.Contains(output, fence) {
				fence += "`"
			}
			content = append(content, dto.ClaudeMediaMessage{Type: "text", Text: kitutil.GetPointer(fence + "output\n" + output + "\n" + fence)})
			continue
		}
		if part.FunctionCall == nil {
			continue
		}

		hasToolUse = true
		toolID := strings.TrimSpace(part.FunctionCall.ID)
		if toolID == "" {
			toolID = sharedgemini.SynthesizeToolCallID()
		}
		if _, exists := usedToolIDs[toolID]; exists {
			toolID = sharedgemini.SynthesizeToolCallID()
		}
		usedToolIDs[toolID] = struct{}{}
		input := part.FunctionCall.Arguments
		if input == nil {
			input = map[string]interface{}{}
		}
		content = append(content, dto.ClaudeMediaMessage{
			Type:  "tool_use",
			Id:    toolID,
			Name:  part.FunctionCall.FunctionName,
			Input: input,
		})
	}

	var renderedText string
	var annotations json.RawMessage
	if chatResponse, ok := chatValue.(*dto.OpenAITextResponse); ok && len(chatResponse.Choices) > 0 {
		renderedText = chatResponse.Choices[0].Message.StringContent()
		annotations = chatResponse.Choices[0].Message.Annotations
	}
	attachGeminiClaudeCitations(content, annotations, renderedText)
	claudeResponse.Content = content
	claudeResponse.StopReason = geminiFinishReasonToClaude(candidate.FinishReason, hasToolUse, false)
	return claudeResponse, usage, nil
}

func claudeImageMimeType(mimeType string) bool {
	switch mimeType {
	case "image/jpeg", "image/jpg", "image/png", "image/gif", "image/webp":
		return true
	default:
		return false
	}
}

func appendGeminiClaudeMediaFallback(c context.Context, content *[]dto.ClaudeMediaMessage, partIndex int, mimeType string, data string, reason string) {
	if content == nil {
		return
	}
	mimeType = strings.TrimSpace(mimeType)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	var text string
	if strings.HasPrefix(data, "http://") || strings.HasPrefix(data, "https://") {
		text = fmt.Sprintf("[Gemini media file (%s): %s]", mimeType, data)
	} else if data != "" {
		text = fmt.Sprintf("![media](data:%s;base64,%s)", mimeType, data)
	} else {
		text = fmt.Sprintf("[Gemini media (%s) unavailable]", mimeType)
	}
	*content = append(*content, dto.ClaudeMediaMessage{Type: "text", Text: kitutil.GetPointer(text)})
	convdiag.Add(c, types.ConversionDiagnostic{
		Code:      "gemini_output_media_fallback",
		LossClass: types.ConversionLossSemantic,
		Path:      fmt.Sprintf("candidates[0].content.parts[%d]", partIndex),
		Message:   fmt.Sprintf("%s; the payload was preserved as text", reason),
		Severity:  types.ConversionDiagnosticWarning,
		From:      types.RelayFormatGemini,
		To:        types.RelayFormatClaude,
	})
}

type geminiClaudeCitation struct {
	start   int
	end     int
	payload map[string]any
}

func attachGeminiClaudeCitations(content []dto.ClaudeMediaMessage, raw json.RawMessage, rendered string) {
	if len(content) == 0 || len(raw) == 0 || rendered == "" {
		return
	}
	citationsByBlock := make([][]map[string]any, len(content))
	for _, citation := range geminiClaudeCitations(raw, rendered) {
		blockIndex := geminiTextBlockAtOffset(content, rendered, citation.start)
		if blockIndex >= 0 {
			citationsByBlock[blockIndex] = append(citationsByBlock[blockIndex], citation.payload)
		}
	}
	for index := range citationsByBlock {
		if len(citationsByBlock[index]) == 0 {
			continue
		}
		encoded, err := kitutil.Marshal(citationsByBlock[index])
		if err == nil {
			content[index].Citations = json.RawMessage(encoded)
		}
	}
}

func geminiClaudeCitations(raw json.RawMessage, rendered string) []geminiClaudeCitation {
	var annotations []map[string]any
	if err := kitutil.Unmarshal(raw, &annotations); err != nil {
		return nil
	}
	runes := []rune(rendered)
	citations := make([]geminiClaudeCitation, 0, len(annotations))
	for _, annotation := range annotations {
		if strings.TrimSpace(kitutil.Interface2String(annotation["type"])) != "url_citation" {
			continue
		}
		citation, ok := annotation["url_citation"].(map[string]any)
		if !ok {
			citation = annotation
		}
		url := strings.TrimSpace(kitutil.Interface2String(citation["url"]))
		start, okStart := geminiCitationIndex(citation["start_index"])
		end, okEnd := geminiCitationIndex(citation["end_index"])
		if url == "" || !okStart || !okEnd || start < 0 || end <= start || end > len(runes) {
			continue
		}
		result := map[string]any{
			"type":       "web_search_result_location",
			"url":        url,
			"cited_text": string(runes[start:end]),
		}
		if title := strings.TrimSpace(kitutil.Interface2String(citation["title"])); title != "" {
			result["title"] = title
		}
		citations = append(citations, geminiClaudeCitation{start: start, end: end, payload: result})
	}
	return citations
}

func geminiCitationIndex(value any) (int, bool) {
	switch number := value.(type) {
	case float64:
		return int(number), number >= 0 && number == float64(int(number))
	case int:
		return number, number >= 0
	case json.Number:
		parsed, err := number.Int64()
		return int(parsed), err == nil && parsed >= 0
	default:
		return 0, false
	}
}

func geminiTextBlockAtOffset(content []dto.ClaudeMediaMessage, rendered string, offset int) int {
	searchByte := 0
	for index := range content {
		if content[index].Type != "text" {
			continue
		}
		text := content[index].GetText()
		if text == "" || searchByte > len(rendered) {
			continue
		}
		relativeByte := strings.Index(rendered[searchByte:], text)
		if relativeByte < 0 {
			continue
		}
		startByte := searchByte + relativeByte
		endByte := startByte + len(text)
		startRune := len([]rune(rendered[:startByte]))
		endRune := startRune + len([]rune(text))
		if offset >= startRune && offset < endRune {
			return index
		}
		searchByte = endByte
	}
	return -1
}

func appendGeminiClaudeCitationDeltas(responses *[]*dto.ClaudeResponse, raw json.RawMessage, state *geminiToClaudeStreamState) {
	if responses == nil || state == nil || len(raw) == 0 {
		return
	}
	if state.sentCitations == nil {
		state.sentCitations = make(map[string]struct{})
	}
	for _, citation := range geminiClaudeCitations(raw, state.accumulatedText) {
		encoded, err := kitutil.Marshal(citation.payload)
		if err != nil {
			continue
		}
		key := string(encoded)
		if _, exists := state.sentCitations[key]; exists {
			continue
		}
		state.sentCitations[key] = struct{}{}
		if !state.textStarted {
			state.textIndex = state.nextIndex
			state.nextIndex++
			state.textStarted = true
			index := state.textIndex
			*responses = append(*responses, &dto.ClaudeResponse{
				Type:  "content_block_start",
				Index: &index,
				ContentBlock: &dto.ClaudeMediaMessage{
					Type: "text",
					Text: kitutil.GetPointer(""),
				},
			})
		}
		index := state.textIndex
		*responses = append(*responses, &dto.ClaudeResponse{
			Type:  "content_block_delta",
			Index: &index,
			Delta: &dto.ClaudeMediaMessage{
				Type:     "citations_delta",
				Citation: json.RawMessage(encoded),
			},
		})
	}
}

func newGeminiToClaudeStreamState(options ResponseStreamOptions) any {
	id := strings.TrimSpace(options.ID)
	if id == "" {
		id = fmt.Sprintf("chatcmpl-%s", kitutil.GetUUID())
	}
	return &geminiToClaudeStreamState{
		id:            id,
		model:         strings.TrimSpace(options.Model),
		chatState:     geminichat.NewGeminiToChatStreamState(id, 0),
		sentCitations: make(map[string]struct{}),
		seenFileParts: make(map[string]struct{}),
	}
}

func convertGeminiChatStreamResponseChunkToClaudeMessages(c context.Context, info convmeta.Meta, response any, state any) ([]any, *dto.Usage, error) {
	geminiResponse, err := asGeminiChatResponse(response)
	if err != nil {
		return nil, nil, err
	}
	streamState, ok := state.(*geminiToClaudeStreamState)
	if !ok || streamState == nil {
		return nil, nil, errors.New("Gemini chat to Claude Messages stream state is required")
	}
	if streamState.done {
		return nil, streamState.latestUsage, nil
	}

	usage := UsageFromGeminiMetadata(geminiResponse.GetUsageMetadata(), fallbackPromptTokens(info))
	if usage != nil {
		usage = UsageFromChatUsage(usage)
		streamState.latestUsage = dto.MergeUsageNonZero(streamState.latestUsage, usage)
	}
	if model := publicResponseModelName(info); model != "" {
		streamState.model = model
	}

	responses := make([]*dto.ClaudeResponse, 0, 3)
	if !streamState.started {
		message := &dto.ClaudeMediaMessage{
			Id:    streamState.id,
			Type:  "message",
			Role:  "assistant",
			Model: streamState.model,
			Usage: geminiClaudeUsage(usage),
		}
		message.SetContent(make([]any, 0))
		responses = append(responses, &dto.ClaudeResponse{Type: "message_start", Message: message})
		streamState.started = true
	}

	if blockReason := geminiResponseBlockReason(geminiResponse); blockReason != "" {
		streamState.blockedText = fmt.Sprintf("Request blocked by Gemini safety filters: %s", blockReason)
	}

	if len(geminiResponse.Candidates) > 0 {
		candidate := geminiResponse.Candidates[0]
		if candidate.FinishReason != nil && strings.TrimSpace(*candidate.FinishReason) != "" {
			streamState.finishReason = *candidate.FinishReason
		}

		if streamState.chatState == nil {
			streamState.chatState = geminichat.NewGeminiToChatStreamState(streamState.id, 0)
		}
		chatChunks, convertErr := streamState.chatState.ConvertChunk(geminiResponse, streamState.model, nil)
		if convertErr != nil {
			return nil, nil, convertErr
		}
		var visibleText strings.Builder
		var annotations json.RawMessage
		for _, chunk := range chatChunks {
			if len(chunk.Choices) == 0 {
				continue
			}
			visibleText.WriteString(chunk.Choices[0].Delta.GetContentString())
			if len(chunk.Choices[0].Delta.Annotations) > 0 {
				annotations = chunk.Choices[0].Delta.Annotations
			}
		}
		if streamState.seenFileParts == nil {
			streamState.seenFileParts = make(map[string]struct{})
		}
		toolSlot := 0
		for partIndex, part := range candidate.Content.Parts {
			if part.FileData != nil {
				key := fmt.Sprintf("%d:%s:%s", partIndex, part.FileData.MimeType, part.FileData.FileUri)
				if _, exists := streamState.seenFileParts[key]; !exists {
					streamState.seenFileParts[key] = struct{}{}
					if visibleText.Len() > 0 && !strings.HasSuffix(visibleText.String(), "\n") {
						visibleText.WriteByte('\n')
					}
					mimeType := strings.TrimSpace(part.FileData.MimeType)
					uri := strings.TrimSpace(part.FileData.FileUri)
					lowerURI := strings.ToLower(uri)
					mediaType, _, _ := strings.Cut(mimeType, ";")
					lowerMIME := strings.ToLower(strings.TrimSpace(mediaType))
					if (strings.HasPrefix(lowerURI, "https://") || strings.HasPrefix(lowerURI, "http://")) && claudeImageMimeType(lowerMIME) {
						visibleText.WriteString(fmt.Sprintf("![image](%s)", uri))
					} else {
						visibleText.WriteString(fmt.Sprintf("[Gemini media file (%s): %s]", mimeType, uri))
						convdiag.Add(c, types.ConversionDiagnostic{
							Code:      "gemini_output_media_fallback",
							LossClass: types.ConversionLossSemantic,
							Path:      fmt.Sprintf("candidates[0].content.parts[%d].fileData", partIndex),
							Message:   "Claude Messages cannot directly carry this Gemini file reference; the reference was preserved as text",
							Severity:  types.ConversionDiagnosticWarning,
							From:      types.RelayFormatGemini,
							To:        types.RelayFormatClaude,
						})
					}
				}
			}
			if part.FunctionCall == nil {
				continue
			}

			// CC Switch semantics: each chunk is a cumulative snapshot of
			// content.parts, so tool calls are matched by position within the
			// snapshot; a later snapshot updates the same slot in place.
			for len(streamState.tools) <= toolSlot {
				streamState.tools = append(streamState.tools, geminiToClaudeToolSnapshot{id: sharedgemini.SynthesizeToolCallID()})
			}
			tool := &streamState.tools[toolSlot]
			if toolID := strings.TrimSpace(part.FunctionCall.ID); toolID != "" {
				tool.id = toolID
			}
			tool.name = part.FunctionCall.FunctionName
			arguments, marshalErr := kitutil.Marshal(part.FunctionCall.Arguments)
			if marshalErr != nil {
				return nil, nil, marshalErr
			}
			tool.arguments = string(arguments)
			toolSlot++
		}

		delta := visibleText.String()
		streamState.accumulatedText += delta
		if delta != "" {
			if !streamState.textStarted {
				streamState.textIndex = streamState.nextIndex
				streamState.nextIndex++
				streamState.textStarted = true
				index := streamState.textIndex
				responses = append(responses, &dto.ClaudeResponse{
					Type:  "content_block_start",
					Index: &index,
					ContentBlock: &dto.ClaudeMediaMessage{
						Type: "text",
						Text: kitutil.GetPointer(""),
					},
				})
			}
			index := streamState.textIndex
			responses = append(responses, &dto.ClaudeResponse{
				Type:  "content_block_delta",
				Index: &index,
				Delta: &dto.ClaudeMediaMessage{
					Type: "text_delta",
					Text: &delta,
				},
			})
		}
		appendGeminiClaudeCitationDeltas(&responses, annotations, streamState)
	}

	if streamState.blockedText != "" || (streamState.finishReason != "" && streamState.latestUsage != nil) {
		finalized, finalUsage, finalizeErr := finalizeGeminiChatStreamResponseToClaudeMessages(c, info, streamState)
		if finalizeErr != nil {
			return nil, nil, finalizeErr
		}
		for _, value := range finalized {
			claudeResponse, ok := value.(*dto.ClaudeResponse)
			if !ok {
				return nil, nil, fmt.Errorf("expected Claude stream response, got %T", value)
			}
			responses = append(responses, claudeResponse)
		}
		if finalUsage != nil {
			usage = finalUsage
		}
	}

	return streamValuesFromAny(responses), usage, nil
}

func finalizeGeminiChatStreamResponseToClaudeMessages(_ context.Context, info convmeta.Meta, state any) ([]any, *dto.Usage, error) {
	streamState, ok := state.(*geminiToClaudeStreamState)
	if !ok || streamState == nil {
		return nil, nil, errors.New("Gemini chat to Claude Messages stream state is required")
	}
	if streamState.done {
		return nil, streamState.latestUsage, nil
	}

	responses := make([]*dto.ClaudeResponse, 0, len(streamState.tools)*3+5)
	if !streamState.started {
		message := &dto.ClaudeMediaMessage{
			Id:    streamState.id,
			Type:  "message",
			Role:  "assistant",
			Model: streamState.model,
			Usage: geminiClaudeUsage(streamState.latestUsage),
		}
		message.SetContent(make([]any, 0))
		responses = append(responses, &dto.ClaudeResponse{Type: "message_start", Message: message})
		streamState.started = true
	}

	if streamState.accumulatedText == "" && streamState.blockedText != "" {
		streamState.textIndex = streamState.nextIndex
		streamState.nextIndex++
		streamState.textStarted = true
		index := streamState.textIndex
		blockedText := streamState.blockedText
		responses = append(responses,
			&dto.ClaudeResponse{
				Type:  "content_block_start",
				Index: &index,
				ContentBlock: &dto.ClaudeMediaMessage{
					Type: "text",
					Text: kitutil.GetPointer(""),
				},
			},
			&dto.ClaudeResponse{
				Type:  "content_block_delta",
				Index: &index,
				Delta: &dto.ClaudeMediaMessage{
					Type: "text_delta",
					Text: &blockedText,
				},
			},
		)
	}
	if streamState.textStarted {
		index := streamState.textIndex
		responses = append(responses, &dto.ClaudeResponse{Type: "content_block_stop", Index: &index})
	}

	for _, tool := range streamState.tools {
		index := streamState.nextIndex
		streamState.nextIndex++
		arguments := tool.arguments
		if arguments == "" || arguments == "null" {
			arguments = "{}"
		}
		responses = append(responses,
			&dto.ClaudeResponse{
				Type:  "content_block_start",
				Index: &index,
				ContentBlock: &dto.ClaudeMediaMessage{
					Type:  "tool_use",
					Id:    tool.id,
					Name:  tool.name,
					Input: map[string]interface{}{},
				},
			},
			&dto.ClaudeResponse{
				Type:  "content_block_delta",
				Index: &index,
				Delta: &dto.ClaudeMediaMessage{
					Type:        "input_json_delta",
					PartialJson: &arguments,
				},
			},
			&dto.ClaudeResponse{Type: "content_block_stop", Index: &index},
		)
	}

	stopReason := geminiFinishReasonToClaude(nil, len(streamState.tools) > 0, streamState.blockedText != "")
	if streamState.finishReason != "" {
		stopReason = geminiFinishReasonToClaude(&streamState.finishReason, len(streamState.tools) > 0, streamState.blockedText != "")
	}
	responses = append(responses,
		&dto.ClaudeResponse{
			Type:  "message_delta",
			Usage: geminiClaudeUsage(streamState.latestUsage),
			Delta: &dto.ClaudeMediaMessage{StopReason: &stopReason},
		},
		&dto.ClaudeResponse{Type: "message_stop"},
	)
	streamState.done = true
	if info != nil {
		claudeInfo := info.EnsureClaudeConvertInfo()
		claudeInfo.Usage = streamState.latestUsage
		claudeInfo.Done = true
	}
	return streamValuesFromAny(responses), streamState.latestUsage, nil
}

func geminiFinishReasonToClaude(reason *string, hasToolUse bool, blocked bool) string {
	if blocked {
		return "refusal"
	}
	if reason != nil {
		switch strings.ToUpper(strings.TrimSpace(*reason)) {
		case "MAX_TOKENS":
			return "max_tokens"
		case "SAFETY", "RECITATION", "SPII", "BLOCKLIST", "PROHIBITED_CONTENT":
			return "refusal"
		}
	}
	if hasToolUse {
		return "tool_use"
	}
	return "end_turn"
}

func geminiResponseBlockReason(response *dto.GeminiChatResponse) string {
	if response == nil || response.PromptFeedback == nil || response.PromptFeedback.BlockReason == nil {
		return ""
	}
	return strings.TrimSpace(*response.PromptFeedback.BlockReason)
}

func geminiClaudeUsage(usage *dto.Usage) *dto.ClaudeUsage {
	if usage == nil {
		return &dto.ClaudeUsage{}
	}
	chatUsage := *usage
	chatUsage.InputTokens = 0
	chatUsage.OutputTokens = 0
	if chatUsage.InputTokensDetails != nil {
		chatUsage.PromptTokensDetails = *chatUsage.InputTokensDetails
		chatUsage.InputTokensDetails = nil
	}
	claudeUsage := oaichat.ClaudeUsageFromOpenAIUsage(&chatUsage)
	if claudeUsage != nil {
		return claudeUsage
	}
	return &dto.ClaudeUsage{}
}

func (s *geminiToClaudeStreamState) StreamUsage() *dto.Usage {
	if s == nil {
		return nil
	}
	return s.latestUsage
}

func (s *geminiToClaudeStreamState) SetStreamUsage(usage *dto.Usage) {
	if s != nil && usage != nil {
		s.latestUsage = dto.MergeUsageNonZero(s.latestUsage, UsageFromChatUsage(usage))
	}
}
