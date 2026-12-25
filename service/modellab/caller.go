package modellab

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

type UserRelayCallerConfig struct {
	UserID          int
	Role            int
	Username        string
	UserGroups      []string
	UserAgent       string
	RemoteAddr      string
	TokenNamePrefix string
	RelayHandler    RelayHandler
}

type RelayHandler func(*gin.Context, types.RelayFormat)

type userRelayModelCaller struct {
	userID          int
	role            int
	username        string
	userGroups      []string
	userAgent       string
	remoteAddr      string
	tokenNamePrefix string
	relayHandler    RelayHandler
}

func NewUserRelayModelCaller(config UserRelayCallerConfig) ModelCaller {
	if config.TokenNamePrefix == "" {
		config.TokenNamePrefix = "model-lab"
	}
	return &userRelayModelCaller{userID: config.UserID, role: config.Role, username: config.Username,
		userGroups: config.UserGroups, userAgent: config.UserAgent, remoteAddr: config.RemoteAddr,
		tokenNamePrefix: config.TokenNamePrefix, relayHandler: config.RelayHandler}
}

func NewUserRelayModelCallerFromContext(c *gin.Context, relayHandler RelayHandler) ModelCaller {
	groups := common.GetContextKeyStringSlice(c, constant.ContextKeyUserGroups)
	if len(groups) == 0 {
		if group := common.GetContextKeyString(c, constant.ContextKeyUserGroup); group != "" {
			groups = []string{group}
		}
	}
	userAgent, remoteAddr := "", ""
	if c != nil && c.Request != nil {
		userAgent = c.Request.UserAgent()
		remoteAddr = c.Request.RemoteAddr
	}
	return NewUserRelayModelCaller(UserRelayCallerConfig{
		UserID: c.GetInt("id"), Role: c.GetInt("role"), Username: c.GetString("username"),
		UserGroups: groups, UserAgent: userAgent, RemoteAddr: remoteAddr, RelayHandler: relayHandler,
	})
}

func (u *userRelayModelCaller) Invoke(ctx context.Context, req CallRequest) (*CallResponse, error) {
	return invokeViaSyntheticRelay(ctx, u.userID, u.role, u.username, u.userGroups, u.userAgent, u.remoteAddr, u.tokenNamePrefix, u.relayHandler, req)
}

type adminInspectionModelCaller struct {
	rootUserID   int
	relayHandler RelayHandler
}

func NewAdminInspectionModelCaller(rootUserID int, relayHandler RelayHandler) ModelCaller {
	return &adminInspectionModelCaller{rootUserID: rootUserID, relayHandler: relayHandler}
}

func (a *adminInspectionModelCaller) Invoke(ctx context.Context, req CallRequest) (*CallResponse, error) {
	if req.ChannelID > 0 {
		return invokeDirectChannelPrompt(ctx, a.rootUserID, req)
	}
	groups := []string{}
	if req.Group != "" {
		groups = []string{req.Group}
	}
	return invokeViaSyntheticRelay(ctx, a.rootUserID, common.RoleRootUser, "root", groups, "new-api-model-lab", "127.0.0.1:0", "model-lab-inspect", a.relayHandler, req)
}

func buildSyntheticRelayEndpointPayload(req CallRequest, maxTokens int) (requestPath string, relayFormat types.RelayFormat, payload any) {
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
