package relay

import (
	"errors"
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel"
	claudechannel "github.com/QuantumNous/new-api/relay/channel/claude"
	geminichannel "github.com/QuantumNous/new-api/relay/channel/gemini"
	openai "github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/channelcompat"
	"github.com/QuantumNous/new-api/service/protocolstate"
	"github.com/gin-gonic/gin"
)

func selectedProtocolPlan(c *gin.Context) (channelcompat.ProtocolPlan, bool) {
	if c == nil {
		return channelcompat.ProtocolPlan{}, false
	}
	return common.GetContextKeyType[channelcompat.ProtocolPlan](c, constant.ContextKeyProtocolPlan)
}

func applyProtocolPlan(info *relaycommon.RelayInfo, plan channelcompat.ProtocolPlan) func() {
	if info == nil || plan.Status == channelcompat.StatusIncompatible {
		return func() {}
	}
	if plan.Operation != "" && plan.Operation != relayconvert.OperationGenerate && plan.CompactionMode != relayconvert.CompactionSummary {
		return func() {}
	}
	savedRelayMode := info.RelayMode
	savedRequestURLPath := info.RequestURLPath
	savedFinalFormat := info.FinalRequestRelayFormat
	switch plan.UpstreamProtocol {
	case channelcompat.ProtocolChat:
		info.FinalRequestRelayFormat = types.RelayFormatOpenAI
		info.RelayMode = relayconstant.RelayModeChatCompletions
		info.RequestURLPath = "/v1/chat/completions"
	case channelcompat.ProtocolMessages:
		info.FinalRequestRelayFormat = types.RelayFormatClaude
		info.RelayMode = relayconstant.RelayModeUnknown
		info.RequestURLPath = "/v1/messages"
	case channelcompat.ProtocolResponses:
		info.FinalRequestRelayFormat = types.RelayFormatOpenAIResponses
		info.RelayMode = relayconstant.RelayModeResponses
		info.RequestURLPath = "/v1/responses"
	case channelcompat.ProtocolGemini:
		info.FinalRequestRelayFormat = types.RelayFormatGemini
		if plan.CompactionMode == relayconvert.CompactionSummary {
			info.RelayMode = relayconstant.RelayModeGemini
		}
		modelName := strings.TrimSpace(plan.EffectiveUpstreamModel)
		if modelName == "" {
			modelName = strings.TrimSpace(info.UpstreamModelName)
		}
		if modelName == "" {
			modelName = "model"
		}
		action := "generateContent"
		if plan.Features.Stream {
			action = "streamGenerateContent?alt=sse"
		}
		info.RequestURLPath = "/v1beta/models/" + modelName + ":" + action
	}
	return func() {
		info.RelayMode = savedRelayMode
		info.RequestURLPath = savedRequestURLPath
		info.FinalRequestRelayFormat = savedFinalFormat
	}
}

func convertRequestForProtocolPlan(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, plan channelcompat.ProtocolPlan, request dto.Request) (any, error) {
	if request == nil {
		return nil, fmt.Errorf("protocol bridge request is nil")
	}
	converted := any(request)
	if plan.Status == channelcompat.StatusConvertible {
		result, err := service.ConvertRequestByID(c, info, plan.RequestConverter, request)
		if err != nil {
			return nil, hosttypes.NewErrorWithStatusCode(
				err,
				hosttypes.ErrorCodeConvertRequestFailed,
				http.StatusBadRequest,
				hosttypes.ErrOptionWithSkipRetry(),
			)
		}
		converted = result.Value
	}

	switch plan.UpstreamProtocol {
	case channelcompat.ProtocolChat:
		chatRequest, ok := converted.(*dto.GeneralOpenAIRequest)
		if !ok {
			return nil, fmt.Errorf("expected OpenAI chat request for protocol plan, got %T", converted)
		}
		if plan.Status == channelcompat.StatusConvertible && plan.RequestProtocol == channelcompat.ProtocolMessages {
			for messageIndex := range chatRequest.Messages {
				if chatRequest.Messages[messageIndex].IsStringContent() {
					continue
				}
				content := chatRequest.Messages[messageIndex].ParseContent()
				changed := false
				for contentIndex := range content {
					if len(content[contentIndex].CacheControl) == 0 {
						continue
					}
					content[contentIndex].CacheControl = nil
					changed = true
				}
				if changed {
					chatRequest.Messages[messageIndex].SetMediaContent(content)
				}
			}
		}
		if plan.Status == channelcompat.StatusConvertible && plan.RequestProtocol == channelcompat.ProtocolResponses &&
			!dto.GetOpenAIChatCapabilities(info.UpstreamModelName, info.ReasoningEffort).UseDeveloperRole {
			for messageIndex := range chatRequest.Messages {
				if chatRequest.Messages[messageIndex].Role == "developer" {
					chatRequest.Messages[messageIndex].Role = "system"
				}
			}
		}
		return adaptor.ConvertOpenAIRequest(c, info, chatRequest)
	case channelcompat.ProtocolMessages:
		messagesRequest, ok := converted.(*dto.ClaudeRequest)
		if !ok {
			return nil, fmt.Errorf("expected Anthropic Messages request for protocol plan, got %T", converted)
		}
		return adaptor.ConvertClaudeRequest(c, info, messagesRequest)
	case channelcompat.ProtocolResponses:
		responsesRequest, ok := converted.(*dto.OpenAIResponsesRequest)
		if !ok {
			return nil, fmt.Errorf("expected OpenAI Responses request for protocol plan, got %T", converted)
		}
		if plan.RequestProtocol == channelcompat.ProtocolMessages {
			protocolstate.ApplyMessagesContinuation(c, responsesRequest)
		}
		return adaptor.ConvertOpenAIResponsesRequest(c, info, *responsesRequest)
	case channelcompat.ProtocolGemini:
		geminiRequest, ok := converted.(*dto.GeminiChatRequest)
		if !ok {
			return nil, fmt.Errorf("expected Gemini generateContent request for protocol plan, got %T", converted)
		}
		return adaptor.ConvertGeminiRequest(c, info, geminiRequest)
	default:
		return nil, fmt.Errorf("unsupported upstream protocol %q", plan.UpstreamProtocol)
	}
}

func protocolPlanRequiresConversion(plan channelcompat.ProtocolPlan) bool {
	return plan.Status == channelcompat.StatusConvertible && plan.RequestProtocol != plan.UpstreamProtocol
}

func protocolPlanRequiresStructuredRequest(info *relaycommon.RelayInfo, plan channelcompat.ProtocolPlan) bool {
	return info != nil &&
		plan.UpstreamProtocol == channelcompat.ProtocolResponses &&
		info.ApiType == constant.APITypeXai
}

// conversionLossPolicyForPlan maps the conversion tier the channel committed to
// onto the request-phase tool-loss policy. A channel that opted into lossy
// conversion also accepts dropping execution tuning (for example a Claude
// web_search max_uses cap the upstream cannot carry), while losses that change
// what a tool may reach stay fatal.
func conversionLossPolicyForPlan(plan channelcompat.ProtocolPlan) types.ConversionLossPolicy {
	switch plan.Conversion {
	case hostdto.ProtocolConversionLossless:
		return types.ConversionLossPolicyStrict
	case hostdto.ProtocolConversionLossy:
		return types.ConversionLossPolicyLossy
	default:
		return types.ConversionLossPolicySafe
	}
}

func protocolPlanUses(c *gin.Context, requestProtocol, upstreamProtocol channelcompat.Protocol) bool {
	plan, ok := selectedProtocolPlan(c)
	return ok && plan.RequestProtocol == requestProtocol && plan.UpstreamProtocol == upstreamProtocol
}

func protocolFormatForPlan(plan channelcompat.ProtocolPlan) types.RelayFormat {
	switch plan.UpstreamProtocol {
	case channelcompat.ProtocolChat:
		return types.RelayFormatOpenAI
	case channelcompat.ProtocolMessages:
		return types.RelayFormatClaude
	case channelcompat.ProtocolResponses:
		return types.RelayFormatOpenAIResponses
	case channelcompat.ProtocolGemini:
		return types.RelayFormatGemini
	default:
		return ""
	}
}

// handleBufferedStreamResponse converts an upstream SSE stream into a buffered
// JSON response for a non-streaming client. When it reports handled=true the
// upstream body has been consumed, so the caller must not fall through to
// adaptor.DoResponse; a handled response without usage is a hard error because
// billing would otherwise be skipped silently.
func handleBufferedStreamResponse(c *gin.Context, info *relaycommon.RelayInfo, httpResp *http.Response, upstreamFormat types.RelayFormat, statusCodeMappingStr string) (*dto.Usage, bool, *hosttypes.NewAPIError) {
	if !service.ResponseBodyIsEventStream(httpResp) {
		// Some compatible gateways label a buffered JSON completion as
		// text/event-stream but send no SSE frames. Restore the JSON media type
		// and let the caller fall through to the normal non-stream handler.
		if httpResp.Header != nil {
			httpResp.Header.Set("Content-Type", "application/json")
		}
		return nil, false, nil
	}

	var usage *dto.Usage
	var apiError *hosttypes.NewAPIError
	switch upstreamFormat {
	case types.RelayFormatOpenAI:
		usage, apiError = openai.OaiChatBufferedStreamHandler(c, info, httpResp)
	case types.RelayFormatOpenAIResponses:
		usage, apiError = openai.OaiResponsesToChatBufferedStreamHandler(c, info, httpResp)
	case types.RelayFormatClaude:
		usage, apiError = claudechannel.ClaudeBufferedStreamHandler(c, info, httpResp)
	case types.RelayFormatGemini:
		usage, apiError = geminichannel.GeminiBufferedStreamHandler(c, info, httpResp)
	default:
		return nil, false, nil
	}
	if apiError != nil {
		service.ResetStatusCode(apiError, statusCodeMappingStr)
		return nil, true, apiError
	}
	if usage == nil {
		return nil, true, hosttypes.NewOpenAIError(errors.New("buffered stream handler returned no usage"), hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	return usage, true, nil
}
