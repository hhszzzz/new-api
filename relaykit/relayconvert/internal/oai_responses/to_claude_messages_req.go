package oairesponses

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	sharedbridge "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/bridge"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	sharedopenai "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/openai"
	sharedtoolmedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/toolmedia"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/toolconv"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
)

func convertOpenAIResponsesRequestToClaudeMessages(c context.Context, info convmeta.Meta, request any) (any, error) {
	responsesRequest, err := OpenAIResponsesRequestFromAny(request)
	if err != nil {
		return nil, err
	}
	return OpenAIResponsesRequestToClaudeMessages(c, info, responsesRequest)
}

func OpenAIResponsesRequestToClaudeMessages(c context.Context, info convmeta.Meta, req *dto.OpenAIResponsesRequest) (*dto.ClaudeRequest, error) {
	if req == nil {
		return nil, fmt.Errorf("request is nil")
	}
	if req.Model == "" {
		return nil, fmt.Errorf("model is required")
	}
	if _, err := statelessRequestOptions(c, info, types.RelayFormatClaude, req); err != nil {
		return nil, err
	}

	cache := sharedclaude.MessageCache{Enabled: convmeta.OptionsOf(info).Claude.ResponsesPromptCaching}
	claudeRequest := &dto.ClaudeRequest{
		Model:       req.Model,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Stream:      req.Stream,
	}
	if req.MaxOutputTokens != nil {
		claudeRequest.MaxTokens = kitutil.GetPointer(*req.MaxOutputTokens)
	}
	functions, err := RequestFunctionDeclarations(req.Tools)
	if err != nil {
		return nil, err
	}
	if len(functions) > 0 {
		claudeRequest.Tools = responsesFunctionDeclarationsToClaudeTools(functions)
	}

	toolChoice, err := RequestToolChoiceToChat(req.ToolChoice)
	if err != nil {
		return nil, err
	}
	if toolChoice != nil || RawJSONPresent(req.ParallelToolCalls) {
		claudeRequest.ToolChoice = sharedclaude.MapOpenAIToolChoice(toolChoice, ParallelToolCalls(req.ParallelToolCalls))
	}
	_, toolState, err := toolconv.PrepareResponsesToolsForChat(c, req)
	if err != nil {
		return nil, err
	}
	sourceReasoning, diagnostics, err := reasoning.FromOpenAIResponses(req)
	if err != nil {
		return nil, reasoning.AsClientError(err)
	}
	convdiag.Add(c, diagnostics...)
	if err := sharedclaude.ApplyReasoning(c, claudeRequest, info, sourceReasoning, true); err != nil {
		return nil, reasoning.AsClientError(err)
	}
	if claudeRequest.MaxTokens == nil {
		if defaultMaxTokens, configured := convmeta.OptionsOf(info).Claude.DefaultMaxTokensFor(claudeRequest.Model); configured {
			value := uint(defaultMaxTokens)
			claudeRequest.MaxTokens = &value
		}
	}

	systemMessages := make([]dto.ClaudeMediaMessage, 0)
	if RawJSONPresent(req.Instructions) {
		instructions, err := JSONString(req.Instructions)
		if err != nil {
			return nil, fmt.Errorf("invalid instructions: %w", err)
		}
		if strings.TrimSpace(instructions) != "" {
			systemMessages = append(systemMessages, dto.ClaudeMediaMessage{
				Type: "text",
				Text: kitutil.GetPointer(instructions),
			})
		}
	}

	leadingInstructions := len(systemMessages)
	inputItems, err := InputItems(req.Input)
	if err != nil {
		return nil, err
	}
	inputItems, err = filterIncompleteResponsesToolHistory(inputItems, true)
	if err != nil {
		return nil, err
	}
	allowLossy := convmeta.OptionsOf(info).ToolLossPolicy == types.ConversionLossPolicyAllow
	for _, item := range inputItems {
		itemType := strings.TrimSpace(kitutil.Interface2String(item["type"]))
		switch itemType {
		case ResponsesInputTypeFunctionCall:
			toolUse, err := responsesCallItemToClaudeToolUse(item, "arguments", sharedbridge.ToolKindFunction, toolState)
			if err != nil {
				return nil, err
			}
			claudeRequest.Messages = appendClaudeToolUse(claudeRequest.Messages, toolUse)
		case ResponsesInputTypeCustomToolCall:
			toolUse, err := responsesCallItemToClaudeToolUse(item, "input", sharedbridge.ToolKindCustom, toolState)
			if err != nil {
				return nil, err
			}
			claudeRequest.Messages = appendClaudeToolUse(claudeRequest.Messages, toolUse)
		case ResponsesInputTypeFunctionCallOutput, ResponsesInputTypeCustomToolOutput:
			result, err := responsesToolOutputToClaude(c, CallID(item), item["output"], &cache)
			if err != nil {
				return nil, err
			}
			claudeRequest.Messages = appendClaudeToolResult(claudeRequest.Messages, result)
		case "tool_search_call":
			toolUse, err := responsesCallItemToClaudeToolUse(item, "arguments", sharedbridge.ToolKindToolSearch, toolState)
			if err != nil {
				return nil, err
			}
			claudeRequest.Messages = appendClaudeToolUse(claudeRequest.Messages, toolUse)
		case "local_shell_call":
			toolUse, err := responsesCallItemToClaudeToolUse(item, "action", sharedbridge.ToolKindLocalShell, toolState)
			if err != nil {
				return nil, err
			}
			claudeRequest.Messages = appendClaudeToolUse(claudeRequest.Messages, toolUse)
		case "tool_search_output":
			result, err := responsesToolOutputToClaude(c, CallID(item), item["tools"], &cache)
			if err != nil {
				return nil, err
			}
			claudeRequest.Messages = appendClaudeToolResult(claudeRequest.Messages, result)
		case "local_shell_call_output":
			result, err := responsesToolOutputToClaude(c, CallID(item), item["output"], &cache)
			if err != nil {
				return nil, err
			}
			claudeRequest.Messages = appendClaudeToolResult(claudeRequest.Messages, result)
		case "additional_tools":
			continue
		case "reasoning":
			encodedState := kitutil.Interface2String(item["encrypted_content"])
			if encodedState == "" {
				continue
			}
			if info == nil || !info.HasChannelMeta() {
				return nil, fmt.Errorf("provider reasoning state requires its originating channel")
			}
			block, ok, err := sharedclaude.DecodeThinkingBlock(encodedState, info.GetChannelID(), convmeta.OptionsOf(info).ProviderStateSecret)
			if err != nil {
				return nil, fmt.Errorf("invalid Anthropic reasoning state: %w", err)
			}
			if !ok {
				return nil, fmt.Errorf("provider reasoning state cannot be restored on this channel")
			}
			claudeRequest.Messages = appendClaudeConversationContent(claudeRequest.Messages, "assistant", []dto.ClaudeMediaMessage{block})
		default:
			if toolconv.IsResponsesHostedHistoryItem(itemType) {
				return nil, fmt.Errorf("Responses server tool history item %q cannot be converted to Anthropic Messages without losing context", itemType)
			}
			sourceRole := strings.TrimSpace(kitutil.Interface2String(item["role"]))
			role := responsesClaudeRole(sourceRole)
			parts, err := responsesInputContentToClaudeMediaMessages(c, item["content"], role, &cache, allowLossy)
			if err != nil {
				return nil, err
			}
			if sourceRole == "" && len(parts) == 0 {
				continue
			}
			if role == "system" {
				systemMessages = append(systemMessages, parts...)
				if len(claudeRequest.Messages) == 0 {
					leadingInstructions = len(systemMessages)
				}
				continue
			}
			if len(parts) == 0 {
				continue
			}
			claudeRequest.Messages = appendClaudeConversationContent(claudeRequest.Messages, role, parts)
		}
	}
	claudeRequest.Messages = omitTrailingAssistantText(c, claudeRequest.Messages,
		func(message dto.ClaudeMessage) bool { return message.Role == "user" },
		func(message dto.ClaudeMessage) bool {
			return message.Role == "assistant" && !slices.ContainsFunc(claudeMessageContentParts(message.Content), func(part dto.ClaudeMediaMessage) bool { return part.Type == "tool_use" })
		})
	claudeRequest.Messages = normalizeResponsesClaudeMessages(claudeRequest.Messages)

	cache.ReconcileInstructions(systemMessages[leadingInstructions:], claudeRequest.Messages)
	if err := cache.Check(c, info, types.RelayFormatOpenAIResponses, types.RelayFormatClaude); err != nil {
		return nil, err
	}
	if len(systemMessages) > 0 {
		claudeRequest.System = systemMessages
	}
	if len(claudeRequest.Messages) > 0 || len(systemMessages) > 0 {
		claudeRequest.Messages = ensureClaudeMessagesStartWithUser(claudeRequest.Messages)
	}
	if len(claudeRequest.Messages) == 0 {
		return nil, fmt.Errorf("cannot convert Responses request: empty Messages input")
	}
	if err := applyResponsesReasoningToClaude(req, claudeRequest); err != nil {
		return nil, err
	}
	if err := sharedclaude.ResolveThinkingToolChoice(claudeRequest); err != nil {
		return nil, err
	}
	// Checked last so every injection path has had its chance to satisfy the
	// required field.
	if claudeRequest.MaxTokens == nil {
		return nil, sharedclaude.ErrMissingMaxTokens
	}
	// A cache key or prior turns alone do not authorize a billed cache write.
	return claudeRequest, nil
}

func responsesFunctionDeclarationsToClaudeTools(functions []dto.FunctionRequest) []any {
	tools := make([]any, 0, len(functions))
	for _, function := range functions {
		inputSchema, _, _ := sharedclaude.FunctionParametersToInputSchema(function.Parameters)
		tools = append(tools, &dto.Tool{
			Name:        function.Name,
			Description: function.Description,
			InputSchema: inputSchema,
			Strict:      function.Strict,
		})
	}
	return tools
}

func responsesInputContentToClaudeMediaMessages(c context.Context, content any, role string, cache *sharedclaude.MessageCache, allowLossy bool) ([]dto.ClaudeMediaMessage, error) {
	contentParts, err := ContentParts(content)
	if err != nil {
		return nil, err
	}

	parts := make([]dto.ClaudeMediaMessage, 0, len(contentParts))
	for _, contentPart := range contentParts {
		cacheControl, err := cache.Block(contentPart)
		if err != nil {
			return nil, err
		}
		partType := strings.TrimSpace(kitutil.Interface2String(contentPart["type"]))
		switch partType {
		case "input_text", "output_text", "text":
			text := kitutil.Interface2String(contentPart["text"])
			if text != "" {
				parts = append(parts, dto.ClaudeMediaMessage{
					Type:         "text",
					Text:         kitutil.GetPointer(text),
					CacheControl: cacheControl,
				})
			}
		case "input_image", "input_file", "input_audio", "input_video":
			if partType == "input_audio" || partType == "input_video" {
				if err := omitUnsupportedResponsesContent(c, cache, cacheControl, partType, "Claude Messages cannot carry this content type", allowLossy); err != nil {
					return nil, err
				}
				continue
			}
			source := ContentPartToFileSource(contentPart)
			if source == nil {
				reason := "content has no reusable URL or data source"
				if strings.TrimSpace(kitutil.Interface2String(contentPart["file_id"])) != "" {
					reason = "provider file IDs cannot be reused across protocols"
				}
				if err := omitUnsupportedResponsesContent(c, cache, cacheControl, partType, reason, allowLossy); err != nil {
					return nil, err
				}
				continue
			}
			reason := ""
			var block dto.ClaudeMediaMessage
			base64Data, mimeType, err := relaymedia.ResolveBase64Data(c, source, "formatting Responses input for Claude")
			if err != nil {
				return nil, fmt.Errorf("get file data failed: %s", err.Error())
			}
			block, reason = sharedclaude.MediaBlock(base64Data, mimeType, partType == "input_image")
			if reason != "" {
				if err := omitUnsupportedResponsesContent(c, cache, cacheControl, partType, reason, allowLossy); err != nil {
					return nil, err
				}
				continue
			}
			if role == "system" && block.Type != "text" {
				if err := omitUnsupportedResponsesContent(c, cache, cacheControl, partType, "system and developer messages must be text-only", allowLossy); err != nil {
					return nil, err
				}
				continue
			}
			block.CacheControl = cacheControl
			parts = append(parts, block)
		default:
			if err := omitUnsupportedResponsesContent(c, cache, cacheControl, partType, "Claude Messages cannot carry this content type", allowLossy); err != nil {
				return nil, err
			}
		}
	}
	return parts, nil
}

func omitUnsupportedResponsesContent(c context.Context, cache *sharedclaude.MessageCache, cacheControl json.RawMessage, partType string, reason string, allowLossy bool) error {
	if !allowLossy {
		return fmt.Errorf("Responses content type %q cannot be converted to Claude Messages: %s", partType, reason)
	}
	cache.OmitContent(cacheControl)
	convdiag.Add(c, types.ConversionDiagnostic{
		Code:     "unsupported_media_type",
		Path:     "input.content",
		Message:  reason + "; the part was omitted",
		Severity: types.ConversionDiagnosticError,
	})
	return nil
}

func responsesCallItemToClaudeToolUse(item map[string]any, inputKey string, kind sharedbridge.ToolKind, toolState *sharedbridge.ToolState) (dto.ClaudeMediaMessage, error) {
	name := strings.TrimSpace(kitutil.Interface2String(item["name"]))
	namespace := strings.TrimSpace(kitutil.Interface2String(item["namespace"]))
	if kind == sharedbridge.ToolKindToolSearch {
		name, namespace = "tool_search", ""
	}
	if kind == sharedbridge.ToolKindLocalShell {
		name, namespace = sharedbridge.LocalShellToolName, ""
	}
	if name == "" {
		return dto.ClaudeMediaMessage{}, fmt.Errorf("%s item is missing name", item["type"])
	}
	upstreamName, err := toolconv.UpstreamToolName(toolState, kind, namespace, name)
	if err != nil {
		return dto.ClaudeMediaMessage{}, err
	}
	var input map[string]any
	switch kind {
	case sharedbridge.ToolKindCustom:
		input = ObjectValue(toolconv.CustomInputArguments(item[inputKey]), inputKey)
	case sharedbridge.ToolKindToolSearch:
		input = ObjectValue(toolconv.ToolSearchArguments(item[inputKey]), inputKey)
	case sharedbridge.ToolKindLocalShell:
		input = ObjectValue(sharedbridge.LocalShellCallArguments(item[inputKey]), inputKey)
	default:
		input, err = responsesFunctionArgumentsObject(item[inputKey])
		if err != nil {
			return dto.ClaudeMediaMessage{}, fmt.Errorf("function_call %q: %w", CallID(item), err)
		}
	}
	return dto.ClaudeMediaMessage{Type: "tool_use", Id: CallID(item), Name: upstreamName, Input: input}, nil
}

// responsesToolOutputToClaude maps a function_call_output payload onto Claude
// tool_result content. A Responses content-part array becomes the text, image,
// and document blocks tool_result accepts; stringifying it instead would hand
// base64 media to the upstream text tokenizer. An array holding any other part
// type, or media that cannot be resolved, keeps the stringified form, and other
// payload shapes pass through unchanged.
func responsesToolOutputToClaude(c context.Context, id string, value any, cache *sharedclaude.MessageCache) (dto.ClaudeMediaMessage, error) {
	result := dto.ClaudeMediaMessage{Type: "tool_result", ToolUseId: id, Content: value}
	if sharedtoolmedia.ContainsMCPImage(value) {
		cleaned, media, changed, err := sharedtoolmedia.StripAndClamp(
			value,
			sharedtoolmedia.ImagesOnly,
			map[string]any{"type": "text", "text": sharedtoolmedia.ToolResultMediaAttachedMarker},
			sharedtoolmedia.ToolResultMediaAttachedMarker,
		)
		if err != nil {
			return result, err
		}
		if changed {
			parts := make([]dto.ClaudeMediaMessage, 0, len(media)+1)
			text := sharedopenai.ToolOutputText(cleaned)
			if text != "" {
				parts = append(parts, dto.ClaudeMediaMessage{Type: "text", Text: kitutil.GetPointer(text)})
			}
			for _, item := range media {
				if image, ok := claudeImageFromToolMedia(item); ok {
					parts = append(parts, image)
				}
			}
			result.Content = parts
			return result, nil
		}
	}
	rawParts, ok := value.([]any)
	if !ok || len(rawParts) == 0 {
		if value == nil {
			result.Content = ""
		}
		return result, nil
	}
	labels := make([]string, 0, len(rawParts))
	for _, rawPart := range rawParts {
		part, isMap := rawPart.(map[string]any)
		if !isMap {
			result.Content = sharedopenai.ToolOutputText(value)
			return result, nil
		}
		switch partType := strings.TrimSpace(kitutil.Interface2String(part["type"])); partType {
		case "input_text", "output_text", "text":
		case "input_image", "input_file", "input_audio", "input_video":
			if label := "[" + strings.TrimPrefix(partType, "input_") + "]"; !slices.Contains(labels, label) {
				labels = append(labels, label)
			}
		default:
			result.Content = sharedopenai.ToolOutputText(value)
			return result, nil
		}
	}
	// Only recognized arrays are content parts. Arbitrary tool JSON above
	// may contain application fields named like protocol cache hints.
	result, err := cache.ToolResult(id, rawParts)
	if err != nil {
		return result, err
	}
	blocks, err := responsesInputContentToClaudeMediaMessages(c, result.Content, "tool", cache, false)
	if err != nil {
		// Serialized JSON cannot stand in for the media in a cached prefix.
		cache.OmitContent(nil)
		result.Content = sharedopenai.ToolOutputText(result.Content)
	} else if len(blocks) == 0 {
		// Every media part was omitted. Claude requires a nonempty result.
		result.Content = strings.Join(labels, " ")
	} else {
		result.Content = blocks
	}
	result.CacheControl = cache.Keep(result.CacheControl)
	return result, nil
}

func claudeImageFromToolMedia(media dto.MediaContent) (dto.ClaudeMediaMessage, bool) {
	url := sharedtoolmedia.ImageURL(media)
	if url == "" {
		return dto.ClaudeMediaMessage{}, false
	}
	lower := strings.ToLower(url)
	if strings.HasPrefix(lower, "data:") {
		rest := url[len("data:"):]
		meta, data, ok := strings.Cut(rest, ",")
		if !ok || data == "" {
			return dto.ClaudeMediaMessage{}, false
		}
		mediaType, _, _ := strings.Cut(meta, ";")
		if mediaType == "" {
			mediaType = "image/png"
		}
		return dto.ClaudeMediaMessage{Type: "image", Source: &dto.ClaudeMessageSource{
			Type: "base64", MediaType: mediaType, Data: data,
		}}, true
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return dto.ClaudeMediaMessage{Type: "image", Source: &dto.ClaudeMessageSource{
			Type: "url", Url: url,
		}}, true
	}
	return dto.ClaudeMediaMessage{}, false
}

func appendClaudeToolUse(messages []dto.ClaudeMessage, toolUse dto.ClaudeMediaMessage) []dto.ClaudeMessage {
	return appendClaudeConversationContent(messages, "assistant", []dto.ClaudeMediaMessage{toolUse})
}

func appendClaudeConversationContent(messages []dto.ClaudeMessage, role string, parts []dto.ClaudeMediaMessage) []dto.ClaudeMessage {
	if len(parts) == 0 {
		return messages
	}
	if len(messages) > 0 && messages[len(messages)-1].Role == role {
		last := messages[len(messages)-1]
		last.Content = append(claudeMessageContentParts(last.Content), parts...)
		messages[len(messages)-1] = last
		return messages
	}
	return append(messages, dto.ClaudeMessage{Role: role, Content: parts})
}

func appendClaudeToolResult(messages []dto.ClaudeMessage, toolResult dto.ClaudeMediaMessage) []dto.ClaudeMessage {
	if len(messages) > 0 && messages[len(messages)-1].Role == "user" {
		last := messages[len(messages)-1]
		parts := claudeMessageContentParts(last.Content)
		insertAt := len(parts)
		for index, part := range parts {
			if part.Type != "tool_result" {
				insertAt = index
				break
			}
		}
		parts = append(parts, dto.ClaudeMediaMessage{})
		copy(parts[insertAt+1:], parts[insertAt:])
		parts[insertAt] = toolResult
		last.Content = parts
		messages[len(messages)-1] = last
		return messages
	}
	return append(messages, dto.ClaudeMessage{
		Role:    "user",
		Content: []dto.ClaudeMediaMessage{toolResult},
	})
}

func claudeMessageContentParts(content any) []dto.ClaudeMediaMessage {
	switch typed := content.(type) {
	case []dto.ClaudeMediaMessage:
		return typed
	case string:
		if typed == "" {
			return nil
		}
		return []dto.ClaudeMediaMessage{
			{
				Type: "text",
				Text: kitutil.GetPointer(typed),
			},
		}
	default:
		parts, _ := kitutil.Any2Type[[]dto.ClaudeMediaMessage](content)
		return parts
	}
}

func responsesClaudeRole(role string) string {
	switch role {
	case "assistant":
		return "assistant"
	case "system", "developer":
		return "system"
	default:
		return "user"
	}
}

func ensureClaudeMessagesStartWithUser(messages []dto.ClaudeMessage) []dto.ClaudeMessage {
	if len(messages) > 0 && messages[0].Role == "user" {
		return messages
	}
	return append([]dto.ClaudeMessage{
		{
			Role: "user",
			Content: []dto.ClaudeMediaMessage{
				{
					Type: "text",
					Text: kitutil.GetPointer("..."),
				},
			},
		},
	}, messages...)
}

func normalizeResponsesClaudeMessages(messages []dto.ClaudeMessage) []dto.ClaudeMessage {
	if len(messages) == 0 {
		return nil
	}
	messages = removeEmptyClaudeMessageContent(messages)
	messages = dropIncompleteClaudeToolTurns(messages)
	messages = removeEmptyClaudeMessageContent(messages)
	messages = ensureClaudeMessagesStartWithUser(messages)
	trimTrailingClaudeAssistantText(messages)
	return removeEmptyClaudeMessageContent(messages)
}

func removeEmptyClaudeMessageContent(messages []dto.ClaudeMessage) []dto.ClaudeMessage {
	sanitized := make([]dto.ClaudeMessage, 0, len(messages))
	for _, message := range messages {
		parts := claudeMessageContentParts(message.Content)
		filtered := make([]dto.ClaudeMediaMessage, 0, len(parts))
		for _, part := range parts {
			if part.Type == "text" && strings.TrimSpace(part.GetText()) == "" && (len(part.CacheControl) == 0 || string(part.CacheControl) == "null") {
				continue
			}
			filtered = append(filtered, part)
		}
		if len(filtered) == 0 {
			continue
		}
		message.Content = filtered
		sanitized = append(sanitized, message)
	}
	return sanitized
}

func dropIncompleteClaudeToolTurns(messages []dto.ClaudeMessage) []dto.ClaudeMessage {
	sanitized := make([]dto.ClaudeMessage, 0, len(messages))
	for index := 0; index < len(messages); {
		message := messages[index]
		toolUseIDs := claudeMessageBlockIDs(message, "tool_use")
		if message.Role == "assistant" && len(toolUseIDs) > 0 {
			var pairedUser *dto.ClaudeMessage
			if index+1 < len(messages) && messages[index+1].Role == "user" {
				paired := messages[index+1]
				pairedUser = &paired
			}
			if pairedUser != nil && claudeToolTurnIsComplete(toolUseIDs, claudeMessageBlockIDs(*pairedUser, "tool_result")) {
				sanitized = append(sanitized, message, *pairedUser)
				index += 2
				continue
			}
			if pairedUser != nil {
				if cleaned, ok := removeClaudeToolResultBlocks(*pairedUser); ok {
					sanitized = append(sanitized, cleaned)
				}
				index += 2
				continue
			}
			index++
			continue
		}
		if message.Role == "user" {
			if cleaned, ok := removeClaudeToolResultBlocks(message); ok {
				sanitized = append(sanitized, cleaned)
			}
			index++
			continue
		}
		sanitized = append(sanitized, message)
		index++
	}
	return sanitized
}

func claudeMessageBlockIDs(message dto.ClaudeMessage, blockType string) []string {
	parts := claudeMessageContentParts(message.Content)
	ids := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.Type != blockType {
			continue
		}
		if blockType == "tool_use" {
			ids = append(ids, strings.TrimSpace(part.Id))
		} else if blockType == "tool_result" {
			ids = append(ids, strings.TrimSpace(part.ToolUseId))
		}
	}
	return ids
}

func claudeToolTurnIsComplete(toolUseIDs []string, toolResultIDs []string) bool {
	if len(toolUseIDs) == 0 || len(toolUseIDs) != len(toolResultIDs) {
		return false
	}
	uses := make(map[string]struct{}, len(toolUseIDs))
	for _, id := range toolUseIDs {
		if id == "" {
			return false
		}
		if _, exists := uses[id]; exists {
			return false
		}
		uses[id] = struct{}{}
	}
	results := make(map[string]struct{}, len(toolResultIDs))
	for _, id := range toolResultIDs {
		if id == "" {
			return false
		}
		if _, exists := results[id]; exists {
			return false
		}
		results[id] = struct{}{}
	}
	if len(uses) != len(results) {
		return false
	}
	for id := range uses {
		if _, ok := results[id]; !ok {
			return false
		}
	}
	return true
}

func removeClaudeToolResultBlocks(message dto.ClaudeMessage) (dto.ClaudeMessage, bool) {
	parts := claudeMessageContentParts(message.Content)
	filtered := make([]dto.ClaudeMediaMessage, 0, len(parts))
	for _, part := range parts {
		if part.Type != "tool_result" {
			filtered = append(filtered, part)
		}
	}
	if len(filtered) == 0 {
		return dto.ClaudeMessage{}, false
	}
	message.Content = filtered
	return message, true
}

func trimTrailingClaudeAssistantText(messages []dto.ClaudeMessage) {
	if len(messages) == 0 || messages[len(messages)-1].Role != "assistant" {
		return
	}
	last := messages[len(messages)-1]
	parts := claudeMessageContentParts(last.Content)
	if len(parts) == 0 || parts[len(parts)-1].Type != "text" {
		return
	}
	text := strings.TrimRight(parts[len(parts)-1].GetText(), " \t\r\n")
	if text == "" && len(parts[len(parts)-1].CacheControl) == 0 {
		parts = parts[:len(parts)-1]
	} else {
		parts[len(parts)-1].Text = kitutil.GetPointer(text)
	}
	last.Content = parts
	messages[len(messages)-1] = last
}

func applyResponsesReasoningToClaude(_ *dto.OpenAIResponsesRequest, request *dto.ClaudeRequest) error {
	if request == nil || request.Thinking == nil || request.Thinking.Type == "disabled" {
		return nil
	}
	if !claudeMessagesSupportThinking(request.Messages) {
		if sharedclaude.ThinkingCannotBeDisabled(request.Model) {
			return fmt.Errorf("cannot convert Responses request: Anthropic model %q requires thinking but the tool history cannot preserve it", request.Model)
		}
		request.Thinking = &dto.Thinking{Type: "disabled"}
		request.OutputConfig = nil
	}
	return nil
}

func claudeMessagesSupportThinking(messages []dto.ClaudeMessage) bool {
	if len(messages) == 0 || messages[len(messages)-1].Role != "user" {
		return false
	}
	if messages[len(messages)-1].IsStringContent() {
		return true
	}
	lastParts, err := messages[len(messages)-1].ParseContent()
	if err != nil {
		return false
	}
	toolResultIDs := make([]string, 0)
	for _, part := range lastParts {
		if part.Type != "tool_result" {
			continue
		}
		toolUseID := strings.TrimSpace(part.ToolUseId)
		if toolUseID == "" {
			return false
		}
		toolResultIDs = append(toolResultIDs, toolUseID)
	}
	if len(toolResultIDs) == 0 {
		return true
	}
	if len(messages) < 2 || messages[len(messages)-2].Role != "assistant" {
		return false
	}
	assistantParts, err := messages[len(messages)-2].ParseContent()
	if err != nil {
		return false
	}
	toolUseIDs := make(map[string]struct{})
	hasSignedThinking := false
	for _, part := range assistantParts {
		switch part.Type {
		case "thinking":
			hasSignedThinking = hasSignedThinking || strings.TrimSpace(part.Signature) != ""
		case "redacted_thinking":
			hasSignedThinking = hasSignedThinking || strings.TrimSpace(part.Data) != ""
		case "tool_use":
			if id := strings.TrimSpace(part.Id); id != "" {
				toolUseIDs[id] = struct{}{}
			}
		}
	}
	if !hasSignedThinking {
		return false
	}
	for _, id := range toolResultIDs {
		if _, ok := toolUseIDs[id]; !ok {
			return false
		}
	}
	return true
}
