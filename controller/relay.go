package controller

import (
	"errors"
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	relaydto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/protocolstate"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *hosttypes.NewAPIError {
	var err *hosttypes.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	case relayconstant.RelayModeAlphaSearch:
		err = relay.AlphaSearchHelper(c, info)
	case relayconstant.RelayModeToolsSearch, relayconstant.RelayModeToolsFetch:
		err = relay.DeepSeekToolsHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *hosttypes.NewAPIError {
	if info.IsNativeGeminiEmbedding() {
		return relay.GeminiEmbeddingHandler(c, info)
	}
	return relay.GeminiHelper(c, info)
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {

	requestId := c.GetString(common.RequestIdKey)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError *hosttypes.NewAPIError
		relayInfo   *relaycommon.RelayInfo
		ws          *websocket.Conn
		err         error
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, hosttypes.NewError(err, hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		defer ws.Close()
	}

	var ingressRecord []relaycommon.RequestPluginRecord
	// Registered first so that it runs last: the request plugins' report
	// hooks receive the request once the client has the whole response and
	// the request has settled.
	defer func() {
		requestplugin.Report(c, relayFormat, relayInfo, ingressRecord, newAPIError)
	}()

	defer func() {
		if newAPIError != nil {
			service.RecordRequestPolicyTermination(c, newAPIError)
			if newAPIError.GetErrorCode() == hosttypes.ErrorCodeClientDisconnected {
				logger.LogInfo(c, "relay client disconnected before stream completion")
				return
			}
			logger.LogError(c, common.LogText("relay error: %s", common.LocalLogPreview(newAPIError.Error())))
			clientErr := newAPIError.ForClient()
			privacyInfo := relayInfo
			if privacyInfo == nil {
				if routeTarget := common.GetContextKeyString(c, constant.ContextKeyUserModelRouteTarget); routeTarget != "" {
					privacyInfo = &relaycommon.RelayInfo{
						UserModelRouteId:     common.GetContextKeyInt(c, constant.ContextKeyUserModelRouteId),
						OriginModelName:      common.GetContextKeyString(c, constant.ContextKeyOriginalModel),
						RouteTargetModelName: routeTarget,
						ChannelMeta:          &relaycommon.ChannelMeta{UpstreamModelName: routeTarget},
					}
				}
			}
			publicMessage := clientErr.Error()
			publicMessage = relaycommon.RedactUserModelRouteText(publicMessage, privacyInfo)
			clientErr.SetMessage(common.MessageWithRequestId(publicMessage, requestId))
			if privacyInfo != nil && privacyInfo.IsStream && !c.Writer.Written() && service.RelayErrorSource(clientErr) == "local" {
				common.SetContextKey(c, constant.ContextKeyStreamErrorBeforeOutput, true)
			}
			writeRelayErrorResponse(c, relayFormat, clientErr, privacyInfo, ws)
		}
	}()

	// Ingress takes the request plugin plan and may patch the stored body
	// before it is parsed. A Realtime session runs its instances on its
	// events instead.
	var ingressSteps []relaycommon.RequestPluginStep
	requestChanged := false
	if relayFormat == types.RelayFormatOpenAIRealtime {
		requestplugin.StartRealtime(c)
	} else if requestChanged, ingressSteps, ingressRecord, newAPIError = requestplugin.IngressWithChange(c, relayFormat); newAPIError != nil {
		// The request reached no channel; its error log shows what the
		// plugins did.
		ingress := &relaycommon.RelayInfo{}
		ingress.SetRequestPluginIngress(ingressSteps, ingressRecord)
		service.RecordRelayErrorLog(c, 0, newAPIError, ingress)
		return
	}

	request, requestCached := common.GetContextKeyType[relaydto.Request](c, constant.ContextKeyValidatedRelayRequest)
	if !requestCached || requestChanged {
		request, err = helper.GetAndValidateRequest(c, relayFormat)
	}
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = hosttypes.NewErrorWithStatusCode(errors.New(i18n.T(c, i18n.MsgRelayRequestBodyTooLarge)), hosttypes.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, hosttypes.ErrOptionWithSkipRetry())
		} else {
			newAPIError = hosttypes.NewError(err, hosttypes.ErrorCodeInvalidRequest, hosttypes.ErrOptionWithStatusCode(http.StatusBadRequest), hosttypes.ErrOptionWithSkipRetry())
		}
		return
	}
	sessionID := distributionRiskSessionID(c, request)
	c.Request.Header.Del("X-Session-ID")

	relayInfo, err = relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = hosttypes.NewError(err, hosttypes.ErrorCodeGenRelayInfoFailed)
		return
	}
	relayInfo.SetRequestPluginIngress(ingressSteps, ingressRecord)
	if requestChanged {
		if auditErr := middleware.ReinspectRelayPromptAfterRequestProcessing(c, relayFormat, relayInfo.OriginModelName, request); auditErr != nil {
			newAPIError = auditErr
			service.RecordRelayErrorLog(c, relayInfo.ChannelId, auditErr, relayInfo)
			return
		}
	}
	if relayFormat == types.RelayFormatGemini {
		relay.ConfigureGeminiBillingModel(relayInfo)
	}
	var nativeChannel *pluginruntime.TransformChannel
	if relayInfo.ChannelMeta != nil {
		nativeChannel = &pluginruntime.TransformChannel{ID: relayInfo.ChannelMeta.ChannelId, Type: relayInfo.ChannelMeta.ChannelType}
	}
	channelPlugins := []string(nil)
	if relayInfo.ChannelMeta != nil {
		channelPlugins = relayInfo.ChannelSetting.RequestPlugins
	} else if channelSetting, ok := common.GetContextKeyType[taskdto.ChannelSettings](c, constant.ContextKeyChannelSetting); ok {
		channelPlugins = channelSetting.RequestPlugins
	}
	service.SetDistributionRiskRequest(c, relayInfo.UsingGroup, relayInfo.OriginModelName, string(relayInfo.RelayFormat))
	riskDecision, riskErr, riskHandled := requestplugin.NativeRelay(c.Request.Context(), c, pluginruntime.NativeRelayContext{
		Host: c, UserID: relayInfo.UserId, TokenID: relayInfo.TokenId, IP: c.ClientIP(),
		UserAgent: c.Request.UserAgent(), SessionID: sessionID,
	}, relayInfo.OriginModelName, relayInfo.UsingGroup, nativeChannel, channelPlugins)
	if !riskHandled {
		riskDecision, riskErr = service.CheckDistributionRisk(c, relayInfo.UserId, relayInfo.TokenId, c.ClientIP(), c.Request.UserAgent(), sessionID, service.DistributionRiskRequest{Group: relayInfo.UsingGroup, Model: relayInfo.OriginModelName, Protocol: string(relayInfo.RelayFormat)})
		switch {
		case riskErr != nil:
			requestplugin.TraceCorePolicy(c, requestplugin.StageDistributionRisk, "failed", "distribution_risk", true)
		case riskDecision != nil && riskDecision.Blocked:
			requestplugin.TraceCorePolicy(c, requestplugin.StageDistributionRisk, "blocked", "distribution_risk", true)
		default:
			requestplugin.TraceCorePolicy(c, requestplugin.StageDistributionRisk, "allowed", "distribution_risk", false)
		}
	}
	if riskErr != nil {
		common.SysLog(common.LogText("distribution risk check failed: %s", riskErr.Error()))
	}
	if nativeDecision := service.DistributionRiskDecisionFromContext(c); nativeDecision != nil && riskDecision != nil {
		nativeDecision.Blocked = riskDecision.Blocked
		if riskDecision.Release != nil {
			nativeDecision.Release = riskDecision.Release
		}
		riskDecision = nativeDecision
	}
	if riskDecision != nil && riskDecision.Release != nil {
		defer riskDecision.Release()
	}
	if riskDecision != nil && riskDecision.Blocked {
		if riskDecision.Action == "hold" {
			newAPIError = hosttypes.NewErrorWithStatusCode(errors.New("Request blocked by distribution risk review"), hosttypes.ErrorCodeAccessDenied, http.StatusForbidden, hosttypes.ErrOptionWithSkipRetry())
			return
		}
		if riskDecision.Action == "rate_limit" {
			if riskDecision.RetryAfterSeconds > 0 {
				c.Header("Retry-After", strconv.Itoa(riskDecision.RetryAfterSeconds))
			}
		}
		newAPIError = hosttypes.NewErrorWithStatusCode(
			errors.New(i18n.T(c, i18n.MsgRateLimitRPMExceeded)),
			hosttypes.ErrorCodeRateLimitExceeded,
			http.StatusTooManyRequests,
			hosttypes.ErrOptionWithSkipRetry(),
		)
		return
	}
	// The radar-driven tier override must be decided before ModelPriceHelper
	// fixes the pricing identity and pre-consumes quota below.
	helper.ResolveRadarAutoEffort(c, relayInfo)

	if shouldApplyUserRateLimits(c, relayInfo) && !common.GetContextKeyBool(c, constant.ContextKeyUserRateLimitApplied) {
		policy := service.UserRateLimitPolicyFromContext(c)
		waitOptions := service.UserConcurrencyWaitOptions{}
		if policy.HasConcurrencyLimit() && relayInfo.IsStream {
			helper.EnsureStreamWriteMutex(c)
			if relayFormat == types.RelayFormatOpenAIRealtime {
				waitOptions.Heartbeat = func() error {
					if ws == nil {
						return errors.New("websocket connection is nil")
					}
					return ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second))
				}
			} else if common.GetContextKeyBool(c, constant.ContextKeyPromptAuditChecked) {
				waitOptions.Heartbeat = func() error {
					helper.SetEventStreamHeaders(c)
					return helper.PingData(c)
				}
			}
		}
		guard, apiErr := service.BeginUserRequestRateLimit(c, policy, relayInfo.OriginModelName, waitOptions)
		if apiErr != nil {
			newAPIError = apiErr
			return
		}
		defer guard.Release()
		if relayInfo.IsStream && guard.Pacer != nil {
			service.InstallUserStreamPacer(c, guard.Pacer)
			defer service.InstallUserStreamPacer(c, nil)
		}
	}

	defer func() {
		recovered := recover()
		resultErr := newAPIError
		if recovered != nil {
			resultErr = hosttypes.NewError(fmt.Errorf("relay panic: %v", recovered), hosttypes.ErrorCodeBadResponse)
		}
		if relayFormat != types.RelayFormatOpenAIRealtime {
			perfmetrics.RecordRelayResult(c.Request.Context(), relayInfo, resultErr)
		}
		if recovered != nil {
			panic(recovered)
		}
	}()

	generalSettings := operation_setting.GetGeneralSetting()
	if relayFormat == types.RelayFormatClaude && relayInfo.IsStream && generalSettings.PingIntervalEnabled {
		stopKeepAlive := helper.StartStreamKeepAlive(c, time.Duration(generalSettings.PingIntervalSeconds)*time.Second)
		defer stopKeepAlive()
	}

	if newAPIError = relay.PrepareRequestBilling(c, relayInfo); newAPIError != nil {
		return
	}
	defer func() {
		newAPIError = relay.RefundFailedRequestBilling(c, relayInfo, newAPIError)
	}()

	retryParam := buildRelayRetryParam(c, relayInfo)
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil
	channelAdmissionOptions := service.ChannelRateLimitOptions{}
	if relayInfo.IsStream {
		if relayFormat == types.RelayFormatOpenAIRealtime {
			channelAdmissionOptions.Heartbeat = func() error {
				if ws == nil {
					return errors.New("websocket connection is nil")
				}
				return ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second))
			}
		} else {
			helper.EnsureStreamWriteMutex(c)
			channelAdmissionOptions.Heartbeat = func() error {
				helper.SetEventStreamHeaders(c)
				return helper.PingData(c)
			}
		}
	}

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.StreamStatus = nil
		relayInfo.PerformanceBusinessRejection = false
		relayInfo.PerformanceOutputTokens = 0
		relayInfo.RetryIndex = retryParam.GetRetry()
		protocolstate.ResetAttempt(c)
		var (
			channel          *model.Channel
			channelRateGuard *service.ChannelRateLimitGuard
			channelErr       *hosttypes.NewAPIError
		)
		if relayInfo.IsChannelTest {
			channel, channelErr = getChannel(c, relayInfo, retryParam)
		} else {
			channel, channelRateGuard, channelErr = getChannelAttempt(c, relayInfo, retryParam, channelAdmissionOptions)
		}
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			newAPIError = channelErr
			break
		}
		forwarded := false
		func() {
			if channelRateGuard != nil {
				defer channelRateGuard.Release()
			}
			service.AppendUsedChannel(c, channel.Id)
			if billingErr := service.PrepareTieredBillingForSelectedGroup(c, relayInfo); billingErr != nil {
				newAPIError = billingErr
				return
			}
			// 上下文上限拦截（Messages / Chat / Responses 入口）：普通超限请求以
			// 各协议原生的超限错误拒绝（Claude Code、Codex 据此触发本地压缩），
			// 压缩请求本身放行；不重试其他渠道。
			if contextLimitErr := enforceContextLimit(relayFormat, request, relayInfo, channel); contextLimitErr != nil {
				newAPIError = contextLimitErr
				return
			}

			bodyStorage, bodyErr := common.GetBodyStorage(c)
			if bodyErr != nil {
				// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
				if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
					newAPIError = hosttypes.NewErrorWithStatusCode(errors.New(i18n.T(c, i18n.MsgRelayRequestBodyTooLarge)), hosttypes.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, hosttypes.ErrOptionWithSkipRetry())
				} else {
					newAPIError = hosttypes.NewErrorWithStatusCode(bodyErr, hosttypes.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, hosttypes.ErrOptionWithSkipRetry())
				}
				return
			}
			c.Request.Body = io.NopCloser(bodyStorage)
			finishReply := requestplugin.Reply(c, relayFormat, relayInfo)
			forwarded = true

			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				newAPIError = relay.WssHelper(c, relayInfo)
			case types.RelayFormatClaude:
				newAPIError = relay.ClaudeHelper(c, relayInfo)
			case types.RelayFormatGemini:
				newAPIError = geminiRelayHandler(c, relayInfo)
			default:
				newAPIError = relayHandler(c, relayInfo)
			}
			finishReply()
		}()
		if !forwarded {
			break
		}

		if newAPIError == nil {
			service.MarkRequestPolicySuccess(c, relayInfo.StreamStatus)
			relayInfo.LastError = nil
			middleware.CommitAutoProtocolAffinity(c)
			if commitErr := protocolstate.Commit(c); commitErr != nil {
				logger.LogError(c, "failed to persist protocol bridge state: "+commitErr.Error())
			}
			return
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError

		replayFallback := protocolstate.EnableReplayFallback(c, newAPIError)
		if replayFallback {
			retryParam.SetRetry(0)
			retryParam.ResetRetryNextTry()
			continue
		}
		if middleware.AdvanceAutoProtocolAttempt(c, newAPIError) {
			retryParam.ResetRetryNextTry()
			continue
		}

		var channelError *hosttypes.ChannelError
		if newAPIError.GetErrorCode() != hosttypes.ErrorCodeClientDisconnected {
			channelError = hosttypes.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan())
			service.ApplyQuotaCooldown(c, *channelError, newAPIError, relayInfo)
		}
		decision := service.DecideRelayRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry())
		if c.Writer.Written() {
			decision = service.PolicyDecision{Action: "stop", Reason: "response_started", Source: "system"}
		}
		service.RecordPolicyFailure(c, channel.Id, newAPIError, decision)
		if channelError != nil {
			processChannelError(c, *channelError, newAPIError, relayInfo)
		}

		if decision.Action != "retry" {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := common.LogText("retry: %s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
}

func distributionRiskSessionID(c *gin.Context, request relaydto.Request) string {
	for _, header := range []string{"x-deepseek-harness-session-id", "session_id", "x-session-id"} {
		if value := strings.TrimSpace(c.GetHeader(header)); value != "" {
			return value
		}
	}
	claudeRequest, ok := request.(*relaydto.ClaudeRequest)
	if !ok || len(claudeRequest.Metadata) == 0 {
		return ""
	}
	var metadata struct {
		UserID string `json:"user_id"`
	}
	if err := common.Unmarshal(claudeRequest.Metadata, &metadata); err != nil || strings.TrimSpace(metadata.UserID) == "" {
		return ""
	}
	var identity struct {
		SessionID string `json:"session_id"`
	}
	if err := common.Unmarshal([]byte(metadata.UserID), &identity); err != nil {
		return ""
	}
	return strings.TrimSpace(identity.SessionID)
}

func shouldApplyUserRateLimits(c *gin.Context, relayInfo *relaycommon.RelayInfo) bool {
	if c == nil || relayInfo == nil || relayInfo.IsPlayground || relayInfo.IsChannelTest {
		return false
	}
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeChatCompletions,
		relayconstant.RelayModeCompletions,
		relayconstant.RelayModeResponses,
		relayconstant.RelayModeResponsesCompact,
		relayconstant.RelayModeRealtime:
		return true
	case relayconstant.RelayModeGemini:
		path := strings.ToLower(c.Request.URL.Path)
		return strings.HasSuffix(path, ":generatecontent") || strings.HasSuffix(path, ":streamgeneratecontent")
	default:
		return relayInfo.RelayFormat == types.RelayFormatClaude && strings.HasSuffix(c.Request.URL.Path, "/messages")
	}
}

func writeRelayErrorResponse(c *gin.Context, relayFormat types.RelayFormat, apiError *hosttypes.NewAPIError, privacyInfo *relaycommon.RelayInfo, ws *websocket.Conn) {
	if apiError == nil {
		return
	}
	if privacyInfo != nil && privacyInfo.StreamStatus != nil {
		snapshot := privacyInfo.StreamStatus.Snapshot()
		if snapshot.TerminalDelivered && snapshot.TerminalState == relaycommon.StreamTerminalFailure {
			return
		}
	}
	streamResponse := c.Writer.Written() || privacyInfo != nil && privacyInfo.IsStream &&
		!common.GetContextKeyBool(c, constant.ContextKeyStreamErrorBeforeOutput)
	switch relayFormat {
	case types.RelayFormatOpenAIRealtime:
		publicError := relaycommon.SanitizeUserModelRouteOpenAIError(apiError.ToOpenAIError(), privacyInfo)
		publicError.Message = common.MaskSensitiveInfo(publicError.Message, common.UpstreamAddresses(c)...)
		helper.WssError(c, ws, publicError)
	case types.RelayFormatClaude:
		publicError := relaycommon.SanitizeUserModelRouteClaudeError(apiError.ToClaudeError(), privacyInfo)
		publicError.Message = common.MaskSensitiveInfo(publicError.Message, common.UpstreamAddresses(c)...)
		// 上下文上限拦截模拟真实 Anthropic API 的流前校验：即便请求带 stream 也以
		// HTTP 400 JSON 返回（客户端在流开始前识别 prompt-too-long 并触发本地压缩）；
		// SSE 事件通道对这类错误的识别不可靠。
		if apiError.GetErrorCode() != hosttypes.ErrorCodeContextLimitExceeded && streamResponse {
			markRelayStreamFailure(c, apiError, privacyInfo, publicError.Type)
			helper.SetEventStreamHeaders(c)
			if err := helper.ClaudeData(c, relaydto.ClaudeResponse{Type: "error", Error: publicError}); err != nil {
				logger.LogError(c, "failed to write Messages stream error: "+err.Error())
			} else if privacyInfo != nil && privacyInfo.StreamStatus != nil {
				privacyInfo.StreamStatus.MarkTerminalFrameDelivered()
			}
			return
		}
		clearUncommittedStreamHeaders(c)
		c.JSON(apiError.StatusCode, gin.H{
			"type":  "error",
			"error": publicError,
		})
	case types.RelayFormatOpenAIResponses:
		if privacyInfo != nil && privacyInfo.StreamStatus != nil && privacyInfo.StreamStatus.HasTerminalDelivered() &&
			privacyInfo.StreamStatus.ResponseOutcome() != string(relaycommon.ResponseOutcomeCompleted) {
			return
		}
		publicError := relaycommon.SanitizeUserModelRouteOpenAIError(apiError.ToOpenAIError(), privacyInfo)
		if apiError.HasProtocolUnsupportedEvidence() {
			publicError.Code = "unsupported_endpoint"
		}
		publicError.Message = common.MaskSensitiveInfo(publicError.Message, common.UpstreamAddresses(c)...)
		// 超限拦截按上游的流内失败事件（response.failed）下发：Codex 只有在流内
		// 事件里才能识别 error.code=context_length_exceeded 并把本轮判定为上下文
		// 超限（下一次请求前自动压缩）；裸 error 事件与预流式 400 都不被识别。
		if apiError.GetErrorCode() == hosttypes.ErrorCodeContextLimitExceeded && privacyInfo != nil && privacyInfo.IsStream {
			markRelayStreamFailure(c, apiError, privacyInfo, publicError.Type)
			helper.SetEventStreamHeaders(c)
			if err := helper.ResponsesFailedData(c, "resp_"+c.GetString(common.RequestIdKey), publicError); err != nil {
				logger.LogError(c, "failed to write Responses context-limit event: "+err.Error())
			} else if privacyInfo.StreamStatus != nil {
				privacyInfo.StreamStatus.MarkTerminalFrameDelivered()
			}
			return
		}
		if streamResponse {
			markRelayStreamFailure(c, apiError, privacyInfo, publicError.Type)
			helper.SetEventStreamHeaders(c)
			if err := helper.ResponsesErrorData(c, publicError); err != nil {
				logger.LogError(c, "failed to write Responses stream error: "+err.Error())
			} else if privacyInfo != nil && privacyInfo.StreamStatus != nil {
				privacyInfo.StreamStatus.MarkTerminalFrameDelivered()
			}
			return
		}
		clearUncommittedStreamHeaders(c)
		c.JSON(apiError.StatusCode, gin.H{"error": publicError})
	default:
		publicError := relaycommon.SanitizeUserModelRouteOpenAIError(apiError.ToOpenAIError(), privacyInfo)
		publicError.Message = common.MaskSensitiveInfo(publicError.Message, common.UpstreamAddresses(c)...)
		// 超限拦截模拟真实 OpenAI API 的流前校验：即便请求带 stream 也以 HTTP 400
		// JSON 返回（客户端在流开始前识别 context_length_exceeded）。
		if apiError.GetErrorCode() == hosttypes.ErrorCodeContextLimitExceeded {
			clearUncommittedStreamHeaders(c)
			c.JSON(apiError.StatusCode, gin.H{"error": publicError})
			return
		}
		if streamResponse {
			markRelayStreamFailure(c, apiError, privacyInfo, publicError.Type)
			helper.SetEventStreamHeaders(c)
			hadPriorOutput := c.Writer.Written()
			if err := helper.ObjectData(c, gin.H{"error": publicError}); err != nil {
				logger.LogError(c, "failed to write Chat Completions stream error: "+err.Error())
			} else if hadPriorOutput {
				if err := helper.Done(c); err != nil {
					logger.LogError(c, "failed to terminate Chat Completions error stream: "+err.Error())
				}
			}
			if c.Writer.Written() {
				if privacyInfo != nil && privacyInfo.StreamStatus != nil {
					privacyInfo.StreamStatus.MarkTerminalFrameDelivered()
				}
			}
			return
		}
		clearUncommittedStreamHeaders(c)
		c.JSON(apiError.StatusCode, gin.H{"error": publicError})
	}
}

func clearUncommittedStreamHeaders(c *gin.Context) {
	if c == nil || c.Writer == nil || c.Writer.Written() {
		return
	}
	for _, header := range []string{"Content-Type", "Cache-Control", "Connection", "Transfer-Encoding", "X-Accel-Buffering"} {
		c.Writer.Header().Del(header)
	}
}

func markRelayStreamFailure(c *gin.Context, apiError *hosttypes.NewAPIError, privacyInfo *relaycommon.RelayInfo, errorType string) {
	if c == nil || apiError == nil {
		return
	}
	status, _ := common.GetContextKeyType[*relaycommon.StreamStatus](c, constant.ContextKeyResponseStreamStatus)
	if status == nil {
		if privacyInfo != nil {
			status = privacyInfo.StreamStatus
		}
		if status == nil {
			status = relaycommon.NewStreamStatus()
		}
	}
	if privacyInfo != nil {
		privacyInfo.StreamStatus = status
	}
	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
	status.MarkFailed(string(apiError.GetErrorCode()), errorType, apiError.StatusCode)
}

// CountClaudeTokens implements Anthropic's token-counting utility endpoint.
// It deliberately skips upstream generation and billing; callers use this
// endpoint to size prompts before creating a Message.
func CountClaudeTokens(c *gin.Context) {
	request, err := helper.GetAndValidateClaudeRequest(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "invalid_request_error",
				"message": common.MessageWithRequestId(common.PublicError(err).Error(), c.GetString(common.RequestIdKey)),
			},
		})
		return
	}

	info := relaycommon.GenRelayInfoClaude(c, request)
	inputTokens, err := service.CountRequestToken(c, request.GetTokenCountMeta(), info)
	if err != nil {
		statusCode := http.StatusInternalServerError
		errType := "api_error"
		if service.IsMediaInputError(err) {
			statusCode = http.StatusBadRequest
			errType = "invalid_request_error"
		}
		c.JSON(statusCode, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    errType,
				"message": common.MessageWithRequestId(common.PublicError(err).Error(), c.GetString(common.RequestIdKey)),
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{"input_tokens": inputTokens})
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime", "responses"},
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func getChannelAttempt(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam, admissionOptions ...service.ChannelRateLimitOptions) (*model.Channel, *service.ChannelRateLimitGuard, *hosttypes.NewAPIError) {
	if retryParam == nil {
		return nil, nil, hosttypes.NewError(errors.New("invalid channel selection parameters"), hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
	}
	options := service.ChannelRateLimitOptions{}
	if len(admissionOptions) > 0 {
		options = admissionOptions[0]
	}
	rejected := false
	var preferred *model.Channel
	defer retryParam.ClearChannelExclusions()
	for {
		channel, apiErr := getChannel(c, info, retryParam)
		if apiErr != nil {
			if rejected {
				if preferred == nil {
					return nil, nil, service.NewChannelRateLimitError(c)
				}
				service.RequestPolicy(c).BeginAttempt(preferred, info.UsingGroup)
				if setupErr := middleware.SetupContextForSelectedChannel(c, preferred, info.OriginModelName, true); setupErr != nil {
					return nil, nil, setupErr
				}
				waitOptions := options
				if waitOptions.RefreshChannel == nil {
					waitOptions.RefreshChannel = func() (*model.Channel, error) {
						return model.CacheGetChannel(preferred.Id)
					}
				}
				guard, allowed := service.AcquireChannelRateLimit(c, preferred, waitOptions)
				if allowed {
					return preferred, guard, nil
				}
				if c.Request.Context().Err() != nil {
					return nil, nil, hosttypes.NewError(c.Request.Context().Err(), hosttypes.ErrorCodeClientDisconnected, hosttypes.ErrOptionWithSkipRetry())
				}
				return nil, nil, service.NewChannelRateLimitError(c)
			}
			return nil, nil, apiErr
		}
		guard, allowed := service.TryAcquireChannelRateLimit(c, channel)
		if allowed {
			return channel, guard, nil
		}
		if c.Request.Context().Err() != nil {
			return nil, nil, hosttypes.NewError(c.Request.Context().Err(), hosttypes.ErrorCodeClientDisconnected, hosttypes.ErrOptionWithSkipRetry())
		}
		if preferred == nil && service.ChannelRateLimitWasConcurrencyBlocked(c, channel.Id) {
			preferred = channel
		}
		rejected = true
		retryParam.ExcludeChannel(channel.Id)
	}
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *hosttypes.NewAPIError) {
	if info.ChannelMeta == nil {
		channelID := c.GetInt("channel_id")
		if !retryParam.IsChannelExcluded(channelID) {
			channel, err := model.CacheGetChannel(channelID)
			if err != nil {
				return nil, hosttypes.NewError(fmt.Errorf("failed to reload channel %d: %w", channelID, err), hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
			}
			service.RequestPolicy(c).BeginAttempt(channel, info.UsingGroup)
			return channel, nil
		}
	}
	if channelID, retrySameChannel := middleware.PendingAutoProtocolRetryChannelID(c); retrySameChannel && !retryParam.IsChannelExcluded(channelID) {
		channel, err := model.CacheGetChannel(channelID)
		if err != nil {
			return nil, hosttypes.NewError(fmt.Errorf("failed to reload channel %d for automatic protocol retry: %w", channelID, err), hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
		}
		if channel == nil || channel.Status != common.ChannelStatusEnabled || !channel.IsSchedulableAt(time.Now()) {
			return nil, hosttypes.NewError(errors.New(i18n.T(c, i18n.MsgRelayChannelUnavailableForProtocolRetry, map[string]any{"Id": channelID})), hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
		}
		if setupErr := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName, true); setupErr != nil {
			return nil, setupErr
		}
		return channel, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)
	if err != nil {
		if errors.Is(err, model.ErrNoCompatibleChannel) {
			message := i18n.T(c, i18n.MsgRelayNoCompatibleChannel)
			if reason, ok := common.GetContextKeyType[string](c, constant.ContextKeyProtocolIncompatibleReason); ok && reason != "" {
				message = i18n.T(c, i18n.MsgRelayNoCompatibleChannelReason, map[string]any{"Reason": reason})
			}
			return nil, hosttypes.NewErrorWithStatusCode(errors.New(message), hosttypes.ErrorCodeInvalidRequest, http.StatusBadRequest, hosttypes.ErrOptionWithSkipRetry())
		}
		if errors.Is(err, model.ErrNoChannelSupportsRequestPath) {
			message := i18n.T(c, i18n.MsgRelayNoChannelSupportsRequestPath, map[string]any{"Group": selectGroup, "Model": info.OriginModelName})
			return nil, hosttypes.NewErrorWithStatusCode(errors.New(message), hosttypes.ErrorCodeInvalidRequest, http.StatusBadRequest, hosttypes.ErrOptionWithSkipRetry())
		}
		if common.GetContextKeyInt(c, constant.ContextKeyUserModelRouteId) > 0 {
			return nil, hosttypes.NewError(errors.New(i18n.T(c, i18n.MsgRelayUserModelRouteNoAvailable)), hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
		}
		return nil, hosttypes.NewError(errors.New(i18n.T(c, i18n.MsgRelayGetChannelFailed, map[string]any{"Model": info.OriginModelName, "Group": selectGroup, "Error": err.Error()})), hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		if common.GetContextKeyInt(c, constant.ContextKeyUserModelRouteId) > 0 {
			return nil, hosttypes.NewError(errors.New(i18n.T(c, i18n.MsgRelayUserModelRouteNoAvailable)), hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
		}
		return nil, hosttypes.NewError(errors.New(i18n.T(c, i18n.MsgRelayNoAvailableChannel, map[string]any{"Model": info.OriginModelName, "Group": selectGroup})), hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
	}

	if routeGroup := common.GetContextKeyString(c, constant.ContextKeyUserModelRouteGroup); routeGroup != "" {
		info.RouteExecutionGroup = routeGroup
	}

	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)

	service.RequestPolicy(c).BeginAttempt(channel, selectGroup)
	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName, true)
	if newAPIError != nil {
		return nil, newAPIError
	}
	return channel, nil
}

func shouldRetry(c *gin.Context, openaiErr *hosttypes.NewAPIError, retryTimes int) bool {
	if c != nil && c.Writer != nil && c.Writer.Written() {
		return false
	}
	return service.ShouldRetryRelayError(c, openaiErr, retryTimes)
}

func processChannelError(c *gin.Context, channelError hosttypes.ChannelError, err *hosttypes.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	service.ProcessChannelError(c, channelError, err, relayInfo)
}

func RelayMidjourney(c *gin.Context) {
	policy := service.RequestPolicy(c)
	defer func() {
		if policy.Attempts > 0 && !policy.Successful {
			service.RecordRequestPolicyTermination(c, hosttypes.NewErrorWithStatusCode(errors.New("Midjourney submission failed"), hosttypes.ErrorCodeBadResponseStatusCode, http.StatusBadGateway, hosttypes.ErrOptionWithSkipRetry()))
		}
	}()
	var relayInfo *relaycommon.RelayInfo
	var reportErr *hosttypes.NewAPIError
	// Registered first so that it runs last: the request plugins' report
	// hooks receive a submission once the client has the response.
	defer func() {
		requestplugin.Report(c, types.RelayFormatMjProxy, relayInfo, nil, reportErr)
	}()
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": i18n.T(c, i18n.MsgRelayGenInfoFailed),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}
	applyChannelRateLimit := true
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify,
		relayconstant.RelayModeMidjourneyTaskFetch,
		relayconstant.RelayModeMidjourneyTaskFetchByCondition,
		relayconstant.RelayModeMidjourneyTaskImageSeed:
		applyChannelRateLimit = false
	}
	if applyChannelRateLimit {
		retryParam := buildRelayRetryParam(c, relayInfo)
		channel, guard, apiErr := getChannelAttempt(c, relayInfo, retryParam)
		if apiErr != nil {
			statusCode := apiErr.StatusCode
			if statusCode == 0 {
				statusCode = http.StatusServiceUnavailable
			}
			message := apiErr.Error()
			if statusCode == http.StatusTooManyRequests {
				message = "rate_limit_exceeded"
				c.JSON(statusCode, gin.H{"description": message, "type": "rate_limit_exceeded", "code": 30})
				return
			}
			c.JSON(statusCode, gin.H{"description": message, "type": "upstream_error", "code": 4})
			return
		}
		if guard != nil {
			defer guard.Release()
		}
		service.AppendUsedChannel(c, channel.Id)
	}
	var mjErr *taskdto.MidjourneyResponse
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	default:
		if reportErr = midjourneyRequestPlugins(c, relayInfo); reportErr != nil {
			code := constant.MjRequestError
			if reportErr.StatusCode >= http.StatusInternalServerError {
				code = constant.MjErrorUnknown
			}
			c.JSON(reportErr.StatusCode, gin.H{
				"description": common.MessageWithRequestId(reportErr.Error(), c.GetString(common.RequestIdKey)),
				"type":        string(reportErr.GetErrorCode()),
				"code":        code,
			})
			return
		}
		if relayInfo.RelayMode == relayconstant.RelayModeSwapFace {
			mjErr = relay.RelaySwapFace(c, relayInfo)
		} else {
			mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
		}
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		policy.Successful = false
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = i18n.T(c, i18n.MsgChannelUpstreamSaturated)
			statusCode = http.StatusTooManyRequests
		}
		reportErr = hosttypes.NewErrorWithStatusCode(fmt.Errorf("%s %s", mjErr.Description, mjErr.Result), hosttypes.ErrorCodeBadResponseStatusCode, statusCode)
		c.JSON(statusCode, gin.H{
			"description": common.PublicErrorText(fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, common.LogText("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
}

// midjourneyRequestPlugins runs the request plugins of a Midjourney
// submission on its client body before the body is read: the request's
// ingress, then the late ingress of its channel. A Midjourney submission
// has one attempt, so the late record stays with the request's. A stop is
// written to the error log.
func midjourneyRequestPlugins(c *gin.Context, relayInfo *relaycommon.RelayInfo) *hosttypes.NewAPIError {
	_, steps, record, apiErr := requestplugin.SubmitIngress(c, types.RelayFormatMjProxy, common.GetContextKeyString(c, constant.ContextKeyOriginalModel))
	relayInfo.SetRequestPluginIngress(steps, record)
	channelID := 0
	if apiErr == nil {
		relayInfo.InitChannelMeta(c)
		channelID = relayInfo.ChannelId
		_, apiErr = requestplugin.TaskAttempt(c, relayInfo)
		relayInfo.SetRequestPluginIngress(relayInfo.RequestPluginSteps, relayInfo.RequestPluginRecord)
		if apiErr == nil {
			apiErr = service.ReinspectTaskPromptAfterRequestProcessing(c, string(types.RelayFormatMjProxy), common.GetContextKeyString(c, constant.ContextKeyOriginalModel))
		}
	}
	if apiErr != nil {
		service.RecordRelayErrorLog(c, channelID, apiErr, relayInfo)
	}
	return apiErr
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: i18n.T(c, i18n.MsgRelayNotImplemented),
		Type:    "new_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	// The web fallback may already have applied static-asset cache headers.
	// A missing API or asset can appear after an upgrade; never cache its 404.
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate, private, max-age=0")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	err := types.OpenAIError{
		Message: i18n.T(c, i18n.MsgRelayInvalidUrl, map[string]any{"Method": c.Request.Method, "Path": c.Request.URL.Path}),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

// RelayTaskPluginEndpoint keeps unclaimed shared-endpoint traffic on its
// existing handler while claimed requests enter the generation-pinned
// host-owned protocol bridge.
func RelayTaskPluginEndpoint(c *gin.Context, fallback gin.HandlerFunc) {
	pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint)
	if !exists {
		fallback(c)
		return
	}
	pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint)
	if !ok || pinned.Plugin == nil || pinned.Generation == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message": i18n.T(c, i18n.MsgRelayTaskProtocolError),
				"type":    "new_api_error",
				"code":    "task_protocol_error",
			},
		})
		return
	}
	switch pinned.Protocol {
	case "openai_responses":
		serveTaskPluginProtocol(c, pinned, defaultPluginProtocolBridgeDeps())
	case pluginruntime.ProtocolOpenAIImage:
		serveTaskPluginImageProtocol(c, pinned, defaultPluginProtocolBridgeDeps())
	default:
		fallback(c)
	}
}

func RelayTaskFetch(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		respondTaskError(c, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if taskErr := relay.RelayTaskFetch(c, relayInfo.RelayMode); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

type taskSubmissionOutcome struct {
	Result    *relay.TaskSubmitResult
	Task      *model.Task
	RelayInfo *relaycommon.RelayInfo
}

func RelayTask(c *gin.Context) {
	var relayInfo *relaycommon.RelayInfo
	var taskErr *taskdto.TaskError
	// Registered first so that it runs last: the request plugins' report
	// hooks receive the submission once the client has the response.
	defer func() {
		requestplugin.Report(c, types.RelayFormatTask, relayInfo, nil, taskReportError(taskErr))
	}()
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		respondTaskSubmissionError(c, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if action := c.GetString("task_action"); action != "" {
		relayInfo.Action = action
	}

	if taskErr = relay.ResolveOriginTask(c, relayInfo); taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}
	if taskErr = relay.ApplyOriginTaskAffinity(c, relayInfo); taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}

	// Origin-task submissions (notably video remix) are resolved after the
	// distributor has run. Apply the same account route policy here before a
	// locked origin channel can be used.
	if relayInfo.OriginRouteSnapshotVersion == 0 {
		route, routeErr := middleware.ApplyUserModelRoute(c, relayInfo.OriginModelName, relayInfo.UsingGroup)
		if routeErr != nil {
			respondTaskError(c, service.TaskErrorWrapperLocal(routeErr, "user_model_route_unavailable", http.StatusServiceUnavailable))
			return
		}
		if route != nil {
			relayInfo.UserModelRouteId = route.Id
			relayInfo.RouteTargetModelName = strings.TrimSpace(route.TargetModel)
			relayInfo.RouteExecutionGroup = strings.TrimSpace(route.ExecutionGroup)
		}
	}
	if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
		if err := middleware.ValidateSelectedRouteChannel(c, lockedCh, c.Request.URL.Path); err != nil {
			respondTaskError(c, service.TaskErrorWrapperLocal(err, "task_channel_outside_user_route", http.StatusForbidden))
			return
		}
		if routeGroup := common.GetContextKeyString(c, constant.ContextKeyUserModelRouteGroup); routeGroup != "" {
			relayInfo.RouteExecutionGroup = routeGroup
		}
		if setupErr := middleware.SetupContextForSelectedChannel(c, lockedCh, relayInfo.OriginModelName, true); setupErr != nil {
			respondTaskError(c, service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError))
			return
		}
	}

	outcome, taskErr := executeTaskSubmission(c, relayInfo)
	if taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}
	presentTaskSubmission(c, outcome)
}

// taskReportError is the error a task submission's client received, as the
// request plugins' report record shows it; nil when it succeeded.
func taskReportError(taskErr *taskdto.TaskError) *hosttypes.NewAPIError {
	if taskErr == nil {
		return nil
	}
	err := taskErr.Error
	if err == nil {
		err = errors.New(taskErr.Message)
	}
	return hosttypes.NewErrorWithStatusCode(err, hosttypes.ErrorCode(taskErr.Code), taskErr.StatusCode)
}

// executeTaskSubmission owns the retry, billing, and persistence lifecycle.
// It deliberately performs no client response writes so JSON and protocol
// presenters share the same durable task barrier. Its cancellation semantics
// come from c.Request.Context: native task endpoints use the client context,
// while the Responses bridge supplies an independently bounded context.
func executeTaskSubmission(c *gin.Context, relayInfo *relaycommon.RelayInfo) (*taskSubmissionOutcome, *taskdto.TaskError) {
	return executeTaskSubmissionWith(c, relayInfo, relay.RelayTaskSubmit)
}

type taskSubmitAttempt func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError)

func executeTaskSubmissionWith(
	c *gin.Context,
	relayInfo *relaycommon.RelayInfo,
	submit taskSubmitAttempt,
) (*taskSubmissionOutcome, *taskdto.TaskError) {
	policy := service.RequestPolicy(c)
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	diagnostics.start(relayInfo)
	var result *relay.TaskSubmitResult
	var taskErr *taskdto.TaskError
	durable := false
	stage := "start"
	defer func() {
		// The client of a relayed event stream already holds the vendor's
		// work, so the submission is billed instead of refunded.
		if !durable && relayInfo.Billing != nil && !c.Writer.Written() {
			diagnostics.refund(stage)
			relayInfo.Billing.Refund(c)
		}
	}()
	stage = "before_attempt"
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_attempt", 0)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	// The request plugins' ingress runs once, on the client body, before the
	// submission is validated, priced or reserved; a changed body is decoded
	// again.
	stage = "request_plugins"
	var format types.RelayFormat = types.RelayFormatTask
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint); ok && (pinned.Protocol == string(types.RelayFormatOpenAIResponses) || pinned.Protocol == pluginruntime.ProtocolOpenAIImage) {
			format = types.RelayFormat(pinned.Protocol)
		}
	}
	ingressModel := relayInfo.OriginModelName
	if ingressModel == "" {
		ingressModel = common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	}
	changed, ingressSteps, ingressRecord, ingressErr := requestplugin.SubmitIngress(c, format, ingressModel)
	relayInfo.SetRequestPluginIngress(ingressSteps, ingressRecord)
	if ingressErr != nil {
		// The submission reached no channel and reserved nothing; its error
		// log shows what the plugins did.
		service.RecordRelayErrorLog(c, 0, ingressErr, relayInfo)
		taskErr = requestplugin.TaskError(ingressErr)
		diagnostics.failed(stage, "request_plugin", taskErr, false)
		return nil, taskErr
	}
	if changed {
		if taskErr = middleware.RefreshTaskPluginRequest(c); taskErr != nil {
			diagnostics.failed(stage, "request_decode", taskErr, false)
			return nil, taskErr
		}
		if auditErr := service.ReinspectTaskPromptAfterRequestProcessing(c, string(format), ingressModel); auditErr != nil {
			service.RecordRelayErrorLog(c, relayInfo.ChannelId, auditErr, relayInfo)
			taskErr = requestplugin.TaskError(auditErr)
			diagnostics.failed(stage, "prompt_audit", taskErr, false)
			return nil, taskErr
		}
	}

	retryParam := buildRelayRetryParam(c, relayInfo)

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		relayInfo.RuntimeHeadersOverride = nil
		relayInfo.UseRuntimeHeadersOverride = false

		stage = "select_channel"
		if requestErr := c.Request.Context().Err(); requestErr != nil {
			diagnostics.cancelled("before_attempt", retryParam.GetRetry()+1)
			taskErr = service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
			break
		}
		var (
			channel          *model.Channel
			channelRateGuard *service.ChannelRateLimitGuard
		)

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			policy.BeginAttempt(channel, relayInfo.UsingGroup)
			if retryParam.GetRetry() > 0 {
				if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName, true); setupErr != nil {
					taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
					break
				}
			}
			var allowed bool
			channelRateGuard, allowed = service.AcquireChannelRateLimit(c, channel, service.ChannelRateLimitOptions{
				WaitTimeout: 5 * time.Second,
				RefreshChannel: func() (*model.Channel, error) {
					return model.CacheGetChannel(channel.Id)
				},
			})
			if !allowed {
				rateLimitError := service.NewChannelRateLimitError(c)
				taskErr = service.TaskErrorWrapperLocal(rateLimitError.Err, "rate_limit_exceeded", http.StatusTooManyRequests)
				break
			}
		} else {
			var channelErr *hosttypes.NewAPIError
			channel, channelRateGuard, channelErr = getChannelAttempt(c, relayInfo, retryParam, service.ChannelRateLimitOptions{WaitTimeout: 5 * time.Second})
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				statusCode := channelErr.StatusCode
				if statusCode == 0 {
					statusCode = http.StatusInternalServerError
				}
				errorCode := "get_channel_failed"
				if statusCode == http.StatusTooManyRequests {
					errorCode = "rate_limit_exceeded"
				}
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, errorCode, statusCode)
				break
			}
		}
		diagnostics.attempt(retryParam.GetRetry()+1, channel, relayInfo.LockedChannel != nil)

		service.AppendUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			if channelRateGuard != nil {
				channelRateGuard.Release()
			}
			stage = "read_body"
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(errors.New(i18n.T(c, i18n.MsgRelayRequestBodyTooLarge)), "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		stage = "submit"
		func() {
			if channelRateGuard != nil {
				defer channelRateGuard.Release()
			}
			result, taskErr = submit(c, relayInfo)
		}()
		if requestErr := c.Request.Context().Err(); requestErr != nil {
			diagnostics.cancelled("after_submit", retryParam.GetRetry()+1)
			taskErr = service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
			break
		}
		if taskErr == nil {
			diagnostics.attemptSucceeded(retryParam.GetRetry()+1, result)
			break
		}

		taskAPIError := taskSubmissionAPIError(taskErr)
		relayInfo.LastError = taskAPIError
		var channelError *hosttypes.ChannelError
		if !taskErr.LocalError {
			channelError = hosttypes.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
				common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan())
			service.ApplyQuotaCooldown(c, *channelError, taskAPIError, relayInfo)
		}
		decision := decideTaskRetry(c, taskErr, taskAPIError, common.RetryTimes-retryParam.GetRetry())
		service.RecordPolicyFailure(c, channel.Id, taskAPIError, decision)
		if channelError != nil {
			processChannelError(c, *channelError, taskAPIError, relayInfo)
		} else if requestplugin.Stopped(taskErr) {
			// A request plugin stopped the attempt; its error log shows what
			// the plugins did.
			service.RecordRelayErrorLog(c, channel.Id, taskReportError(taskErr), relayInfo)
		}

		willRetry := decision.Action == "retry"
		diagnostics.attemptFailed(retryParam.GetRetry()+1, channel, taskErr, willRetry)
		if !willRetry {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := common.LogText("retry: %s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	if taskErr != nil {
		diagnostics.failed(stage, "task_error", taskErr, false)
		return nil, taskErr
	}
	if result == nil {
		taskErr = service.TaskErrorWrapperLocal(errors.New(i18n.T(c, i18n.MsgRelayTaskSubmitNoResult)), "task_submit_failed", http.StatusInternalServerError)
		diagnostics.failed("submit", "missing_result", taskErr, false)
		return nil, taskErr
	}
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_reserve", retryParam.GetRetry()+1)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	// Reserve any submit-time upward billing adjustment before persistence.
	// This keeps insertion failures fully refundable while ensuring settlement
	// after the barrier normally has a zero positive delta. A relayed event
	// stream is billed even when this reserve fails: settlement then charges
	// past the available quota, as it does for any usage above its reservation.
	if relayInfo.Billing != nil {
		stage = "reserve"
		diagnostics.reserve("reserve_start", result.Quota)
		if reserveErr := relayInfo.Billing.Reserve(result.Quota); reserveErr != nil {
			common.SysError(common.LogText("reserve adjusted task billing error: %s", reserveErr.Error()))
			if !c.Writer.Written() {
				taskErr = service.TaskErrorWrapperLocal(errors.New(i18n.T(c, i18n.MsgQuotaInsufficient)), string(hosttypes.ErrorCodeInsufficientUserQuota), http.StatusForbidden)
				diagnostics.failed("reserve", "insufficient_quota", taskErr, false)
				return nil, taskErr
			}
		} else {
			diagnostics.reserve("reserve_complete", result.Quota)
		}
	}
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_insert", retryParam.GetRetry()+1)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	stage = "insert"
	task := model.InitTask(result.Platform, relayInfo)
	task.PrivateData.Execution = service.TaskExecutionSnapshotFromContext(c)
	task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
	task.PrivateData.BillingSource = relayInfo.BillingSource
	task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
	task.PrivateData.TokenId = relayInfo.TokenId
	task.PrivateData.NodeName = common.NodeName
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelPrice:         relayInfo.PriceData.ModelPrice,
		GroupRatio:         relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		GroupRatioSnapshot: true,
		ModelRatio:         relayInfo.PriceData.ModelRatio,
		OtherRatios:        relayInfo.PriceData.OtherRatios(),
		OriginModelName:    relayInfo.OriginModelName,
		PerCallBilling:     common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName) || relayInfo.PriceData.UsePrice,
		TieredSnapshot:     relayInfo.TieredBillingSnapshot,
	}
	task.Quota = result.Quota
	task.Data = result.TaskData
	if len(result.PluginState) > 0 {
		task.PrivateData.PluginState = result.PluginState
	}
	// A request plugin instance that may report the task gets it once, at
	// its final state.
	task.PrivateData.RequestPlugins = requestplugin.TaskReport(c, relayInfo)
	task.Action = relayInfo.Action
	if immediate := result.Immediate; immediate != nil {
		task.Status = model.TaskStatus(immediate.Status)
		task.Progress = immediate.Progress
		if immediate.Status == model.TaskStatusSuccess || immediate.Status == model.TaskStatusFailure {
			task.FinishTime = time.Now().Unix()
		}
		if immediate.Status == model.TaskStatusFailure {
			task.FailReason = immediate.Reason
		}
		if immediate.Url != "" {
			task.PrivateData.ResultURL = immediate.Url
		} else if immediate.Status == model.TaskStatusSuccess {
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		}
	}
	// The presenter reads the in-memory snapshot. Asynchronous tasks also
	// need it in storage for polling and retrieval.
	var insertOmits []string
	immediateTerminal := result.Immediate != nil && (result.Immediate.Status == model.TaskStatusSuccess || result.Immediate.Status == model.TaskStatusFailure)
	if pluginruntime.DiscardsImmediateResult(c) {
		if immediateTerminal {
			task.PrivateData.ResultDiscarded = true
			insertOmits = append(insertOmits, "data")
		} else if pinned, ok := common.GetContextKeyType[pluginruntime.PinnedRoute](c, pluginruntime.ContextKeyPinnedRoute); ok {
			logger.LogWarn(c, common.LogText("task plugin route %s %s declares retainResult: false but returned an asynchronous result; retaining task %s", pinned.Route.Method, pinned.Route.Path, task.TaskID))
		}
	}
	diagnostics.insertStart(task)
	if insertErr := task.InsertWithContext(c.Request.Context(), insertOmits...); insertErr != nil {
		common.SysError("insert task error: " + insertErr.Error())
		taskErr = service.TaskErrorWrapperLocal(errors.New(i18n.T(c, i18n.MsgRelayTaskPersistFailed)), "task_insert_failed", http.StatusInternalServerError)
		diagnostics.failed("insert", "database_error", taskErr, false)
		// The client of a relayed event stream already holds the vendor's
		// work, so it is settled and logged without a task row.
		if c.Writer.Written() {
			if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
				common.SysError(common.LogText("settle task billing error: %s", settleErr.Error()))
				return nil, taskErr
			}
			service.LogTaskConsumption(c, relayInfo, task)
		}
		return nil, taskErr
	}
	durable = true
	requestplugin.TaskCreated(c)
	if immediateTerminal {
		// Reported once settled, whatever the settlement did.
		defer requestplugin.ReportTask(task)
	}
	stage = "settle"
	diagnostics.durable(task)
	diagnostics.settleStart(task, result.Quota)

	if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
		common.SysError("settle task billing error: " + settleErr.Error())
		taskErr = service.TaskErrorWrapperLocal(errors.New(i18n.T(c, i18n.MsgRelayTaskBillingSettleFailed)), "task_billing_settlement_failed", http.StatusInternalServerError)
		diagnostics.failed("settle", "billing_error", taskErr, true)
		return nil, taskErr
	}
	perfmetrics.RecordImmediateTaskResult(relayInfo, result.Immediate)
	if task.Status != model.TaskStatusFailure {
		service.MarkRequestPolicySuccess(c, nil)
	} else {
		policy.AddEvent(service.PolicyEvent{Decision: service.PolicyDecision{Action: "stop", Reason: "task_failed", Source: "upstream"}})
	}
	service.LogTaskConsumption(c, relayInfo, task)
	diagnostics.complete(task, result.Quota)

	return &taskSubmissionOutcome{Result: result, Task: task, RelayInfo: relayInfo}, nil
}

func presentTaskSubmission(c *gin.Context, outcome *taskSubmissionOutcome) {
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	// A native route that relayed the vendor's event stream has answered.
	if c.Writer.Written() {
		diagnostics.present(outcome.Task, "native_stream")
		return
	}
	otherRatios := outcome.RelayInfo.PriceData.OtherRatios()
	if otherRatios == nil {
		otherRatios = map[string]float64{}
	}
	if ratiosJSON, err := common.Marshal(otherRatios); err == nil {
		c.Header("X-New-Api-Other-Ratios", string(ratiosJSON))
	}
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedRoute); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedRoute); ok && pinned.Plugin != nil && pinned.Route.Render != "" {
			view, err := service.BuildTaskPluginView(outcome.Task)
			requestValue, _ := c.Get(pluginruntime.ContextKeyRouteRequest)
			requestContext, _ := requestValue.(pluginruntime.RouteRequestContext)
			if err == nil {
				viewValue, valueErr := taskPluginProtocolJSONValue(view)
				if valueErr == nil {
					if body, callErr := pinned.Plugin.Engine.CallPath(c.Request.Context(), "native", []string{pinned.Route.Render}, requestContext.JSValue(), viewValue); callErr == nil {
						if replyErr := middleware.WriteNativeReply(c, http.StatusOK, body); replyErr == nil {
							diagnostics.present(outcome.Task, "native_presenter")
							return
						} else {
							logger.LogError(c, common.LogText("task plugin native submit presenter failed: %s", replyErr.Error()))
						}
					} else {
						logger.LogError(c, common.LogText("task plugin native submit presenter failed: %s", callErr.Error()))
					}
				} else {
					logger.LogError(c, common.LogText("encode task plugin native submit view failed: %s", valueErr.Error()))
				}
			} else {
				logger.LogError(c, common.LogText("build task plugin native submit view failed: %s", err.Error()))
			}
		}
	}
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint); ok && pinned.Protocol == "openai_video" && pinned.Operation.Name == "create" {
			diagnostics.present(outcome.Task, "openai_video_create")
			c.JSON(http.StatusOK, outcome.Task.ToOpenAIVideo())
			return
		}
	}
	createdAt := outcome.Task.CreatedAt
	if createdAt == 0 {
		createdAt = outcome.Task.SubmitTime
	}
	diagnostics.present(outcome.Task, "host_fallback")
	c.JSON(http.StatusOK, map[string]any{
		"id":         outcome.Task.TaskID,
		"task_id":    outcome.Task.TaskID,
		"status":     "queued",
		"model":      outcome.RelayInfo.OriginModelName,
		"created_at": createdAt,
	})
}

func respondTaskSubmissionError(c *gin.Context, taskErr *taskdto.TaskError) {
	service.RecordRequestPolicyTermination(c, taskSubmissionAPIError(taskErr))
	newTaskPluginSubmitDiagnostics(c).presentError(taskErr)
	// The client of a relayed event stream already has the vendor's events,
	// including any error event; nothing can follow them.
	if c.Writer.Written() {
		return
	}
	if middleware.RespondTaskPluginError(c, taskErr) {
		return
	}
	respondTaskError(c, taskErr)
}

func buildRelayRetryParam(c *gin.Context, info *relaycommon.RelayInfo) *service.RetryParam {
	modelName := info.OriginModelName
	if routedModel := common.GetContextKeyString(c, constant.ContextKeyUserModelRouteTarget); routedModel != "" {
		modelName = routedModel
	}
	group := info.TokenGroup
	executionGroups, _ := common.GetContextKeyType[[]string](c, constant.ContextKeyUserModelRouteGroups)
	if len(executionGroups) > 1 {
		group = "auto"
	} else if routedGroup := common.GetContextKeyString(c, constant.ContextKeyUserModelRouteGroup); routedGroup != "" {
		group = routedGroup
	}
	channelIds, _ := common.GetContextKeyType[[]int](c, constant.ContextKeyUserModelRouteChannel)
	return &service.RetryParam{
		Ctx:                 c,
		TokenGroup:          group,
		ModelName:           modelName,
		RequestPath:         c.Request.URL.Path,
		AllowedChannelIds:   channelIds,
		AllowedGroups:       executionGroups,
		CandidateFilter:     middleware.BuildChannelCandidateFilter(c, modelName, group),
		CandidateClassifier: middleware.BuildChannelCandidateClassifier(c, modelName, group),
		ClientGroupFilter: func(candidateGroup string) bool {
			return middleware.RequestPluginGroupAllowsClient(c, candidateGroup, modelName, "")
		},
		ClientChannelFilter: func(candidateGroup string, channel *model.Channel) bool {
			return middleware.RequestPluginChannelAllowsClient(c, channel, candidateGroup, modelName, "")
		},
		Retry: common.GetPointer(0),
	}
}

// respondTaskError 统一输出 Task 错误响应（含 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *taskdto.TaskError) {
	public := *taskErr
	public.Message = common.PublicErrorText(taskErr.Message)
	if taskErr.StatusCode == http.StatusTooManyRequests {
		if taskErr.Code == "rate_limit_exceeded" {
			if !taskErr.LocalError {
				public.Message = "rate_limit_exceeded"
			}
		} else {
			public.Message = i18n.T(c, i18n.MsgChannelUpstreamSaturated)
		}
	}
	c.JSON(public.StatusCode, &public)
}

// taskSubmissionAPIError adapts a task error for the shared relay error paths.
// TaskError.Error is nil for many local rejections, so fall back to the message.
func taskSubmissionAPIError(taskErr *taskdto.TaskError) *hosttypes.NewAPIError {
	if taskErr == nil {
		return nil
	}
	if apiErr, ok := errors.AsType[*hosttypes.NewAPIError](taskErr.Error); ok && apiErr != nil {
		return apiErr
	}
	if apiErr, ok := errors.AsType[*types.NewAPIError](taskErr.Error); ok && apiErr != nil {
		return hosttypes.FromRelayKitError(apiErr)
	}
	err := taskErr.Error
	if err == nil {
		err = errors.New(taskErr.Message)
	}
	if taskErr.LocalError {
		code := hosttypes.ErrorCode(taskErr.Code)
		if code == "" {
			code = hosttypes.ErrorCodeInvalidRequest
		}
		return hosttypes.NewErrorWithStatusCode(err, code, taskErr.StatusCode)
	}
	if taskErr.Code == string(hosttypes.ErrorCodeDoRequestFailed) {
		return hosttypes.NewErrorWithStatusCode(err, hosttypes.ErrorCodeDoRequestFailed, taskErr.StatusCode)
	}
	return hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseStatusCode, taskErr.StatusCode)
}

// decideTaskRetry is the single retry decision for task submissions. The
// reason is recorded in the request policy decision events of the log details.
func decideTaskRetry(c *gin.Context, taskErr *taskdto.TaskError, apiErr *hosttypes.NewAPIError, retryTimes int) service.PolicyDecision {
	stop := service.PolicyDecision{Action: "stop", Source: "system"}
	retry := service.PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "system"}
	skipRetry := apiErr != nil && !hosttypes.IsChannelError(apiErr) && hosttypes.IsSkipRetryError(apiErr)
	switch {
	case taskErr == nil:
		stop.Reason = "request_completed"
	case service.QuotaCooldownApplied(c, apiErr):
		stop.Reason, stop.Source = "quota_cooldown", "upstream"
	case taskErr.NoRetry:
		stop.Reason = "task_accepted"
	case requestplugin.Stopped(taskErr):
		stop.Reason, stop.Source = "local_rejection", "plugin"
	case taskErr.LocalError && taskErr.Code == string(hosttypes.ErrorCodePromptAuditUnavailable):
		stop.Reason = "local_rejection"
	case skipRetry:
		if taskErr.LocalError {
			stop.Reason = "local_rejection"
		} else {
			stop.Reason = "non_retryable_error"
		}
	case service.ShouldSkipRetryAfterChannelAffinityFailure(c):
		stop.Reason, stop.Source = "strict_session", "session_rule"
		if source := service.RequestPolicy(c).SessionModeSource; source != "" {
			stop.Source = source
		}
	case retryTimes <= 0:
		stop.Reason, stop.Source = "attempt_budget_exhausted", "global"
	case service.GetChannelConstraints(c).SuppressesRetry():
		stop.Reason, stop.Source = "pinned_channel", "channel_constraint"
	case taskErr.StatusCode == http.StatusTooManyRequests, taskErr.StatusCode == 307:
		return retry
	case taskErr.StatusCode/100 == 5:
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			stop.Reason = "system_retry_exclusion"
			break
		}
		return retry
	case taskErr.StatusCode == http.StatusBadRequest, taskErr.StatusCode == 408:
		// azure处理超时不重试
		stop.Reason = "status_not_retryable"
	case taskErr.LocalError:
		stop.Reason = "local_rejection"
	case taskErr.StatusCode/100 == 2:
		stop.Reason = "system_retry_exclusion"
	default:
		return retry
	}
	return stop
}
