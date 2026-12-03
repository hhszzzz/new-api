package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/modellab"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

// userRelayModelCaller executes user self-test probes through middleware.Distribute + Relay
// so every call obeys real user group permissions, model limits, rate limits, billing, and consume logs.
type userRelayModelCaller struct {
	userID          int
	role            int
	username        string
	userGroups      []string
	userAgent       string
	remoteAddr      string
	tokenNamePrefix string
}

func newUserRelayModelCaller(c *gin.Context) *userRelayModelCaller {
	groups := common.GetContextKeyStringSlice(c, constant.ContextKeyUserGroups)
	if len(groups) == 0 {
		if g := common.GetContextKeyString(c, constant.ContextKeyUserGroup); g != "" {
			groups = []string{g}
		}
	}
	ua := ""
	remoteAddr := ""
	if c.Request != nil {
		ua = c.Request.UserAgent()
		remoteAddr = c.Request.RemoteAddr
	}
	return &userRelayModelCaller{
		userID:          c.GetInt("id"),
		role:            c.GetInt("role"),
		username:        c.GetString("username"),
		userGroups:      groups,
		userAgent:       ua,
		remoteAddr:      remoteAddr,
		tokenNamePrefix: "model-lab",
	}
}

func (u *userRelayModelCaller) Invoke(ctx context.Context, req modellab.CallRequest) (*modellab.CallResponse, error) {
	return invokeViaSyntheticRelay(ctx, u.userID, u.role, u.username, u.userGroups, u.userAgent, u.remoteAddr, u.tokenNamePrefix, req)
}

// adminInspectionModelCaller executes site inspection probes. In channel mode it invokes
// the specific channel directly via the channel-test adaptor pipeline; in group mode it
// routes through Distribute + Relay under the root user.
type adminInspectionModelCaller struct {
	rootUserID int
}

func newAdminInspectionModelCaller() (*adminInspectionModelCaller, error) {
	uid, err := resolveChannelTestUserID(nil)
	if err != nil {
		return nil, err
	}
	return &adminInspectionModelCaller{rootUserID: uid}, nil
}

func (a *adminInspectionModelCaller) Invoke(ctx context.Context, req modellab.CallRequest) (*modellab.CallResponse, error) {
	if req.ChannelID > 0 {
		return invokeDirectChannelPrompt(ctx, a.rootUserID, req)
	}
	groups := []string{}
	if req.Group != "" {
		groups = []string{req.Group}
	}
	return invokeViaSyntheticRelay(ctx, a.rootUserID, common.RoleRootUser, "root", groups, "new-api-model-lab", "127.0.0.1:0", "model-lab-inspect", req)
}

func buildSyntheticRelayEndpointPayload(req modellab.CallRequest, maxTokens int) (requestPath string, relayFormat types.RelayFormat, payload any) {
	endpoint := constant.EndpointType(strings.TrimSpace(req.EndpointType))
	switch endpoint {
	case constant.EndpointTypeOpenAIResponse:
		inputMsgs := make([]map[string]any, 0, len(req.Messages))
		for _, m := range req.Messages {
			inputMsgs = append(inputMsgs, map[string]any{"role": m.Role, "content": m.Content})
		}
		body := map[string]any{
			"model":             req.Model,
			"input":             inputMsgs,
			"max_output_tokens": maxTokens,
			"stream":            false,
		}
		if req.Temperature != nil {
			body["temperature"] = *req.Temperature
		}
		if req.ReasoningEffort != "" {
			body["reasoning"] = map[string]any{"effort": req.ReasoningEffort}
		}
		return "/v1/responses", types.RelayFormatOpenAIResponses, body

	case constant.EndpointTypeAnthropic:
		var systemText string
		msgs := make([]map[string]any, 0, len(req.Messages))
		for _, m := range req.Messages {
			if m.Role == "system" {
				systemText = m.Content
				continue
			}
			msgs = append(msgs, map[string]any{"role": m.Role, "content": m.Content})
		}
		body := map[string]any{
			"model":      req.Model,
			"messages":   msgs,
			"max_tokens": maxTokens,
			"stream":     false,
		}
		if systemText != "" {
			body["system"] = systemText
		}
		if req.Temperature != nil {
			body["temperature"] = *req.Temperature
		}
		if req.ReasoningEffort != "" {
			body["output_config"] = map[string]any{"effort": req.ReasoningEffort}
		}
		return "/v1/messages", types.RelayFormatClaude, body

	case constant.EndpointTypeGemini:
		contents := make([]map[string]any, 0, len(req.Messages))
		var systemParts []map[string]any
		for _, m := range req.Messages {
			role := m.Role
			if role == "system" {
				systemParts = append(systemParts, map[string]any{"text": m.Content})
				continue
			} else if role == "assistant" {
				role = "model"
			}
			contents = append(contents, map[string]any{
				"role":  role,
				"parts": []map[string]any{{"text": m.Content}},
			})
		}
		genCfg := map[string]any{
			"maxOutputTokens": maxTokens,
		}
		if req.Temperature != nil {
			genCfg["temperature"] = *req.Temperature
		}
		if req.ReasoningEffort != "" {
			genCfg["thinkingConfig"] = map[string]any{
				"thinkingLevel":   req.ReasoningEffort,
				"includeThoughts": true,
			}
		}
		body := map[string]any{
			"contents":         contents,
			"generationConfig": genCfg,
		}
		if len(systemParts) > 0 {
			body["systemInstruction"] = map[string]any{"parts": systemParts}
		}
		return fmt.Sprintf("/v1beta/models/%s:generateContent", req.Model), types.RelayFormatGemini, body

	default:
		body := map[string]any{
			"model":      req.Model,
			"messages":   req.Messages,
			"max_tokens": maxTokens,
			"stream":     false,
		}
		if req.Temperature != nil {
			body["temperature"] = *req.Temperature
		}
		if req.ReasoningEffort != "" {
			body["reasoning_effort"] = req.ReasoningEffort
		}
		return "/v1/chat/completions", types.RelayFormatOpenAI, body
	}
}

func invokeViaSyntheticRelay(
	ctx context.Context,
	userID int,
	role int,
	username string,
	userGroups []string,
	userAgent string,
	remoteAddr string,
	tokenNamePrefix string,
	req modellab.CallRequest,
) (*modellab.CallResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	start := time.Now()

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 2048
	}
	if maxTokens > modellab.MaxProbeMaxTokens {
		maxTokens = modellab.MaxProbeMaxTokens
	}

	requestPath, relayFormat, payload := buildSyntheticRelayEndpointPayload(req, maxTokens)

	bodyBytes, err := common.Marshal(payload)
	if err != nil {
		return &modellab.CallResponse{ErrorCode: "marshal_error"}, err
	}

	w := httptest.NewRecorder()
	subCtx, _ := gin.CreateTestContext(w)
	httpReq := httptest.NewRequestWithContext(ctx, http.MethodPost, requestPath, bytes.NewReader(bodyBytes))
	httpReq.Header.Set("Content-Type", "application/json")
	if userAgent != "" {
		httpReq.Header.Set("User-Agent", userAgent)
	}
	if remoteAddr != "" {
		httpReq.RemoteAddr = remoteAddr
	}
	subCtx.Request = httpReq
	defer common.CleanupBodyStorage(subCtx)

	userCache, err := model.GetUserCache(userID)
	if err != nil {
		return &modellab.CallResponse{ErrorCode: "user_cache_error"}, err
	}
	userCache.WriteContext(subCtx)
	subCtx.Set("id", userID)
	subCtx.Set("role", role)
	subCtx.Set("username", username)
	if len(userGroups) > 0 {
		common.SetContextKey(subCtx, constant.ContextKeyUserGroups, userGroups)
		common.SetContextKey(subCtx, constant.ContextKeyUserGroup, userGroups[0])
	}
	usingGroup := req.Group
	if usingGroup == "" && len(userGroups) > 0 {
		usingGroup = userGroups[0]
	}
	if usingGroup != "" {
		common.SetContextKey(subCtx, constant.ContextKeyUsingGroup, usingGroup)
		common.SetContextKey(subCtx, constant.ContextKeyTokenGroup, usingGroup)
	}

	quotaBefore := userCache.Quota

	tempToken := &model.Token{
		UserId: userID,
		Name:   fmt.Sprintf("%s-%s", tokenNamePrefix, usingGroup),
		Group:  usingGroup,
	}
	_ = middleware.SetupContextForToken(subCtx, tempToken)

	middleware.Distribute()(subCtx)
	if subCtx.IsAborted() || w.Code >= 400 {
		latency := time.Since(start).Milliseconds()
		errCode, errMsg := parseRelayErrorBytes(w.Body.Bytes(), w.Code)
		return &modellab.CallResponse{
			LatencyMs: latency,
			ErrorCode: errCode,
		}, errors.New(errMsg)
	}

	Relay(subCtx, relayFormat)
	latency := time.Since(start).Milliseconds()

	respBytes := w.Body.Bytes()
	if w.Code >= 400 {
		errCode, errMsg := parseRelayErrorBytes(respBytes, w.Code)
		return &modellab.CallResponse{
			LatencyMs: latency,
			ErrorCode: errCode,
		}, errors.New(errMsg)
	}
	if bodyErr := detectErrorFromTestResponseBody(respBytes); bodyErr != nil {
		errCode, errMsg := parseRelayErrorBytes(respBytes, w.Code)
		return &modellab.CallResponse{
			LatencyMs: latency,
			ErrorCode: errCode,
		}, errors.New(errMsg)
	}

	content, reasoning, upstreamModel, promptTokens, completionTokens := extractResponseTextAndUsage(respBytes, false)
	quotaUsed := 0
	if afterCache, cacheErr := model.GetUserCache(userID); cacheErr == nil && quotaBefore > afterCache.Quota {
		quotaUsed = quotaBefore - afterCache.Quota
	}

	return &modellab.CallResponse{
		Content:          content,
		ReasoningContent: reasoning,
		UpstreamModel:    upstreamModel,
		LatencyMs:        latency,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		QuotaUsed:        quotaUsed,
	}, nil
}

// invokeDirectChannelPrompt runs a single prompt against a specific ChannelID using the
// same adaptor & settlement pipeline as controller/channel-test.go.
func invokeDirectChannelPrompt(ctx context.Context, testUserID int, req modellab.CallRequest) (*modellab.CallResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tik := time.Now()

	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		return &modellab.CallResponse{ErrorCode: "channel_not_found"}, err
	}

	testModel := strings.TrimSpace(req.Model)
	endpointType := normalizeChannelTestEndpoint(channel, testModel, req.EndpointType)
	isStream := shouldUseStreamForAutomaticChannelTest(channel)
	requestPath := "/v1/chat/completions"

	if endpointType != "" {
		if endpointInfo, ok := common.GetDefaultEndpointInfo(constant.EndpointType(endpointType)); ok {
			requestPath = strings.ReplaceAll(endpointInfo.Path, "{model}", testModel)
		}
	} else if strings.Contains(strings.ToLower(testModel), "codex") {
		requestPath = "/v1/responses"
		endpointType = string(constant.EndpointTypeOpenAIResponse)
	}
	if isStream && constant.EndpointType(endpointType) == constant.EndpointTypeGemini {
		requestPath = strings.Replace(requestPath, ":generateContent", ":streamGenerateContent", 1)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, requestPath, nil)
	c.Request.Header.Set("Content-Type", "application/json")
	defer common.CleanupBodyStorage(c)

	cache, err := model.GetUserCache(testUserID)
	if err != nil {
		return &modellab.CallResponse{ErrorCode: "user_cache_error"}, err
	}
	cache.WriteContext(c)
	c.Set("id", testUserID)
	c.Set("channel", channel.Type)
	c.Set("base_url", channel.GetBaseURL())
	group := req.Group
	if group == "" {
		group, _ = model.GetUserGroup(testUserID, false)
	}
	c.Set("group", group)

	if setupErr := middleware.SetupContextForSelectedChannel(c, channel, testModel, false); setupErr != nil {
		return &modellab.CallResponse{
			LatencyMs: time.Since(tik).Milliseconds(),
			ErrorCode: string(setupErr.GetErrorCode()),
		}, setupErr
	}

	relayFormat := types.RelayFormatOpenAI
	switch constant.EndpointType(endpointType) {
	case constant.EndpointTypeOpenAIResponse:
		relayFormat = types.RelayFormatOpenAIResponses
	case constant.EndpointTypeAnthropic:
		relayFormat = types.RelayFormatClaude
	case constant.EndpointTypeGemini:
		relayFormat = types.RelayFormatGemini
	}

	dtoReq := buildModelLabChannelDTO(req, testModel, endpointType, isStream)
	info, err := relaycommon.GenRelayInfo(c, relayFormat, dtoReq, nil)
	if err != nil {
		return &modellab.CallResponse{ErrorCode: "gen_relay_info_failed"}, err
	}
	info.IsChannelTest = true
	info.InitChannelMeta(c)

	if err := attachTestBillingRequestInput(info, dtoReq); err != nil {
		return &modellab.CallResponse{ErrorCode: "billing_input_failed"}, err
	}
	if err := helper.ModelMappedHelper(c, info, dtoReq); err != nil {
		return &modellab.CallResponse{ErrorCode: "model_mapped_error"}, err
	}
	if err := helper.ApplyReasoningModelSuffix(c, info, dtoReq); err != nil {
		return &modellab.CallResponse{ErrorCode: "reasoning_suffix_error"}, err
	}

	upstreamModel := info.UpstreamModelName
	dtoReq.SetModelName(upstreamModel)

	adaptor := relay.GetAdaptor(info.ApiType)
	if adaptor == nil {
		return &modellab.CallResponse{ErrorCode: "invalid_api_type"}, fmt.Errorf("invalid api type: %d", info.ApiType)
	}
	priceData, err := helper.ModelPriceHelper(c, info, 0, dtoReq.GetTokenCountMeta())
	if err != nil {
		return &modellab.CallResponse{ErrorCode: "model_price_error"}, err
	}
	adaptor.Init(info)

	var converted any
	switch info.RelayMode {
	case relayconstant.RelayModeResponses:
		r := dtoReq.(*dto.OpenAIResponsesRequest)
		converted, err = adaptor.ConvertOpenAIResponsesRequest(c, info, *r)
	default:
		switch r := dtoReq.(type) {
		case *dto.GeneralOpenAIRequest:
			converted, err = adaptor.ConvertOpenAIRequest(c, info, r)
		case *dto.ClaudeRequest:
			converted, err = adaptor.ConvertClaudeRequest(c, info, r)
		case *dto.GeminiChatRequest:
			converted, err = adaptor.ConvertGeminiRequest(c, info, r)
		default:
			return &modellab.CallResponse{ErrorCode: "unsupported_request_type"}, errors.New("unsupported channel inspection request type")
		}
	}
	if err != nil {
		return &modellab.CallResponse{ErrorCode: "convert_request_failed"}, err
	}

	jsonData, err := common.Marshal(converted)
	if err != nil {
		return &modellab.CallResponse{ErrorCode: "json_marshal_failed"}, err
	}
	if len(info.ParamOverride) > 0 {
		jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
		if err != nil {
			return &modellab.CallResponse{ErrorCode: "param_override_failed"}, err
		}
	}

	c.Request.Body = io.NopCloser(bytes.NewBuffer(jsonData))
	resp, err := adaptor.DoRequest(c, info, bytes.NewBuffer(jsonData))
	if err != nil {
		return &modellab.CallResponse{
			LatencyMs: time.Since(tik).Milliseconds(),
			ErrorCode: "do_request_failed",
		}, err
	}
	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.Response
		if httpResp.StatusCode != http.StatusOK {
			relayErr := service.RelayErrorHandler(c.Request.Context(), httpResp, true)
			return &modellab.CallResponse{
				LatencyMs: time.Since(tik).Milliseconds(),
				ErrorCode: fmt.Sprintf("upstream_http_%d", httpResp.StatusCode),
			}, relayErr
		}
	}

	usageAny, respErr := adaptor.DoResponse(c, httpResp, info)
	if respErr != nil {
		return &modellab.CallResponse{
			LatencyMs: time.Since(tik).Milliseconds(),
			ErrorCode: string(respErr.GetErrorCode()),
		}, respErr
	}
	usage, usageErr := coerceTestUsage(usageAny, isStream, info.GetEstimatePromptTokens())
	if usageErr != nil {
		usage = &dto.Usage{PromptTokens: info.GetEstimatePromptTokens()}
	}

	result := w.Result()
	respBody, err := io.ReadAll(io.LimitReader(result.Body, 2*1024*1024))
	_ = result.Body.Close()
	if err != nil {
		return &modellab.CallResponse{
			LatencyMs: time.Since(tik).Milliseconds(),
			ErrorCode: "read_response_failed",
		}, err
	}
	if bodyErr := detectErrorFromTestResponseBody(respBody); bodyErr != nil {
		return &modellab.CallResponse{
			LatencyMs: time.Since(tik).Milliseconds(),
			ErrorCode: "upstream_error",
		}, bodyErr
	}

	info.SetEstimatePromptTokens(usage.PromptTokens)
	quota, tieredResult := settleTestQuota(info, priceData, usage)
	elapsedMs := time.Since(tik).Milliseconds()
	other := buildTestLogOther(c, info, priceData, usage, tieredResult)
	model.RecordConsumeLog(c, testUserID, model.RecordConsumeLogParams{
		ChannelId:        channel.Id,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		ModelName:        info.OriginModelName,
		TokenName:        "Model Lab Inspection",
		Quota:            quota,
		Content:          []*common.Message{common.NewMessage("Model Lab Inspection")},
		UseTimeSeconds:   int(float64(elapsedMs) / 1000.0),
		IsStream:         info.IsStream,
		Group:            info.UsingGroup,
		Other:            other,
	})

	content, reasoning, respModel, parsedPrompt, parsedCompletion := extractResponseTextAndUsage(respBody, isStream)
	if respModel == "" {
		respModel = upstreamModel
	}
	promptTokens := usage.PromptTokens
	if promptTokens == 0 {
		promptTokens = parsedPrompt
	}
	completionTokens := usage.CompletionTokens
	if completionTokens == 0 {
		completionTokens = parsedCompletion
	}

	return &modellab.CallResponse{
		Content:          content,
		ReasoningContent: reasoning,
		UpstreamModel:    respModel,
		LatencyMs:        elapsedMs,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		QuotaUsed:        quota,
	}, nil
}

func buildModelLabChannelDTO(req modellab.CallRequest, modelName string, endpointType string, isStream bool) dto.Request {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 2048
	}
	if maxTokens > modellab.MaxProbeMaxTokens {
		maxTokens = modellab.MaxProbeMaxTokens
	}
	maxTokUint := uint(maxTokens)

	switch constant.EndpointType(endpointType) {
	case constant.EndpointTypeOpenAIResponse:
		inputMsgs := make([]map[string]any, 0, len(req.Messages))
		for _, m := range req.Messages {
			inputMsgs = append(inputMsgs, map[string]any{"role": m.Role, "content": m.Content})
		}
		rawInput, _ := common.Marshal(inputMsgs)
		r := &dto.OpenAIResponsesRequest{
			Model:           modelName,
			Input:           rawInput,
			MaxOutputTokens: &maxTokUint,
			Stream:          lo.ToPtr(isStream),
		}
		if req.Temperature != nil {
			r.Temperature = req.Temperature
		}
		if req.ReasoningEffort != "" {
			r.Reasoning = &dto.Reasoning{Effort: req.ReasoningEffort}
		}
		return r

	case constant.EndpointTypeAnthropic:
		var systemText string
		msgs := make([]dto.ClaudeMessage, 0, len(req.Messages))
		for _, m := range req.Messages {
			if m.Role == "system" {
				systemText = m.Content
				continue
			}
			msgs = append(msgs, dto.ClaudeMessage{Role: m.Role, Content: m.Content})
		}
		r := &dto.ClaudeRequest{
			Model:     modelName,
			System:    systemText,
			Messages:  msgs,
			MaxTokens: &maxTokUint,
			Stream:    lo.ToPtr(isStream),
		}
		if req.Temperature != nil {
			r.Temperature = req.Temperature
		}
		if req.ReasoningEffort != "" {
			if rawCfg, err := common.Marshal(dto.OutputConfigForEffort{Effort: req.ReasoningEffort}); err == nil {
				r.OutputConfig = rawCfg
			}
		}
		return r

	case constant.EndpointTypeGemini:
		contents := make([]dto.GeminiChatContent, 0, len(req.Messages))
		var systemParts []dto.GeminiPart
		for _, m := range req.Messages {
			role := m.Role
			if role == "system" {
				systemParts = append(systemParts, dto.GeminiPart{Text: m.Content})
				continue
			} else if role == "assistant" {
				role = "model"
			}
			contents = append(contents, dto.GeminiChatContent{
				Role:  role,
				Parts: []dto.GeminiPart{{Text: m.Content}},
			})
		}
		r := &dto.GeminiChatRequest{
			Contents: contents,
			GenerationConfig: dto.GeminiChatGenerationConfig{
				MaxOutputTokens: &maxTokUint,
			},
		}
		if req.Temperature != nil {
			r.GenerationConfig.Temperature = req.Temperature
		}
		if req.ReasoningEffort != "" {
			r.GenerationConfig.ThinkingConfig = &dto.GeminiThinkingConfig{
				ThinkingLevel:   req.ReasoningEffort,
				IncludeThoughts: lo.ToPtr(true),
			}
		}
		if len(systemParts) > 0 {
			r.SystemInstructions = &dto.GeminiChatContent{Parts: systemParts}
		}
		return r

	default:
		msgs := make([]dto.Message, 0, len(req.Messages))
		for _, m := range req.Messages {
			msgs = append(msgs, dto.Message{Role: m.Role, Content: m.Content})
		}
		r := &dto.GeneralOpenAIRequest{
			Model:     modelName,
			Messages:  msgs,
			MaxTokens: &maxTokUint,
			Stream:    lo.ToPtr(isStream),
		}
		if req.Temperature != nil {
			r.Temperature = req.Temperature
		}
		if req.ReasoningEffort != "" {
			r.ReasoningEffort = req.ReasoningEffort
		}
		if isStream {
			r.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
		}
		return r
	}
}

func parseRelayErrorBytes(raw []byte, statusCode int) (string, string) {
	code := ojson.GetBytes(raw, "error.code").String()
	if code == "" {
		code = ojson.GetBytes(raw, "error.type").String()
	}
	if code == "" {
		switch statusCode {
		case http.StatusForbidden:
			code = "forbidden"
		case http.StatusTooManyRequests:
			code = "rate_limit_exceeded"
		case http.StatusPaymentRequired:
			code = "insufficient_user_quota"
		default:
			code = fmt.Sprintf("http_%d", statusCode)
		}
	}
	msg := detectErrorMessageFromJSONBytes(raw)
	if msg == "" {
		msg = ojson.GetBytes(raw, "message").String()
	}
	if msg == "" {
		msg = fmt.Sprintf("request failed with status %d", statusCode)
	}
	return code, common.MaskSensitiveInfo(msg)
}

func extractResponseTextAndUsage(raw []byte, isStream bool) (content string, reasoning string, respModel string, promptTokens int, completionTokens int) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", "", "", 0, 0
	}
	if isStream || bytes.HasPrefix(trimmed, []byte("data:")) || bytes.HasPrefix(trimmed, []byte("event:")) {
		return extractSSEResponseTextAndUsage(trimmed)
	}

	respModel = ojson.GetBytes(trimmed, "model").String()
	promptTokens = int(ojson.GetBytes(trimmed, "usage.prompt_tokens").Int())
	completionTokens = int(ojson.GetBytes(trimmed, "usage.completion_tokens").Int())
	if promptTokens == 0 {
		promptTokens = int(ojson.GetBytes(trimmed, "usage.input_tokens").Int())
	}
	if completionTokens == 0 {
		completionTokens = int(ojson.GetBytes(trimmed, "usage.output_tokens").Int())
	}
	if promptTokens == 0 {
		promptTokens = int(ojson.GetBytes(trimmed, "usageMetadata.promptTokenCount").Int())
	}
	if completionTokens == 0 {
		completionTokens = int(ojson.GetBytes(trimmed, "usageMetadata.candidatesTokenCount").Int())
	}

	// OpenAI Chat Completions
	if msgContent := ojson.GetBytes(trimmed, "choices.0.message.content"); msgContent.Exists() {
		if msgContent.Type == ojson.String {
			content = msgContent.String()
		} else if msgContent.IsArray() {
			var sb strings.Builder
			msgContent.ForEach(func(_, part ojson.Result) bool {
				if t := part.Get("text").String(); t != "" {
					sb.WriteString(t)
				}
				return true
			})
			content = sb.String()
		}
		reasoning = ojson.GetBytes(trimmed, "choices.0.message.reasoning_content").String()
		return content, reasoning, respModel, promptTokens, completionTokens
	}

	// OpenAI Responses API
	if outText := ojson.GetBytes(trimmed, "output_text").String(); outText != "" {
		return outText, "", respModel, promptTokens, completionTokens
	}
	if output := ojson.GetBytes(trimmed, "output"); output.IsArray() {
		var sb strings.Builder
		output.ForEach(func(_, item ojson.Result) bool {
			if item.Get("type").String() == "message" {
				item.Get("content").ForEach(func(_, part ojson.Result) bool {
					if t := part.Get("text").String(); t != "" {
						sb.WriteString(t)
					}
					return true
				})
			}
			return true
		})
		if sb.Len() > 0 {
			return sb.String(), "", respModel, promptTokens, completionTokens
		}
	}

	// Anthropic Messages
	if blocks := ojson.GetBytes(trimmed, "content"); blocks.IsArray() {
		var sb, rsb strings.Builder
		blocks.ForEach(func(_, blk ojson.Result) bool {
			switch blk.Get("type").String() {
			case "text":
				sb.WriteString(blk.Get("text").String())
			case "thinking":
				rsb.WriteString(blk.Get("thinking").String())
			}
			return true
		})
		return sb.String(), rsb.String(), respModel, promptTokens, completionTokens
	}

	// Gemini GenerateContent
	if parts := ojson.GetBytes(trimmed, "candidates.0.content.parts"); parts.IsArray() {
		var sb strings.Builder
		parts.ForEach(func(_, p ojson.Result) bool {
			if t := p.Get("text").String(); t != "" {
				sb.WriteString(t)
			}
			return true
		})
		return sb.String(), "", respModel, promptTokens, completionTokens
	}

	return "", "", respModel, promptTokens, completionTokens
}

func extractSSEResponseTextAndUsage(raw []byte) (content string, reasoning string, respModel string, promptTokens int, completionTokens int) {
	var contentBuf, reasoningBuf strings.Builder
	for line := range bytes.SplitSeq(raw, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}
		if m := ojson.GetBytes(payload, "model").String(); m != "" {
			respModel = m
		}
		if m := ojson.GetBytes(payload, "response.model").String(); m != "" {
			respModel = m
		}
		if d := ojson.GetBytes(payload, "choices.0.delta.content").String(); d != "" {
			contentBuf.WriteString(d)
		}
		if r := ojson.GetBytes(payload, "choices.0.delta.reasoning_content").String(); r != "" {
			reasoningBuf.WriteString(r)
		}
		if ojson.GetBytes(payload, "type").String() == "response.output_text.delta" {
			contentBuf.WriteString(ojson.GetBytes(payload, "delta").String())
		}
		if ojson.GetBytes(payload, "type").String() == "content_block_delta" {
			if t := ojson.GetBytes(payload, "delta.text").String(); t != "" {
				contentBuf.WriteString(t)
			}
		}
		if parts := ojson.GetBytes(payload, "candidates.0.content.parts"); parts.IsArray() {
			parts.ForEach(func(_, part ojson.Result) bool {
				if t := part.Get("text").String(); t != "" {
					contentBuf.WriteString(t)
				}
				return true
			})
		}
		if pt := int(ojson.GetBytes(payload, "usage.prompt_tokens").Int()); pt > 0 {
			promptTokens = pt
		}
		if ct := int(ojson.GetBytes(payload, "usage.completion_tokens").Int()); ct > 0 {
			completionTokens = ct
		}
		if pt := int(ojson.GetBytes(payload, "response.usage.input_tokens").Int()); pt > 0 {
			promptTokens = pt
		}
		if ct := int(ojson.GetBytes(payload, "response.usage.output_tokens").Int()); ct > 0 {
			completionTokens = ct
		}
		if pt := int(ojson.GetBytes(payload, "usageMetadata.promptTokenCount").Int()); pt > 0 {
			promptTokens = pt
		}
		if ct := int(ojson.GetBytes(payload, "usageMetadata.candidatesTokenCount").Int()); ct > 0 {
			completionTokens = ct
		}
		if pt := int(ojson.GetBytes(payload, "message.usage.input_tokens").Int()); pt > 0 {
			promptTokens = pt
		}
		if ct := int(ojson.GetBytes(payload, "usage.output_tokens").Int()); ct > 0 {
			completionTokens = ct
		}
		if ct := int(ojson.GetBytes(payload, "delta.usage.output_tokens").Int()); ct > 0 {
			completionTokens = ct
		}
	}
	return contentBuf.String(), reasoningBuf.String(), respModel, promptTokens, completionTokens
}

// Keep unused import check satisfied if hosttypes is referenced.
var _ *hosttypes.NewAPIError
