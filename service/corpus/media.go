package corpus

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"slices"
	"strings"
)

type mediaExtractor struct {
	pack    *stagingPack
	cfg     Config
	disk    diskBudget
	refs    []MediaRef
	created []string
}

func (m *mediaExtractor) strip(record *CorpusRecord) error {
	// Existing refs cannot carry media from another pack. Only payloads actually
	// present in this sample can populate this self-contained pack's references.
	record.MediaRefs = nil
	for i, message := range record.Messages {
		value, err := m.walk(message, "", 0)
		if err != nil {
			return err
		}
		if normalized, ok := value.(map[string]any); ok {
			record.Messages[i] = normalized
		} else {
			record.Messages[i] = map[string]any{"content": value}
		}
	}
	fields := []*any{&record.Tools, &record.Response.Content, &record.Response.ReasoningContent, &record.Response.ToolCalls, &record.Response.Usage}
	fields = append(fields, &record.SourceRequest)
	for _, field := range fields {
		value, err := m.walk(*field, "", 0)
		if err != nil {
			return err
		}
		*field = value
	}
	record.MediaRefs = m.refs
	return nil
}

func (m *mediaExtractor) walk(value any, parent string, depth int) (any, error) {
	if depth > 128 {
		return nil, fmt.Errorf("corpus JSON nesting exceeds 128 levels")
	}
	switch value := value.(type) {
	case string:
		return m.dataURLs(value)
	case []any:
		for i, item := range value {
			next, err := m.walk(item, parent, depth+1)
			if err != nil {
				return nil, err
			}
			value[i] = next
		}
	case map[string]any:
		mediaType, _ := value["type"].(string)
		if mediaType == "media_ref" {
			// A reference supplied by the client has no verified local payload.
			return m.reference("", stringField(value, "mime"), "missing_payload")
		}
		mimeType := stringField(value, "mime_type", "mimeType", "media_type", "mime")
		encoding := stringField(value, "encoding")
		if data, ok := value["data"].(string); ok && (mediaType == "base64" || encoding == "base64" || mimeType != "" || parent == "inline_data" || parent == "inlineData" || parent == "input_audio") {
			if parent == "input_audio" && mimeType == "" {
				mimeType = "audio/" + stringField(value, "format")
			}
			if strings.HasPrefix(strings.TrimSpace(data), "data:") {
				return m.dataURLs(data)
			}
			return m.reference(data, mimeType, "")
		}
		// Stable traversal also keeps media_refs deterministic across map orders.
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			item := value[key]
			if data, ok := item.(string); ok && (key == "file_data" || key == "b64_json" || key == "image_base64" || key == "audio_base64") && !strings.HasPrefix(strings.TrimSpace(data), "data:") {
				kind := mimeType
				if kind == "" && (key == "b64_json" || key == "image_base64") {
					kind = "image/png"
				}
				if kind == "" {
					kind = mime.TypeByExtension(filepath.Ext(stringField(value, "filename", "file_name")))
				}
				next, err := m.reference(data, kind, "")
				if err != nil {
					return nil, err
				}
				value[key] = next
				continue
			}
			next, err := m.walk(item, key, depth+1)
			if err != nil {
				return nil, err
			}
			value[key] = next
		}
	}
	return value, nil
}

func stringField(value map[string]any, names ...string) string {
	for _, name := range names {
		if text, ok := value[name].(string); ok && text != "" {
			return text
		}
	}
	return ""
}

// Embedded data URLs become standard content parts so surrounding text is
// preserved. A field containing just one data URL becomes a media_ref object.
func (m *mediaExtractor) dataURLs(text string) (any, error) {
	var parts []any
	rest := text
	for {
		start := strings.Index(rest, "data:")
		if start < 0 {
			break
		}
		comma := strings.IndexByte(rest[start:], ',')
		if comma < 0 || comma > 1024 {
			break
		}
		comma += start
		header, ok := strings.CutSuffix(rest[start+5:comma], ";base64")
		if !ok {
			// Continue looking without losing the non-base64 text prefix.
			next := strings.Index(rest[comma+1:], "data:")
			if next < 0 {
				break
			}
			prefix := rest[:comma+1+next]
			parts = append(parts, map[string]any{"type": "text", "text": prefix})
			rest = rest[comma+1+next:]
			continue
		}
		end := comma + 1
		for end < len(rest) && isBase64Byte(rest[end]) {
			end++
		}
		// A standalone URI is stripped even when its payload is malformed.
		standalone := len(parts) == 0 && strings.TrimSpace(rest[:start]) == "" && strings.TrimSpace(rest[end:]) == ""
		ref, err := m.reference(rest[comma+1:end], header, "")
		if err != nil {
			return nil, err
		}
		if standalone {
			return ref, nil
		}
		if start > 0 {
			parts = append(parts, map[string]any{"type": "text", "text": rest[:start]})
		}
		parts = append(parts, ref)
		rest = rest[end:]
	}
	if len(parts) == 0 {
		return text, nil
	}
	if rest != "" {
		parts = append(parts, map[string]any{"type": "text", "text": rest})
	}
	return parts, nil
}

func isBase64Byte(value byte) bool {
	return value >= 'A' && value <= 'Z' || value >= 'a' && value <= 'z' || value >= '0' && value <= '9' || strings.ContainsRune("+/=_-\r\n", rune(value))
}

func (m *mediaExtractor) reference(encoded, mimeType, reason string) (MediaRef, error) {
	kind, _, err := mime.ParseMediaType(mimeType)
	if err != nil || len(kind) > 255 {
		kind = "application/octet-stream"
	}
	ref := MediaRef{Type: "media_ref", MIME: kind, OmittedReason: reason}
	if reason == "" {
		encoded = strings.TrimSpace(encoded)
		length := len(encoded) - strings.Count(encoded, "\r") - strings.Count(encoded, "\n")
		padding := 0
		for i := len(encoded) - 1; i >= 0; i-- {
			if encoded[i] == '\r' || encoded[i] == '\n' {
				continue
			}
			if encoded[i] != '=' {
				break
			}
			padding++
		}
		ref.Bytes = int64(length/4*3 - padding)
		if padding == 0 {
			ref.Bytes += int64(length % 4 * 6 / 8)
		}
		ref.Bytes = max(0, ref.Bytes)
		switch {
		case !m.cfg.StoreMedia:
			ref.OmittedReason = "storage_disabled"
		case ref.Bytes > m.cfg.MediaMaxBytes:
			ref.OmittedReason = "media_too_large"
		default:
			codec := base64.StdEncoding
			if padding == 0 {
				codec = base64.RawStdEncoding
			}
			if strings.ContainsAny(encoded, "-_") {
				codec = base64.URLEncoding
				if padding == 0 {
					codec = base64.RawURLEncoding
				}
			}
			data, err := io.ReadAll(io.LimitReader(base64.NewDecoder(codec, strings.NewReader(encoded)), m.cfg.MediaMaxBytes+1))
			if err != nil {
				ref.OmittedReason = "invalid_base64"
			} else if int64(len(data)) > m.cfg.MediaMaxBytes {
				ref.OmittedReason = "media_too_large"
			} else {
				ref.Bytes = int64(len(data))
				digest := sha256.Sum256(data)
				ref.SHA256 = hex.EncodeToString(digest[:])
				ref.Path = "media/" + ref.SHA256 + mediaExtension(kind)
				if existing, ok := m.pack.media[ref.SHA256]; ok {
					ref.Path = existing
				} else {
					if err := m.disk.writeFile(filepath.Join(m.pack.dir, filepath.FromSlash(ref.Path)), data); err != nil {
						return ref, err
					}
					m.pack.media[ref.SHA256] = ref.Path
					m.created = append(m.created, ref.SHA256)
				}
			}
		}
	}
	if !slices.Contains(m.refs, ref) {
		m.refs = append(m.refs, ref)
	}
	return ref, nil
}

func mediaExtension(kind string) string {
	switch kind {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/avif":
		return ".avif"
	case "application/pdf":
		return ".pdf"
	case "text/plain":
		return ".txt"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "audio/mpeg":
		return ".mp3"
	case "video/mp4":
		return ".mp4"
	default:
		return ".bin"
	}
}
