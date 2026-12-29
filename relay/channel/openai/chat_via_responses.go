package openai

import (
	"bufio"
	"encoding/json"
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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

func OaiResponsesToChatHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, hosttypes.NewOpenAIError(fmt.Errorf("invalid response"), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}

	responsesResp, apiErr := decodeResponsesResponse(info, resp.StatusCode, body)
	if responsesResp == nil {
		return nil, apiErr
	}
	var responseFields map[string]json.RawMessage
	_ = common.Unmarshal(body, &responseFields)
	if responsesResp.FailureType() == dto.ResponsesEventCancelled {
		return nil, hosttypes.FromRelayKitError(cancelledResponsesError())
	}
	if apiErr != nil {
		return nil, apiErr
	}
	if err := protocolstate.ValidateResponsesContinuation(c, responsesResp.PreviousResponseID); err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusBadGateway)
	}
	responseValue, usage, err := convertResponsesResponseForClient(c, info, responsesResp)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if claudeResponse, ok := responseValue.(*dto.ClaudeResponse); ok {
		protocolstate.CaptureMessagesResponseData(c, responsesResp, responseFields["output"], claudeResponse)
	}
	responseBody, err := common.Marshal(responseValue)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}

	resp.Header = resp.Header.Clone()
	resp.Header.Set("Content-Type", "application/json")
	if err := service.IOCopyBytesGracefully(c, resp, responseBody); err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	return usage, nil
}

func OaiResponsesToChatBufferedStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, hosttypes.NewOpenAIError(fmt.Errorf("invalid response"), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	info.StreamStatus = relaycommon.NewStreamStatus()
	info.StreamStatus.RequireTerminal()
	accumulator := relayconvert.NewResponsesBufferedAccumulator()
	// Only Chat can return a custom invocation and its result as custom.
	accumulator.SkipCustomToolRecovery = info.RelayFormat != types.RelayFormatOpenAI
	billing := service.NewBufferedResponsesUsageAccumulator(info)
	defer billing.Finish()
	var finalResponse *dto.OpenAIResponsesResponse
	var streamErr *hosttypes.NewAPIError

	scanner := helper.NewStreamScanner(helper.BoundedStreamReader(resp.Body))
	scanner.Split(bufio.ScanLines)
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 6 || line[:5] != "data:" {
			continue
		}
		data := line[5:]
		data = strings.TrimSpace(data)
		if data == "" || data == "[DONE]" {
			if data == "[DONE]" {
				break
			}
			continue
		}

		streamResp, err := billing.Decode(data)
		if err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal buffered responses stream event: %s", err.Error()))
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			break
		}
		if streamResp.Response != nil {
			if err := protocolstate.ValidateResponsesContinuation(c, streamResp.Response.PreviousResponseID); err != nil {
				streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusBadGateway)
				break
			}
		}
		if _, observeErr := protocolstate.ObserveResponsesStreamData(c, streamResp, []byte(data)); observeErr != nil {
			streamErr = hosttypes.NewOpenAIError(observeErr, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			break
		}
		if streamResp.IsFailure() {
			streamErr = hosttypes.FromRelayKitError(responsesStreamAPIError(streamResp))
			break
		}
		accumulator.ProcessEvent(streamResp)
		switch streamResp.Type {
		case "response.completed", "response.done", "response.incomplete", "response.cancelled", "response.canceled":
			finalResponse = streamResp.Response
			if streamResp.Type == "response.incomplete" || streamResp.Type == "response.cancelled" || streamResp.Type == "response.canceled" {
				if finalResponse == nil {
					finalResponse = &dto.OpenAIResponsesResponse{}
				}
				if len(finalResponse.Status) == 0 {
					status := "incomplete"
					if streamResp.Type == "response.cancelled" || streamResp.Type == "response.canceled" {
						status = "cancelled"
					}
					finalResponse.Status, _ = common.Marshal(status)
				}
			}
			if streamResp.Type == "response.incomplete" {
				finalResponse.MarkIncomplete()
			}
		}
		if finalResponse != nil {
			break
		}
		if streamErr != nil {
			break
		}
	}
	if streamErr != nil {
		return nil, streamErr
	}
	if err := scanner.Err(); err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	streamEndedWithoutTerminal := false
	if finalResponse == nil {
		streamEndedWithoutTerminal = true
		terminalErr := fmt.Errorf("Responses stream ended without a terminal response event")
		info.Generation.JSONUnfinished = true
		info.StreamStatus.MarkTerminalFailure(terminalErr)
		if !info.ChannelSetting.NoChargeEmptyFailure {
			usage := billing.FinishBuffered(nil)
			return usage, hosttypes.NewOpenAIError(terminalErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
		finalResponse = &dto.OpenAIResponsesResponse{
			ID: helper.GetResponseID(c), CreatedAt: dto.IntValue(time.Now().Unix()),
			Model: info.PublicResponseModelName(), Status: []byte(`"incomplete"`),
		}
		finalResponse.MarkIncomplete()
	}
	accumulator.SupplementResponseOutput(finalResponse)
	observed := billing.FinishBuffered(finalResponse)
	terminal := finalResponse.Usage
	if observed.CompletionTokens > 0 && (terminal == nil || terminal.OutputTokens == 0 && terminal.CompletionTokens == 0) {
		// The accumulator has already applied the terminal snapshot, including
		// explicit cache resets. Keep its details and project the final counters
		// into the Responses fields even when they were estimated locally.
		terminal = dto.MergeUsageNonZero(terminal, observed)
		terminal.InputTokens = observed.PromptTokens
		terminal.OutputTokens = observed.CompletionTokens
		finalResponse.Usage = terminal
		if billing.OutputEstimated {
			common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
		}
	}

	responseValue, usage, err := convertResponsesResponseForClient(c, info, finalResponse)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if streamEndedWithoutTerminal {
		info.Generation.JSONUnfinished = true
		info.StreamStatus.MarkTerminalFailure(fmt.Errorf("Responses stream ended without a terminal response event"))
	}
	if claudeResponse, ok := responseValue.(*dto.ClaudeResponse); ok {
		protocolstate.CaptureMessagesResponse(c, finalResponse, claudeResponse)
	}
	responseBody, err := common.Marshal(responseValue)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}

	resp.Header = resp.Header.Clone()
	resp.Header.Set("Content-Type", "application/json")
	if err := service.IOCopyBytesGracefully(c, resp, responseBody); err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	return usage, nil
}

// A cancelled generation must not be restarted on another channel.
func cancelledResponsesError() *types.NewAPIError {
	return types.NewOpenAIError(fmt.Errorf("upstream response cancelled"), types.ErrorCodeBadResponse, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
}

func responsesStreamAPIError(event *dto.ResponsesStreamResponse) *types.NewAPIError {
	kind := event.FailureType()
	if kind == dto.ResponsesEventCancelled {
		return cancelledResponsesError()
	}
	param, _ := event.Param.(string)
	if looksLikeUpstreamAddress(param) {
		param = ""
	}
	code := event.Code
	if codeString, ok := code.(string); ok && codeString != string(types.ErrorCodeViolationFeeGrokCSAM) && looksLikeUpstreamAddress(codeString) {
		code = string(types.ErrorCodeBadResponse)
	}
	detail := types.OpenAIError{Code: code, Message: event.Message, Param: param}
	if code, ok := code.(string); ok {
		detail.Type = code
	}
	if event.Response != nil {
		if nested := event.Response.GetOpenAIError(); nested != nil && (nested.Type != "" || nested.Message != "") {
			detail = *nested
		}
	}
	if looksLikeUpstreamAddress(detail.Param) {
		detail.Param = ""
	}
	if code, ok := detail.Code.(string); ok && code != string(types.ErrorCodeViolationFeeGrokCSAM) && looksLikeUpstreamAddress(code) {
		detail.Code = string(types.ErrorCodeBadResponse)
	}
	// New provider diagnostics are for the client. Never use their arbitrary
	// code or text as evidence for a fee, channel disable or retry exclusion.
	failure := fmt.Errorf("responses stream error: %s", kind)
	if detail.Code == nil || detail.Code == "" {
		detail.Code = string(types.ErrorCodeBadResponse)
	}
	if detail.Message == "" {
		detail.Message = failure.Error()
	}
	internalMessage := failure.Error()
	if kind == "error" && hosttypes.IsProtocolUnsupportedMessage(detail.Message) {
		internalMessage = "upstream reported unsupported endpoint"
	} else if kind == "error" && fmt.Sprint(detail.Code) == string(types.ErrorCodeViolationFeeGrokCSAM) {
		internalMessage = "provider diagnostic"
	} else if kind == "error" && fmt.Sprint(detail.Code) != string(types.ErrorCodeViolationFeeGrokCSAM) && !looksLikeUpstreamAddress(detail.Message) {
		internalMessage = detail.Message
	}
	internal := types.NewOpenAIError(fmt.Errorf("%s", internalMessage), types.ErrorCodeBadResponse, http.StatusInternalServerError, types.ErrOptionWithClientDetail(detail))
	if openAIError, ok := internal.RelayError.(types.OpenAIError); ok {
		openAIError.Message = internalMessage
		internal.RelayError = openAIError
	}
	return internal
}

func looksLikeUpstreamAddress(value string) bool {
	value = strings.TrimSpace(value)
	if strings.Contains(value, "://") || strings.Contains(value, "/") {
		return true
	}
	if strings.ContainsAny(value, "_ \t\r\n") {
		return false
	}
	return strings.Contains(value, ".")
}

func convertResponsesResponseForClient(c *gin.Context, info *relaycommon.RelayInfo, response *dto.OpenAIResponsesResponse) (any, *dto.Usage, error) {
	response.Model = info.PublicResponseModelName()
	if responseID := helper.GetResponseID(c); responseID != "" {
		response.ID = responseID
	}

	usage := relayconvert.UsageFromResponsesUsage(response.Usage)
	if usage == nil || usage.TotalTokens == 0 {
		text := service.ExtractOutputTextFromResponses(response)
		usage = service.ResponseText2Usage(c, text, info.UpstreamModelName, info.GetEstimatePromptTokens())
		response.Usage = relayconvert.UsageFromChatUsage(usage)
	}

	result, err := service.ConvertResponse(c, info, info.RelayFormat, response)
	if err != nil {
		return nil, nil, err
	}
	if result.Usage != nil && result.Usage.TotalTokens != 0 {
		usage = result.Usage
	}
	return result.Value, usage, nil
}

func OaiResponsesToChatStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, hosttypes.NewOpenAIError(fmt.Errorf("invalid response"), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	responseId := helper.GetResponseID(c)
	createAt := time.Now().Unix()
	state, err := info.ConversionSession().StreamState(types.RelayFormatOpenAIResponses, info.RelayFormat, relayconvert.ResponseStreamOptions{
		ID:           responseId,
		Model:        info.PublicResponseModelName(),
		Created:      createAt,
		IncludeUsage: info.ShouldIncludeUsage || info.RelayFormat == types.RelayFormatClaude || info.RelayFormat == types.RelayFormatGemini,
	})
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	var streamErr *hosttypes.NewAPIError
	var clientStreamErr *types.NewAPIError
	terminalSeen := false
	terminalSucceeded := false
	semanticOutputSeen := false
	usageComplete := false
	// upstreamFailed records an error / response.failed / response.error event and
	// failedUsage the usage it reported, if any.
	upstreamFailed := false
	var failedUsage *dto.Usage
	sentClientOutput := false
	billing := service.NewResponsesUsageAccumulator(info)

	if info.RelayFormat == types.RelayFormatClaude && info.ClaudeConvertInfo == nil {
		info.ClaudeConvertInfo = &relaycommon.ClaudeConvertInfo{LastMessagesType: relaycommon.LastMessageTypeNone}
	}

	// writeFailed stops the stream after a failed client write. When the client
	// went away the upstream already produced output, so the request settles
	// normally instead of failing; any other write error stays a server error.
	writeFailed := func(err error) bool {
		if c.Request.Context().Err() != nil {
			info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, err)
			return false
		}
		streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
		info.StreamStatus.MarkWriteError(err)
		return false
	}

	sendStreamResult := func(result relayconvert.ResponseResult) bool {
		var writeErr error
		switch value := result.Value.(type) {
		case dto.ChatCompletionsStreamResponse:
			if len(value.Choices) == 0 && value.Usage == nil {
				return true
			}
			writeErr = helper.ObjectData(c, &value)
		case *dto.ChatCompletionsStreamResponse:
			if value == nil || (len(value.Choices) == 0 && value.Usage == nil) {
				return true
			}
			writeErr = helper.ObjectData(c, value)
		case dto.ClaudeResponse:
			protocolstate.ObserveClaudeStream(c, &value)
			writeErr = helper.ClaudeData(c, value)
		case *dto.ClaudeResponse:
			if value == nil {
				return true
			}
			protocolstate.ObserveClaudeStream(c, value)
			writeErr = helper.ClaudeData(c, *value)
		case dto.GeminiChatResponse:
			writeErr = helper.ObjectData(c, &value)
		case *dto.GeminiChatResponse:
			if value == nil {
				return true
			}
			writeErr = helper.ObjectData(c, value)
		default:
			streamErr = hosttypes.NewOpenAIError(fmt.Errorf("unsupported converted stream response type %T", result.Value), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
		if writeErr != nil {
			return writeFailed(writeErr)
		}
		switch value := result.Value.(type) {
		case dto.ChatCompletionsStreamResponse:
			for _, choice := range value.Choices {
				if choice.Delta.GetContentString() != "" || choice.Delta.GetReasoningContent() != "" || len(choice.Delta.ParseToolCalls()) > 0 {
					sentClientOutput = true
					break
				}
			}
		case *dto.ChatCompletionsStreamResponse:
			if value != nil {
				for _, choice := range value.Choices {
					if choice.Delta.GetContentString() != "" || choice.Delta.GetReasoningContent() != "" || len(choice.Delta.ParseToolCalls()) > 0 {
						sentClientOutput = true
						break
					}
				}
			}
		case dto.ClaudeResponse:
			sentClientOutput = sentClientOutput || value.Type == "content_block_delta" && value.Delta != nil && (value.Delta.GetText() != "" || value.Delta.Thinking != nil && *value.Delta.Thinking != "" || value.Delta.PartialJson != nil && *value.Delta.PartialJson != "")
			if value.Type == "content_block_start" && value.ContentBlock != nil && (value.ContentBlock.Type == "tool_use" || value.ContentBlock.Type == "server_tool_use" || value.ContentBlock.Type == "mcp_tool_use") {
				sentClientOutput = true
			}
		case *dto.ClaudeResponse:
			if value != nil {
				sentClientOutput = sentClientOutput || value.Type == "content_block_delta" && value.Delta != nil && (value.Delta.GetText() != "" || value.Delta.Thinking != nil && *value.Delta.Thinking != "" || value.Delta.PartialJson != nil && *value.Delta.PartialJson != "")
				if value.Type == "content_block_start" && value.ContentBlock != nil && (value.ContentBlock.Type == "tool_use" || value.ContentBlock.Type == "server_tool_use" || value.ContentBlock.Type == "mcp_tool_use") {
					sentClientOutput = true
				}
			}
		case dto.GeminiChatResponse:
			for _, candidate := range value.Candidates {
				sentClientOutput = sentClientOutput || len(candidate.Content.Parts) > 0
			}
		case *dto.GeminiChatResponse:
			if value != nil {
				for _, candidate := range value.Candidates {
					sentClientOutput = sentClientOutput || len(candidate.Content.Parts) > 0
				}
			}
		}
		return true
	}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if streamErr != nil {
			stopStream(sr, streamErr)
			return
		}

		streamResp, err := billing.Decode(data)
		if err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal responses stream event: %s", err.Error()))
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusBadGateway)
			sr.Stop(streamErr)
			return
		}
		if streamResp.Response != nil {
			if err := protocolstate.ValidateResponsesContinuation(c, streamResp.Response.PreviousResponseID); err != nil {
				streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusBadGateway)
				sr.Stop(streamErr)
				return
			}
			streamResp.Response.Model = info.PublicResponseModelName()
			if streamResp.Response.Usage != nil {
				usageComplete = true
				info.StreamStatus.MarkUsageComplete()
			}
			if len(streamResp.Response.Output) > 0 {
				semanticOutputSeen = true
				info.StreamStatus.MarkSemanticOutput()
			}
		}
		if _, err := protocolstate.ObserveResponsesStreamData(c, streamResp, []byte(data)); err != nil {
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
		if (streamResp.Type == "response.output_text.delta" && streamResp.Delta != "") ||
			(streamResp.Type == dto.ResponsesOutputTypeItemDone && streamResp.Item != nil) {
			semanticOutputSeen = true
			info.StreamStatus.MarkSemanticOutput()
		}
		if streamResp.IsFailure() {
			upstreamFailed = true
			if streamResp.Response != nil {
				failedUsage = streamResp.Response.Usage
			}
			clientStreamErr = responsesStreamAPIError(streamResp)
			streamErr = hosttypes.FromRelayKitError(clientStreamErr)
			service.MarkProtocolUnsupportedStreamError(streamErr)
			if hosttypes.IsProtocolUnsupportedMessage(streamErr.ForClient().Error()) {
				streamErr.MarkProtocolUnsupported()
			}
			if info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCancelled) {
				sr.Done()
				return
			}
			if info.RelayFormat == types.RelayFormatClaude && info.StreamStatus.Snapshot().ResponseAccepted && !c.Writer.Written() {
				claudeState := info.EnsureClaudeConvertInfo()
				messageID := claudeState.MessageID
				if messageID == "" {
					messageID = responseId
					if messageID == "" {
						messageID = common.GetUUID()
					}
					claudeState.MessageID = messageID
				}
				claudeState.MessageModel = info.PublicResponseModelName()
				if err := helper.ClaudeData(c, dto.ClaudeResponse{
					Type: "message_start",
					Message: &dto.ClaudeMediaMessage{
						Id: messageID, Type: "message", Role: "assistant", Model: info.PublicResponseModelName(),
						Content: []dto.ClaudeMediaMessage{}, Usage: &dto.ClaudeUsage{InputTokens: info.GetEstimatePromptTokens()},
					},
				}); err != nil {
					streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
					sr.Stop(streamErr)
					return
				}
				claudeState.MessageStarted = true
			}
			stopStream(sr, streamErr)
			return
		}
		switch streamResp.Type {
		case "response.completed", "response.done":
			terminalSeen = true
			if !usageComplete && !semanticOutputSeen {
				streamErr = hosttypes.NewOpenAIError(fmt.Errorf("Responses stream completed without usage or semantic output"), hosttypes.ErrorCodeEmptyResponse, http.StatusBadGateway)
				info.StreamStatus.MarkTerminalFailure(streamErr)
				sr.Stop(streamErr)
				return
			}
			terminalSucceeded = true
			info.StreamStatus.MarkTerminalSuccess()
		case "response.incomplete":
			terminalSeen = true
			if streamResp.Response != nil && streamResp.Response.IncompleteDetails != nil &&
				(streamResp.Response.IncompleteDetails.Reason == "max_output_tokens" || streamResp.Response.IncompleteDetails.Reason == "max_tokens") {
				terminalSucceeded = true
				info.StreamStatus.MarkTerminalSuccess()
			} else if semanticOutputSeen {
				terminalSucceeded = true
				info.StreamStatus.MarkTerminalSuccess()
			} else {
				streamErr = hosttypes.NewOpenAIError(fmt.Errorf("Responses stream ended with terminal event %s", streamResp.Type), hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
				info.StreamStatus.MarkTerminalFailure(streamErr)
				sr.Stop(streamErr)
				return
			}
		}

		results, err := service.ConvertStreamResponseChunk(c, info, state, streamResp)
		if err != nil {
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
		for _, result := range results {
			if !sendStreamResult(result) {
				stopStream(sr, streamErr)
				return
			}
		}
	})
	info.StreamStatus.RequireTerminal()

	usage := billing.Finish()
	if streamErr != nil && (info.RelayFormat == types.RelayFormatOpenAI || info.GetEstimatePromptTokens() > 0) && !semanticOutputSeen && !service.ValidUsage(usage) {
		usage = nil
	}
	if info.StreamStatus.IsClientGone() {
		return usage, nil
	}
	emptyFailure := !sentClientOutput && !info.Generation.HasOutput && !service.UsageHasOutputTokens(usage)
	if info.ChannelSetting.NoChargeEmptyFailure && emptyFailure {
		if streamErr != nil {
			info.StreamStatus.MarkTerminalFailure(streamErr)
		}
		if !terminalSeen || !terminalSucceeded {
			info.StreamStatus.MarkTerminalFailure(fmt.Errorf("Responses stream ended without a terminal response event"))
		}
		if info.RelayFormat == types.RelayFormatOpenAI {
			if err := helper.Done(c); err != nil {
				info.StreamStatus.MarkWriteError(err)
				return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			}
		}
		return usage, nil
	}
	if streamErr != nil {
		if !sentClientOutput {
			if info.RelayFormat == types.RelayFormatGemini {
				return nil, streamErr
			}
			if info.StreamStatus.Snapshot().ResponseAccepted && c.Writer.Written() && info.GetEstimatePromptTokens() > 0 {
				streamErr = hosttypes.NewError(streamErr, hosttypes.ErrorCodeBadResponse, hosttypes.ErrOptionWithSkipRetry())
				return nil, streamErr
			}
			if clientStreamErr != nil {
				clientErr := hosttypes.FromRelayKitError(clientStreamErr)
				if streamErr.HasProtocolUnsupportedEvidence() {
					clientErr.MarkProtocolUnsupported()
				}
				if streamErr.ProtocolUnsupportedChecked() {
					clientErr.MarkProtocolUnsupportedChecked()
				}
				if hosttypes.IsSkipRetryError(streamErr) {
					hosttypes.ErrOptionWithSkipRetry()(clientErr)
				}
				if !hosttypes.IsRecordErrorLog(streamErr) {
					hosttypes.ErrOptionWithNoRecordErrorLog()(clientErr)
				}
				return usage, clientErr.ForClient()
			}
			return usage, streamErr
		}
		if info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCancelled) {
			return usage, hosttypes.NewError(streamErr, hosttypes.ErrorCodeBadResponse, hosttypes.ErrOptionWithSkipRetry())
		}
		if state.UsageText() == "" {
			return usage, hosttypes.NewError(streamErr, hosttypes.ErrorCodeBadResponse, hosttypes.ErrOptionWithSkipRetry())
		}
		if !upstreamFailed {
			return usage, hosttypes.NewError(streamErr, hosttypes.ErrorCodeBadResponse, hosttypes.ErrOptionWithSkipRetry())
		}
		usage = relayconvert.UsageFromResponsesUsage(failedUsage)
		if usage == nil || usage.TotalTokens == 0 {
			usage = state.Usage()
		}
		if usage == nil || usage.TotalTokens == 0 {
			usage = service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		} else if usage.CompletionTokens == 0 || usage.PromptTokens == 0 {
			estimate := service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
			if usage.CompletionTokens == 0 {
				usage.CompletionTokens = estimate.CompletionTokens
			}
			if usage.PromptTokens == 0 {
				usage.PromptTokens = estimate.PromptTokens
			}
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
			if usage.BillingUsage != nil {
				usage.BillingUsage = dto.CloneBillingUsageWithEstimatedCompletion(usage.BillingUsage, usage.CompletionTokens)
			}
		}
		state.SetUsage(usage)
		logger.LogError(c, common.LogText("responses stream failed after output was delivered, billing the delivered output: %s", streamErr.Error()))
		clientErr := clientStreamErr
		if clientErr == nil {
			clientErr = types.WithOpenAIError(streamErr.ToOpenAIError(), streamErr.StatusCode)
		}
		clientErr = clientErr.ForClient()
		clientErr.SetMessage(common.MessageWithRequestId(clientErr.Error(), c.GetString(common.RequestIdKey)))
		helper.StreamErrorEvent(c, info.RelayFormat, clientErr)
		info.StreamStatus.MarkTerminalDelivered()
		return usage, nil
	}
	if err := streamStatusError(info); err != nil {
		return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
	}
	if !terminalSeen || !terminalSucceeded {
		terminalErr := fmt.Errorf("Responses stream ended without a terminal response event")
		info.StreamStatus.MarkTerminalFailure(terminalErr)
		return usage, hosttypes.NewOpenAIError(
			terminalErr,
			hosttypes.ErrorCodeBadResponse,
			http.StatusBadGateway,
		)
	}

	state.SetUsage(usage)

	if info.RelayFormat == types.RelayFormatClaude && info.ClaudeConvertInfo != nil {
		info.ClaudeConvertInfo.Usage = usage
	}
	finalResults, err := service.FinalizeStreamResponse(c, info, state)
	if err != nil {
		return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	for _, result := range finalResults {
		if !sendStreamResult(result) {
			return usage, streamErr
		}
	}
	if info.RelayFormat == types.RelayFormatOpenAI && info.ShouldIncludeUsage && usage != nil {
		if err := helper.ObjectData(c, helper.GenerateFinalUsageResponse(responseId, createAt, info.PublicResponseModelName(), *usage)); err != nil {
			info.StreamStatus.MarkWriteError(err)
			return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
	}

	if info.RelayFormat == types.RelayFormatOpenAI {
		if err := helper.Done(c); err != nil {
			info.StreamStatus.MarkWriteError(err)
			return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
	}
	info.StreamStatus.MarkTerminalDelivered()
	if info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) {
		protocolstate.MarkStreamCompleted(c)
	}
	return usage, nil
}
