package relay

import (
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"

	"github.com/gin-gonic/gin"
)

func isNoThinkingRequest(req *dto.GeminiChatRequest) bool {
	if req.GenerationConfig.ThinkingConfig != nil && req.GenerationConfig.ThinkingConfig.ThinkingBudget != nil {
		configBudget := req.GenerationConfig.ThinkingConfig.ThinkingBudget
		if configBudget != nil && *configBudget == 0 {
			// 如果思考预算为 0，则认为是非思考请求
			return true
		}
	}
	return false
}

// ConfigureGeminiBillingModel selects the virtual no-thinking pricing variant
// before pre-consume without changing either the client-requested model or the
// model that will later be selected by channel mapping.
func ConfigureGeminiBillingModel(info *relaycommon.RelayInfo) {
	if info == nil || !model_setting.GetGeminiSettings().ThinkingAdapterEnabled {
		return
	}
	request, ok := info.Request.(*dto.GeminiChatRequest)
	if !ok || !isNoThinkingRequest(request) || strings.HasSuffix(info.OriginModelName, "-nothinking") {
		return
	}
	noThinkingModelName := info.OriginModelName + "-nothinking"
	if helper.HasModelBillingConfig(noThinkingModelName) {
		info.BillingModelName = noThinkingModelName
	}
}

func GeminiHelper(c *gin.Context, info *relaycommon.RelayInfo) *hosttypes.NewAPIError {
	return executeText(c, info)
}

func applyGeminiLeadingSystemPrompt(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) {
	hasClientSystemInstruction := false
	if request.SystemInstructions != nil {
		for _, part := range request.SystemInstructions.Parts {
			if part.Text != "" {
				hasClientSystemInstruction = true
				break
			}
		}
	}
	if leadingPrompt := info.LeadingSystemPrompt(hasClientSystemInstruction); leadingPrompt != "" {
		if request.SystemInstructions == nil {
			request.SystemInstructions = &dto.GeminiChatContent{
				Parts: []dto.GeminiPart{{Text: leadingPrompt}},
			}
		} else if !hasClientSystemInstruction {
			request.SystemInstructions.Parts = append([]dto.GeminiPart{{Text: leadingPrompt}}, request.SystemInstructions.Parts...)
		} else {
			common.SetContextKey(c, constant.ContextKeySystemPromptOverride, true)
			merged := false
			for i := range request.SystemInstructions.Parts {
				if request.SystemInstructions.Parts[i].Text == "" {
					continue
				}
				request.SystemInstructions.Parts[i].Text = leadingPrompt + "\n" + request.SystemInstructions.Parts[i].Text
				merged = true
				break
			}
			if !merged {
				request.SystemInstructions.Parts = append([]dto.GeminiPart{{Text: leadingPrompt}}, request.SystemInstructions.Parts...)
			}
		}
	}

	// Clean up empty system instruction
	if request.SystemInstructions != nil {
		hasContent := false
		for _, part := range request.SystemInstructions.Parts {
			if part.Text != "" {
				hasContent = true
				break
			}
		}
		if !hasContent {
			request.SystemInstructions = nil
		}
	}

}

func GeminiEmbeddingHandler(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *hosttypes.NewAPIError) {
	info.InitChannelMeta(c)

	_, info.IsGeminiBatchEmbedding = info.Request.(*dto.GeminiBatchEmbeddingRequest)
	isBatch := info.IsGeminiBatchEmbedding

	var req dto.Request
	var err error
	var inputTexts []string

	if isBatch {
		// Only native Gemini and native passthrough adaptors support
		// batchEmbedContents. Reject other providers before dispatch so a vector
		// request cannot be sent to a generation endpoint and retried there.
		switch info.ApiType {
		case constant.APITypeGemini, constant.APITypeNewAPI, constant.APITypeSub2API,
			constant.APITypeAdvancedCustom, constant.APITypeProviderPlugin:
		default:
			return hosttypes.NewErrorWithStatusCode(
				fmt.Errorf("unsupported Gemini batch embedding request for API type %d", info.ApiType),
				hosttypes.ErrorCodeInvalidRequest,
				http.StatusBadRequest,
				hosttypes.ErrOptionWithSkipRetry(),
			)
		}
		batchRequest := &dto.GeminiBatchEmbeddingRequest{}
		err = common.UnmarshalBodyReusable(c, batchRequest)
		if err != nil {
			return hosttypes.NewError(err, hosttypes.ErrorCodeInvalidRequest, hosttypes.ErrOptionWithSkipRetry())
		}
		req = batchRequest
		for _, r := range batchRequest.Requests {
			for _, part := range r.Content.Parts {
				if part.Text != "" {
					inputTexts = append(inputTexts, part.Text)
				}
			}
		}
	} else {
		singleRequest := &dto.GeminiEmbeddingRequest{}
		err = common.UnmarshalBodyReusable(c, singleRequest)
		if err != nil {
			return hosttypes.NewError(err, hosttypes.ErrorCodeInvalidRequest, hosttypes.ErrOptionWithSkipRetry())
		}
		req = singleRequest
		for _, part := range singleRequest.Content.Parts {
			if part.Text != "" {
				inputTexts = append(inputTexts, part.Text)
			}
		}
	}
	if !model_setting.GetGlobalSettings().PassThroughRequestEnabled && !info.ShouldPassThroughBody() {
		switch request := req.(type) {
		case *dto.GeminiEmbeddingRequest:
			if err := normalizeGeminiParts(request.Content.Parts); err != nil {
				return newConvertRequestFailedError(c, info, err)
			}
		case *dto.GeminiBatchEmbeddingRequest:
			for i, embedding := range request.Requests {
				if err := normalizeGeminiParts(embedding.Content.Parts); err != nil {
					return newConvertRequestFailedError(c, info, fmt.Errorf("requests[%d]: %w", i, err))
				}
			}
		}
	}

	err = helper.ModelMappedHelper(c, info, req)
	if err != nil {
		return hosttypes.NewError(err, hosttypes.ErrorCodeChannelModelMappedError, hosttypes.ErrOptionWithSkipRetry())
	}
	if err := helper.ApplyReasoningModelSuffix(c, info, req); err != nil {
		return newConvertRequestFailedError(c, info, err)
	}

	req.SetModelName("models/" + info.UpstreamModelName)

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return hosttypes.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), hosttypes.ErrorCodeInvalidApiType, hosttypes.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	var requestBody io.Reader
	jsonData, err := common.Marshal(req)
	if err != nil {
		return hosttypes.NewError(err, hosttypes.ErrorCodeConvertRequestFailed, hosttypes.ErrOptionWithSkipRetry())
	}

	if jsonData, newAPIError = requestplugin.Outbound(c, info, jsonData); newAPIError != nil {
		return newAPIError
	}
	// apply param override
	if len(info.ParamOverride) > 0 {
		jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
		if err != nil {
			return newAPIErrorFromParamOverride(err)
		}
	}
	jsonData, newAPIError = requestplugin.ApplyChannelTextTransformForInfo(c, info, jsonData)
	if newAPIError != nil {
		return newAPIError
	}
	if newAPIError = requestplugin.Egress(c, info, jsonData); newAPIError != nil {
		return newAPIError
	}
	logger.LogDebug(c, "Gemini embedding request body: %s", jsonData)
	body, closer, err := relaycommon.NewOutboundJSONBody(jsonData)
	if err != nil {
		return hosttypes.NewError(err, hosttypes.ErrorCodeConvertRequestFailed, hosttypes.ErrOptionWithSkipRetry())
	}
	defer closer.Close()
	jsonData = nil
	requestBody = body

	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		logger.LogError(c, "Do gemini request failed: "+err.Error())
		return hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")
	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.Response
		if httpResp.StatusCode != http.StatusOK {
			newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
			service.ResetStatusCode(newAPIError, statusCodeMappingStr)
			return newAPIError
		}
	}

	usage, openaiErr := adaptor.DoResponse(c, resp.Response, info)
	if openaiErr != nil {
		service.ResetStatusCode(openaiErr, statusCodeMappingStr)
		return openaiErr
	}

	service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
	return nil
}

func normalizeGeminiInlineData(request *dto.GeminiChatRequest) error {
	if request == nil {
		return nil
	}
	if request.SystemInstructions != nil {
		if err := normalizeGeminiParts(request.SystemInstructions.Parts); err != nil {
			return fmt.Errorf("systemInstruction: %w", err)
		}
	}
	for i, content := range request.Contents {
		if err := normalizeGeminiParts(content.Parts); err != nil {
			return fmt.Errorf("contents[%d]: %w", i, err)
		}
	}
	for i := range request.Requests {
		if err := normalizeGeminiInlineData(&request.Requests[i]); err != nil {
			return fmt.Errorf("requests[%d]: %w", i, err)
		}
	}
	return nil
}

func normalizeGeminiParts(parts []dto.GeminiPart) error {
	for i, part := range parts {
		if part.InlineData != nil {
			data, err := service.NormalizeBase64Data(part.InlineData.Data)
			if err != nil {
				return fmt.Errorf("parts[%d].inlineData.data: %w", i, err)
			}
			part.InlineData.Data = data
		}
		if response := part.FunctionResponse; response != nil && len(response.Parts) > 0 {
			if err := normalizeGeminiFunctionMedia(response); err != nil {
				return fmt.Errorf("parts[%d].functionResponse: %w", i, err)
			}
		}
	}
	return nil
}

func normalizeGeminiFunctionMedia(response *dto.GeminiFunctionResponse) error {
	parts := ojson.GetBytesNoCopy(response.Parts, "@this")
	if !parts.IsArray() {
		return nil
	}
	var doc *ojson.Doc
	for i, part := range parts.Array() {
		for _, key := range []string{"inlineData", "inline_data"} {
			value := part.Get(key + ".data")
			if value.Type != ojson.String {
				continue
			}
			data, err := service.NormalizeBase64Data(value.Str)
			if err != nil {
				return fmt.Errorf("parts[%d].%s.data: %w", i, key, err)
			}
			if data == value.Str {
				continue
			}
			if doc == nil {
				doc = ojson.NewDoc(response.Parts)
			}
			if err := relaycommon.SetJSONMember(doc, fmt.Sprintf("%d.%s", i, key), "data", data); err != nil {
				return err
			}
		}
	}
	if doc != nil {
		response.Parts = doc.Bytes()
	}
	return nil
}
