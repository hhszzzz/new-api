package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// structuredTaskUpstreamError projects only fields the native presenter may
// see. Free-form upstream text must never enter a TaskError or its logs.
func structuredTaskUpstreamError(resp *http.Response) *dto.TaskUpstreamError {
	if resp == nil {
		return nil
	}
	upstream := &dto.TaskUpstreamError{Status: resp.StatusCode}
	if values := resp.Header.Values("Retry-After"); len(values) == 1 {
		value := strings.Trim(values[0], " \t")
		if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
			upstream.RetryAfter = strconv.FormatUint(seconds, 10)
		} else if date, err := http.ParseTime(value); err == nil {
			upstream.RetryAfter = date.UTC().Format(http.TimeFormat)
		}
	}
	if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusUnprocessableEntity {
		return upstream
	}
	if resp.Body == nil {
		return upstream
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, jsplugin.MaxRejectedBodyBytes+1))
	if err != nil || len(body) > jsplugin.MaxRejectedBodyBytes {
		return upstream
	}
	var fields map[string]json.RawMessage
	if common.Unmarshal(body, &fields) != nil {
		return upstream
	}
	raw, present := fields["code"]
	if !present {
		var nested map[string]json.RawMessage
		if common.Unmarshal(fields["error"], &nested) != nil {
			return upstream
		}
		raw = nested["code"]
	}
	// An arbitrary identifier can itself be a credential. Only accept
	// signed 32-bit integers and a fixed vocabulary of public error names.
	if code, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 32); err == nil {
		upstream.Code = int32(code)
	} else {
		var name string
		if common.Unmarshal(raw, &name) == nil {
			switch name {
			case "invalid_request_error", "invalid_parameter", "invalid_value", "content_policy_violation":
				upstream.Code = name
			}
		}
	}
	return upstream
}

type TaskSubmitResult struct {
	UpstreamTaskID string
	TaskData       []byte
	ClientResponse any
	Platform       constant.TaskPlatform
	Quota          int
	Immediate      *relaycommon.TaskInfo
	PluginState    []byte
	//PerCallPrice   types.PriceData
}

// ResolveOriginTask 处理基于已有任务的提交（remix / continuation）：
// 查找原始任务、从中提取模型名称、将渠道锁定到原始任务的渠道
// （通过 info.LockedChannel，重试时复用同一渠道并轮换 key），
// 以及提取 OtherRatios（时长、分辨率）。
// 该函数在控制器的重试循环之前调用一次，其结果通过 info 字段和上下文持久化。
func ResolveOriginTask(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	// 检测 remix action
	path := c.Request.URL.Path
	if strings.Contains(path, "/v1/videos/") && strings.HasSuffix(path, "/remix") {
		info.Action = constant.TaskActionRemix
	}

	// 提取 remix 任务的 video_id
	if info.Action == constant.TaskActionRemix {
		videoID := c.Param("video_id")
		if strings.TrimSpace(videoID) == "" {
			return service.TaskErrorWrapperLocal(fmt.Errorf("video_id is required"), "invalid_request", http.StatusBadRequest)
		}
		info.OriginTaskID = videoID
	}

	if info.OriginTaskID == "" {
		return nil
	}

	// 查找原始任务
	originTask, exist, err := model.GetByTaskId(info.UserId, info.OriginTaskID)
	if err != nil {
		return service.TaskErrorWrapper(err, "get_origin_task_failed", http.StatusInternalServerError, common.UpstreamAddresses(c)...)
	}
	if !exist {
		return service.TaskErrorWrapperLocal(errors.New("task_origin_not_exist"), "task_not_exist", http.StatusBadRequest)
	}

	// 从原始任务推导模型名称
	if info.OriginModelName == "" {
		originModelName, err := resolveTrustedOriginModelName(originTask.Properties)
		if err != nil {
			return service.TaskErrorWrapperLocal(err, "task_origin_model_unavailable", http.StatusBadRequest)
		}
		info.OriginModelName = originModelName
	}

	if originTask.PrivateData.ModelRouteSnapshotVersion > 0 {
		info.OriginRouteSnapshotVersion = originTask.PrivateData.ModelRouteSnapshotVersion
		info.UserModelRouteId = 0
		info.RouteTargetModelName = ""
		info.RouteExecutionGroup = ""
		clearOriginRouteContext(c)
		if originTask.PrivateData.UserModelRouteId > 0 {
			targetModel := strings.TrimSpace(originTask.PrivateData.RouteTargetModelName)
			executionGroup := strings.TrimSpace(originTask.PrivateData.RouteExecutionGroup)
			if targetModel == "" || executionGroup == "" || originTask.ChannelId <= 0 {
				return service.TaskErrorWrapperLocal(errors.New("task route snapshot is incomplete"), "task_origin_route_unavailable", http.StatusBadRequest)
			}
			info.UserModelRouteId = originTask.PrivateData.UserModelRouteId
			info.RouteTargetModelName = targetModel
			info.RouteExecutionGroup = executionGroup
			common.SetContextKey(c, constant.ContextKeyUserModelRouteId, info.UserModelRouteId)
			common.SetContextKey(c, constant.ContextKeyUserModelRouteTarget, targetModel)
			common.SetContextKey(c, constant.ContextKeyUserModelRouteGroup, executionGroup)
			common.SetContextKey(c, constant.ContextKeyUserModelRouteGroups, []string{executionGroup})
			common.SetContextKey(c, constant.ContextKeyUserModelRouteChannel, []int{originTask.ChannelId})
			if common.GetContextKeyString(c, constant.ContextKeyUsingGroup) == "auto" {
				common.SetContextKey(c, constant.ContextKeyAutoGroup, executionGroup)
			}
		} else if strings.TrimSpace(originTask.PrivateData.RouteTargetModelName) != "" ||
			strings.TrimSpace(originTask.PrivateData.RouteExecutionGroup) != "" {
			return service.TaskErrorWrapperLocal(errors.New("task route snapshot is inconsistent"), "task_origin_route_unavailable", http.StatusBadRequest)
		}
	}

	// 锁定到原始任务的渠道（重试时复用同一渠道，轮换 key）。具体的
	// 上下文初始化由控制器在路由校验后完成，避免在这里绕过用户渠道池。
	ch, err := model.GetChannelById(originTask.ChannelId, true)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "channel_not_found", http.StatusBadRequest)
	}
	if ch.Status != common.ChannelStatusEnabled {
		return service.TaskErrorWrapperLocal(errors.New("the channel of the origin task is disabled"), "task_channel_disable", http.StatusBadRequest)
	}
	info.LockedChannel = ch

	// 提取 remix 参数（时长、分辨率 → OtherRatios）
	if info.Action == constant.TaskActionRemix {
		if originTask.PrivateData.BillingContext != nil {
			// 新的 remix 逻辑：直接从原始任务的 BillingContext 中提取 OtherRatios（如果存在）
			for s, f := range originTask.PrivateData.BillingContext.OtherRatios {
				info.PriceData.AddOtherRatio(s, f)
			}
		} else {
			// 旧的 remix 逻辑：直接从 task data 解析 seconds 和 size（如果存在）
			var taskData map[string]any
			_ = common.Unmarshal(originTask.Data, &taskData)
			secondsStr, _ := taskData["seconds"].(string)
			seconds, _ := strconv.Atoi(secondsStr)
			if seconds <= 0 {
				seconds = 4
			}
			// 历史任务数据可能包含未经校验的时长，作为计费乘数前必须钳制
			if seconds > relaycommon.MaxTaskDurationSeconds {
				seconds = relaycommon.MaxTaskDurationSeconds
			}
			sizeStr, _ := taskData["size"].(string)
			info.PriceData.AddOtherRatio("seconds", float64(seconds))
			info.PriceData.AddOtherRatio("size", 1)
			if sizeStr == "1792x1024" || sizeStr == "1024x1792" {
				info.PriceData.AddOtherRatio("size", 1.666667)
			}
		}
	}

	return nil
}

func clearOriginRouteContext(c *gin.Context) {
	if c == nil || c.Keys == nil {
		return
	}
	for _, key := range []constant.ContextKey{
		constant.ContextKeyUserModelRouteId,
		constant.ContextKeyUserModelRouteTarget,
		constant.ContextKeyUserModelRouteGroup,
		constant.ContextKeyUserModelRouteGroups,
		constant.ContextKeyUserModelRouteChannel,
		constant.ContextKeyAutoGroup,
	} {
		delete(c.Keys, string(key))
	}
}

func resolveTrustedOriginModelName(properties model.Properties) (string, error) {
	if strings.TrimSpace(properties.OriginModelName) == "" {
		return "", errors.New("origin task does not contain a trusted original model")
	}
	return properties.OriginModelName, nil
}

// ApplyChannelPin copies plugin-declared origin-task facts from the prepare
// context onto RelayInfo and, when the resolved pin retries on the same
// channel, writes LockedChannel. ResolveOriginTask is unchanged.
func ApplyChannelPin(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	return service.ApplyTaskChannelPin(c, info)
}

// ApplyOriginTaskAffinity is the compatibility name for ApplyChannelPin.
func ApplyOriginTaskAffinity(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	return ApplyChannelPin(c, info)
}

// RelayTaskSubmit 完成 task 提交的全部流程（每次尝试调用一次）：
// 刷新渠道元数据 → 确定 platform/adaptor → 验证请求 →
// 估算计费(EstimateBilling) → 计算价格 → 预扣费（重试时补足差额）→
// 构建/发送/解析上游请求 → 提交后计费调整(AdjustBillingOnSubmit)。
// 共享控制器编排负责未落库退款、最终额度预留、落库和结算。
func RelayTaskSubmit(c *gin.Context, info *relaycommon.RelayInfo) (result *TaskSubmitResult, taskErr *dto.TaskError) {
	defer func() {
		taskErr = sanitizeTaskErrorForPublic(c, taskErr, info)
	}()
	info.InitChannelMeta(c)

	// The attempt's late request plugins see the client body before it is
	// validated and priced; a changed body is decoded again.
	if changed, apiErr := requestplugin.TaskAttempt(c, info); apiErr != nil {
		return nil, requestplugin.TaskError(apiErr)
	} else if changed {
		if taskErr := middleware.RefreshTaskPluginRequest(c); taskErr != nil {
			return nil, taskErr
		}
		if auditErr := service.ReinspectTaskPromptAfterRequestProcessing(c, string(info.RelayFormat), info.OriginModelName); auditErr != nil {
			service.RecordRelayErrorLog(c, info.ChannelId, auditErr, info)
			return nil, requestplugin.TaskError(auditErr)
		}
	}

	// 1. 确定 platform → 创建适配器 → 验证请求
	platform := constant.TaskPlatform(c.GetString("platform"))
	if platform == "" {
		platform = GetTaskPlatform(c)
	}
	platform, adaptor := getTaskAdaptorForRequest(c, platform)
	if adaptor == nil {
		code, message := TaskPlatformUnavailableError(platform)
		return nil, service.TaskErrorWrapperLocal(errors.New(message), code, http.StatusBadRequest)
	}
	// buildSubmitRequest runs during validation and the unreleased plugin
	// contract exposes this host-generated id to that hook.
	if info.PublicTaskID == "" {
		info.PublicTaskID = model.GenerateTaskID()
	}
	adaptor.Init(info)
	// Plugin submit hooks run during ValidateRequestAndSetAction and cache the
	// upstream body. OriginModelName is already seeded on that line (protocol
	// resolved_task_model, legacy submit, or GenRelayInfo original_model), so
	// map before validation. The empty-name CoverTaskActionToModelName
	// synthesis happens after validate and cannot move; skip the late block
	// when early mapping ran so a chain is never applied twice.
	mappedBeforeValidate := info.OriginModelName != ""
	if mappedBeforeValidate {
		info.UpstreamModelName = info.OriginModelName
		if err := helper.ModelMappedHelper(c, info, nil); err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
		}
	}
	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return nil, taskErr
	}

	// 2. 确定模型名称
	modelName := info.OriginModelName
	if modelName == "" {
		modelName = service.CoverTaskActionToModelName(platform, info.Action)
	}

	if !mappedBeforeValidate {
		info.OriginModelName = modelName
		info.UpstreamModelName = modelName
		if err := helper.ModelMappedHelper(c, info, nil); err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
		}
	}

	// 4. 价格计算：基础模型价格。重试可能换了插件或渠道，每次尝试都重新定价，
	//    不沿用上一次尝试的表达式快照。
	info.OriginModelName = modelName
	info.TieredBillingSnapshot = nil
	var priceData types.PriceData
	var err error
	pluginKey := c.GetString("task_plugin_key")
	pinnedValue, _ := c.Get(jsplugin.ContextKeyPinnedPlugin)
	pinnedPlugin, _ := pinnedValue.(jsplugin.PinnedPlugin)
	if pinnedPlugin.Plugin != nil {
		pluginKey = pinnedPlugin.Plugin.Meta.Key
	}
	relaysModel := pinnedPlugin.Plugin != nil && pinnedPlugin.Plugin.Meta.RelaysModel(modelName)
	price := billing_setting.ResolveTaskPrice(pluginKey, modelName, info.UpstreamModelName, relaysModel)
	info.TaskPriceSource, info.TaskPriceModel = price.Source, price.Model
	exprStr := price.Expression
	modelMultiplier := 1.0
	if price.Source == billing_setting.TaskSourcePlugin {
		modelMultiplier = billing_setting.GetPluginBillingMultiplier(pluginKey, price.Model)
	} else if price.Source == billing_setting.TaskSourceModel {
		modelMultiplier = billing_setting.GetModelMultiplier(price.Model)
	}
	if price.Tiered {
		provider, supported := adaptor.(channel.TaskUsageFactsProvider)
		if billingexpr.UsesFixedPricing(exprStr) {
			return nil, service.TaskErrorWrapper(fmt.Errorf("fixed pricing is not supported for task usage expressions"), "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
		if !price.HasExpression || !supported {
			return nil, service.TaskErrorWrapper(fmt.Errorf("task model %s has no usage expression or meter", modelName), "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
		var schema map[string]jsplugin.UsageFieldSchema
		if pinnedPlugin.Plugin != nil {
			schema, _ = pinnedPlugin.Plugin.Meta.UsageForModels(info.UpstreamModelName, modelName)
		}
		// Keep accepting previously saved single-provider expressions when a
		// plugin narrows its schema. Shared providers require an exact match.
		switch price.Issue(relaysModel, schema) {
		case billing_setting.TaskPriceMissing:
			err = errors.New(i18n.T(c, i18n.MsgRelayTaskPriceNotConfigured, map[string]any{"Model": modelName, "Plugin": pluginKey}))
			return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		case billing_setting.TaskPriceIncompatible:
			if pinnedPlugin.Plugin != nil && (pinnedPlugin.Generation.SharedModel(modelName) || pinnedPlugin.Generation.SharedModel(info.UpstreamModelName)) {
				return nil, service.TaskErrorWrapper(fmt.Errorf("task model %s pricing is not configured for plugin %s", modelName, pluginKey), "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
			}
		}
		var facts map[string]any
		if validatedProvider, ok := adaptor.(channel.TaskValidatedUsageFactsProvider); ok {
			facts, err = validatedProvider.ExtractUsageFactsValidated(c, info)
			if err != nil {
				return nil, service.TaskErrorWrapperLocal(err, "plugin_usage_invalid", http.StatusBadRequest)
			}
		} else {
			facts = provider.ExtractUsageFacts(c, info)
		}
		cost, trace, runErr := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
		if runErr != nil || cost < 0 {
			if runErr == nil {
				runErr = fmt.Errorf("negative task expression result")
			}
			return nil, service.TaskErrorWrapper(runErr, "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
		cost *= modelMultiplier
		if trace.FixedPrice != nil {
			fixedPrice := *trace.FixedPrice * modelMultiplier
			trace.FixedPrice = &fixedPrice
		}
		groupRatioInfo := helper.HandleGroupRatio(c, info)
		quotaPerUnit := common.GetQuotaPerUnit()
		quota, clamp := common.QuotaRoundChecked(cost * quotaPerUnit * groupRatioInfo.GroupRatio)
		noteTaskQuotaClamp(info, clamp)
		priceData = types.PriceData{Quota: quota, QuotaToPreConsume: quota, GroupRatioInfo: groupRatioInfo}
		info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{BillingMode: billing_setting.BillingModeTieredExpr, ModelName: modelName, ExprString: exprStr, ExprHash: billingexpr.ExprHashString(exprStr), ModelMultiplier: common.GetPointer(modelMultiplier), GroupRatio: groupRatioInfo.GroupRatio, EstimatedQuotaBeforeGroup: cost * quotaPerUnit, EstimatedQuotaAfterGroup: quota, EstimatedTier: trace.MatchedTier, QuotaPerUnit: quotaPerUnit, ExprVersion: billingexpr.ExprVersion(exprStr), TaskUsageBilling: true, UsageFacts: facts}
	} else {
		priceData, err = helper.ModelPriceHelperPerCall(c, info)
		if err == nil && relaysModel && !priceData.UsePrice {
			err = errors.New(i18n.T(c, i18n.MsgRelayTaskPriceNotConfigured, map[string]any{"Model": modelName, "Plugin": pluginKey}))
		}
		if err != nil {
			return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
	}
	info.PriceData = priceData

	// 5. 计费估算：让适配器根据用户请求提供 OtherRatios（时长、分辨率等）
	//    必须在 ModelPriceHelperPerCall 之后调用（它会重建 PriceData）。
	//    ResolveOriginTask 可能已在 remix 路径中预设了 OtherRatios，此处合并。
	if info.TieredBillingSnapshot == nil {
		var estimatedRatios map[string]float64
		if validatedProvider, ok := adaptor.(channel.TaskValidatedBillingProvider); ok {
			estimatedRatios, err = validatedProvider.EstimateBillingValidated(c, info)
			if err != nil {
				return nil, service.TaskErrorWrapperLocal(err, "plugin_usage_invalid", http.StatusBadRequest)
			}
		} else {
			estimatedRatios = adaptor.EstimateBilling(c, info)
		}
		if len(estimatedRatios) > 0 {
			for k, v := range estimatedRatios {
				info.PriceData.AddOtherRatio(k, v)
			}
		}
	}

	// 6. 将 OtherRatios 应用到基础额度（饱和转换，防止溢出成负数）
	if info.TieredBillingSnapshot == nil && !common.StringsContains(constant.TaskPricePatches, modelName) {
		quotaWithRatios := info.PriceData.ApplyOtherRatiosToFloat(float64(info.PriceData.Quota))
		quota, clamp := common.QuotaFromFloatChecked(quotaWithRatios)
		info.PriceData.Quota = quota
		noteTaskQuotaClamp(info, clamp)
	}

	// 7. 预扣费：首次尝试创建计费会话；重试时会话已存在，换到更贵的渠道要在
	//    发起上游请求前补足预扣，余额不足就不发请求。
	// Only the internal channel probe sets IsChannelTest. It evaluates the
	// same request and completion facts, without opening a billing session.
	if info.IsChannelTest {
		endpoint, ok := common.GetContextKeyType[jsplugin.PinnedEndpoint](c, jsplugin.ContextKeyPinnedEndpoint)
		if !ok || endpoint.Protocol != jsplugin.ProtocolOpenAIImage || endpoint.Plugin == nil || endpoint.Plugin != pinnedPlugin.Plugin || info.Billing != nil {
			return nil, service.TaskErrorWrapperLocal(errors.New("Channel tests only support synchronous image generation for task endpoints"), "plugin_request_invalid", http.StatusBadRequest)
		}
	} else if info.Billing != nil || !info.PriceData.FreeModel {
		info.ForcePreConsume = true
		if apiErr := service.PreConsumeBilling(c, info.PriceData.Quota, info); apiErr != nil {
			return nil, service.TaskErrorFromAPIError(apiErr)
		}
	}

	// 8. 构建请求体
	requestBody, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "build_request_failed", http.StatusInternalServerError, common.UpstreamAddresses(c)...)
	}
	// The egress request plugins check the body the attempt sends; the
	// reservation of a stopped attempt is refunded.
	requestBody, apiErr := requestplugin.TaskEgress(c, info, requestBody)
	if apiErr != nil {
		taskErr := requestplugin.TaskError(apiErr)
		if !requestplugin.Stopped(taskErr) {
			service.RecordRelayErrorLog(c, info.ChannelId, apiErr, info)
		}
		return nil, taskErr
	}

	// 9. 发送请求
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "do_request_failed", http.StatusInternalServerError, common.UpstreamAddresses(c)...)
	}
	if resp == nil {
		return nil, service.TaskErrorWrapperLocal(errors.New("upstream returned an empty response"), "fail_to_fetch_task", http.StatusBadGateway)
	}
	defer resp.Body.Close()
	// Any 2xx is a successful submission: task APIs commonly answer 201 Created
	// or 202 Accepted, and parseSubmitResponse receives the exact status code.
	if resp.StatusCode/100 != 2 {
		pinned, _ := common.GetContextKeyType[jsplugin.PinnedRoute](c, jsplugin.ContextKeyPinnedRoute)
		if pinned.Route.Type == jsplugin.RouteTypeSubmit && pinned.Route.UpstreamError == jsplugin.RouteUpstreamErrorStructured {
			return nil, &dto.TaskError{
				Code: "fail_to_fetch_task", StatusCode: resp.StatusCode,
				Error:    fmt.Errorf("task submission returned HTTP %d", resp.StatusCode),
				Upstream: structuredTaskUpstreamError(resp),
			}
		}
		responseBody, _ := io.ReadAll(resp.Body)
		return nil, service.TaskErrorWrapper(errors.New(string(responseBody)), "fail_to_fetch_task", resp.StatusCode, common.UpstreamAddresses(c)...)
	}

	// 10. Parse only. The controller presents the response after the durable
	// task barrier and billing settlement.
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	if taskErr != nil {
		return nil, taskErr
	}
	if parsed == nil {
		return nil, service.TaskErrorWrapperLocal(errors.New("task adaptor returned an empty response"), "plugin_submit_response_invalid", http.StatusBadGateway)
	}

	// 11. 提交后计费调整：让适配器根据上游实际返回调整 OtherRatios
	finalQuota := info.PriceData.Quota
	if parsed.Immediate != nil && parsed.Immediate.Status == model.TaskStatusFailure {
		finalQuota = 0
	} else if snap := info.TieredBillingSnapshot; snap != nil {
		if parsed.Immediate != nil && parsed.Immediate.Status == model.TaskStatusSuccess && len(parsed.Immediate.UsageFacts) > 0 {
			settlement, facts, err := service.EvaluateTaskCompletionUsage(snap, parsed.Immediate.UsageFacts)
			if err != nil {
				logger.LogWarn(c, common.LogText("task immediate usage settlement failed; retaining reserved quota: %v", err))
			} else {
				finalQuota = settlement.ActualQuotaAfterGroup
				snap.UsageFacts = facts
				snap.EstimatedTier = settlement.MatchedTier
				noteTaskQuotaClamp(info, settlement.Clamp)
			}
		}
	} else {
		if adjustedRatios := adaptor.AdjustBillingOnSubmit(info, parsed.TaskData); len(adjustedRatios) > 0 {
			if adjustedQuota, ok := recalcQuotaFromRatios(info, adjustedRatios); ok {
				// 基于调整后的 ratios 重新计算 quota
				finalQuota = adjustedQuota
				info.PriceData.ReplaceOtherRatios(adjustedRatios)
				info.PriceData.Quota = finalQuota
			}
		}
	}

	info.PriceData.Quota = finalQuota

	return &TaskSubmitResult{
		UpstreamTaskID: parsed.UpstreamTaskID,
		TaskData:       parsed.TaskData,
		ClientResponse: parsed.ClientResponse,
		Platform:       platform,
		Quota:          finalQuota,
		Immediate:      parsed.Immediate,
		PluginState:    parsed.PluginState,
	}, nil
}

func sanitizeTaskErrorForPublic(c *gin.Context, taskErr *dto.TaskError, info *relaycommon.RelayInfo) *dto.TaskError {
	if taskErr == nil || info == nil {
		return taskErr
	}

	taskErr.Message = taskcommon.RedactModelRoutingText(taskErr.Message, info.OriginModelName, info.RouteTargetModelName, info.UpstreamModelName)
	lowerMessage := strings.ToLower(taskErr.Message)
	if strings.Contains(lowerMessage, "post") || strings.Contains(lowerMessage, "dial") || strings.Contains(lowerMessage, "http") {
		taskErr.Message = common.MaskSensitiveInfo(taskErr.Message, common.UpstreamAddresses(c)...)
	}
	taskErr.Code = taskcommon.RedactModelRoutingText(taskErr.Code, info.OriginModelName, info.RouteTargetModelName, info.UpstreamModelName)
	if taskErr.Data == nil {
		return taskErr
	}

	data, err := common.Marshal(taskErr.Data)
	if err != nil {
		taskErr.Data = nil
		return taskErr
	}
	sanitizedData, err := taskcommon.SanitizePublicTaskErrorData(data, info.OriginModelName, info.RouteTargetModelName, info.UpstreamModelName)
	if err != nil {
		taskErr.Data = nil
		return taskErr
	}
	taskErr.Data = json.RawMessage(common.MaskSensitiveInfo(string(sanitizedData), common.UpstreamAddresses(c)...))
	return taskErr
}

// recalcQuotaFromRatios 根据 adjustedRatios 重新计算 quota。
// 公式: baseQuota × ∏(ratio) — 其中 baseQuota 是不含 OtherRatios 的基础额度。
func recalcQuotaFromRatios(info *relaycommon.RelayInfo, ratios map[string]float64) (int, bool) {
	// 从 PriceData 获取不含 OtherRatios 的基础价格
	baseQuota := info.PriceData.RemoveOtherRatiosFromFloat(float64(info.PriceData.Quota))
	priceData := info.PriceData
	if !priceData.ReplaceOtherRatios(ratios) {
		return 0, false
	}
	// 应用新的 ratios
	result := priceData.ApplyOtherRatiosToFloat(baseQuota)
	quota, clamp := common.QuotaFromFloatChecked(result)
	noteTaskQuotaClamp(info, clamp)
	return quota, true
}

// noteTaskQuotaClamp records the first quota saturation event onto the task's
// RelayInfo so LogTaskConsumption can surface it on the submit log's
// admin_info. First non-nil clamp wins.
func noteTaskQuotaClamp(info *relaycommon.RelayInfo, clamp *common.QuotaClamp) {
	if clamp == nil || info == nil {
		return
	}
	if info.QuotaClamp == nil {
		info.QuotaClamp = clamp
	}
}

var fetchRespBuilders = map[int]func(c *gin.Context) (respBody []byte, taskResp *dto.TaskError){
	relayconstant.RelayModeSunoFetch:      sunoFetchRespBodyBuilder,
	relayconstant.RelayModeSunoFetchByID:  sunoFetchByIDRespBodyBuilder,
	relayconstant.RelayModeVideoFetchByID: videoFetchByIDRespBodyBuilder,
}

type TaskDtoAudience uint8

const (
	// TaskDtoAudiencePublic is used by user-facing and API-token task queries.
	// Model routing is an administrative detail and is removed from this view.
	TaskDtoAudiencePublic TaskDtoAudience = iota
	// TaskDtoAudienceAdmin is reserved for administrator/root management views.
	TaskDtoAudienceAdmin
)

func RelayTaskFetch(c *gin.Context, relayMode int) (taskResp *dto.TaskError) {
	respBuilder, ok := fetchRespBuilders[relayMode]
	if !ok {
		return service.TaskErrorWrapperLocal(errors.New("invalid_relay_mode"), "invalid_relay_mode", http.StatusBadRequest)
	}

	respBody, taskErr := respBuilder(c)
	if taskErr != nil {
		return taskErr
	}
	if len(respBody) == 0 {
		respBody = []byte("{\"code\":\"success\",\"data\":null}")
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	_, err := io.Copy(c.Writer, bytes.NewBuffer(respBody))
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "copy_response_body_failed", http.StatusInternalServerError)
		return
	}
	return
}

func sunoFetchRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	userId := c.GetInt("id")
	var condition = struct {
		IDs    []any  `json:"ids"`
		Action string `json:"action"`
	}{}
	err := c.BindJSON(&condition)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "invalid_request", http.StatusBadRequest)
		return
	}
	var tasks []any
	if len(condition.IDs) > 0 {
		taskModels, err := model.GetByTaskIds(userId, condition.IDs)
		if err != nil {
			taskResp = service.TaskErrorWrapper(err, "get_tasks_failed", http.StatusInternalServerError)
			return
		}
		for _, task := range taskModels {
			tasks = append(tasks, TaskModel2Dto(task, TaskDtoAudiencePublic))
		}
	} else {
		tasks = make([]any, 0)
	}
	respBody, err = common.Marshal(dto.TaskResponse[[]any]{
		Code: "success",
		Data: tasks,
	})
	return
}

func sunoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("id")
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: TaskModel2Dto(originTask, TaskDtoAudiencePublic),
	})
	return
}

func videoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("task_id")
	if taskId == "" {
		taskId = c.GetString("task_id")
	}
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist || !originTask.ResultRetrievable() {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	isOpenAIVideoAPI := strings.HasPrefix(c.Request.URL.Path, "/v1/videos/")

	// Gemini/Vertex 支持实时查询：用户 fetch 时直接从上游拉取最新状态
	if realtimeResp := tryRealtimeFetch(originTask, isOpenAIVideoAPI); len(realtimeResp) > 0 {
		respBody = realtimeResp
		return
	}

	// OpenAI Video API 格式: 走各 adaptor 的 ConvertToOpenAIVideo
	if isOpenAIVideoAPI {
		adaptor := GetTaskAdaptor(originTask.Platform)
		if adaptor == nil {
			taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("invalid channel id: %d", originTask.ChannelId), "invalid_channel_id", http.StatusBadRequest)
			return
		}
		if converter, ok := adaptor.(channel.OpenAIVideoConverter); ok {
			openAIVideoData, err := converter.ConvertToOpenAIVideo(originTask)
			if err != nil {
				taskResp = service.TaskErrorWrapper(err, "convert_to_openai_video_failed", http.StatusInternalServerError)
				return
			}
			respBody, err = taskcommon.SanitizePublicTaskData(
				openAIVideoData,
				originTask.Properties.OriginModelName,
				originTask.PrivateData.RouteTargetModelName,
				originTask.Properties.UpstreamModelName,
			)
			if err != nil {
				taskResp = service.TaskErrorWrapper(err, "sanitize_openai_video_failed", http.StatusInternalServerError)
				return
			}
			return
		}
		taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("not_implemented:%s", originTask.Platform), "not_implemented", http.StatusNotImplemented)
		return
	}

	// 通用 TaskDto 格式
	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: TaskModel2Dto(originTask, TaskDtoAudiencePublic),
	})
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "marshal_response_failed", http.StatusInternalServerError)
	}
	return
}

// tryRealtimeFetch 尝试从上游实时拉取 Gemini/Vertex 任务状态。
// 仅当渠道类型为 Gemini 或 Vertex 时触发；其他渠道或出错时返回 nil。
// 当非 OpenAI Video API 时，还会构建自定义格式的响应体。
func tryRealtimeFetch(task *model.Task, isOpenAIVideoAPI bool) []byte {
	channelModel, err := model.GetChannelById(task.ChannelId, true)
	if err != nil {
		return nil
	}
	if channelModel.Type != constant.ChannelTypeVertexAi && channelModel.Type != constant.ChannelTypeGemini {
		return nil
	}

	baseURL := constant.GetChannelBaseURL(channelModel.Type)
	if channelModel.GetBaseURL() != "" {
		baseURL = channelModel.GetBaseURL()
	}
	proxy := channelModel.GetSetting().Proxy
	adaptor := GetTaskAdaptor(constant.TaskPlatform(strconv.Itoa(channelModel.Type)))
	if adaptor == nil {
		return nil
	}
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType:     channelModel.Type,
		ChannelId:       channelModel.Id,
		ChannelBaseUrl:  baseURL,
		ApiKey:          channelModel.Key,
		ChannelSetting:  channelModel.GetSetting(),
		HeadersOverride: channelModel.GetHeaderOverride(),
	}})

	resp, err := adaptor.FetchTask(baseURL, channelModel.Key, task, proxy)
	if err != nil || resp == nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	ti, err := adaptor.ParseTaskResult(task, resp, body)
	if err != nil || ti == nil {
		return nil
	}

	snap := task.Snapshot()
	status := model.TaskStatus(ti.Status)
	finished := status == model.TaskStatusSuccess || status == model.TaskStatusFailure
	if finished && snap.Status != model.TaskStatusSuccess && snap.Status != model.TaskStatusFailure {
		// Finishing a task settles or refunds it. Let the poller record the
		// final status, as it does for every other task, so that happens once.
		upstreamID := task.GetUpstreamTaskID()
		_ = service.UpdateVideoTasks(context.Background(), task.Platform,
			map[int][]string{task.ChannelId: {upstreamID}}, map[string]*model.Task{upstreamID: task})
	} else {
		// 将上游最新状态更新到 task
		if ti.Status != "" {
			task.Status = status
		}
		if ti.Progress != "" {
			task.Progress = ti.Progress
		}
		if strings.HasPrefix(ti.Url, "data:") {
			// data: URI — kept in Data, not ResultURL
		} else if ti.Url != "" {
			task.PrivateData.ResultURL = ti.Url
		} else if task.Status == model.TaskStatusSuccess {
			// No URL from adaptor — construct proxy URL using public task ID
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		}

		if !snap.Equal(task.Snapshot()) {
			_, _ = task.UpdateWithStatus(snap.Status)
		}
	}

	// OpenAI Video API 由调用者的 ConvertToOpenAIVideo 分支处理
	if isOpenAIVideoAPI {
		return nil
	}

	// 非 OpenAI Video API: 构建自定义格式响应
	format := detectVideoFormat(body)
	out := map[string]any{
		"error":    nil,
		"format":   format,
		"metadata": nil,
		"status":   mapTaskStatusToSimple(task.Status),
		"task_id":  task.TaskID,
		"url": taskcommon.RedactModelRoutingText(
			task.GetResultURL(),
			task.Properties.OriginModelName,
			task.PrivateData.RouteTargetModelName,
			task.Properties.UpstreamModelName,
		),
	}
	respBody, _ := common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: out,
	})
	return respBody
}

// detectVideoFormat 从 Gemini/Vertex 原始响应中探测视频格式
func detectVideoFormat(rawBody []byte) string {
	var raw map[string]any
	if err := common.Unmarshal(rawBody, &raw); err != nil {
		return "mp4"
	}
	respObj, ok := raw["response"].(map[string]any)
	if !ok {
		return "mp4"
	}
	vids, ok := respObj["videos"].([]any)
	if !ok || len(vids) == 0 {
		return "mp4"
	}
	v0, ok := vids[0].(map[string]any)
	if !ok {
		return "mp4"
	}
	mt, ok := v0["mimeType"].(string)
	if !ok || mt == "" || strings.Contains(mt, "mp4") {
		return "mp4"
	}
	return mt
}

// mapTaskStatusToSimple 将内部 TaskStatus 映射为简化状态字符串
func mapTaskStatusToSimple(status model.TaskStatus) string {
	switch status {
	case model.TaskStatusSuccess:
		return "succeeded"
	case model.TaskStatusFailure:
		return "failed"
	case model.TaskStatusQueued, model.TaskStatusSubmitted:
		return "queued"
	default:
		return "processing"
	}
}

func TaskModel2Dto(task *model.Task, audience TaskDtoAudience) *dto.TaskDto {
	properties := task.Properties
	taskData := task.Data
	failReason := task.FailReason
	resultURL := task.GetResultURL()
	if audience != TaskDtoAudienceAdmin {
		properties.UpstreamModelName = ""
		properties.Input = taskcommon.RedactModelRoutingText(properties.Input, properties.OriginModelName, task.PrivateData.RouteTargetModelName, task.Properties.UpstreamModelName)
		failReason = common.PublicErrorText(taskcommon.RedactModelRoutingText(failReason, properties.OriginModelName, task.PrivateData.RouteTargetModelName, task.Properties.UpstreamModelName))
		resultURL = common.PublicErrorText(taskcommon.RedactModelRoutingText(resultURL, properties.OriginModelName, task.PrivateData.RouteTargetModelName, task.Properties.UpstreamModelName))

		maskTaskErrorData := task.Status == model.TaskStatusFailure
		if !maskTaskErrorData && len(task.Data) > 0 {
			var envelope struct {
				Error json.RawMessage `json:"error"`
			}
			if common.Unmarshal(task.Data, &envelope) == nil && common.GetJsonType(envelope.Error) != "null" && len(envelope.Error) > 0 {
				maskTaskErrorData = true
			}
		}
		sanitizeTaskData := taskcommon.SanitizePublicTaskData
		if maskTaskErrorData {
			sanitizeTaskData = taskcommon.SanitizePublicTaskErrorData
		}
		sanitizedTaskData, err := sanitizeTaskData(task.Data, properties.OriginModelName, task.PrivateData.RouteTargetModelName, task.Properties.UpstreamModelName)
		if err != nil {
			taskData = nil
		} else {
			taskData = sanitizedTaskData
		}
	}

	return &dto.TaskDto{
		ID:         task.ID,
		CreatedAt:  task.CreatedAt,
		UpdatedAt:  task.UpdatedAt,
		TaskID:     task.TaskID,
		Platform:   string(task.Platform),
		UserId:     task.UserId,
		Group:      task.Group,
		ChannelId:  task.ChannelId,
		Quota:      task.Quota,
		Action:     constant.NormalizeTaskAction(task.Action),
		Status:     string(task.Status),
		FailReason: failReason,
		ResultURL:  resultURL,
		SubmitTime: task.SubmitTime,
		StartTime:  task.StartTime,
		FinishTime: task.FinishTime,
		Progress:   task.Progress,
		Properties: properties,
		Username:   task.Username,
		Data:       taskData,
	}
}
