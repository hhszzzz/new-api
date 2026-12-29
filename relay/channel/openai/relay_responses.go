package openai

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/protocolstate"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// Only a fully decoded response can establish a terminal status. A response
// may carry both a cancellation status and a typed upstream error.
func decodeResponsesResponse(info *relaycommon.RelayInfo, statusCode int, body []byte) (*dto.OpenAIResponsesResponse, *hosttypes.NewAPIError) {
	var response dto.OpenAIResponsesResponse
	if err := common.Unmarshal(body, &response); err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if upstream := response.GetOpenAIError(); upstream != nil && upstream.Type != "" {
		return &response, hosttypes.WithOpenAIError(*upstream, statusCode)
	}
	service.ObserveResponsesJSON(info, &response, body)
	return &response, nil
}

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	response, apiErr := decodeResponsesResponse(info, resp.StatusCode, responseBody)
	if apiErr != nil {
		return nil, apiErr
	}
	responseBody = rewriteSGLangResponsesCreatedAt(info, responseBody, "created_at", response.CreatedAt)
	if err := protocolstate.ValidateResponsesContinuation(c, response.PreviousResponseID); err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusBadGateway)
	}
	if protocolstate.PublicResponseID(c, "") != "" {
		responseBody, err = protocolstate.CaptureResponsesResponseData(c, response.ID, response, responseBody)
		if err != nil {
			return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
		}
	}
	if info.HasModelRouting() {
		response.Model = info.PublicResponseModelName()
		responseBody, err = relaycommon.RedactUserModelRouteJSON(responseBody, info)
		if err != nil {
			return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}
	if err := service.IOCopyBytesGracefully(c, resp, responseBody); err != nil {
		return info.Generation.Usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	return info.Generation.Usage, nil
}

func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, common.LogText("invalid response or response body"))
		return nil, hosttypes.NewError(fmt.Errorf("invalid response"), hosttypes.ErrorCodeBadResponse)
	}
	defer service.CloseResponseBodyGracefully(resp)
	accumulator := service.NewResponsesUsageAccumulator(info)
	var streamErr *hosttypes.NewAPIError
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		event, err := accumulator.Decode(data)
		if err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal stream response: %s", err.Error()))
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusBadGateway)
			sr.Stop(streamErr)
			return
		}
		if event.Response != nil {
			data = string(rewriteSGLangResponsesCreatedAt(info, []byte(data), "response.created_at", event.Response.CreatedAt))
			if err := protocolstate.ValidateResponsesContinuation(c, event.Response.PreviousResponseID); err != nil {
				streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusBadGateway)
				sr.Stop(streamErr)
				return
			}
		}
		if protocolstate.PublicResponseID(c, "") != "" {
			encoded, err := protocolstate.ObserveResponsesStreamData(c, event, []byte(data))
			if err != nil {
				streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
				sr.Stop(streamErr)
				return
			}
			data = string(encoded)
		} else {
			protocolstate.ObserveResponsesStream(c, event)
		}
		if info.HasModelRouting() {
			if event.Response != nil {
				event.Response.Model = info.PublicResponseModelName()
			}
			for _, privateName := range []string{info.RouteTargetModelName, info.UpstreamModelName} {
				privateName = strings.TrimSpace(privateName)
				if privateName == "" || privateName == info.PublicResponseModelName() || !strings.Contains(data, privateName) {
					continue
				}
				redacted, err := relaycommon.RedactUserModelRouteJSON([]byte(data), info)
				if err != nil {
					streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
					sr.Stop(streamErr)
					return
				}
				data = string(redacted)
				break
			}
		}
		if event.Type == "response.incomplete" {
			reason := ""
			if event.Response != nil && event.Response.IncompleteDetails != nil {
				reason = event.Response.IncompleteDetails.Reason
			}
			if reason != "max_output_tokens" && reason != "max_tokens" {
				if err := sendResponsesStreamData(c, *event, data); err != nil {
					streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
					info.StreamStatus.MarkWriteError(err)
					sr.Stop(streamErr)
					return
				}
				streamErr = hosttypes.NewOpenAIError(fmt.Errorf("Responses stream ended with terminal event %s", event.Type), hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
				info.StreamStatus.MarkTerminalFailure(streamErr)
				info.StreamStatus.MarkTerminalFrameDelivered()
				sr.Done()
				return
			}
		}
		if event.FailureType() != "" {
			if event.Type == "response.failed" || event.Type == "response.error" ||
				event.Type == "response.incomplete" || event.Type == "response.cancelled" || event.Type == "response.canceled" {
				var writeErr error
				preservePromptOnlyUsage := event.Type == "response.failed" && event.Response != nil && event.Response.Usage != nil &&
					event.Response.Usage.InputTokens > 0 && event.Response.Usage.OutputTokens == 0
				if event.Type == "response.failed" && !preservePromptOnlyUsage || event.Type == "response.error" {
					failure := hosttypes.FromRelayKitError(responsesStreamAPIError(event)).ForClient()
					openAIError := relaycommon.SanitizeUserModelRouteOpenAIError(failure.ToOpenAIError(), info)
					openAIError.Message = common.MaskSensitiveInfo(openAIError.Message, common.UpstreamAddresses(c)...)
					writeErr = helper.ResponsesErrorData(c, openAIError)
				} else {
					writeErr = sendResponsesStreamData(c, *event, data)
				}
				if writeErr != nil {
					streamErr = hosttypes.NewOpenAIError(writeErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
					info.StreamStatus.MarkWriteError(writeErr)
					sr.Stop(streamErr)
					return
				}
				streamErr = hosttypes.FromRelayKitError(responsesStreamAPIError(event))
				service.MarkProtocolUnsupportedStreamError(streamErr)
				info.StreamStatus.MarkTerminalFailure(streamErr)
				info.StreamStatus.MarkTerminalFrameDelivered()
				sr.Done()
				return
			}
			failure := hosttypes.FromRelayKitError(responsesStreamAPIError(event))
			if event.FailureType() == dto.ResponsesEventCancelled {
				streamErr = failure
			} else {
				message := common.MaskSensitiveInfo(failure.ForClient().Error(), common.UpstreamAddresses(c)...)
				streamErr = hosttypes.NewOpenAIError(fmt.Errorf("%s", message), hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
			}
			service.MarkProtocolUnsupportedStreamError(streamErr)
			sr.Stop(streamErr)
			return
		}
		if err := sendResponsesStreamData(c, *event, data); err != nil {
			streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			info.StreamStatus.MarkWriteError(err)
			sr.Stop(streamErr)
			return
		}
		if (event.Type == "response.completed" || event.Type == "response.done") &&
			event.Response != nil && info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) {
			info.StreamStatus.MarkTerminalDelivered()
			protocolstate.MarkStreamCompleted(c)
			sr.Done()
		}
	})
	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	info.StreamStatus.RequireTerminal()
	usage := accumulator.Finish()
	if streamErr != nil {
		return usage, streamErr
	}
	if err := streamStatusError(info); err != nil {
		return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
	}
	snapshot := info.StreamStatus.Snapshot()
	if snapshot.ExpectsTerminal && !snapshot.TerminalSeen && snapshot.Response == relaycommon.ResponseOutcomeUnknown {
		if info.ResponsesUsageInfo != nil {
			for _, tool := range info.ResponsesUsageInfo.BuiltInTools {
				if tool != nil && tool.CallCount > 0 {
					info.StreamStatus.MarkTerminalFailure(fmt.Errorf("Responses stream ended without a terminal response event"))
					return usage, nil
				}
			}
		}
		return usage, hosttypes.NewOpenAIError(fmt.Errorf("Responses stream ended without a terminal response event"), hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
	}
	if snapshot.Response == relaycommon.ResponseOutcomeCompleted && !snapshot.SemanticOutput && !snapshot.UsageComplete {
		return usage, hosttypes.NewOpenAIError(fmt.Errorf("empty response from Responses API"), hosttypes.ErrorCodeEmptyResponse, http.StatusBadGateway)
	}
	return usage, nil
}

func rewriteSGLangResponsesCreatedAt(info *relaycommon.RelayInfo, payload []byte, path string, createdAt dto.IntValue) []byte {
	if info.GetChannelType() != constant.ChannelTypeSGLang {
		return payload
	}
	if !ojson.GetBytes(payload, path).Exists() {
		return payload
	}
	patched, err := ojson.SetBytes(payload, path, int(createdAt))
	if err != nil {
		return payload
	}
	return patched
}
