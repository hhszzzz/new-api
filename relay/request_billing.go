package relay

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

// PrepareRequestBilling estimates and reserves one request's charge. Transports
// provide the current request body through BodyStorage or BillingRequestInput;
// channel retries retain the resulting billing session and pricing snapshot.
func PrepareRequestBilling(c *gin.Context, info *relaycommon.RelayInfo) *hosttypes.NewAPIError {
	meta := &types.TokenCountMeta{TokenType: types.TokenTypeTokenizer}
	if info.Request != nil && constant.CountToken {
		if request, ok := info.Request.(*dto.OpenAIResponsesRequest); ok {
			// Channel attempts edit clones. The original input stays read-only
			// through token estimation and request-scoped media cache cleanup.
			meta = request.GetTokenCountMetaNoCopy()
		} else {
			meta = info.Request.GetTokenCountMeta()
		}
	} else {
		// Avoid building CombineText when only the pricing quantities are needed.
		switch request := info.Request.(type) {
		case *dto.GeneralOpenAIRequest:
			meta.MaxTokens = int(max(lo.FromPtr(request.MaxTokens), lo.FromPtr(request.MaxCompletionTokens)))
		case *dto.OpenAIResponsesRequest:
			meta.MaxTokens = int(lo.FromPtr(request.MaxOutputTokens))
		case *dto.ClaudeRequest:
			meta.MaxTokens = int(lo.FromPtr(request.MaxTokens))
		case *dto.ImageRequest:
			meta = request.GetTokenCountMeta()
		}
	}

	if !common.GetContextKeyBool(c, constant.ContextKeyPromptAuditChecked) {
		coverageIncomplete := false
		if responses, ok := info.Request.(*dto.OpenAIResponsesRequest); ok {
			coverageIncomplete = strings.TrimSpace(responses.PreviousResponseID) != ""
		}
		auditRequest := service.PromptAuditRequest{
			Snapshot:           dto.PromptAuditSnapshotOf(info.Request),
			Protocol:           string(info.RelayFormat),
			Model:              info.OriginModelName,
			Stage:              "http",
			Stream:             info.IsStream,
			CoverageIncomplete: coverageIncomplete,
		}
		result, apiErr := service.InspectPrompt(c, auditRequest)
		if apiErr != nil {
			service.RecordPromptAuditError(c, result, apiErr, info.OriginModelName, info.IsStream)
			service.RecordRequestPolicyTermination(c, apiErr)
			return apiErr
		}
		if result.AuditID == 0 {
			// No gate read this request; with recording on it is still stored,
			// but only once a channel admits it and the request is forwarded.
			service.DeferPromptAuditStored(c, auditRequest)
		}
	}
	tokens, err := service.EstimateRequestToken(c, meta, info)
	if err != nil {
		if service.IsMediaInputError(err) {
			return hosttypes.NewErrorWithStatusCode(err, hosttypes.ErrorCodeCountTokenFailed, http.StatusBadRequest, hosttypes.ErrOptionWithSkipRetry())
		}
		return hosttypes.NewError(err, hosttypes.ErrorCodeCountTokenFailed)
	}
	info.SetEstimatePromptTokens(tokens)

	priceData, err := helper.ModelPriceHelper(c, info, tokens, meta)
	if err != nil {
		return hosttypes.NewError(err, hosttypes.ErrorCodeModelPriceError, hosttypes.ErrOptionWithStatusCode(http.StatusBadRequest))
	}
	if priceData.FreeModel {
		logger.LogInfo(c, common.LogText("model %s is free, skipping pre-consume", info.OriginModelName))
		return nil
	}
	return service.PreConsumeBilling(c, priceData.QuotaToPreConsume, info)
}

// RefundFailedRequestBilling applies the common final-failure policy after all
// eligible attempts have ended. A settled BillingSession never refunds again.
func RefundFailedRequestBilling(c *gin.Context, info *relaycommon.RelayInfo, apiErr *hosttypes.NewAPIError) *hosttypes.NewAPIError {
	if apiErr == nil {
		return nil
	}
	apiErr = service.NormalizeViolationFeeError(apiErr)
	if info.Billing != nil {
		info.Billing.Refund(c)
	}
	service.ChargeViolationFeeIfNeeded(c, info, apiErr)
	return apiErr
}

// WaiveEmptyStreamFailure 只保留上游一条 SSE 事件都未发送时原有的报错和重试逻辑。
// 收到过事件但无输出的请求仍须正常响应，由 service.settleUsageQuota 判断是否免扣费。
func WaiveEmptyStreamFailure(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if !info.ChannelSetting.NoChargeEmptyFailure || !info.StreamStatus.EndedWithoutEvent() {
		return nil
	}
	message := i18n.T(c, i18n.MsgRelayUpstreamNoOutput)
	if text := info.StreamStatus.NonEventText(); text != "" {
		detail := text
		var errResponse dto.GeneralErrorResponse
		if common.UnmarshalJsonStr(text, &errResponse) == nil {
			if msg := errResponse.ToMessage(); msg != "" {
				detail = msg
			}
		}
		message += ": " + detail
	}
	var options []types.NewAPIErrorOptions
	if info.StreamStatus.WroteAfterNoEvent(c.Writer.Size()) {
		options = append(options, types.ErrOptionWithSkipRetry())
	}
	return types.NewErrorWithStatusCode(errors.New(message), types.ErrorCodeEmptyResponse, http.StatusBadGateway, options...)
}
