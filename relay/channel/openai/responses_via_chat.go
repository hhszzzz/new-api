package openai

import (
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/protocolstate"
	"github.com/gin-gonic/gin"
)

func OaiChatToResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, hosttypes.NewOpenAIError(fmt.Errorf("invalid response"), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}

	var chatResp dto.OpenAITextResponse
	if apiErr := decodeChatResponse(c, info, resp.StatusCode, body, &chatResp); apiErr != nil {
		return nil, hosttypes.FromRelayKitError(apiErr)
	}
	upstreamResponseID := chatResp.Id
	if responseID := protocolstate.PublicResponseID(c, helper.GetResponseID(c)); responseID != "" {
		chatResp.Id = responseID
	}
	convertResult, err := service.ConvertResponse(c, info, types.RelayFormatOpenAIResponses, &chatResp)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	responsesResp, ok := convertResult.Value.(*dto.OpenAIResponsesResponse)
	if !ok {
		return nil, hosttypes.NewOpenAIError(fmt.Errorf("expected OpenAI responses response, got %T", convertResult.Value), hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	responsesResp.Model = info.PublicResponseModelName()
	usage := convertResult.Usage
	if usage == nil || usage.TotalTokens == 0 {
		text := service.ExtractOutputTextFromResponses(responsesResp)
		usage = service.ResponseText2Usage(c, text, info.UpstreamModelName, info.GetEstimatePromptTokens())
		responsesResp.Usage = relayconvert.UsageFromChatUsage(usage)
	}
	protocolstate.CaptureResponsesResponse(c, upstreamResponseID, responsesResp)

	responseBody, err := common.Marshal(responsesResp)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}

	if err := service.IOCopyBytesGracefully(c, resp, responseBody); err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	return usage, nil
}

func OaiChatToResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, hosttypes.NewOpenAIError(fmt.Errorf("invalid response"), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	responseID := protocolstate.PublicResponseID(c, helper.GetResponseID(c))
	createdAt := common.GetTimestamp()
	state, err := info.ConversionSession().StreamState(types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses, relayconvert.ResponseStreamOptions{
		ID:                 responseID,
		Model:              info.PublicResponseModelName(),
		EmitSequenceNumber: true,
	})
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	streamErr := (*hosttypes.NewAPIError)(nil)
	upstreamCompleted := false
	var upstreamFailure *hosttypes.NewAPIError
	lastSequence := -1
	var terminalOutput []dto.ResponsesOutput
	// Repair duplicated parallel tool-call indexes before the Responses
	// converter, which requires a distinct index per function call.
	toolIndexNormalizer := &toolCallIndexNormalizer{}

	sendEvent := func(event relayconvert.ChatToResponsesStreamEvent) bool {
		if event.Payload.SequenceNumber != nil && *event.Payload.SequenceNumber > lastSequence {
			lastSequence = *event.Payload.SequenceNumber
		}
		if event.Type == dto.ResponsesOutputTypeItemDone && event.Payload.Item != nil {
			terminalOutput = append(terminalOutput, *event.Payload.Item)
		}
		protocolstate.ObserveResponsesStream(c, &event.Payload)
		data, err := common.Marshal(event.Payload)
		if err != nil {
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
			return false
		}
		if err := helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: event.Type}, string(data)); err != nil {
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			info.StreamStatus.MarkWriteError(err)
			return false
		}
		return true
	}
	failResponsesStream := func(err error) bool {
		failureResults, handled := service.FailResponsesStream(c, state, err)
		if !handled {
			return false
		}
		info.StreamStatus.MarkFailed("", "", 0)
		for _, result := range failureResults {
			event, ok := result.Value.(relayconvert.ChatToResponsesStreamEvent)
			if !ok {
				streamErr = hosttypes.NewOpenAIError(fmt.Errorf("expected OAI responses stream event, got %T", result.Value), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
				return true
			}
			if !sendEvent(event) {
				return true
			}
		}
		if streamErr == nil {
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
		}
		info.StreamStatus.MarkTerminalFailure(streamErr)
		return true
	}

	scanChatStream(c, resp, info, func(data string, sr *helper.StreamResult) {
		if streamErr != nil {
			stopStream(sr, streamErr)
			return
		}

		var errorResp dto.OpenAITextResponse
		if err := common.UnmarshalJsonStr(data, &errorResp); err == nil {
			if oaiError := errorResp.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
				upstreamErr := hosttypes.WithOpenAIError(*oaiError, resp.StatusCode)
				service.MarkProtocolUnsupportedStreamError(upstreamErr)
				if info.StreamStatus == nil || !info.StreamStatus.Snapshot().ResponseCommitted {
					streamErr = upstreamErr
					info.StreamStatus.MarkTerminalFailure(streamErr)
					sr.Stop(streamErr)
					return
				}
				if failResponsesStream(fmt.Errorf("%s", oaiError.Message)) {
					upstreamFailure = hosttypes.WithOpenAIError(*oaiError, resp.StatusCode, hosttypes.ErrOptionWithSkipRetry())
					streamErr = upstreamFailure
					info.StreamStatus.MarkTerminalFailure(streamErr)
					sr.Stop(streamErr)
					return
				}
				streamErr = upstreamErr
				info.StreamStatus.MarkTerminalFailure(streamErr)
				sr.Stop(streamErr)
				return
			}
		}

		var chunk dto.ChatCompletionsStreamResponse
		if err := common.UnmarshalJsonStr(data, &chunk); err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal chat stream response: %s", err.Error()))
			if failResponsesStream(err) {
				upstreamFailure = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError, hosttypes.ErrOptionWithSkipRetry())
				streamErr = upstreamFailure
				sr.Stop(upstreamFailure)
				return
			}
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
		toolIndexNormalizer.normalizeChunk(&chunk)
		if chunk.IsFinished() {
			upstreamCompleted = true
			info.StreamStatus.MarkTerminalSuccess()
		}
		if service.ValidUsage(chunk.Usage) {
			info.StreamStatus.MarkUsageComplete()
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.GetContentString() != "" || choice.Delta.GetReasoningContent() != "" || len(choice.Delta.ParseToolCalls()) > 0 {
				info.StreamStatus.MarkSemanticOutput()
			}
		}
		protocolstate.SetUpstreamResponseID(c, chunk.Id)

		info.ObserveResponseModel(chunk.Model)
		results, err := service.ConvertStreamResponseChunk(c, info, state, &chunk)
		if err != nil {
			if info.ChannelSetting.NoChargeEmptyFailure && !info.Generation.HasOutput && !service.UsageHasOutputTokens(chunk.Usage) {
				state.SetUsage(chunk.Usage)
				return
			}
			if failResponsesStream(err) {
				upstreamFailure = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError, hosttypes.ErrOptionWithSkipRetry())
				streamErr = upstreamFailure
				sr.Stop(upstreamFailure)
				return
			}
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
		for _, result := range results {
			event, ok := result.Value.(relayconvert.ChatToResponsesStreamEvent)
			if !ok {
				streamErr = hosttypes.NewOpenAIError(fmt.Errorf("expected OAI responses stream event, got %T", result.Value), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
				sr.Stop(streamErr)
				return
			}
			if !sendEvent(event) {
				stopStream(sr, streamErr)
				return
			}
		}
	})

	usage := state.Usage()
	noUpstreamUsage := usage == nil || usage.TotalTokens == 0
	if upstreamFailure != nil && noUpstreamUsage && state.UsageText() == "" {
		return nil, upstreamFailure
	}
	if noUpstreamUsage && (upstreamCompleted || state.UsageText() != "") {
		usage = service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		state.SetUsage(usage)
	} else {
		service.EstimateForwardedOutput(info, info.Generation.Usage, state.UsageText)
	}
	hasBillableToolCalls := false
	if info.ResponsesUsageInfo != nil {
		for _, tool := range info.ResponsesUsageInfo.BuiltInTools {
			hasBillableToolCalls = hasBillableToolCalls || tool != nil && tool.CallCount > 0
		}
	}
	emptyFailure := info.ChannelSetting.NoChargeEmptyFailure && !upstreamCompleted && !info.Generation.HasOutput &&
		!info.Generation.DownstreamStopped && !service.UsageHasOutputTokens(usage) && !hasBillableToolCalls
	if emptyFailure {
		info.StreamStatus.MarkTerminalFailure(fmt.Errorf("Chat Completions stream ended without a terminal finish_reason"))
	}
	if streamErr != nil {
		return usage, streamErr
	}
	if err := streamStatusError(info); err != nil && !emptyFailure && !hasBillableToolCalls {
		return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
	}
	if !upstreamCompleted {
		terminalErr := fmt.Errorf("Chat Completions stream ended without a terminal finish_reason")
		info.StreamStatus.MarkTerminalFailure(terminalErr)
		if !emptyFailure && !hasBillableToolCalls {
			return usage, hosttypes.NewOpenAIError(terminalErr, hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
		}
		sequence := lastSequence + 1
		terminal := dto.ResponsesStreamResponse{
			Type: "response.completed", SequenceNumber: &sequence,
			Response: &dto.OpenAIResponsesResponse{
				ID: responseID, Object: "response", CreatedAt: dto.IntValue(createdAt),
				Status: []byte(`"completed"`), Model: info.PublicResponseModelName(),
				Output: terminalOutput, Usage: usage,
			},
		}
		data, marshalErr := common.Marshal(terminal)
		if marshalErr != nil {
			return usage, hosttypes.NewOpenAIError(marshalErr, hosttypes.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
		}
		if writeErr := helper.ResponseChunkData(c, terminal, string(data)); writeErr != nil {
			info.StreamStatus.MarkWriteError(writeErr)
			return usage, hosttypes.NewOpenAIError(writeErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
		info.StreamStatus.MarkTerminalFrameDelivered()
		return usage, nil
	}

	finalResults, err := service.FinalizeStreamResponse(c, info, state)
	if err != nil {
		if failResponsesStream(err) {
			return usage, streamErr
		}
		return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	for _, result := range finalResults {
		event, ok := result.Value.(relayconvert.ChatToResponsesStreamEvent)
		if !ok {
			return usage, hosttypes.NewOpenAIError(fmt.Errorf("expected OAI responses stream event, got %T", result.Value), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
		if !sendEvent(event) {
			return usage, streamErr
		}
	}
	info.StreamStatus.MarkTerminalDelivered()
	protocolstate.MarkStreamCompleted(c)

	return usage, nil
}

// stopStream ends a converted stream from the scanner callback. A nil
// streamErr (the stream stops because the client went away) must reach
// StreamResult.Stop as an untyped nil; a typed nil *NewAPIError is a non-nil
// error that StreamResult would record as a failure and dereference.
func stopStream(sr *helper.StreamResult, streamErr *hosttypes.NewAPIError) {
	if streamErr == nil {
		sr.Stop(nil)
		return
	}
	sr.Stop(streamErr)
}
