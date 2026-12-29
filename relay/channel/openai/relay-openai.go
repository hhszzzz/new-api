package openai

import (
	"cmp"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/openrouter"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/protocolstate"
	"github.com/QuantumNous/new-api/tokenkit"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

func sendStreamData(c *gin.Context, info *relaycommon.RelayInfo, data string) error {
	if data == "" {
		return nil
	}

	if info != nil && info.HasUserModelRoute() {
		redacted, err := relaycommon.RedactUserModelRouteJSON([]byte(data), info)
		if err != nil {
			return err
		}
		data = string(redacted)
	}
	return helper.StringData(c, data)
}

// normalizeEmptyChatTextDelta turns an empty text-part array into the string
// form expected by the Chat stream DTO. Empty text carries no output, and
// dropping only those empty parts keeps the stream parseable without changing
// any client-visible content.
func normalizeEmptyChatTextDelta(data string) string {
	content := ojson.GetBytesNoCopy([]byte(data), "choices.0.delta.content")
	if !content.IsArray() {
		return data
	}
	for _, part := range content.Array() {
		if part.Get("type").String() != "text" || part.Get("text").String() != "" {
			return data
		}
	}
	patched, err := ojson.SetBytes([]byte(data), "choices.0.delta.content", "")
	if err != nil {
		return data
	}
	return string(patched)
}

func OaiStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, "invalid response or response body")
		return nil, hosttypes.NewOpenAIError(fmt.Errorf("invalid response"), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	model := info.PublicResponseModelName()
	var responseId string
	var createAt int64 = 0
	var systemFingerprint string
	var containStreamUsage bool
	var responseTextBuilder strings.Builder
	var toolCount int
	var usage = &dto.Usage{}
	var lastStreamData string
	var secondLastStreamData string // 保留倒数第二个stream data；部分兼容网关把完整usage放在倒数第二个事件
	seenStreamToolCalls := make(map[string]struct{})
	var streamFunctionCallNames []string
	var streamErr *hosttypes.NewAPIError
	var claudeFrameError error
	streamErrorFromUpstream := false
	upstreamCompleted := false
	// Some OpenAI-compatible relays reuse one tool-call index for parallel
	// calls to the same function. Repair the indexes before the chunk reaches
	// any downstream converter (Messages, Responses or native passthrough).
	toolIndexNormalizer := &toolCallIndexNormalizer{}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if streamErr != nil && streamErrorFromUpstream && info.ChannelSetting.NoChargeEmptyFailure {
			// Keep reading usage frames that providers occasionally send after an
			// inline error. The output channel is already failed, so these frames
			// are observed for settlement and never forwarded as successful output.
			var trailing struct {
				Usage *dto.Usage `json:"usage"`
			}
			if common.UnmarshalJsonStr(data, &trailing) == nil && trailing.Usage != nil {
				service.ObserveChatUsage(info, trailing.Usage, ojson.Get(data, "usage"))
			}
			return
		}
		if data != "" {
			data = normalizeEmptyChatTextDelta(data)
			data = toolIndexNormalizer.rewriteStreamChunk(data)
		}
		if lastStreamData != "" && claudeFrameError == nil {
			if err := HandleStreamFormat(c, info, lastStreamData); err != nil {
				if info.RelayFormat == types.RelayFormatClaude && info.RelayMode == 0 {
					claudeFrameError = err
				} else {
					streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
					info.StreamStatus.MarkTerminalFailure(streamErr)
					sr.Stop(streamErr)
					return
				}
			}
		}
		if len(data) > 0 {
			var errorResponse dto.OpenAITextResponse
			if err := common.UnmarshalJsonStr(data, &errorResponse); err == nil {
				if openAIError := errorResponse.GetOpenAIError(); openAIError != nil && openAIError.Type != "" {
					streamErrorFromUpstream = true
					streamErr = hosttypes.WithOpenAIError(*openAIError, http.StatusInternalServerError)
					info.StreamStatus.MarkTerminalFailure(streamErr)
					service.MarkProtocolUnsupportedStreamError(streamErr)
					if !info.ChannelSetting.NoChargeEmptyFailure {
						sr.Stop(streamErr)
					}
					return
				}
			}

			// 对音频模型，保存倒数第二个stream data
			if lastStreamData != "" {
				secondLastStreamData = lastStreamData
			}

			lastStreamData = data
			if info.RelayMode == relayconstant.RelayModeChatCompletions {
				var streamResponse dto.ChatCompletionsStreamResponse
				if common.UnmarshalJsonStr(data, &streamResponse) == nil && streamResponse.IsFinished() {
					failedFinishReason := slices.ContainsFunc(streamResponse.Choices, func(choice dto.ChatCompletionsStreamResponseChoice) bool {
						return choice.FinishReason != nil && *choice.FinishReason == "error"
					})
					if !failedFinishReason {
						upstreamCompleted = true
						info.StreamStatus.MarkTerminalSuccess()
					}
				}
				if service.ValidUsage(streamResponse.Usage) {
					info.StreamStatus.MarkUsageComplete()
				}
				for _, choice := range streamResponse.Choices {
					if choice.Delta.GetContentString() != "" || choice.Delta.GetReasoningContent() != "" || len(choice.Delta.ParseToolCalls()) > 0 {
						info.StreamStatus.MarkSemanticOutput()
						break
					}
				}
				ObserveChatStreamOutcome(info, data)
			}
			observeStreamChoices(info, data, seenStreamToolCalls, &streamFunctionCallNames)
			if err := processTokenData(info, data, &responseTextBuilder, &toolCount); err != nil {
				logger.LogError(c, "error processing stream token data: "+err.Error())
				if info.RelayFormat == types.RelayFormatClaude && info.RelayMode == relayconstant.RelayModeChatCompletions {
					_ = HandleStreamFormat(c, info, data)
				}
				streamErr = hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
				info.StreamStatus.MarkTerminalFailure(streamErr)
				sr.Stop(streamErr)
				return
			}
		}
	}, helper.WithFirstResponsePredicate(hasOpenAIStreamOutput))
	if streamErr != nil {
		if streamErrorFromUpstream && info.RelayFormat == types.RelayFormatClaude && info.StreamStatus != nil && info.StreamStatus.ResponseFailed() {
			if !c.Writer.Written() {
				return info.Generation.Usage, streamErr
			}
			clientErr := streamErr.ForClient()
			helper.StreamErrorData(c, info.RelayFormat, types.NewOpenAIError(
				fmt.Errorf("%s", clientErr.Error()),
				types.ErrorCodeBadResponse,
				clientErr.StatusCode,
			))
			info.StreamStatus.MarkTerminalFrameDelivered()
			usage := info.Generation.Usage
			if usage == nil && info.Generation.HasOutput {
				usage = service.ResponseText2Usage(c, responseTextBuilder.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
			}
			return usage, nil
		}
		return info.Generation.Usage, streamErr
	}
	if err := streamStatusError(info); err != nil && claudeFrameError == nil {
		snapshot := info.StreamStatus.Snapshot()
		hasDeliveredOutput := snapshot.SemanticOutput || info.Generation.Usage != nil &&
			(info.Generation.Usage.CompletionTokens > 0 || info.Generation.Usage.OutputTokens > 0)
		emptyFailure := info.ChannelSetting.NoChargeEmptyFailure && !hasDeliveredOutput
		if !emptyFailure {
			// The final data frame is held so the handler can inspect terminal
			// usage and finish metadata. If the upstream ends abnormally, deliver
			// that already-received frame before reporting the read failure.
			if lastStreamData != "" {
				if writeErr := HandleStreamFormat(c, info, lastStreamData); writeErr != nil {
					return usage, hosttypes.NewOpenAIError(writeErr, hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
				}
			}
			return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
		}
	}
	if info.ReplyPluginStopped {
		return service.ResponseText2Usage(c, info.ReplyPluginReleasedText, info.UpstreamModelName, info.GetEstimatePromptTokens()), nil
	}
	if info.RelayMode == relayconstant.RelayModeChatCompletions && !upstreamCompleted {
		snapshot := info.StreamStatus.Snapshot()
		if info.RelayFormat == types.RelayFormatOpenAI && snapshot.TerminalState != relaycommon.StreamTerminalFailure &&
			snapshot.UsageComplete && info.Generation.HasOutput {
			upstreamCompleted = true
			info.StreamStatus.MarkTerminalSuccess()
		} else {
			missingTerminalErr := fmt.Errorf("Chat Completions stream ended without a terminal finish_reason")
			info.StreamStatus.MarkTerminalFailure(missingTerminalErr)
			hasDeliveredOutput := snapshot.SemanticOutput || info.Generation.Usage != nil &&
				(info.Generation.Usage.CompletionTokens > 0 || info.Generation.Usage.OutputTokens > 0)
			if !info.ChannelSetting.NoChargeEmptyFailure || hasDeliveredOutput {
				return nil, hosttypes.NewOpenAIError(
					missingTerminalErr,
					hosttypes.ErrorCodeBadResponse,
					http.StatusBadGateway,
				)
			}
		}
	}

	info.StreamStatus.RequireTerminal()

	// 处理最后的响应
	shouldSendLastResp := true
	if err := handleLastResponse(lastStreamData, &responseId, &createAt, &systemFingerprint, &model, &usage,
		&containStreamUsage, info, &shouldSendLastResp); err != nil {
		logger.LogError(c, fmt.Sprintf("error handling last response: %s, lastStreamData: [%s]", err.Error(), lastStreamData))
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	// 部分兼容网关把完整的累计usage附在倒数第二个事件上，随后发送一个空的最后事件。
	// 仅当最后一个事件没有有效usage时，回退到倒数第二个事件的完整快照。
	usageFrame := lastStreamData
	if !containStreamUsage && secondLastStreamData != "" {
		var streamResp struct {
			Usage *dto.Usage `json:"usage"`
		}
		err := common.Unmarshal([]byte(secondLastStreamData), &streamResp)
		if err == nil && streamResp.Usage != nil &&
			streamResp.Usage.PromptTokens > 0 &&
			(streamResp.Usage.CompletionTokens > 0 || streamResp.Usage.TotalTokens > 0) {
			usage = dto.MergeUsageNonZero(usage, streamResp.Usage)
			containStreamUsage = true
			usageFrame = secondLastStreamData

			if common.DebugEnabled {
				logger.LogDebug(c, "usage extracted from second last SSE: PromptTokens=%d, CompletionTokens=%d, TotalTokens=%d, InputTokens=%d, OutputTokens=%d",
					usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens,
					usage.InputTokens, usage.OutputTokens)
			}
		}
	}

	if info.RelayFormat == types.RelayFormatOpenAI {
		if shouldSendLastResp {
			if err := sendStreamData(c, info, lastStreamData); err != nil {
				info.StreamStatus.MarkWriteError(err)
				return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			}
		}
	}

	if !containStreamUsage {
		usage = service.ResponseText2Usage(c, responseTextBuilder.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		usage.CompletionTokens += toolCount * 7
	} else {
		service.EstimateForwardedOutput(info, info.Generation.Usage, responseTextBuilder.String)
	}

	applyUsagePostProcessing(info, usage, common.StringToByteSlice(usageFrame))

	for _, name := range streamFunctionCallNames {
		info.CountBillableToolCall(dto.BuildInCallFunctionCall, name)
	}
	if claudeFrameError != nil {
		info.StreamStatus.MarkTerminalFailure(claudeFrameError)
		return usage, nil
	}

	if err := HandleFinalResponse(c, info, lastStreamData, responseId, createAt, model, systemFingerprint, usage, containStreamUsage); err != nil {
		info.StreamStatus.MarkWriteError(err)
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	info.StreamStatus.MarkTerminalDelivered()
	if info.RelayFormat == types.RelayFormatClaude {
		protocolstate.MarkStreamCompleted(c)
	}

	return usage, nil
}

// scanChatStream 在任何转换、缓冲或补尾帧之前采集 Chat 上游的原始用量、
// 工具调用和终态。首字时间属于整个请求，不能用于判断本次尝试是否有输出。
func scanChatStream(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, handle func(string, *helper.StreamResult)) {
	seen := make(map[string]struct{})
	var names []string
	var convertedText strings.Builder
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		frame := observeStreamChoices(info, data, seen, &names)
		// 转 Claude 和 Gemini 时，客户端的 RelayMode 不会走 Chat 的文本估算。
		// 复用已解码的上游帧，避免改变给客户端补发的 usage。
		if frame != nil && (info.RelayFormat == types.RelayFormatClaude || info.RelayFormat == types.RelayFormatGemini) {
			for _, choice := range frame.Choices {
				convertedText.WriteString(ojson.ParseBytes(choice.Delta.Content).Str)
				convertedText.WriteString(cmp.Or(ojson.ParseBytes(choice.Delta.ReasoningContent).Str, ojson.ParseBytes(choice.Delta.Reasoning).Str))
			}
		}
		for _, name := range names {
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, name)
		}
		names = names[:0]
		handle(data, sr)
	}, helper.WithFirstResponsePredicate(hasOpenAIStreamOutput))
	if convertedText.Len() > 0 {
		service.EstimateForwardedOutput(info, info.Generation.Usage, convertedText.String)
	}
	info.StreamStatus.RequireTerminal()
}

func observeChatFinishReason(info *relaycommon.RelayInfo, reason *string) {
	if reason == nil || *reason == "" {
		return
	}
	if *reason == "error" {
		info.StreamStatus.MarkFailed("", "", 0)
		return
	}
	if *reason == constant.FinishReasonContentFilter {
		info.PerformanceBusinessRejection = true
	}
	info.StreamStatus.MarkCompleted()
}

// ObserveChatStreamOutcome reads the original Chat frame before a provider
// rewrites it. Adaptors with their own token accounting can ignore the frame.
func ObserveChatStreamOutcome(info *relaycommon.RelayInfo, data string) *chatStreamFrame {
	var frame chatStreamFrame
	if err := common.UnmarshalJsonStr(data, &frame); err != nil {
		return nil
	}
	for _, choice := range frame.Choices {
		info.Generation.HasOutput = info.Generation.HasOutput || hasNonEmptyJSONValue(choice.Text) || choice.Delta.hasOutput()
		observeChatFinishReason(info, choice.FinishReason)
	}
	if upstream := dto.GetOpenAIError(frame.Error); upstream != nil && upstream.Message != "" {
		info.StreamStatus.MarkFailed("", upstream.Type, 0)
	}
	info.Generation.HasOutput = info.Generation.HasOutput || service.UsageHasOutputTokens(frame.Usage)
	return &frame
}

// observeStreamChoices keeps even partial usage frames. The final chunk may
// contain only a finish reason, or omit counts reported earlier.
func observeStreamChoices(info *relaycommon.RelayInfo, data string, seen map[string]struct{}, names *[]string) *chatStreamFrame {
	streamResponse := ObserveChatStreamOutcome(info, data)
	if streamResponse == nil {
		return nil
	}
	if u := streamResponse.Usage; u != nil {
		service.ObserveChatUsage(info, u, ojson.Get(data, "usage"))
	}
	for _, choice := range streamResponse.Choices {
		var calls []dto.ToolCallResponse
		if len(choice.Delta.ToolCalls) == 0 || common.Unmarshal(choice.Delta.ToolCalls, &calls) != nil {
			continue
		}
		for i, tc := range calls {
			name := strings.TrimSpace(tc.Function.Name)
			if name == "" {
				continue
			}
			toolIdx := i
			if tc.Index != nil {
				toolIdx = *tc.Index
			}
			fallbackKey := fmt.Sprintf("index\x00%d\x00%d\x00%s", choice.Index, toolIdx, name)
			activeKey := fmt.Sprintf("active\x00%d\x00%d\x00%s", choice.Index, toolIdx, name)
			callID := strings.TrimSpace(tc.ID)
			if callID != "" {
				idKey := fmt.Sprintf("id\x00%d\x00%s", choice.Index, callID)
				if _, ok := seen[idKey]; ok {
					continue
				}
				seen[idKey] = struct{}{}
				seen[activeKey] = struct{}{}
				if _, delayedID := seen[fallbackKey]; delayedID {
					delete(seen, fallbackKey)
					continue
				}
			} else {
				if _, ok := seen[fallbackKey]; ok {
					continue
				}
				if _, ok := seen[activeKey]; ok {
					continue
				}
				seen[fallbackKey] = struct{}{}
				seen[activeKey] = struct{}{}
			}
			*names = append(*names, name)
		}
	}
	return streamResponse
}

func decodeChatResponse(c *gin.Context, info *relaycommon.RelayInfo, status int, responseBody []byte, response *dto.OpenAITextResponse) *types.NewAPIError {
	err := common.Unmarshal(responseBody, response)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	if oaiError := response.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return types.WithOpenAIError(*oaiError, status)
	}

	info.ObserveResponseModel(response.Model)
	// Preserve usage before prompt estimation or protocol conversion can replace it.
	service.ObserveChatUsage(info, &response.Usage, ojson.GetBytes(responseBody, "usage"))
	service.EstimateForwardedOutput(info, info.Generation.Usage, func() string {
		var text strings.Builder
		for i := range response.Choices {
			message := &response.Choices[i].Message
			text.WriteString(message.StringContent())
			text.WriteString(message.GetReasoningContent())
		}
		return text.String()
	})
	ObserveChatOutcome(c, info, responseBody, response.Choices, &response.Usage)
	for _, choice := range response.Choices {
		for _, tc := range choice.Message.ParseToolCalls() {
			info.CountBillableToolCallOnce(dto.BuildInCallFunctionCall, tc.Function.Name, tc.ID)
		}
	}
	info.ApplyVendorToolUsage(responseBody)
	return nil
}

// ObserveChatOutcome records output and completion before provider-specific
// usage normalization. It never writes a response or decides whether to retry.
func ObserveChatOutcome(c *gin.Context, info *relaycommon.RelayInfo, responseBody []byte, choices []dto.OpenAITextResponseChoice, usage *dto.Usage) {
	info.Generation.JSONUnfinished = true
	info.Generation.HasOutput = service.UsageHasOutputTokens(usage)
	for _, choice := range choices {
		if text, _ := choice.Message.Content.(string); text != "" || choice.Message.GetReasoningContent() != "" {
			info.Generation.HasOutput = true
		}
		if choice.FinishReason != "" && choice.FinishReason != "error" {
			info.Generation.JSONUnfinished = false
		}
		if choice.FinishReason == constant.FinishReasonContentFilter {
			info.PerformanceBusinessRejection = true
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "openai_finish_reason=content_filter")
		}
	}
	if !info.Generation.HasOutput && len(choices) > 0 {
		info.Generation.HasOutput = chatHasOutput(responseBody)
	}
}

func OpenaiHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	var simpleResponse dto.OpenAITextResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	logger.LogDebug(c, "upstream response body: %s", responseBody)
	// Unmarshal to simpleResponse
	if info.ChannelType == constant.ChannelTypeOpenRouter && info.ChannelOtherSettings.IsOpenRouterEnterprise() {
		// 尝试解析为 openrouter enterprise
		var enterpriseResponse openrouter.OpenRouterEnterpriseResponse
		err = common.Unmarshal(responseBody, &enterpriseResponse)
		if err != nil {
			return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		if enterpriseResponse.Success {
			responseBody = enterpriseResponse.Data
		} else {
			logger.LogError(c, fmt.Sprintf("openrouter enterprise response success=false, data: %s", enterpriseResponse.Data))
			return nil, hosttypes.NewOpenAIError(fmt.Errorf("openrouter response success=false"), hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}

	if apiErr := decodeChatResponse(c, info, resp.StatusCode, responseBody, &simpleResponse); apiErr != nil {
		return nil, hosttypes.FromRelayKitError(apiErr)
	}
	if info.HasUserModelRoute() || info.RelayFormat == types.RelayFormatClaude {
		simpleResponse.Model = info.PublicResponseModelName()
	}
	forceFormat := info.ChannelSetting.ForceFormat

	usageModified := false
	if simpleResponse.Usage.PromptTokens == 0 {
		completionTokens := simpleResponse.Usage.CompletionTokens
		if completionTokens == 0 {
			for _, choice := range simpleResponse.Choices {
				ctkm := tokenkit.Count(info.UpstreamModelName, choice.Message.StringContent()+choice.Message.GetReasoningContent())
				completionTokens += ctkm
			}
		}
		fallbackUsage := &dto.Usage{
			PromptTokens:     info.GetEstimatePromptTokens(),
			CompletionTokens: completionTokens,
			TotalTokens:      info.GetEstimatePromptTokens() + completionTokens,
		}
		simpleResponse.Usage = *fallbackUsage
		usageModified = true
	}

	applyUsagePostProcessing(info, &simpleResponse.Usage, responseBody)

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		if usageModified {
			usageJSON, err := common.Marshal(simpleResponse.Usage)
			if err != nil {
				return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
			responseBody, err = ojson.SetRawBytes(responseBody, "usage", usageJSON)
			if err != nil {
				return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
		}
		if info.HasUserModelRoute() {
			modelJSON, marshalErr := common.Marshal(info.PublicResponseModelName())
			if marshalErr != nil {
				return nil, hosttypes.NewOpenAIError(marshalErr, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
			responseBody, err = ojson.SetRawBytes(responseBody, "model", modelJSON)
			if err != nil {
				return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
		}
		if forceFormat {
			responseBody, err = common.Marshal(simpleResponse)
			if err != nil {
				return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
		}
	case types.RelayFormatClaude:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatClaude, &simpleResponse)
		if err != nil {
			return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
		}
		claudeRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
		}
		responseBody = claudeRespStr
	case types.RelayFormatGemini:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatGemini, &simpleResponse)
		if err != nil {
			return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
		}
		geminiRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
		}
		responseBody = geminiRespStr
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)

	return &simpleResponse.Usage, nil
}
