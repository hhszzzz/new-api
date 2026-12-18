package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/tidwall/gjson"
)

// PromptAuditSnapshotFromBody reads the prompt-bearing fields from a JSON
// relay body in the protocol the request-processing hook received.
func PromptAuditSnapshotFromBody(format relaytypes.RelayFormat, path string, body []byte) (dto.PromptAuditSnapshot, error) {
	if !promptAuditBodyHasInspectableFields(format, path, body) {
		return dto.PromptAuditSnapshot{}, fmt.Errorf("request body has no recognized prompt fields for relay format %q", format)
	}
	switch format {
	case relaytypes.RelayFormatOpenAI:
		var request dto.GeneralOpenAIRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatOpenAIResponses:
		var request dto.OpenAIResponsesRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatOpenAIResponsesCompaction:
		var request dto.OpenAIResponsesCompactionRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatClaude:
		var request dto.ClaudeRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatGemini:
		lowerPath := strings.ToLower(path)
		if strings.Contains(lowerPath, ":batchembedcontents") {
			var request dto.GeminiBatchEmbeddingRequest
			if err := common.Unmarshal(body, &request); err != nil {
				return dto.PromptAuditSnapshot{}, err
			}
			return request.GetPromptAuditSnapshot(), nil
		}
		if strings.Contains(lowerPath, ":embedcontent") || strings.Contains(lowerPath, "/engines/") {
			var request dto.GeminiEmbeddingRequest
			if err := common.Unmarshal(body, &request); err != nil {
				return dto.PromptAuditSnapshot{}, err
			}
			return request.GetPromptAuditSnapshot(), nil
		}
		var request dto.GeminiChatRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatOpenAIImage:
		var request struct {
			Prompt    *string         `json:"prompt"`
			Input     json.RawMessage `json:"input"`
			Instances json.RawMessage `json:"instances"`
		}
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		if request.Prompt != nil {
			return (&dto.ImageRequest{Prompt: *request.Prompt}).GetPromptAuditSnapshot(), nil
		}
		// Replicate sends input.prompt. Imagen sends a prompt for each instance.
		snapshot := (&dto.ImageRequest{Prompt: gjson.GetBytes(request.Input, "prompt").Str}).GetPromptAuditSnapshot()
		for _, instance := range gjson.ParseBytes(request.Instances).Array() {
			if prompt := instance.Get("prompt").Str; strings.TrimSpace(prompt) != "" {
				snapshot.Segments = append(snapshot.Segments, dto.PromptAuditSegment{Role: "task", User: true, Text: prompt})
			}
		}
		return snapshot, nil
	case relaytypes.RelayFormatOpenAIAudio:
		var request dto.AudioRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatEmbedding:
		var request dto.EmbeddingRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatRerank:
		var request dto.RerankRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatOpenAIAlphaSearch:
		var request dto.AlphaSearchRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		request.RawBody = body
		return request.GetPromptAuditSnapshot(), nil
	case relaytypes.RelayFormatDeepSeekTools:
		var request dto.DeepSeekToolsRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return dto.PromptAuditSnapshot{}, err
		}
		request.RawBody = body
		return request.GetPromptAuditSnapshot(), nil
	default:
		return dto.PromptAuditSnapshot{}, fmt.Errorf("unsupported prompt audit relay format %q", format)
	}
}

func promptAuditBodyHasInspectableFields(format relaytypes.RelayFormat, path string, body []byte) bool {
	has := func(paths ...string) bool {
		for _, candidate := range paths {
			if gjson.GetBytes(body, candidate).Exists() {
				return true
			}
		}
		return false
	}

	switch format {
	case relaytypes.RelayFormatOpenAI:
		return has("messages", "prompt", "prefix", "suffix", "input", "instruction")
	case relaytypes.RelayFormatOpenAIResponses, relaytypes.RelayFormatOpenAIResponsesCompaction:
		return has("input", "instructions", "previous_response_id")
	case relaytypes.RelayFormatClaude:
		return has("messages", "prompt", "system")
	case relaytypes.RelayFormatGemini:
		lowerPath := strings.ToLower(path)
		switch {
		case strings.Contains(lowerPath, ":batchembedcontents"):
			return has("requests")
		case strings.Contains(lowerPath, ":embedcontent"), strings.Contains(lowerPath, "/engines/"):
			return has("content.parts")
		default:
			return has("contents", "systemInstruction", "instances")
		}
	case relaytypes.RelayFormatOpenAIImage:
		return has("prompt", "input.prompt", "instances")
	case relaytypes.RelayFormatOpenAIAudio:
		return has("input", "instructions", "ref_text")
	case relaytypes.RelayFormatEmbedding:
		return has("input")
	case relaytypes.RelayFormatRerank:
		return has("query", "documents")
	case relaytypes.RelayFormatOpenAIAlphaSearch:
		return has("input", "instructions", "commands.search_query")
	case relaytypes.RelayFormatDeepSeekTools:
		return has("query", "ori_question", "url")
	default:
		return false
	}
}
