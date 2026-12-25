package protocolstate

import (
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

func stripResponsesReplayProviderState(raw json.RawMessage) (json.RawMessage, error) {
	if common.GetJsonType(raw) != "object" {
		return raw, nil
	}
	var item map[string]any
	if err := common.Unmarshal(raw, &item); err != nil {
		return nil, err
	}
	if strings.TrimSpace(common.Interface2String(item["type"])) != "reasoning" {
		return raw, nil
	}
	if _, exists := item["encrypted_content"]; !exists {
		return raw, nil
	}
	delete(item, "encrypted_content")
	return common.Marshal(item)
}

func sanitizeResponsesReplayItem(raw json.RawMessage) (json.RawMessage, bool, error) {
	var item map[string]any
	if err := common.Unmarshal(raw, &item); err != nil {
		return nil, false, err
	}
	itemType := strings.TrimSpace(common.Interface2String(item["type"]))
	if itemType == "" && strings.TrimSpace(common.Interface2String(item["role"])) != "" {
		itemType = "message"
	}
	prepared := make(map[string]any)
	switch itemType {
	case "message":
		role := strings.ToLower(strings.TrimSpace(common.Interface2String(item["role"])))
		switch role {
		case "user", "assistant", "system", "developer":
		case "latest_reminder":
			role = "user"
		default:
			role = "user"
		}
		prepared["type"] = "message"
		prepared["role"] = role
		prepared["content"] = sanitizeResponsesReplayContent(item["content"])
		if role == "assistant" {
			phase := strings.TrimSpace(common.Interface2String(item["phase"]))
			if phase == "commentary" || phase == "final_answer" {
				prepared["phase"] = phase
			}
		}
	case "function_call":
		prepared = responsesReplayFields(item, "type", "call_id", "name", "namespace", "arguments")
	case "function_call_output":
		prepared = responsesReplayFields(item, "type", "call_id", "output")
	case "custom_tool_call":
		prepared = responsesReplayFields(item, "type", "call_id", "name", "namespace", "input")
	case "custom_tool_call_output":
		prepared = responsesReplayFields(item, "type", "call_id", "output")
	case "tool_search_call":
		execution := strings.TrimSpace(common.Interface2String(item["execution"]))
		if execution != "" && execution != "client" {
			return nil, false, nil
		}
		prepared = responsesReplayFields(item, "type", "call_id", "execution", "arguments")
	case "tool_search_output":
		prepared = responsesReplayFields(item, "type", "call_id")
		prepared["tools"] = sanitizeResponsesReplayTools(item["tools"])
	case "additional_tools":
		prepared["type"] = "additional_tools"
		prepared["tools"] = sanitizeResponsesReplayTools(item["tools"])
	case "input_text", "input_image", "input_file", "input_audio", "input_video":
		part, keep := sanitizeResponsesReplayContentPart(item)
		if !keep {
			return nil, false, nil
		}
		prepared = part
	default:
		return nil, false, nil
	}

	encoded, err := common.Marshal(prepared)
	if err != nil {
		return nil, false, err
	}
	return encoded, true, nil
}

func sanitizeResponsesReplayContent(content any) any {
	parts, ok := content.([]any)
	if !ok {
		return content
	}
	result := make([]any, 0, len(parts))
	for _, value := range parts {
		part, ok := value.(map[string]any)
		if !ok {
			continue
		}
		prepared, keep := sanitizeResponsesReplayContentPart(part)
		if keep {
			result = append(result, prepared)
		}
	}
	return result
}

func sanitizeResponsesReplayContentPart(part map[string]any) (map[string]any, bool) {
	partType := strings.TrimSpace(common.Interface2String(part["type"]))
	switch partType {
	case "output_text", "text":
		return map[string]any{"type": "input_text", "text": common.Interface2String(part["text"])}, true
	case "refusal":
		return map[string]any{"type": "input_text", "text": common.Interface2String(part["refusal"])}, true
	case "input_text":
		return responsesReplayFields(part, "type", "text", "prompt_cache_breakpoint"), true
	case "input_image":
		return responsesReplayFields(part, "type", "detail", "file_id", "image_url", "prompt_cache_breakpoint"), true
	case "input_file":
		return responsesReplayFields(part, "type", "detail", "file_data", "file_id", "file_url", "filename", "prompt_cache_breakpoint"), true
	case "input_audio":
		return responsesReplayFields(part, "type", "input_audio", "audio_url", "data", "format"), true
	case "input_video":
		return responsesReplayFields(part, "type", "video_url", "file_id", "detail"), true
	default:
		return nil, false
	}
}

func sanitizeResponsesReplayTools(value any) []any {
	tools, ok := value.([]any)
	if !ok {
		return nil
	}
	result := make([]any, 0, len(tools))
	for _, value := range tools {
		tool, ok := value.(map[string]any)
		if !ok {
			continue
		}
		toolType := strings.TrimSpace(common.Interface2String(tool["type"]))
		var prepared map[string]any
		switch toolType {
		case "function":
			prepared = responsesReplayFields(tool, "type", "name", "description", "parameters", "strict", "defer_loading", "allowed_callers")
		case "custom", "freeform":
			prepared = responsesReplayFields(tool, "type", "name", "description", "format", "defer_loading", "allowed_callers")
		case "namespace":
			prepared = responsesReplayFields(tool, "type", "name", "description")
			prepared["tools"] = sanitizeResponsesReplayTools(tool["tools"])
		case "tool_search":
			execution := strings.TrimSpace(common.Interface2String(tool["execution"]))
			if execution != "" && execution != "client" {
				continue
			}
			prepared = responsesReplayFields(tool, "type", "description", "execution", "parameters")
		default:
			continue
		}
		result = append(result, prepared)
	}
	return result
}

func responsesReplayFields(source map[string]any, fields ...string) map[string]any {
	result := make(map[string]any, len(fields))
	for _, field := range fields {
		if value, exists := source[field]; exists {
			result[field] = value
		}
	}
	return result
}
