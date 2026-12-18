package relayconvert

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConversionSessionOwnsStreamsAndCannotResumeAfterClose(t *testing.T) {
	first, second := NewConversionSession(nil), NewConversionSession(nil)
	t.Cleanup(first.Close)
	t.Cleanup(second.Close)
	state, err := first.StreamState(types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses, ResponseStreamOptions{})
	require.NoError(t, err)
	_, err = second.Stream(context.Background(), state, &dto.ChatCompletionsStreamResponse{})
	require.ErrorContains(t, err, "different conversion session")
	_, err = second.Finish(context.Background(), state)
	require.ErrorContains(t, err, "does not belong")
	first.Close()
	_, err = first.Request(context.Background(), types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{})
	require.ErrorContains(t, err, "closed")
	_, err = first.Stream(context.Background(), state, &dto.ChatCompletionsStreamResponse{})
	require.ErrorContains(t, err, "closed")
	_, err = first.Finish(context.Background(), state)
	require.ErrorContains(t, err, "closed")
}

func TestConvertClaudeResponseToResponsesPreservesContentBlockOrder(t *testing.T) {
	c := WithProtocolBridgeContext(context.Background())
	response := &dto.ClaudeResponse{
		Id:    "msg_1",
		Model: "claude-test",
		Content: []dto.ClaudeMediaMessage{
			{Type: "text", Text: respPtr("before")},
			{Type: "tool_use", Id: "toolu_1", Name: "lookup", Input: map[string]any{"q": "x"}},
			{Type: "thinking", Thinking: respPtr("inspect")},
			{Type: "text", Text: respPtr("after")},
			{Type: "tool_use", Id: "toolu_2", Name: "fetch", Input: map[string]any{"id": 2}},
		},
	}

	result, err := ConvertResponse(c, nil, types.RelayFormatOpenAIResponses, response)
	require.NoError(t, err)
	converted := result.Value.(*dto.OpenAIResponsesResponse)

	require.Len(t, converted.Output, 5)
	assert.Equal(t, "message", converted.Output[0].Type)
	assert.Equal(t, "before", converted.Output[0].Content[0].Text)
	assert.Equal(t, "function_call", converted.Output[1].Type)
	assert.Equal(t, "toolu_1", converted.Output[1].CallId)
	assert.Equal(t, "reasoning", converted.Output[2].Type)
	require.Len(t, converted.Output[2].Summary, 1)
	assert.Equal(t, "summary_text", converted.Output[2].Summary[0].Type)
	assert.Equal(t, "inspect", converted.Output[2].Summary[0].Text)
	assert.Empty(t, converted.Output[2].Content)
	assert.Equal(t, "message", converted.Output[3].Type)
	assert.Equal(t, "after", converted.Output[3].Content[0].Text)
	assert.Equal(t, "function_call", converted.Output[4].Type)
	assert.Equal(t, "toolu_2", converted.Output[4].CallId)
}

func TestConvertResponsesResponseToClaudePreservesOutputItemOrder(t *testing.T) {
	c := WithProtocolBridgeContext(context.Background())
	result, err := ConvertResponse(c, &convmeta.Values{
		ChannelMetaAttached: true,
		ChannelID:           17,
		Options:             &convmeta.Options{ProviderStateSecret: "bridge-secret"},
	}, types.RelayFormatClaude, &dto.OpenAIResponsesResponse{
		ID:     "resp_1",
		Model:  "gpt-test",
		Status: []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{Type: "message", Role: "assistant", Content: []dto.ResponsesOutputContent{{Type: "output_text", Text: "before"}}},
			{Type: "function_call", ID: "fc_1", CallId: "call_1", Name: "lookup", Arguments: []byte(`{"q":"x"}`)},
			{Type: "reasoning", ID: "rs_1", Summary: []dto.ResponsesReasoningSummaryPart{{Type: "summary_text", Text: "inspect"}}, EncryptedContent: "provider-secret"},
			{Type: "message", Role: "assistant", Content: []dto.ResponsesOutputContent{{Type: "output_text", Text: "after"}}},
			{Type: "function_call", ID: "fc_2", CallId: "call_2", Name: "fetch", Arguments: []byte(`{"id":2}`)},
		},
		Usage: &dto.Usage{InputTokens: 4, OutputTokens: 7, TotalTokens: 11},
	})
	require.NoError(t, err)
	converted := result.Value.(*dto.ClaudeResponse)

	require.Len(t, converted.Content, 5)
	assert.Equal(t, "text", converted.Content[0].Type)
	assert.Equal(t, "before", converted.Content[0].GetText())
	assert.Equal(t, "tool_use", converted.Content[1].Type)
	assert.Equal(t, "call_1", converted.Content[1].Id)
	assert.Equal(t, "thinking", converted.Content[2].Type)
	require.NotNil(t, converted.Content[2].Thinking)
	assert.Equal(t, "inspect", *converted.Content[2].Thinking)
	assert.Empty(t, converted.Content[2].Signature)
	assert.Equal(t, "text", converted.Content[3].Type)
	assert.Equal(t, "after", converted.Content[3].GetText())
	assert.Equal(t, "tool_use", converted.Content[4].Type)
	assert.Equal(t, "call_2", converted.Content[4].Id)
	assert.Equal(t, "tool_use", converted.StopReason)
	assert.Equal(t, 11, result.Usage.TotalTokens)
}

func TestLookupBuiltinResponseConverters(t *testing.T) {
	tests := []struct {
		lookupID       string
		id             string
		from           types.RelayFormat
		to             types.RelayFormat
		quality        ResponseConverterQuality
		stepConverters []string
	}{
		{lookupID: ResponseConverterOAIChatToOAIResponses, id: ConverterOpenAIChatToOpenAIResponses, from: types.RelayFormatOpenAI, to: types.RelayFormatOpenAIResponses, quality: ResponseConverterQualityGood},
		{lookupID: ResponseConverterOAIResponsesToOAIChat, id: ConverterOpenAIResponsesToOpenAIChat, from: types.RelayFormatOpenAIResponses, to: types.RelayFormatOpenAI, quality: ResponseConverterQualityGood},
		{lookupID: ResponseConverterOAIChatToClaudeMessages, id: ConverterOpenAIChatToClaudeMessages, from: types.RelayFormatOpenAI, to: types.RelayFormatClaude, quality: ResponseConverterQualityFair},
		{lookupID: ResponseConverterOAIChatToGeminiChat, id: ConverterOpenAIChatToGeminiContent, from: types.RelayFormatOpenAI, to: types.RelayFormatGemini, quality: ResponseConverterQualityFair},
		{lookupID: ResponseConverterClaudeMessagesToOAIChat, id: ConverterClaudeMessagesToOpenAIChat, from: types.RelayFormatClaude, to: types.RelayFormatOpenAI, quality: ResponseConverterQualityFair},
		{lookupID: ResponseConverterGeminiChatToOAIChat, id: ConverterGeminiContentToOpenAIChat, from: types.RelayFormatGemini, to: types.RelayFormatOpenAI, quality: ResponseConverterQualityFair},
		{
			lookupID: responseConverterClaudeToGemini,
			id:       requestConverterClaudeToGemini,
			from:     types.RelayFormatClaude,
			to:       types.RelayFormatGemini,
			quality:  ResponseConverterQualityDiscouraged,
			stepConverters: []string{
				ConverterClaudeMessagesToOpenAIChat,
				ConverterOpenAIChatToGeminiContent,
			},
		},
		{
			lookupID: responseConverterClaudeToResponses,
			id:       requestConverterClaudeToResponses,
			from:     types.RelayFormatClaude,
			to:       types.RelayFormatOpenAIResponses,
			quality:  ResponseConverterQualityFair,
			stepConverters: []string{
				ConverterClaudeMessagesToOpenAIChat,
				ConverterOpenAIChatToOpenAIResponses,
			},
		},
		{
			lookupID: responseConverterGeminiToClaude,
			id:       requestConverterGeminiToClaude,
			from:     types.RelayFormatGemini,
			to:       types.RelayFormatClaude,
			quality:  ResponseConverterQualityDiscouraged,
		},
		{
			lookupID: responseConverterGeminiToResponses,
			id:       requestConverterGeminiToResponses,
			from:     types.RelayFormatGemini,
			to:       types.RelayFormatOpenAIResponses,
			quality:  ResponseConverterQualityFair,
			stepConverters: []string{
				ConverterGeminiContentToOpenAIChat,
				ConverterOpenAIChatToOpenAIResponses,
			},
		},
		{
			lookupID: responseConverterResponsesToClaude,
			id:       requestConverterResponsesToClaude,
			from:     types.RelayFormatOpenAIResponses,
			to:       types.RelayFormatClaude,
			quality:  ResponseConverterQualityFair,
		},
		{
			lookupID: responseConverterResponsesToGemini,
			id:       ConverterOpenAIResponsesToGemini,
			from:     types.RelayFormatOpenAIResponses,
			to:       types.RelayFormatGemini,
			quality:  ResponseConverterQualityFair,
			stepConverters: []string{
				ConverterOpenAIResponsesToOpenAIChat,
				ConverterOpenAIChatToGeminiContent,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.lookupID, func(t *testing.T) {
			spec, ok := LookupResponseConverter(tt.lookupID)
			require.True(t, ok)
			assert.Equal(t, tt.id, spec.ID)
			assert.Equal(t, tt.from, spec.From)
			assert.Equal(t, tt.to, spec.To)
			assert.Equal(t, tt.quality, spec.Quality)
			assert.Equal(t, tt.stepConverters, spec.StepConverters)
			if len(tt.stepConverters) == 0 {
				assert.NotNil(t, spec.Convert)
			} else {
				assert.Nil(t, spec.Convert)
			}
		})
	}

	_, ok := LookupResponseConverter("missing")
	assert.False(t, ok)
}

func TestConvertResponseRejectsNilAndUnsupportedRoute(t *testing.T) {
	_, err := ConvertResponse(nil, nil, types.RelayFormatOpenAI, (*dto.OpenAITextResponse)(nil))
	require.Error(t, err)

	_, err = ConvertResponse(nil, nil, types.RelayFormatEmbedding, &dto.OpenAITextResponse{})
	require.Error(t, err)
}

func TestConvertResponseDirectConverters(t *testing.T) {
	chat := textRegistryChatResponse()
	info := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}

	toResponses, err := ConvertResponse(nil, info, types.RelayFormatOpenAIResponses, chat)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIChatToOpenAIResponses, toResponses.Converter)
	assert.Equal(t, ResponseConverterQualityGood, toResponses.Quality)
	assert.Equal(t, types.RelayFormatOpenAI, toResponses.From)
	assert.Equal(t, types.RelayFormat(types.RelayFormatOpenAIResponses), toResponses.To)
	assert.Equal(t, []ResponseStep{{Converter: ConverterOpenAIChatToOpenAIResponses, From: types.RelayFormatOpenAI, To: types.RelayFormatOpenAIResponses}}, toResponses.Steps)
	require.IsType(t, &dto.OpenAIResponsesResponse{}, toResponses.Value)
	assert.Equal(t, 9, toResponses.Usage.TotalTokens)
	require.NotNil(t, toResponses.Usage.BillingUsage)
	require.NotNil(t, toResponses.Usage.BillingUsage.OpenAIUsage)
	assert.Equal(t, dto.BillingUsageSourceOAIChat, toResponses.Usage.BillingUsage.Source)
	assert.Equal(t, 4, toResponses.Usage.BillingUsage.OpenAIUsage.PromptTokens)

	responses := &dto.OpenAIResponsesResponse{
		ID:        "resp_1",
		CreatedAt: 123,
		Model:     "gpt-test",
		Status:    []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{
				Type: "message",
				Role: "assistant",
				Content: []dto.ResponsesOutputContent{
					{Type: "output_text", Text: "hello"},
				},
			},
		},
		Usage: &dto.Usage{InputTokens: 4, OutputTokens: 6, TotalTokens: 10},
	}
	toChat, err := ConvertResponse(nil, info, types.RelayFormatOpenAI, responses)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIResponsesToOpenAIChat, toChat.Converter)
	assert.Equal(t, ResponseConverterQualityGood, toChat.Quality)
	require.IsType(t, &dto.OpenAITextResponse{}, toChat.Value)
	assert.Equal(t, 10, toChat.Usage.TotalTokens)
	require.NotNil(t, toChat.Usage.BillingUsage)
	require.NotNil(t, toChat.Usage.BillingUsage.OpenAIUsage)
	assert.Equal(t, dto.BillingUsageSourceOAIResponses, toChat.Usage.BillingUsage.Source)
	assert.Equal(t, 4, toChat.Usage.BillingUsage.OpenAIUsage.InputTokens)

	toClaude, err := ConvertResponse(nil, info, types.RelayFormatClaude, chat)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIChatToClaudeMessages, toClaude.Converter)
	assert.Equal(t, ResponseConverterQualityFair, toClaude.Quality)
	require.IsType(t, &dto.ClaudeResponse{}, toClaude.Value)
	assert.Equal(t, 9, toClaude.Usage.TotalTokens)
	require.NotNil(t, toClaude.Usage.BillingUsage)
	require.NotNil(t, toClaude.Usage.BillingUsage.OpenAIUsage)
	claudeValue := toClaude.Value.(*dto.ClaudeResponse)
	require.NotNil(t, claudeValue.Usage)
	require.NotNil(t, claudeValue.Usage.BillingUsage)
	require.NotNil(t, claudeValue.Usage.BillingUsage.OpenAIUsage)

	toGemini, err := ConvertResponse(nil, info, types.RelayFormatGemini, chat)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIChatToGeminiContent, toGemini.Converter)
	assert.Equal(t, ResponseConverterQualityFair, toGemini.Quality)
	require.IsType(t, &dto.GeminiChatResponse{}, toGemini.Value)
	assert.Equal(t, 9, toGemini.Usage.TotalTokens)
	require.NotNil(t, toGemini.Usage.BillingUsage)
	require.NotNil(t, toGemini.Usage.BillingUsage.OpenAIUsage)
	geminiValue := toGemini.Value.(*dto.GeminiChatResponse)
	require.NotNil(t, geminiValue.UsageMetadata.BillingUsage)
	require.NotNil(t, geminiValue.UsageMetadata.BillingUsage.OpenAIUsage)
}

func TestConvertResponseDirectAndMultiHopConverters(t *testing.T) {
	responses := textRegistryResponsesResponse()

	toClaude, err := ConvertResponse(nil, &convmeta.Values{}, types.RelayFormatClaude, responses)
	require.NoError(t, err)
	assert.Equal(t, requestConverterResponsesToClaude, toClaude.Converter)
	assert.Equal(t, ResponseConverterQualityFair, toClaude.Quality)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToClaudeMessages, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatClaude},
	}, toClaude.Steps)
	require.IsType(t, &dto.ClaudeResponse{}, toClaude.Value)
	claudeValue := toClaude.Value.(*dto.ClaudeResponse)
	require.Len(t, claudeValue.Content, 2)
	assert.Equal(t, "text", claudeValue.Content[0].Type)
	assert.Equal(t, "tool_use", claudeValue.Content[1].Type)
	assert.Equal(t, "lookup", claudeValue.Content[1].Name)
	assertJSONValue(t, `{"q":"x"}`, claudeValue.Content[1].Input)
	assert.Equal(t, 11, toClaude.Usage.TotalTokens)

	toGemini, err := ConvertResponse(nil, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}, types.RelayFormatGemini, responses)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIResponsesToGemini, toGemini.Converter)
	assert.Equal(t, ResponseConverterQualityFair, toGemini.Quality)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToOpenAIChat, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatOpenAI},
		{Converter: ConverterOpenAIChatToGeminiContent, From: types.RelayFormatOpenAI, To: types.RelayFormatGemini},
	}, toGemini.Steps)
	require.IsType(t, &dto.GeminiChatResponse{}, toGemini.Value)
	geminiValue := toGemini.Value.(*dto.GeminiChatResponse)
	require.Len(t, geminiValue.Candidates, 1)
	require.Len(t, geminiValue.Candidates[0].Content.Parts, 2)
	assert.Equal(t, "hello", geminiValue.Candidates[0].Content.Parts[0].Text)
	require.NotNil(t, geminiValue.Candidates[0].Content.Parts[1].FunctionCall)
	assert.Equal(t, "lookup", geminiValue.Candidates[0].Content.Parts[1].FunctionCall.FunctionName)
	assert.Equal(t, map[string]any{"q": "x"}, geminiValue.Candidates[0].Content.Parts[1].FunctionCall.Arguments)
	assert.Equal(t, 11, toGemini.Usage.TotalTokens)
}

func TestConvertResponsePreservesInterleavedResponsesBlocksForClaude(t *testing.T) {
	responses := &dto.OpenAIResponsesResponse{
		ID:     "resp_1",
		Model:  "gpt-test",
		Status: []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{Type: "reasoning", Summary: []dto.ResponsesReasoningSummaryPart{{Type: "summary_text", Text: "**Planning file inspection**"}}},
			{Type: "message", Role: "assistant", Content: []dto.ResponsesOutputContent{{Type: "output_text", Text: "I’ll inspect the starter repository."}}},
			{Type: "reasoning", Summary: []dto.ResponsesReasoningSummaryPart{{Type: "summary_text", Text: "**Clarifying environment task requirements**"}}},
			{Type: "message", Role: "assistant", Content: []dto.ResponsesOutputContent{{Type: "output_text", Text: "What would you like me to build?"}}},
		},
	}

	result, err := ConvertResponse(nil, nil, types.RelayFormatClaude, responses)
	require.NoError(t, err)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToClaudeMessages, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatClaude},
	}, result.Steps)
	claudeResponse := result.Value.(*dto.ClaudeResponse)
	require.Len(t, claudeResponse.Content, 4)
	assert.Equal(t, []string{"thinking", "text", "thinking", "text"}, []string{
		claudeResponse.Content[0].Type,
		claudeResponse.Content[1].Type,
		claudeResponse.Content[2].Type,
		claudeResponse.Content[3].Type,
	})
	require.NotNil(t, claudeResponse.Content[0].Thinking)
	require.NotNil(t, claudeResponse.Content[2].Thinking)
	assert.Equal(t, "**Planning file inspection**", *claudeResponse.Content[0].Thinking)
	assert.Equal(t, "I’ll inspect the starter repository.", claudeResponse.Content[1].GetText())
	assert.Equal(t, "**Clarifying environment task requirements**", *claudeResponse.Content[2].Thinking)
	assert.Equal(t, "What would you like me to build?", claudeResponse.Content[3].GetText())
}

func TestConvertResponseByIDExecutesMultiHopAndChecksSource(t *testing.T) {
	responses := textRegistryResponsesResponse()

	result, err := ConvertResponseByID(nil, nil, responseConverterResponsesToGemini, responses)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIResponsesToGemini, result.Converter)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToOpenAIChat, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatOpenAI},
		{Converter: ConverterOpenAIChatToGeminiContent, From: types.RelayFormatOpenAI, To: types.RelayFormatGemini},
	}, result.Steps)

	_, err = ConvertResponseByID(nil, nil, responseConverterResponsesToGemini, textRegistryChatResponse())
	require.Error(t, err)
}

func TestConvertResponseProviderToOAIChatUsage(t *testing.T) {
	claude := &dto.ClaudeResponse{
		Id:         "msg_1",
		Type:       "message",
		Role:       "assistant",
		Model:      "claude-test",
		StopReason: "end_turn",
		Content: []dto.ClaudeMediaMessage{
			{Type: "tool_use", Id: "toolu_1", Name: "lookup", Input: map[string]any{"q": "x"}},
		},
		Usage: &dto.ClaudeUsage{
			InputTokens:              10,
			CacheReadInputTokens:     3,
			CacheCreationInputTokens: 4,
			OutputTokens:             5,
			CacheCreation: &dto.ClaudeCacheCreationUsage{
				Ephemeral5mInputTokens: 1,
				Ephemeral1hInputTokens: 3,
			},
		},
	}
	toChat, err := ConvertResponse(nil, nil, types.RelayFormatOpenAI, claude)
	require.NoError(t, err)
	assert.Equal(t, ConverterClaudeMessagesToOpenAIChat, toChat.Converter)
	require.IsType(t, &dto.OpenAITextResponse{}, toChat.Value)
	assert.Equal(t, 17, toChat.Usage.PromptTokens)
	assert.Equal(t, 5, toChat.Usage.CompletionTokens)
	assert.Equal(t, 22, toChat.Usage.TotalTokens)
	assert.Equal(t, 3, toChat.Usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 4, toChat.Usage.PromptTokensDetails.CachedCreationTokens)
	assert.Equal(t, 4, toChat.Usage.PromptTokensDetails.CacheWriteTokens)
	require.NotNil(t, toChat.Usage.BillingUsage)
	require.NotNil(t, toChat.Usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, dto.BillingUsageSourceClaudeMessages, toChat.Usage.BillingUsage.Source)
	assert.Equal(t, dto.BillingUsageSemanticAnthropic, toChat.Usage.BillingUsage.Semantic)
	assert.Equal(t, 10, toChat.Usage.BillingUsage.ClaudeUsage.InputTokens)
	assert.Equal(t, 3, toChat.Usage.BillingUsage.ClaudeUsage.CacheReadInputTokens)
	assert.Equal(t, 4, toChat.Usage.BillingUsage.ClaudeUsage.CacheCreationInputTokens)
	assert.Equal(t, 5, toChat.Usage.BillingUsage.ClaudeUsage.OutputTokens)
	chatValue := toChat.Value.(*dto.OpenAITextResponse)
	require.Len(t, chatValue.Choices, 1)
	require.Len(t, chatValue.Choices[0].Message.ParseToolCalls(), 1)
	assert.JSONEq(t, `{"q":"x"}`, chatValue.Choices[0].Message.ParseToolCalls()[0].Function.Arguments)

	gemini := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Parts: []dto.GeminiPart{
						{Text: "hello"},
						{FunctionCall: &dto.FunctionCall{FunctionName: "lookup", Arguments: map[string]any{"q": "x"}}},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        7,
			ToolUsePromptTokenCount: 2,
			CandidatesTokenCount:    5,
			ThoughtsTokenCount:      3,
			TotalTokenCount:         17,
			CachedContentTokenCount: 4,
			PromptTokensDetails: []dto.GeminiPromptTokensDetails{
				{Modality: "TEXT", TokenCount: 5},
				{Modality: "IMAGE", TokenCount: 1},
			},
			ToolUsePromptTokensDetails: []dto.GeminiPromptTokensDetails{
				{Modality: "AUDIO", TokenCount: 3},
			},
			CandidatesTokensDetails: []dto.GeminiPromptTokensDetails{
				{Modality: "TEXT", TokenCount: 4},
				{Modality: "IMAGE", TokenCount: 1},
			},
		},
	}
	toChat, err = ConvertResponse(nil, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}, types.RelayFormatOpenAI, gemini)
	require.NoError(t, err)
	assert.Equal(t, ConverterGeminiContentToOpenAIChat, toChat.Converter)
	require.IsType(t, &dto.OpenAITextResponse{}, toChat.Value)
	assert.Equal(t, 9, toChat.Usage.PromptTokens)
	assert.Equal(t, 8, toChat.Usage.CompletionTokens)
	assert.Equal(t, 17, toChat.Usage.TotalTokens)
	assert.Equal(t, 3, toChat.Usage.CompletionTokenDetails.ReasoningTokens)
	assert.Equal(t, 4, toChat.Usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 5, toChat.Usage.PromptTokensDetails.TextTokens)
	assert.Equal(t, 3, toChat.Usage.PromptTokensDetails.AudioTokens)
	assert.Equal(t, 1, toChat.Usage.PromptTokensDetails.ImageTokens)
	assert.Equal(t, 4, toChat.Usage.CompletionTokenDetails.TextTokens)
	assert.Equal(t, 1, toChat.Usage.CompletionTokenDetails.ImageTokens)
	require.NotNil(t, toChat.Usage.BillingUsage)
	require.NotNil(t, toChat.Usage.BillingUsage.GeminiUsageMetadata)
	assert.Equal(t, dto.BillingUsageSourceGeminiChat, toChat.Usage.BillingUsage.Source)
	assert.Equal(t, dto.BillingUsageSemanticGemini, toChat.Usage.BillingUsage.Semantic)
	assert.Equal(t, 7, toChat.Usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	assert.Equal(t, 2, toChat.Usage.BillingUsage.GeminiUsageMetadata.ToolUsePromptTokenCount)
	assert.Equal(t, 17, toChat.Usage.BillingUsage.GeminiUsageMetadata.TotalTokenCount)
}

func TestConvertResponseMapsGeminiBlockedPromptToClaudeRefusal(t *testing.T) {
	blockReason := "SAFETY"
	result, err := ConvertResponse(nil, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}, types.RelayFormatClaude, &dto.GeminiChatResponse{
		PromptFeedback: &dto.GeminiChatPromptFeedback{BlockReason: &blockReason},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount: 4,
			TotalTokenCount:  4,
		},
		HasUsageMetadata: true,
	})

	require.NoError(t, err)
	response, ok := result.Value.(*dto.ClaudeResponse)
	require.True(t, ok)
	assert.Equal(t, "refusal", response.StopReason)
	require.Len(t, response.Content, 1)
	assert.Equal(t, "text", response.Content[0].Type)
	assert.Equal(t, "Request blocked by Gemini safety filters: SAFETY", response.Content[0].GetText())
	require.NotNil(t, response.Usage)
	assert.Equal(t, 4, response.Usage.InputTokens)
	assert.Zero(t, response.Usage.OutputTokens)
}

func TestConvertGeminiResponseToClaudeMatchesCCSwitchVisibleParts(t *testing.T) {
	stop := "STOP"
	result, err := ConvertResponse(nil, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}, types.RelayFormatClaude, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				FinishReason: &stop,
				Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{
					{Thought: true, Text: "private chain of thought"},
					{Text: "before"},
					{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "aGVsbG8="}},
					{FunctionCall: &dto.FunctionCall{ID: "call_1", FunctionName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
					{Text: "after"},
				}},
			},
			{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "second candidate"}}}},
		},
	})

	require.NoError(t, err)
	assert.Equal(t, requestConverterGeminiToClaude, result.Converter)
	assert.Equal(t, []ResponseStep{{Converter: requestConverterGeminiToClaude, From: types.RelayFormatGemini, To: types.RelayFormatClaude}}, result.Steps)
	response := result.Value.(*dto.ClaudeResponse)
	require.Len(t, response.Content, 4)
	assert.Equal(t, "text", response.Content[0].Type)
	assert.Equal(t, "before", response.Content[0].GetText())
	assert.Equal(t, "image", response.Content[1].Type)
	require.NotNil(t, response.Content[1].Source)
	assert.Equal(t, "base64", response.Content[1].Source.Type)
	assert.Equal(t, "image/png", response.Content[1].Source.MediaType)
	assert.Equal(t, "aGVsbG8=", response.Content[1].Source.Data)
	assert.Equal(t, "tool_use", response.Content[2].Type)
	assert.Equal(t, "call_1", response.Content[2].Id)
	assert.Equal(t, "lookup", response.Content[2].Name)
	assertJSONValue(t, `{"q":"x"}`, response.Content[2].Input)
	assert.Equal(t, "text", response.Content[3].Type)
	assert.Equal(t, "after", response.Content[3].GetText())
	assert.Equal(t, "tool_use", response.StopReason)
}

func TestConvertGeminiResponseToClaudePreservesMediaAndCodeParts(t *testing.T) {
	result, err := ConvertResponse(nil, nil, types.RelayFormatClaude, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{
			{InlineData: &dto.GeminiInlineData{MimeType: "application/pdf", Data: "UERG"}},
			{InlineData: &dto.GeminiInlineData{MimeType: "text/plain", Data: "SGVsbG8gZG9j"}},
			{InlineData: &dto.GeminiInlineData{MimeType: "audio/ogg", Data: "T0dH"}},
			{FileData: &dto.GeminiFileData{MimeType: "image/jpeg", FileUri: "https://files.example/image.jpg"}},
			{FileData: &dto.GeminiFileData{MimeType: "application/pdf", FileUri: "gs://bucket/file.pdf"}},
			{ExecutableCode: &dto.GeminiPartExecutableCode{Language: "python", Code: "print(1)"}},
			{CodeExecutionResult: &dto.GeminiPartCodeExecutionResult{Outcome: "OUTCOME_OK", Output: "1"}},
		}}}},
	})
	require.NoError(t, err)
	response := result.Value.(*dto.ClaudeResponse)
	require.Len(t, response.Content, 7)

	assert.Equal(t, "document", response.Content[0].Type)
	assert.Equal(t, "UERG", response.Content[0].Source.Data)
	assert.Equal(t, "text", response.Content[1].Source.Type)
	assert.Equal(t, "Hello doc", response.Content[1].Source.Data)
	assert.Equal(t, "text", response.Content[2].Type)
	assert.Contains(t, response.Content[2].GetText(), "data:audio/ogg;base64,T0dH")
	assert.Equal(t, "image", response.Content[3].Type)
	assert.Equal(t, "url", response.Content[3].Source.Type)
	assert.Equal(t, "https://files.example/image.jpg", response.Content[3].Source.Url)
	assert.Equal(t, "text", response.Content[4].Type)
	assert.Contains(t, response.Content[4].GetText(), "gs://bucket/file.pdf")
	assert.Contains(t, response.Content[5].GetText(), "print(1)")
	assert.Contains(t, response.Content[6].GetText(), "```output")
	assert.Contains(t, response.Content[6].GetText(), "1")
}

func TestConvertGeminiResponseToClaudeKeepsCitationOnMatchingRepeatedTextBlock(t *testing.T) {
	geminiResponse := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{
				{Text: "same"},
				{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "aGVsbG8="}},
				{Text: "same"},
			}},
			GroundingMetadata: &dto.GeminiGroundingMetadata{
				GroundingChunks:   []byte(`[{"web":{"uri":"https://example.com/second","title":"Second"}}]`),
				GroundingSupports: []byte(`[{"segment":{"partIndex":2,"startIndex":0,"endIndex":4,"text":"same"},"groundingChunkIndices":[0]}]`),
			},
		}},
	}
	result, err := ConvertResponse(nil, nil, types.RelayFormatClaude, geminiResponse)
	require.NoError(t, err)
	response := result.Value.(*dto.ClaudeResponse)
	require.Len(t, response.Content, 3)
	assert.Empty(t, response.Content[0].Citations)
	require.NotEmpty(t, response.Content[2].Citations)
	var citations []map[string]any
	require.NoError(t, kitutil.Unmarshal(response.Content[2].Citations, &citations))
	require.Len(t, citations, 1)
	assert.Equal(t, "web_search_result_location", citations[0]["type"])
	assert.Equal(t, "https://example.com/second", citations[0]["url"])
	assert.Equal(t, "same", citations[0]["cited_text"])
}

func assertJSONValue(t *testing.T, expected string, actual any) {
	t.Helper()
	encoded, err := kitutil.Marshal(actual)
	require.NoError(t, err)
	assert.JSONEq(t, expected, string(encoded))
}

func TestConvertGeminiResponseToClaudeDoesNotInventSafetyText(t *testing.T) {
	safety := "SAFETY"
	result, err := ConvertResponse(nil, nil, types.RelayFormatClaude, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{FinishReason: &safety}},
	})

	require.NoError(t, err)
	response := result.Value.(*dto.ClaudeResponse)
	assert.Equal(t, "refusal", response.StopReason)
	assert.Empty(t, response.Content)
}

func TestConvertGeminiStreamToClaudeSkipsThoughtsAndDefersTools(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatGemini, types.RelayFormatClaude, ResponseStreamOptions{
		ID:    "msg_1",
		Model: "public-model",
	})
	require.NoError(t, err)

	first, err := ConvertStreamResponseChunk(nil, nil, state, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{
			{Thought: true, Text: "private"},
			{Text: "Hel"},
			{FunctionCall: &dto.FunctionCall{ID: "call_1", FunctionName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
		}}}},
	})
	require.NoError(t, err)
	assertClaudeStreamHasTextDelta(t, first, "Hel")
	assertClaudeStreamLacksType(t, first, "thinking_delta")
	assertClaudeStreamLacksType(t, first, "input_json_delta")

	stop := "STOP"
	second, err := ConvertStreamResponseChunk(nil, nil, state, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			FinishReason: &stop,
			Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{
				{Thought: true, Text: "private reasoning"},
				{Text: "Hello"},
				{FunctionCall: &dto.FunctionCall{ID: "call_1", FunctionName: "lookup", Arguments: map[string]interface{}{"q": "x"}}},
			}},
		}},
		UsageMetadata:    dto.GeminiUsageMetadata{PromptTokenCount: 2, CandidatesTokenCount: 3, TotalTokenCount: 5},
		HasUsageMetadata: true,
	})
	require.NoError(t, err)
	assertClaudeStreamHasTextDelta(t, second, "lo")
	assertClaudeStreamLacksType(t, second, "thinking_delta")
	assertClaudeStreamHasType(t, second, "input_json_delta")
	assertClaudeStreamHasType(t, second, "message_stop")

	finalized, err := FinalizeStreamResponse(nil, nil, state)
	require.NoError(t, err)
	assert.Empty(t, finalized)
}

func TestConvertGeminiStreamToClaudePreservesGroundingCitationDeltas(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatGemini, types.RelayFormatClaude, ResponseStreamOptions{
		ID:    "msg_citation",
		Model: "public-model",
	})
	require.NoError(t, err)

	first, err := ConvertStreamResponseChunk(nil, nil, state, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "cited text"}}}}},
	})
	require.NoError(t, err)
	assertClaudeStreamHasTextDelta(t, first, "cited text")

	stop := "STOP"
	second, err := ConvertStreamResponseChunk(nil, nil, state, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			FinishReason: &stop,
			GroundingMetadata: &dto.GeminiGroundingMetadata{
				GroundingChunks:   []byte(`[{"web":{"uri":"https://example.com/source","title":"Source"}}]`),
				GroundingSupports: []byte(`[{"segment":{"partIndex":0,"startIndex":0,"endIndex":10,"text":"cited text"},"groundingChunkIndices":[0]}]`),
			},
		}},
		UsageMetadata:    dto.GeminiUsageMetadata{PromptTokenCount: 2, CandidatesTokenCount: 2, TotalTokenCount: 4},
		HasUsageMetadata: true,
	})
	require.NoError(t, err)
	var citation *dto.ClaudeMediaMessage
	for _, result := range second {
		response, ok := result.Value.(*dto.ClaudeResponse)
		if ok && response.Type == "content_block_delta" && response.Delta != nil && response.Delta.Type == "citations_delta" {
			citation = response.Delta
			break
		}
	}
	require.NotNil(t, citation)
	var citationBody map[string]any
	require.NoError(t, kitutil.Unmarshal(citation.Citation, &citationBody))
	assert.Equal(t, "web_search_result_location", citationBody["type"])
	assert.Equal(t, "https://example.com/source", citationBody["url"])
	assert.Equal(t, "cited text", citationBody["cited_text"])
}

func TestConvertGeminiStreamToClaudeMergesSplitUsageMetadata(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatGemini, types.RelayFormatClaude, ResponseStreamOptions{
		ID:    "msg_split",
		Model: "gemini-4-neon",
	})
	require.NoError(t, err)

	_, err = ConvertStreamResponseChunk(nil, nil, state, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "Hello"}}},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        1000,
			CachedContentTokenCount: 900,
			TotalTokenCount:         1000,
		},
		HasUsageMetadata: true,
	})
	require.NoError(t, err)

	stop := "STOP"
	second, err := ConvertStreamResponseChunk(nil, nil, state, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			FinishReason: &stop,
			Content:      dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "Hello world"}}},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{
			CandidatesTokenCount: 25,
			TotalTokenCount:      25,
		},
		HasUsageMetadata: true,
	})
	require.NoError(t, err)

	var deltaUsage *dto.ClaudeUsage
	for _, result := range second {
		resp, ok := result.Value.(*dto.ClaudeResponse)
		if ok && resp.Type == "message_delta" {
			deltaUsage = resp.Usage
		}
	}
	require.NotNil(t, deltaUsage)
	assert.Equal(t, 100, deltaUsage.InputTokens)
	assert.Equal(t, 900, deltaUsage.CacheReadInputTokens)
	assert.Equal(t, 25, deltaUsage.OutputTokens)
}

func assertClaudeStreamHasTextDelta(t *testing.T, results []ResponseResult, expected string) {
	t.Helper()
	for _, result := range results {
		response, ok := result.Value.(*dto.ClaudeResponse)
		if ok && response.Delta != nil && response.Delta.Text != nil && *response.Delta.Text == expected {
			return
		}
	}
	t.Fatalf("Claude stream did not contain text delta %q", expected)
}

func assertClaudeStreamHasType(t *testing.T, results []ResponseResult, eventType string) {
	t.Helper()
	for _, result := range results {
		response, ok := result.Value.(*dto.ClaudeResponse)
		if !ok {
			continue
		}
		if response.Type == eventType || response.Delta != nil && response.Delta.Type == eventType {
			return
		}
	}
	t.Fatalf("Claude stream did not contain type %q", eventType)
}

func assertClaudeStreamLacksType(t *testing.T, results []ResponseResult, eventType string) {
	t.Helper()
	for _, result := range results {
		response, ok := result.Value.(*dto.ClaudeResponse)
		if !ok {
			continue
		}
		if response.Type == eventType || response.Delta != nil && response.Delta.Type == eventType {
			t.Fatalf("Claude stream unexpectedly contained type %q", eventType)
		}
	}
}

func TestConvertResponsePreservesBillingUsageAcrossChatResponsesBridge(t *testing.T) {
	chat := textRegistryChatResponse()
	chat.Usage.BillingUsage = dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
		InputTokens:              10,
		CacheReadInputTokens:     3,
		CacheCreationInputTokens: 4,
		OutputTokens:             5,
	})

	toResponses, err := ConvertResponse(nil, nil, types.RelayFormatOpenAIResponses, chat)
	require.NoError(t, err)
	require.NotNil(t, toResponses.Usage.BillingUsage)
	require.NotNil(t, toResponses.Usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, 10, toResponses.Usage.BillingUsage.ClaudeUsage.InputTokens)

	responsesValue := toResponses.Value.(*dto.OpenAIResponsesResponse)
	toChat, err := ConvertResponse(nil, nil, types.RelayFormatOpenAI, responsesValue)
	require.NoError(t, err)
	require.NotNil(t, toChat.Usage.BillingUsage)
	require.NotNil(t, toChat.Usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, 4, toChat.Usage.BillingUsage.ClaudeUsage.CacheCreationInputTokens)
}

func TestConvertResponseUsesBillingUsageWhenRestoringNativeTargets(t *testing.T) {
	chat := textRegistryChatResponse()
	chat.Usage.BillingUsage = dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
		InputTokens:              10,
		CacheReadInputTokens:     3,
		CacheCreationInputTokens: 4,
		OutputTokens:             5,
	})

	toClaude, err := ConvertResponse(nil, nil, types.RelayFormatClaude, chat)
	require.NoError(t, err)
	claudeValue := toClaude.Value.(*dto.ClaudeResponse)
	require.NotNil(t, claudeValue.Usage)
	assert.Equal(t, 10, claudeValue.Usage.InputTokens)
	assert.Equal(t, 3, claudeValue.Usage.CacheReadInputTokens)
	assert.Equal(t, 4, claudeValue.Usage.CacheCreationInputTokens)
	assert.Equal(t, 5, claudeValue.Usage.OutputTokens)

	chat.Usage.BillingUsage = dto.NewGeminiChatBillingUsage(&dto.GeminiUsageMetadata{
		PromptTokenCount:        7,
		ToolUsePromptTokenCount: 2,
		CandidatesTokenCount:    5,
		ThoughtsTokenCount:      3,
		TotalTokenCount:         17,
	})

	toGemini, err := ConvertResponse(nil, nil, types.RelayFormatGemini, chat)
	require.NoError(t, err)
	geminiValue := toGemini.Value.(*dto.GeminiChatResponse)
	assert.Equal(t, 7, geminiValue.UsageMetadata.PromptTokenCount)
	assert.Equal(t, 2, geminiValue.UsageMetadata.ToolUsePromptTokenCount)
	assert.Equal(t, 5, geminiValue.UsageMetadata.CandidatesTokenCount)
	assert.Equal(t, 3, geminiValue.UsageMetadata.ThoughtsTokenCount)
	assert.Equal(t, 17, geminiValue.UsageMetadata.TotalTokenCount)
}

func TestConvertStreamResponseDirectConverters(t *testing.T) {
	info := &convmeta.Values{
		ClaudeConvertInfo: &convmeta.ClaudeConvertInfo{
			LastMessagesType: convmeta.LastMessageTypeNone,
		},
	}
	info.SendResponseCount = 1
	finishReason := "stop"
	result, err := ConvertStreamResponse(nil, info, types.RelayFormatClaude, &dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				FinishReason: &finishReason,
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Content: respPtr("hello"),
				},
			},
		},
		Usage: &dto.Usage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5},
	})
	require.NoError(t, err)
	assert.True(t, result.Stream)
	assert.Equal(t, ConverterOpenAIChatToClaudeMessages, result.Converter)
	require.IsType(t, []*dto.ClaudeResponse{}, result.Value)
	assert.Equal(t, 5, result.Usage.TotalTokens)

	result, err = ConvertStreamResponse(nil, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}, types.RelayFormatOpenAI, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "hello"}}}}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:     1,
			CandidatesTokenCount: 2,
			TotalTokenCount:      3,
		},
	})
	require.NoError(t, err)
	assert.True(t, result.Stream)
	assert.Equal(t, ConverterGeminiContentToOpenAIChat, result.Converter)
	require.IsType(t, &dto.ChatCompletionsStreamResponse{}, result.Value)
	assert.Equal(t, 3, result.Usage.TotalTokens)
}

func TestConvertStreamResponseStatefulDirectConverters(t *testing.T) {
	chatState, err := NewResponseStreamState(types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses, ResponseStreamOptions{
		ID:    "resp_1",
		Model: "gpt-test",
	})
	require.NoError(t, err)
	chatResults, err := ConvertStreamResponseChunk(nil, nil, chatState, &dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: respPtr("hello")}},
		},
		Usage: &dto.Usage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5},
	})
	require.NoError(t, err)
	require.NotEmpty(t, chatResults)
	assert.Equal(t, ConverterOpenAIChatToOpenAIResponses, chatResults[0].Converter)
	assert.Equal(t, []ResponseStep{{Converter: ConverterOpenAIChatToOpenAIResponses, From: types.RelayFormatOpenAI, To: types.RelayFormatOpenAIResponses}}, chatResults[0].Steps)
	assert.Equal(t, 5, chatState.Usage().TotalTokens)

	finalResults, err := FinalizeStreamResponse(nil, nil, chatState)
	require.NoError(t, err)
	require.NotEmpty(t, finalResults)
	lastEvent, ok := finalResults[len(finalResults)-1].Value.(ChatToResponsesStreamEvent)
	require.True(t, ok)
	assert.Equal(t, "response.incomplete", lastEvent.Type)
	require.NotNil(t, lastEvent.Payload.Response)
	require.NotNil(t, lastEvent.Payload.Response.IncompleteDetails)
	assert.Equal(t, "max_output_tokens", lastEvent.Payload.Response.IncompleteDetails.Reason)

	responsesState, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatOpenAI, ResponseStreamOptions{
		ID:    "chatcmpl_1",
		Model: "gpt-test",
	})
	require.NoError(t, err)
	responsesResults, err := ConvertStreamResponseChunk(nil, nil, responsesState, &dto.ResponsesStreamResponse{
		Type:  "response.output_text.delta",
		Delta: "hello",
	})
	require.NoError(t, err)
	require.NotEmpty(t, responsesResults)
	assert.Equal(t, ConverterOpenAIResponsesToOpenAIChat, responsesResults[0].Converter)
	assert.Equal(t, []ResponseStep{{Converter: ConverterOpenAIResponsesToOpenAIChat, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatOpenAI}}, responsesResults[0].Steps)
	require.IsType(t, dto.ChatCompletionsStreamResponse{}, responsesResults[len(responsesResults)-1].Value)
}

func TestMarkIncompleteOverridesTheFinalResponsesReason(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatGemini, types.RelayFormatOpenAIResponses, ResponseStreamOptions{
		ID:    "resp_blocked",
		Model: "gemini-test",
	})
	require.NoError(t, err)
	_, err = ConvertStreamResponseChunk(nil, nil, state, &dto.GeminiChatResponse{
		PromptFeedback: &dto.GeminiChatPromptFeedback{BlockReason: respPtr("PROHIBITED_CONTENT")},
	})
	require.NoError(t, err)
	state.MarkIncomplete("content_filter")

	final, err := FinalizeStreamResponse(nil, nil, state)
	require.NoError(t, err)
	require.NotEmpty(t, final)
	lastEvent, ok := final[len(final)-1].Value.(ChatToResponsesStreamEvent)
	require.True(t, ok)
	assert.Equal(t, "response.incomplete", lastEvent.Type)
	require.NotNil(t, lastEvent.Payload.Response.IncompleteDetails)
	assert.Equal(t, "content_filter", lastEvent.Payload.Response.IncompleteDetails.Reason)
}

func TestClaudeStreamToGeminiKeepsUsageAcrossPartialSnapshots(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatClaude, types.RelayFormatGemini, ResponseStreamOptions{Model: "public-model"})
	require.NoError(t, err)
	var responses []*dto.GeminiChatResponse
	for _, raw := range []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"upstream-model","usage":{"input_tokens":3,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	} {
		var event dto.ClaudeResponse
		require.NoError(t, kitutil.Unmarshal([]byte(raw), &event))
		results, err := ConvertStreamResponseChunk(nil, nil, state, &event)
		require.NoError(t, err)
		for _, result := range results {
			response, ok := result.Value.(*dto.GeminiChatResponse)
			require.True(t, ok)
			responses = append(responses, response)
		}
	}
	final, err := FinalizeStreamResponse(nil, nil, state)
	require.NoError(t, err)
	for _, result := range final {
		response, ok := result.Value.(*dto.GeminiChatResponse)
		require.True(t, ok)
		responses = append(responses, response)
	}
	require.NotEmpty(t, responses)
	var text strings.Builder
	for _, response := range responses {
		assert.Equal(t, 3, response.UsageMetadata.PromptTokenCount)
		for _, candidate := range response.Candidates {
			for _, part := range candidate.Content.Parts {
				text.WriteString(part.Text)
			}
		}
	}
	assert.Equal(t, "hello", text.String())
	usage := responses[len(responses)-1].UsageMetadata
	assert.Equal(t, 2, usage.CandidatesTokenCount)
	assert.Equal(t, 5, usage.TotalTokenCount)
	require.NotNil(t, usage.BillingUsage)
	require.NotNil(t, usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, 3, usage.BillingUsage.ClaudeUsage.InputTokens)
	assert.Equal(t, 2, usage.BillingUsage.ClaudeUsage.OutputTokens)
}

func TestConvertStreamResponseStatefulDirectResponsesToClaude(t *testing.T) {
	info := &convmeta.Values{
		ClaudeConvertInfo: &convmeta.ClaudeConvertInfo{
			LastMessagesType: convmeta.LastMessageTypeNone,
		},
	}
	state, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatClaude, ResponseStreamOptions{
		ID:    "chatcmpl_1",
		Model: "gpt-test",
	})
	require.NoError(t, err)

	results, err := ConvertStreamResponseChunk(nil, info, state, &dto.ResponsesStreamResponse{
		Type:  "response.output_text.delta",
		Delta: "hello",
	})
	require.NoError(t, err)
	require.NotEmpty(t, results)
	assert.Equal(t, requestConverterResponsesToClaude, results[0].Converter)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToClaudeMessages, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatClaude},
	}, results[0].Steps)

	var sawTextDelta bool
	for _, result := range results {
		claudeResponse, ok := result.Value.(*dto.ClaudeResponse)
		if !ok || claudeResponse == nil {
			continue
		}
		if claudeResponse.Type == "content_block_delta" && claudeResponse.Delta != nil && claudeResponse.Delta.Text != nil && *claudeResponse.Delta.Text == "hello" {
			sawTextDelta = true
		}
	}
	assert.True(t, sawTextDelta)

	state.SetUsage(&dto.Usage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5})
	_, err = FinalizeStreamResponse(nil, info, state)
	require.NoError(t, err)
	assert.Equal(t, 5, state.Usage().TotalTokens)
}

func TestClaudePromotedJSONSSEConvertsToResponsesWithUsageAndOutput(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatClaude, types.RelayFormatOpenAIResponses, ResponseStreamOptions{
		ID:    "resp_claude_json",
		Model: "gpt-public",
	})
	require.NoError(t, err)
	info := &convmeta.Values{}
	indexThinking, indexText, indexTool := 0, 1, 2
	stopReason := "tool_use"
	chunks := []*dto.ClaudeResponse{
		{Type: "message_start", Message: &dto.ClaudeMediaMessage{
			Id: "msg_upstream", Model: "provider-claude-model",
			Usage: &dto.ClaudeUsage{InputTokens: 8, CacheReadInputTokens: 2},
		}},
		{Type: "content_block_start", Index: &indexThinking, ContentBlock: &dto.ClaudeMediaMessage{Type: "thinking"}},
		{Type: "content_block_delta", Index: &indexThinking, Delta: &dto.ClaudeMediaMessage{Type: "thinking_delta", Thinking: kitutil.GetPointer("inspect")}},
		{Type: "content_block_stop", Index: &indexThinking},
		{Type: "content_block_start", Index: &indexText, ContentBlock: &dto.ClaudeMediaMessage{Type: "text"}},
		{Type: "content_block_delta", Index: &indexText, Delta: &dto.ClaudeMediaMessage{Type: "text_delta", Text: kitutil.GetPointer("hello")}},
		{Type: "content_block_stop", Index: &indexText},
		{Type: "content_block_start", Index: &indexTool, ContentBlock: &dto.ClaudeMediaMessage{Type: "tool_use", Id: "toolu_1", Name: "lookup", Input: map[string]any{}}},
		{Type: "content_block_delta", Index: &indexTool, Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: kitutil.GetPointer(`{"q":"x"}`)}},
		{Type: "content_block_stop", Index: &indexTool},
		{Type: "message_delta", Delta: &dto.ClaudeMediaMessage{StopReason: &stopReason}, Usage: &dto.ClaudeUsage{OutputTokens: 3}},
		{Type: "message_stop"},
	}
	var events []ChatToResponsesStreamEvent
	for _, chunk := range chunks {
		results, err := ConvertStreamResponseChunk(context.Background(), info, state, chunk)
		require.NoError(t, err)
		for _, result := range results {
			event, ok := result.Value.(ChatToResponsesStreamEvent)
			require.True(t, ok)
			events = append(events, event)
		}
	}
	final, err := FinalizeStreamResponse(context.Background(), info, state)
	require.NoError(t, err)
	for _, result := range final {
		event, ok := result.Value.(ChatToResponsesStreamEvent)
		require.True(t, ok)
		events = append(events, event)
	}

	require.NotEmpty(t, events)
	assert.Equal(t, "response.created", events[0].Type)
	assert.Equal(t, "gpt-public", events[0].Payload.Response.Model)
	var eventTypes []string
	for _, event := range events {
		eventTypes = append(eventTypes, event.Type)
	}
	assert.Contains(t, eventTypes, "response.reasoning_summary_text.delta")
	assert.Contains(t, eventTypes, "response.output_text.delta")
	assert.Contains(t, eventTypes, "response.function_call_arguments.done")
	assert.Equal(t, "response.completed", events[len(events)-1].Type)

	usage := state.Usage()
	require.NotNil(t, usage)
	assert.Equal(t, 13, usage.TotalTokens)
	require.NotNil(t, usage.BillingUsage)
	require.NotNil(t, usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, 8, usage.BillingUsage.ClaudeUsage.InputTokens)
	assert.Equal(t, 2, usage.BillingUsage.ClaudeUsage.CacheReadInputTokens)
	assert.Equal(t, 3, usage.BillingUsage.ClaudeUsage.OutputTokens)
}

func TestConvertResponseResponsesToClaudeKeepsToolSearchAmongMixedOutput(t *testing.T) {
	result, err := ConvertResponse(WithProtocolBridgeContext(context.Background()), nil, types.RelayFormatClaude, &dto.OpenAIResponsesResponse{
		ID:     "resp_tool_search",
		Model:  "gpt-test",
		Status: []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{
				Type: "message",
				Role: "assistant",
				Content: []dto.ResponsesOutputContent{
					{Type: "output_text", Text: "I will search."},
				},
			},
			{
				Type:      "tool_search_call",
				ID:        "ts_1",
				CallId:    "call_search_1",
				Arguments: []byte(`{"query":"mail"}`),
			},
		},
	})
	require.NoError(t, err)

	response, ok := result.Value.(*dto.ClaudeResponse)
	require.True(t, ok)
	require.Len(t, response.Content, 2)
	assert.Equal(t, "text", response.Content[0].Type)
	assert.Equal(t, "I will search.", response.Content[0].GetText())
	assert.Equal(t, "tool_use", response.Content[1].Type)
	assert.Equal(t, "call_search_1", response.Content[1].Id)
	assert.Equal(t, "tool_search", response.Content[1].Name)
	assert.Equal(t, map[string]any{"query": "mail"}, response.Content[1].Input)
}

func TestConvertResponseResponsesToClaudeIgnoresNamelessToolWithoutShiftingValidTool(t *testing.T) {
	result, err := ConvertResponse(WithProtocolBridgeContext(context.Background()), nil, types.RelayFormatClaude, &dto.OpenAIResponsesResponse{
		ID:     "resp_tools",
		Model:  "gpt-test",
		Status: []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{Type: "function_call", ID: "fc_bad", CallId: "call_bad", Arguments: []byte(`{}`)},
			{
				Type: "message",
				Role: "assistant",
				Content: []dto.ResponsesOutputContent{
					{Type: "output_text", Text: "Using the valid tool."},
				},
			},
			{Type: "function_call", ID: "fc_good", CallId: "call_good", Name: "lookup", Arguments: []byte(`{"q":"x"}`)},
		},
	})
	require.NoError(t, err)

	response, ok := result.Value.(*dto.ClaudeResponse)
	require.True(t, ok)
	require.Len(t, response.Content, 2)
	assert.Equal(t, "text", response.Content[0].Type)
	assert.Equal(t, "Using the valid tool.", response.Content[0].GetText())
	assert.Equal(t, "tool_use", response.Content[1].Type)
	assert.Equal(t, "call_good", response.Content[1].Id)
	assert.Equal(t, "lookup", response.Content[1].Name)
}

func TestResponsesToClaudeReasoningDoesNotExposeProviderState(t *testing.T) {
	meta := &convmeta.Values{
		ChannelMetaAttached: true,
		ChannelID:           17,
		Options:             &convmeta.Options{ProviderStateSecret: "bridge-secret"},
	}
	responseResult, err := ConvertResponse(WithProtocolBridgeContext(context.Background()), meta, types.RelayFormatClaude, &dto.OpenAIResponsesResponse{
		ID:     "resp_1",
		Model:  "gpt-test",
		Status: []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{
				Type:             "reasoning",
				ID:               "rs_1",
				Summary:          []dto.ResponsesReasoningSummaryPart{{Type: "summary_text", Text: "inspect inputs"}},
				EncryptedContent: "provider-secret",
			},
			{Type: "function_call", ID: "fc_1", CallId: "call_1", Name: "lookup", Arguments: []byte(`{"q":"x"}`)},
		},
	})
	require.NoError(t, err)
	claudeResponse, ok := responseResult.Value.(*dto.ClaudeResponse)
	require.True(t, ok)
	require.Len(t, claudeResponse.Content, 2)
	assert.Equal(t, "thinking", claudeResponse.Content[0].Type)
	assert.Equal(t, "inspect inputs", *claudeResponse.Content[0].Thinking)
	assert.Empty(t, claudeResponse.Content[0].Signature)
	assert.Equal(t, "tool_use", claudeResponse.Content[1].Type)
	encodedResponse, err := kitutil.Marshal(claudeResponse)
	require.NoError(t, err)
	assert.NotContains(t, string(encodedResponse), "provider-secret")
	assert.NotContains(t, string(encodedResponse), "signature")

	nextRequest := &dto.ClaudeRequest{
		Model: "gpt-test",
		Messages: []dto.ClaudeMessage{
			{Role: "assistant", Content: claudeResponse.Content},
			{Role: "user", Content: []dto.ClaudeMediaMessage{{Type: "tool_result", ToolUseId: "call_1", Content: "done"}}},
		},
		Tools: []dto.Tool{{Name: "lookup", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}
	requestResult, err := ConvertRequest(WithProtocolBridgeContext(context.Background()), meta, types.RelayFormatOpenAIResponses, nextRequest)
	require.NoError(t, err)
	converted, ok := requestResult.Value.(*dto.OpenAIResponsesRequest)
	require.True(t, ok)
	var input []map[string]any
	require.NoError(t, kitutil.Unmarshal(converted.Input, &input))
	require.NotEmpty(t, input)
	for _, item := range input {
		assert.NotEqual(t, "reasoning", item["type"])
		assert.NotEqual(t, "provider-secret", item["encrypted_content"])
	}
}

func TestResponsesToClaudeStreamClosesReasoningWithoutSignatureBeforeToolBlock(t *testing.T) {
	meta := &convmeta.Values{
		ChannelMetaAttached: true,
		ChannelID:           17,
		Options:             &convmeta.Options{ProviderStateSecret: "bridge-secret"},
	}
	state, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatClaude, ResponseStreamOptions{Model: "gpt-test"})
	require.NoError(t, err)

	events := []*dto.ResponsesStreamResponse{
		{Type: "response.created", Response: &dto.OpenAIResponsesResponse{ID: "resp_1", Model: "gpt-test"}},
		{Type: "response.reasoning_summary_text.delta", Delta: "inspect inputs"},
		{Type: "response.output_item.done", OutputIndex: respPtr(0), Item: &dto.ResponsesOutput{
			Type:             "reasoning",
			ID:               "rs_1",
			Summary:          []dto.ResponsesReasoningSummaryPart{{Type: "summary_text", Text: "inspect inputs"}},
			EncryptedContent: "provider-secret",
		}},
		{Type: "response.output_item.added", OutputIndex: respPtr(1), Item: &dto.ResponsesOutput{
			Type:      "function_call",
			ID:        "fc_1",
			CallId:    "call_1",
			Name:      "lookup",
			Arguments: []byte(`{}`),
		}},
	}

	convertedEvents := make([]*dto.ClaudeResponse, 0)
	for _, event := range events {
		results, convertErr := ConvertStreamResponseChunk(context.Background(), meta, state, event)
		require.NoError(t, convertErr)
		for _, result := range results {
			if converted, ok := result.Value.(*dto.ClaudeResponse); ok && converted != nil {
				convertedEvents = append(convertedEvents, converted)
			}
		}
	}

	thinkingStopIndex := -1
	toolStartIndex := -1
	for index, event := range convertedEvents {
		if event.Type == "content_block_delta" && event.Delta != nil && event.Delta.Type == "signature_delta" {
			t.Fatalf("Responses provider state leaked as Anthropic signature_delta: %#v", event.Delta)
		}
		if event.Type == "content_block_start" && event.ContentBlock != nil && event.ContentBlock.Type == "redacted_thinking" {
			t.Fatalf("Responses provider state leaked as Anthropic redacted_thinking: %#v", event.ContentBlock)
		}
		if event.Type == "content_block_stop" && thinkingStopIndex == -1 {
			thinkingStopIndex = index
		}
		if event.Type == "content_block_start" && event.ContentBlock != nil && event.ContentBlock.Type == "tool_use" {
			toolStartIndex = index
		}
	}
	require.NotEqual(t, -1, thinkingStopIndex)
	require.NotEqual(t, -1, toolStartIndex)
	assert.Less(t, thinkingStopIndex, toolStartIndex)
}

func TestResponseUsageMatrixChatAndResponsesDetails(t *testing.T) {
	chat := textRegistryChatResponse()
	chat.Usage = dto.Usage{
		PromptTokens:     10,
		CompletionTokens: 5,
		TotalTokens:      20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         3,
			CachedCreationTokens: 2,
			CacheWriteTokens:     6,
			TextTokens:           4,
			AudioTokens:          1,
			ImageTokens:          5,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{
			ReasoningTokens: 2,
			TextTokens:      2,
			AudioTokens:     1,
			ImageTokens:     2,
		},
	}
	result, err := ConvertResponse(nil, nil, types.RelayFormatOpenAIResponses, chat)
	require.NoError(t, err)
	assert.Equal(t, 10, result.Usage.InputTokens)
	assert.Equal(t, 5, result.Usage.OutputTokens)
	assert.Equal(t, 20, result.Usage.TotalTokens)
	require.NotNil(t, result.Usage.InputTokensDetails)
	assert.Equal(t, 3, result.Usage.InputTokensDetails.CachedTokens)
	assert.Equal(t, 2, result.Usage.InputTokensDetails.CachedCreationTokens)
	assert.Equal(t, 6, result.Usage.InputTokensDetails.CacheWriteTokens)
	assert.Equal(t, 4, result.Usage.InputTokensDetails.TextTokens)
	assert.Equal(t, 1, result.Usage.InputTokensDetails.AudioTokens)
	assert.Equal(t, 5, result.Usage.InputTokensDetails.ImageTokens)
	assert.Equal(t, 2, result.Usage.CompletionTokenDetails.ReasoningTokens)
	assert.Equal(t, 2, result.Usage.CompletionTokenDetails.TextTokens)
	assert.Equal(t, 1, result.Usage.CompletionTokenDetails.AudioTokens)
	assert.Equal(t, 2, result.Usage.CompletionTokenDetails.ImageTokens)

	responses := &dto.OpenAIResponsesResponse{
		ID:        "resp_1",
		Status:    []byte(`"completed"`),
		Model:     "gpt-test",
		Output:    []dto.ResponsesOutput{},
		CreatedAt: 123,
		Usage: &dto.Usage{
			InputTokens:  12,
			OutputTokens: 8,
			TotalTokens:  21,
			InputTokensDetails: &dto.InputTokenDetails{
				CachedTokens:         4,
				CachedCreationTokens: 1,
				CacheWriteTokens:     7,
				TextTokens:           5,
				AudioTokens:          2,
				ImageTokens:          1,
			},
			CompletionTokenDetails: dto.OutputTokenDetails{
				ReasoningTokens: 3,
				TextTokens:      4,
				AudioTokens:     1,
				ImageTokens:     3,
			},
		},
	}
	result, err = ConvertResponse(nil, nil, types.RelayFormatOpenAI, responses)
	require.NoError(t, err)
	assert.Equal(t, 12, result.Usage.PromptTokens)
	assert.Equal(t, 8, result.Usage.CompletionTokens)
	assert.Equal(t, 21, result.Usage.TotalTokens)
	assert.Equal(t, 4, result.Usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 1, result.Usage.PromptTokensDetails.CachedCreationTokens)
	assert.Equal(t, 7, result.Usage.PromptTokensDetails.CacheWriteTokens)
	assert.Equal(t, 5, result.Usage.PromptTokensDetails.TextTokens)
	assert.Equal(t, 2, result.Usage.PromptTokensDetails.AudioTokens)
	assert.Equal(t, 1, result.Usage.PromptTokensDetails.ImageTokens)
	assert.Equal(t, 3, result.Usage.CompletionTokenDetails.ReasoningTokens)
	assert.Equal(t, 4, result.Usage.CompletionTokenDetails.TextTokens)
	assert.Equal(t, 1, result.Usage.CompletionTokenDetails.AudioTokens)
	assert.Equal(t, 3, result.Usage.CompletionTokenDetails.ImageTokens)
}

func textRegistryChatResponse() *dto.OpenAITextResponse {
	msg := dto.Message{
		Role:    "assistant",
		Content: "hello",
	}
	msg.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_1",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "lookup",
				Arguments: `{"q":"x"}`,
			},
		},
	})
	return &dto.OpenAITextResponse{
		Id:      "chatcmpl_1",
		Model:   "gpt-test",
		Created: 123,
		Choices: []dto.OpenAITextResponseChoice{
			{
				Index:        0,
				Message:      msg,
				FinishReason: "tool_calls",
			},
		},
		Usage: dto.Usage{PromptTokens: 4, CompletionTokens: 5, TotalTokens: 9},
	}
}

func textRegistryResponsesResponse() *dto.OpenAIResponsesResponse {
	return &dto.OpenAIResponsesResponse{
		ID:        "resp_1",
		CreatedAt: 123,
		Model:     "gpt-test",
		Status:    []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{
				Type: "message",
				Role: "assistant",
				Content: []dto.ResponsesOutputContent{
					{Type: "output_text", Text: "hello"},
				},
			},
			{
				Type:      "function_call",
				ID:        "call_1",
				CallId:    "call_1",
				Name:      "lookup",
				Arguments: []byte(`{"q":"x"}`),
			},
		},
		Usage: &dto.Usage{InputTokens: 4, OutputTokens: 7, TotalTokens: 11},
	}
}

func respPtr[T any](value T) *T {
	return &value
}

func TestConvertResponseToResponsesRestoresRecordedCustomTools(t *testing.T) {
	info := &convmeta.Values{ResponsesTools: &convmeta.ResponsesToolState{CustomToolNames: map[string]struct{}{"exec": {}}}}
	chatMessage := dto.Message{Role: "assistant"}
	chatMessage.SetToolCalls([]dto.ToolCallRequest{{ID: "call_exec", Type: "function", Function: dto.FunctionRequest{Name: "exec", Arguments: `{"input":"ls"}`}}})
	geminiExecCall := `{"candidates":[{"finishReason":"STOP","content":{"role":"model","parts":[{"functionCall":{"name":"exec","args":{"input":"ls"}}}]}}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":2,"totalTokenCount":6}}`
	tests := []struct {
		name     string
		from     types.RelayFormat
		response any
		stream   []any
	}{
		{
			name: "chat",
			from: types.RelayFormatOpenAI,
			response: &dto.OpenAITextResponse{
				Id:      "chatcmpl_1",
				Model:   "gpt-test",
				Choices: []dto.OpenAITextResponseChoice{{Message: chatMessage, FinishReason: "tool_calls"}},
			},
			stream: []any{
				chatStreamChunk(`{"id":"chatcmpl_1","model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_exec","type":"function","function":{"name":"exec","arguments":"{\"input\":"}}]}}]}`),
				chatStreamChunk(`{"id":"chatcmpl_1","model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls\"}"}}]},"finish_reason":"tool_calls"}]}`),
			},
		},
		{
			name: "claude",
			from: types.RelayFormatClaude,
			response: &dto.ClaudeResponse{
				Id:         "msg_1",
				Type:       "message",
				Role:       "assistant",
				Model:      "claude-test",
				StopReason: "tool_use",
				Content:    []dto.ClaudeMediaMessage{{Type: "tool_use", Id: "toolu_exec", Name: "exec", Input: map[string]any{"input": "ls"}}},
			},
			stream: []any{
				claudeStreamChunk(`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[],"usage":{"input_tokens":4,"output_tokens":0}}}`),
				claudeStreamChunk(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_exec","name":"exec","input":{}}}`),
				claudeStreamChunk(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"input\":"}}`),
				claudeStreamChunk(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"ls\"}"}}`),
				claudeStreamChunk(`{"type":"content_block_stop","index":0}`),
				claudeStreamChunk(`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}`),
				claudeStreamChunk(`{"type":"message_stop"}`),
			},
		},
		{
			name:     "gemini",
			from:     types.RelayFormatGemini,
			response: geminiStreamChunk(geminiExecCall),
			stream:   []any{geminiStreamChunk(geminiExecCall)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ConvertResponse(nil, info, types.RelayFormatOpenAIResponses, tt.response)
			require.NoError(t, err)
			responses, ok := result.Value.(*dto.OpenAIResponsesResponse)
			require.True(t, ok)
			require.Len(t, responses.Output, 1)
			assert.Equal(t, "custom_tool_call", responses.Output[0].Type)
			assert.Equal(t, "exec", responses.Output[0].Name)
			assert.Equal(t, `"ls"`, string(responses.Output[0].Input))

			state, err := NewResponseStreamState(tt.from, types.RelayFormatOpenAIResponses, ResponseStreamOptions{ID: "resp_1", Model: "model-test"})
			require.NoError(t, err)
			var results []ResponseResult
			for _, chunk := range tt.stream {
				chunkResults, err := ConvertStreamResponseChunk(nil, info, state, chunk)
				require.NoError(t, err)
				results = append(results, chunkResults...)
			}
			finals, err := FinalizeStreamResponse(nil, info, state)
			require.NoError(t, err)
			results = append(results, finals...)

			var toolEvents []string
			for _, result := range results {
				event, ok := result.Value.(ChatToResponsesStreamEvent)
				require.True(t, ok)
				switch {
				case event.Payload.Item != nil && event.Payload.Item.Type != "message":
					toolEvents = append(toolEvents, event.Type+" "+event.Payload.Item.Type+" "+string(event.Payload.Item.Input))
				case event.Type == "response.custom_tool_call_input.delta":
					toolEvents = append(toolEvents, event.Type+" "+event.Payload.Delta)
				case event.Type == "response.custom_tool_call_input.done":
					require.NotEmpty(t, event.Payload.Input)
					toolEvents = append(toolEvents, event.Type+" "+event.Payload.Input)
				case strings.Contains(event.Type, "function_call_arguments"):
					toolEvents = append(toolEvents, event.Type)
				}
			}
			assert.Equal(t, []string{
				`response.output_item.added custom_tool_call ""`,
				"response.custom_tool_call_input.delta ls",
				"response.custom_tool_call_input.done ls",
				`response.output_item.done custom_tool_call "ls"`,
			}, toolEvents)
		})
	}
}

// Gemini promptTokenCount includes cache reads; cachedContentTokenCount must
// report them on every route that builds Gemini usage from chat usage.
func TestConvertResponseToGeminiReportsCachedContentTokens(t *testing.T) {
	const claudeUsage = `{"input_tokens":2054,"cache_creation_input_tokens":0,"cache_read_input_tokens":12981,"output_tokens":42}`
	const chatUsage = `{"prompt_tokens":1000,"completion_tokens":5,"total_tokens":1005,"prompt_tokens_details":{"cached_tokens":800}}`
	tests := []struct {
		name       string
		from       types.RelayFormat
		response   any
		stream     []any
		stateless  any
		wantPrompt int
		wantCached int
	}{
		{
			name:     "claude",
			from:     types.RelayFormatClaude,
			response: claudeStreamChunk(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":` + claudeUsage + `}`),
			stream: []any{
				claudeStreamChunk(`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[],"usage":{"input_tokens":2054,"cache_creation_input_tokens":0,"cache_read_input_tokens":12981,"output_tokens":1}}}`),
				claudeStreamChunk(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
				claudeStreamChunk(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`),
				claudeStreamChunk(`{"type":"content_block_stop","index":0}`),
				claudeStreamChunk(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":` + claudeUsage + `}`),
				claudeStreamChunk(`{"type":"message_stop"}`),
			},
			wantPrompt: 15035,
			wantCached: 12981,
		},
		{
			name: "chat",
			from: types.RelayFormatOpenAI,
			response: &dto.OpenAITextResponse{
				Choices: []dto.OpenAITextResponseChoice{{Message: dto.Message{Role: "assistant", Content: "hi"}, FinishReason: "stop"}},
				Usage: dto.Usage{
					PromptTokens:        1000,
					CompletionTokens:    5,
					TotalTokens:         1005,
					PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 800},
				},
			},
			stream: []any{
				chatStreamChunk(`{"id":"c1","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`),
				chatStreamChunk(`{"id":"c1","choices":[],"usage":` + chatUsage + `}`),
			},
			stateless:  chatStreamChunk(`{"id":"c1","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}],"usage":` + chatUsage + `}`),
			wantPrompt: 1000,
			wantCached: 800,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &convmeta.Values{}
			result, err := ConvertResponse(nil, info, types.RelayFormatGemini, tt.response)
			require.NoError(t, err)
			gemini, ok := result.Value.(*dto.GeminiChatResponse)
			require.True(t, ok)
			assert.Equal(t, tt.wantPrompt, gemini.UsageMetadata.PromptTokenCount)
			assert.Equal(t, tt.wantCached, gemini.UsageMetadata.CachedContentTokenCount)

			state, err := NewResponseStreamState(tt.from, types.RelayFormatGemini, ResponseStreamOptions{})
			require.NoError(t, err)
			var results []ResponseResult
			for _, chunk := range tt.stream {
				chunkResults, err := ConvertStreamResponseChunk(nil, info, state, chunk)
				require.NoError(t, err)
				results = append(results, chunkResults...)
			}
			finals, err := FinalizeStreamResponse(nil, info, state)
			require.NoError(t, err)
			results = append(results, finals...)
			require.NotEmpty(t, results)
			// Gemini clients read usage from the last chunk.
			last, ok := results[len(results)-1].Value.(*dto.GeminiChatResponse)
			require.True(t, ok)
			assert.Equal(t, tt.wantPrompt, last.UsageMetadata.PromptTokenCount)
			assert.Equal(t, tt.wantCached, last.UsageMetadata.CachedContentTokenCount)

			if tt.stateless == nil {
				return
			}
			result, err = ConvertStreamResponse(nil, info, types.RelayFormatGemini, tt.stateless)
			require.NoError(t, err)
			chunk, ok := result.Value.(*dto.GeminiChatResponse)
			require.True(t, ok)
			assert.Equal(t, tt.wantPrompt, chunk.UsageMetadata.PromptTokenCount)
			assert.Equal(t, tt.wantCached, chunk.UsageMetadata.CachedContentTokenCount)
		})
	}
}
