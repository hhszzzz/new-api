package oaichat

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	sharedbridge "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/bridge"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

const (
	chatFinishReasonLength        = "length"
	chatFinishReasonContentFilter = "content_filter"

	responsesEventCreated                   = "response.created"
	responsesEventInProgress                = "response.in_progress"
	responsesEventCompleted                 = "response.completed"
	responsesEventIncomplete                = "response.incomplete"
	responsesEventContentPartAdded          = "response.content_part.added"
	responsesEventContentPartDone           = "response.content_part.done"
	responsesEventOutputTextDelta           = "response.output_text.delta"
	responsesEventOutputTextDone            = "response.output_text.done"
	responsesEventRefusalDelta              = "response.refusal.delta"
	responsesEventRefusalDone               = "response.refusal.done"
	responsesEventOutputTextAnnotationAdded = "response.output_text.annotation.added"
	responsesEventOutputItemAdded           = "response.output_item.added"
	responsesEventOutputItemDone            = "response.output_item.done"
	responsesEventFunctionArgsDelta         = "response.function_call_arguments.delta"
	responsesEventFunctionArgsDone          = "response.function_call_arguments.done"
	responsesEventCustomToolInputDelta      = "response.custom_tool_call_input.delta"
	responsesEventCustomToolInputDone       = "response.custom_tool_call_input.done"
	responsesEventReasoningSummaryPartAdded = "response.reasoning_summary_part.added"
	responsesEventReasoningSummaryDelta     = "response.reasoning_summary_text.delta"
	responsesEventReasoningSummaryDone      = "response.reasoning_summary_text.done"
	responsesEventReasoningSummaryPartDone  = "response.reasoning_summary_part.done"
	responsesEventReasoningPartAdded        = responsesEventReasoningSummaryPartAdded
	responsesEventReasoningPartDone         = responsesEventReasoningSummaryPartDone
	responsesOutputTypeFunctionCall         = "function_call"
	responsesOutputTypeCustomToolCall       = "custom_tool_call"
	responsesOutputTypeMessage              = "message"
	responsesOutputTypeReasoning            = "reasoning"
	responsesIncompleteReasonContentFilter  = "content_filter"
	responsesIncompleteReasonMaxTokens      = "max_output_tokens"
)

func normalizeResponsesResponseID(id string) string {
	id = strings.TrimSpace(id)
	if strings.HasPrefix(id, "resp_") && len(id) > len("resp_") {
		return id
	}
	seed := responsesIDSeed(id)
	if seed == "" {
		seed = responsesIDSeed(kitutil.GetUUID())
	}
	return "resp_" + seed
}

func responsesSyntheticItemID(prefix, responseID string, index int) string {
	seed := strings.TrimPrefix(normalizeResponsesResponseID(responseID), "resp_")
	return fmt.Sprintf("%s_%s_%d", prefix, seed, index)
}

func responsesIDSeed(id string) string {
	id = strings.TrimSpace(id)
	var seed strings.Builder
	seed.Grow(len(id))
	for _, char := range id {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
			seed.WriteRune(char)
		case char == '_' || char == '-':
			seed.WriteRune(char)
		default:
			seed.WriteByte('_')
		}
	}
	return strings.Trim(seed.String(), "_-")
}

func uniqueResponsesToolCallID(used map[string]struct{}, candidate string, responseID string, index int) string {
	if used == nil {
		used = make(map[string]struct{})
	}
	candidate = strings.TrimSpace(candidate)
	if candidate != "" {
		if _, exists := used[candidate]; !exists {
			used[candidate] = struct{}{}
			return candidate
		}
	}

	base := responsesSyntheticItemID("call", responseID, index)
	candidate = base
	for suffix := 1; ; suffix++ {
		if _, exists := used[candidate]; !exists {
			used[candidate] = struct{}{}
			return candidate
		}
		candidate = fmt.Sprintf("%s_%d", base, suffix)
	}
}

func ChatCompletionsResponseToResponsesResponse(resp *dto.OpenAITextResponse, id string) (*dto.OpenAIResponsesResponse, *dto.Usage, error) {
	return ChatCompletionsResponseToResponsesResponseWithTools(resp, id, nil)
}

func ChatCompletionsResponseToResponsesResponseWithToolState(resp *dto.OpenAITextResponse, id string, toolState *sharedbridge.ToolState) (*dto.OpenAIResponsesResponse, *dto.Usage, error) {
	return ChatCompletionsResponseToResponsesResponseWithTools(resp, id, responsesToolStateFromBridge(resp, toolState))
}

func ChatCompletionsResponseToResponsesResponseWithBridgeState(resp *dto.OpenAITextResponse, id string, toolState *sharedbridge.ToolState, outputState *sharedbridge.ResponseOutputState) (*dto.OpenAIResponsesResponse, *dto.Usage, error) {
	return chatCompletionsResponseToResponsesResponseWithBridgeState(resp, id, responsesToolStateFromBridge(resp, toolState), toolState, outputState)
}

func responsesToolStateFromBridge(resp *dto.OpenAITextResponse, bridge *sharedbridge.ToolState) *convmeta.ResponsesToolState {
	if resp == nil || bridge == nil {
		return nil
	}
	state := &convmeta.ResponsesToolState{CustomToolNames: make(map[string]struct{}), Namespaces: make(map[string]string)}
	for _, choice := range resp.Choices {
		for _, call := range choice.Message.ParseToolCalls() {
			identity, ok := bridge.ResolveUpstream(call.Function.Name)
			if !ok {
				continue
			}
			if identity.Kind == sharedbridge.ToolKindCustom {
				state.CustomToolNames[identity.UpstreamName] = struct{}{}
			}
			if identity.Namespace != "" && identity.Namespace != convmeta.DefaultResponsesToolNamespace {
				state.Namespaces[identity.UpstreamName] = identity.Namespace
			}
		}
	}
	if len(state.CustomToolNames) == 0 && len(state.Namespaces) == 0 {
		return nil
	}
	return state
}

// ChatCompletionsResponseToResponsesResponseWithTools also restores function
// calls that tools marks as Responses custom tools into custom_tool_call items.
func ChatCompletionsResponseToResponsesResponseWithTools(resp *dto.OpenAITextResponse, id string, tools *convmeta.ResponsesToolState) (*dto.OpenAIResponsesResponse, *dto.Usage, error) {
	return chatCompletionsResponseToResponsesResponseWithBridgeState(resp, id, tools, nil, nil)
}

func chatCompletionsResponseToResponsesResponseWithBridgeState(resp *dto.OpenAITextResponse, id string, tools *convmeta.ResponsesToolState, bridge *sharedbridge.ToolState, outputState *sharedbridge.ResponseOutputState) (*dto.OpenAIResponsesResponse, *dto.Usage, error) {
	if resp == nil {
		return nil, nil, errors.New("response is nil")
	}

	usage := UsageFromChatUsage(&resp.Usage)
	responseID := normalizeResponsesResponseID(id)
	out := &dto.OpenAIResponsesResponse{
		ID:        responseID,
		Object:    "response",
		CreatedAt: dto.IntValue(chatCreatedAt(resp.Created)),
		Status:    []byte(`"completed"`),
		Model:     resp.Model,
		Output:    make([]dto.ResponsesOutput, 0),
		Usage:     usage,
	}

	if len(resp.Choices) == 0 {
		return out, usage, nil
	}

	choice := resp.Choices[0]
	toolCalls := choice.Message.ParseToolCalls()
	if status, details := ResponsesStatusFromChatFinishReason(choice.FinishReason); status != "" {
		out.Status = []byte(fmt.Sprintf("%q", status))
		out.IncompleteDetails = details
	}

	if reasoning := choice.Message.GetReasoningContent(); reasoning != "" {
		out.Output = append(out.Output, dto.ResponsesOutput{
			Type:   responsesOutputTypeReasoning,
			ID:     responsesSyntheticItemID("rs", responseID, 0),
			Status: responseOutputStatus(out),
			Summary: []dto.ResponsesReasoningSummaryPart{
				{
					Type: "summary_text",
					Text: reasoning,
				},
			},
		})
	}
	if text, refusal := choice.Message.StringContent(), choice.Message.GetRefusalContent(); text != "" || refusal != "" {
		annotations, err := chatAnnotationsToResponses(choice.Message.Annotations)
		if err != nil {
			return nil, nil, err
		}
		out.Output = append(out.Output, dto.ResponsesOutput{
			Type:    responsesOutputTypeMessage,
			ID:      responsesSyntheticItemID("msg", responseID, 0),
			Status:  responseOutputStatus(out),
			Role:    "assistant",
			Phase:   chatMessagePhase(len(toolCalls) > 0),
			Content: make([]dto.ResponsesOutputContent, 0, 2),
		})
		content := make([]dto.ResponsesOutputContent, 0, 2)
		if text != "" {
			content = append(content, dto.ResponsesOutputContent{Type: "output_text", Text: text, Annotations: annotations})
		}
		if refusal != "" {
			content = append(content, dto.ResponsesOutputContent{Type: "refusal", Refusal: refusal})
		}
		out.Output[len(out.Output)-1].Content = content
	}

	usedToolCallIDs := make(map[string]struct{}, len(toolCalls))
	for i, toolCall := range toolCalls {
		if (toolCall.Type == "" || toolCall.Type == "function") && strings.TrimSpace(toolCall.Function.Name) == "" {
			continue
		}
		toolOutput, err := chatToolCallToResponsesOutputWithBridge(toolCall, responseID, i, responseOutputStatus(out), tools, bridge)
		if err != nil {
			return nil, nil, err
		}
		callID := uniqueResponsesToolCallID(usedToolCallIDs, toolOutput.CallId, responseID, i)
		toolOutput.CallId = callID
		toolOutput.ID = responsesSyntheticItemID("fc", responseID, i)
		out.Output = append(out.Output, toolOutput)
	}
	if outputState != nil && len(outputState.Items) > 0 {
		out.Output = orderChatResponsesOutput(out.Output, outputState, responseID, responseOutputStatus(out), choice.Message.StringContent(), choice.Message.GetRefusalContent(), choice.Message.GetReasoningContent(), len(toolCalls) > 0)
	}

	return out, usage, nil
}

func orderChatResponsesOutput(outputs []dto.ResponsesOutput, state *sharedbridge.ResponseOutputState, responseID string, status string, text string, refusal string, reasoning string, hasToolCalls bool) []dto.ResponsesOutput {
	tools := make([]dto.ResponsesOutput, 0)
	for _, output := range outputs {
		if output.Type == responsesOutputTypeFunctionCall || output.Type == responsesOutputTypeCustomToolCall || output.Type == "tool_search_call" || output.Type == "local_shell_call" {
			tools = append(tools, output)
		}
	}
	ordered := make([]dto.ResponsesOutput, 0, len(outputs))
	usedTools := make([]bool, len(tools))
	usedMessage, usedReasoning, usedRefusal := false, false, false
	messageIndex, reasoningIndex := 0, 0
	for _, item := range state.Items {
		switch item.Kind {
		case sharedbridge.ResponseOutputKindMessage:
			messageRefusal := ""
			if !usedRefusal {
				messageRefusal = refusal
				usedRefusal = refusal != ""
			}
			if item.Text == "" && messageRefusal == "" {
				continue
			}
			ordered = append(ordered, chatResponseMessageOutput(responseID, messageIndex, item.Text, messageRefusal, hasToolCalls, status))
			messageIndex++
			usedMessage = true
		case sharedbridge.ResponseOutputKindReasoning:
			if item.Text == "" && item.EncryptedContent == "" {
				continue
			}
			ordered = append(ordered, chatResponseReasoningOutput(responseID, reasoningIndex, item.Text, item.EncryptedContent, status))
			reasoningIndex++
			usedReasoning = true
		case sharedbridge.ResponseOutputKindTool:
			if item.ToolIndex < 0 || item.ToolIndex >= len(tools) || usedTools[item.ToolIndex] {
				continue
			}
			ordered = append(ordered, tools[item.ToolIndex])
			usedTools[item.ToolIndex] = true
		}
	}
	if reasoning != "" && !usedReasoning {
		ordered = append(ordered, chatResponseReasoningOutput(responseID, reasoningIndex, reasoning, "", status))
	}
	if (text != "" && !usedMessage) || (refusal != "" && !usedRefusal) {
		messageText, messageRefusal := "", ""
		if !usedMessage {
			messageText = text
		}
		if !usedRefusal {
			messageRefusal = refusal
		}
		ordered = append(ordered, chatResponseMessageOutput(responseID, messageIndex, messageText, messageRefusal, hasToolCalls, status))
	}
	for index, tool := range tools {
		if !usedTools[index] {
			ordered = append(ordered, tool)
		}
	}
	return ordered
}

func chatMessagePhase(hasToolCalls bool) string {
	if hasToolCalls {
		return "commentary"
	}
	return "final_answer"
}

func chatResponseMessageOutput(responseID string, index int, text, refusal string, hasToolCalls bool, status string) dto.ResponsesOutput {
	content := make([]dto.ResponsesOutputContent, 0, 2)
	if text != "" {
		content = append(content, dto.ResponsesOutputContent{Type: "output_text", Text: text, Annotations: []any{}})
	}
	if refusal != "" {
		content = append(content, dto.ResponsesOutputContent{Type: "refusal", Refusal: refusal})
	}
	return dto.ResponsesOutput{
		Type: responsesOutputTypeMessage, ID: responsesSyntheticItemID("msg", responseID, index),
		Status: status, Role: "assistant", Phase: chatMessagePhase(hasToolCalls), Content: content,
	}
}

func chatResponseReasoningOutput(responseID string, index int, text, encryptedContent, status string) dto.ResponsesOutput {
	output := dto.ResponsesOutput{
		Type: responsesOutputTypeReasoning, ID: responsesSyntheticItemID("rs", responseID, index),
		Status: status, EncryptedContent: encryptedContent,
	}
	if text != "" {
		output.Summary = []dto.ResponsesReasoningSummaryPart{{Type: "summary_text", Text: text}}
	}
	return output
}

func chatAnnotationsToResponses(raw []byte) ([]any, error) {
	if len(raw) == 0 {
		return []any{}, nil
	}
	var annotations []map[string]any
	if err := kitutil.Unmarshal(raw, &annotations); err != nil {
		return nil, fmt.Errorf("invalid Chat annotations: %w", err)
	}
	converted := make([]any, 0, len(annotations))
	for _, annotation := range annotations {
		if strings.TrimSpace(kitutil.Interface2String(annotation["type"])) != "url_citation" {
			converted = append(converted, annotation)
			continue
		}
		citation, ok := annotation["url_citation"].(map[string]any)
		if !ok {
			converted = append(converted, annotation)
			continue
		}
		flattened := make(map[string]any, len(citation)+1)
		flattened["type"] = "url_citation"
		maps.Copy(flattened, citation)
		converted = append(converted, flattened)
	}
	return converted, nil
}

func ResponsesStatusFromChatFinishReason(finishReason string) (string, *dto.IncompleteDetails) {
	switch strings.TrimSpace(finishReason) {
	case chatFinishReasonLength:
		return "incomplete", &dto.IncompleteDetails{Reason: responsesIncompleteReasonMaxTokens}
	case chatFinishReasonContentFilter:
		return "incomplete", &dto.IncompleteDetails{Reason: responsesIncompleteReasonContentFilter}
	default:
		return "completed", nil
	}
}

func UsageFromChatUsage(src *dto.Usage) *dto.Usage {
	usage := &dto.Usage{}
	if src == nil {
		return usage
	}
	usage.UsageSemantic = src.UsageSemantic
	usage.UsageSource = src.UsageSource
	usage.BillingUsage = dto.CloneBillingUsage(src.BillingUsage)
	if usage.BillingUsage == nil {
		usage.BillingUsage = dto.NewOpenAIChatBillingUsage(src)
	}
	usage.Cost = src.Cost
	if src.PromptTokens != 0 {
		usage.PromptTokens = src.PromptTokens
		usage.InputTokens = src.PromptTokens
	}
	if src.CompletionTokens != 0 {
		usage.CompletionTokens = src.CompletionTokens
		usage.OutputTokens = src.CompletionTokens
	}
	if src.TotalTokens != 0 {
		usage.TotalTokens = src.TotalTokens
	} else {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	if src.PromptTokensDetails.CachedTokens != 0 ||
		src.PromptTokensDetails.ImageTokens != 0 ||
		src.PromptTokensDetails.AudioTokens != 0 ||
		src.PromptTokensDetails.CachedCreationTokens != 0 ||
		src.PromptTokensDetails.CacheWriteTokens != 0 ||
		src.PromptTokensDetails.CacheCreationInputTokens != 0 ||
		src.PromptTokensDetails.TextTokens != 0 {
		details := src.PromptTokensDetails.Clone()
		usage.InputTokensDetails = &details
	}
	if src.CompletionTokenDetails.ReasoningTokens != 0 ||
		src.CompletionTokenDetails.TextTokens != 0 ||
		src.CompletionTokenDetails.AudioTokens != 0 ||
		src.CompletionTokenDetails.ImageTokens != 0 {
		usage.CompletionTokenDetails = src.CompletionTokenDetails
	}
	usage.ClaudeCacheCreation5mTokens = src.ClaudeCacheCreation5mTokens
	usage.ClaudeCacheCreation1hTokens = src.ClaudeCacheCreation1hTokens
	return usage
}

func responseOutputStatus(resp *dto.OpenAIResponsesResponse) string {
	if resp == nil || resp.StatusString() != "incomplete" {
		return "completed"
	}
	return "incomplete"
}

func chatToolCallToResponsesOutput(toolCall dto.ToolCallRequest, responseID string, index int, status string, tools *convmeta.ResponsesToolState) (dto.ResponsesOutput, error) {
	return chatToolCallToResponsesOutputWithBridge(toolCall, responseID, index, status, tools, nil)
}

func chatToolCallToResponsesOutputWithBridge(toolCall dto.ToolCallRequest, responseID string, index int, status string, tools *convmeta.ResponsesToolState, bridge *sharedbridge.ToolState) (dto.ResponsesOutput, error) {
	callID := strings.TrimSpace(toolCall.ID)
	if callID == "" {
		callID = fmt.Sprintf("call_%d", index)
	}
	if toolCall.Type == "" || toolCall.Type == "function" {
		if bridge != nil {
			if identity, ok := bridge.ResolveUpstream(toolCall.Function.Name); ok {
				switch identity.Kind {
				case sharedbridge.ToolKindCustom:
					return dto.ResponsesOutput{
						Type:      responsesOutputTypeCustomToolCall,
						ID:        callID,
						Status:    status,
						CallId:    callID,
						Name:      identity.Name,
						Namespace: identity.Namespace,
						Input:     chatArgumentsRawMessage(customToolInputFromArguments(toolCall.Function.Arguments)),
					}, nil
				case sharedbridge.ToolKindToolSearch:
					return dto.ResponsesOutput{Type: "tool_search_call", ID: responsesSyntheticItemID("ts", responseID, index), Status: status, CallId: callID, Execution: "client", Arguments: []byte(toolCall.Function.Arguments)}, nil
				case sharedbridge.ToolKindLocalShell:
					return dto.ResponsesOutput{Type: "local_shell_call", ID: responsesSyntheticItemID("ls", responseID, index), Status: status, CallId: callID, Action: sharedbridge.LocalShellActionRaw(toolCall.Function.Arguments)}, nil
				}
			}
		}
		namespace, name := tools.ResponsesToolName(toolCall.Function.Name)
		if tools.IsCustomTool(toolCall.Function.Name) {
			return dto.ResponsesOutput{
				Type:      responsesOutputTypeCustomToolCall,
				ID:        callID,
				Status:    status,
				CallId:    callID,
				Name:      name,
				Namespace: namespace,
				Input:     chatArgumentsRawMessage(customToolInputFromArguments(toolCall.Function.Arguments)),
			}, nil
		}
		return dto.ResponsesOutput{
			Type:      responsesOutputTypeFunctionCall,
			ID:        callID,
			Status:    status,
			CallId:    callID,
			Name:      name,
			Namespace: namespace,
			Arguments: chatArgumentsRawMessage(toolCall.Function.Arguments),
		}, nil
	}
	if toolCall.Type == dto.CustomType && len(toolCall.Custom) > 0 {
		var custom struct {
			Name  string `json:"name"`
			Input string `json:"input"`
		}
		if err := kitutil.Unmarshal(toolCall.Custom, &custom); err == nil {
			namespace, name := tools.ResponsesToolName(strings.TrimSpace(custom.Name))
			return dto.ResponsesOutput{
				Type:      responsesOutputTypeCustomToolCall,
				ID:        callID,
				Status:    status,
				CallId:    callID,
				Name:      name,
				Namespace: namespace,
				Input:     chatArgumentsRawMessage(custom.Input),
			}, nil
		}
	}
	return dto.ResponsesOutput{
		Type:      toolCall.Type,
		ID:        callID,
		Status:    status,
		CallId:    callID,
		Arguments: toolCall.Custom,
	}, nil
}

// customToolInputFromArguments unwraps the raw custom tool input from the
// {"input": ...} arguments a Chat function call carries. Arguments of any other
// shape are returned unchanged so the model's output is never dropped.
func customToolInputFromArguments(arguments string) string {
	var value map[string]any
	if err := kitutil.UnmarshalJsonStr(arguments, &value); err != nil {
		return arguments
	}
	input, ok := value[convmeta.CustomToolInputArgument]
	if !ok {
		return arguments
	}
	if text, ok := input.(string); ok {
		return text
	}
	raw, err := kitutil.Marshal(input)
	if err != nil {
		return arguments
	}
	return string(raw)
}

func chatArgumentsRawMessage(arguments string) []byte {
	raw, err := kitutil.Marshal(arguments)
	if err != nil {
		return []byte(`""`)
	}
	return raw
}

func chatCreatedAt(created any) int {
	switch v := created.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case float32:
		return int(v)
	case string:
		if parsed := kitutil.String2Int(v); parsed != 0 {
			return parsed
		}
	}
	return int(time.Now().Unix())
}

func responsesStreamEvent(eventType string, payload dto.ResponsesStreamResponse) ChatToResponsesStreamEvent {
	payload.Type = eventType
	return ChatToResponsesStreamEvent{
		Type:    eventType,
		Payload: payload,
	}
}

func intPtr(v int) *int {
	return &v
}

func stringPtr(v string) *string {
	return &v
}
