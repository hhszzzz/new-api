package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/channelcompat"
	"github.com/QuantumNous/new-api/service/clientpolicy"
	"github.com/gin-gonic/gin"
)

// nativeRequestPlugin is the common adapter used by built-in request policy
// plugins. The policy services remain host-owned, while their lifecycle is
// exposed through the request-plugin registry and instance planner.
type nativeRequestPlugin struct{ key string }

func (plugin nativeRequestPlugin) ValidateConfig(config json.RawMessage) (json.RawMessage, error) {
	if len(config) == 0 || string(config) == "null" {
		return json.RawMessage("{}"), nil
	}
	var value map[string]any
	if err := common.Unmarshal(config, &value); err != nil || value == nil {
		return nil, fmt.Errorf("config must be a JSON object")
	}
	if len(value) > 0 {
		return nil, fmt.Errorf("plugin %s does not accept instance configuration", plugin.key)
	}
	return json.RawMessage("{}"), nil
}

func (plugin nativeRequestPlugin) Candidate(_ context.Context, input jsplugin.NativeCandidateContext) (jsplugin.NativePolicyResult, error) {
	if plugin.key == "protocol-policy" {
		if input.Format == "" {
			return jsplugin.NativePolicyResult{Allowed: true}, nil
		}
		channel, _ := input.Channel.(*model.Channel)
		if channel == nil {
			return jsplugin.NativePolicyResult{Allowed: true}, nil
		}
		features, _ := input.Features.(channelcompat.RequestFeatureSet)
		plan := channelcompat.PlanForRequest(channel, channelcompat.Protocol(input.Format), input.Model, input.Path, features)
		return jsplugin.NativePolicyResult{Allowed: plan.Status != channelcompat.StatusIncompatible, Code: "protocol_incompatible", Message: plan.Reason}, nil
	}
	if plugin.key != "client-policy" {
		return jsplugin.NativePolicyResult{Allowed: true}, nil
	}
	c, _ := input.Host.(*gin.Context)
	if c == nil {
		return jsplugin.NativePolicyResult{Allowed: true}, nil
	}
	channel, _ := input.Channel.(*model.Channel)
	client := clientpolicy.Detect(c.Request)
	groupAllowed := clientpolicy.IsGroupAllowed(input.Group, client)
	if channel == nil {
		return jsplugin.NativePolicyResult{Allowed: groupAllowed}, nil
	}
	channelAllowed := clientpolicy.IsChannelAllowed(channel, client)
	if !channelAllowed {
		common.SetContextKey(c, constant.ContextKeyChannelClientBlocked, true)
		allowed := clientpolicy.AllowedClients(channel.GetEffectiveClientPolicy())
		if len(allowed) > 0 {
			seen := common.GetContextKeyStringSlice(c, constant.ContextKeyChannelClientAllowed)
			for _, name := range allowed {
				if !slices.Contains(seen, name) {
					seen = append(seen, name)
				}
			}
			common.SetContextKey(c, constant.ContextKeyChannelClientAllowed, seen)
		}
	}
	return jsplugin.NativePolicyResult{Allowed: groupAllowed && channelAllowed}, nil
}

func (plugin nativeRequestPlugin) Relay(ctx context.Context, input jsplugin.NativeRelayContext) (jsplugin.NativePolicyResult, error) {
	if plugin.key != "distribution-risk" {
		return jsplugin.NativePolicyResult{Allowed: true}, nil
	}
	c, _ := input.Host.(*gin.Context)
	if c == nil {
		return jsplugin.NativePolicyResult{Allowed: true}, nil
	}
	decision, err := service.CheckDistributionRisk(c, input.UserID, input.TokenID, input.IP, input.UserAgent, input.SessionID)
	if err != nil {
		return jsplugin.NativePolicyResult{Allowed: true}, err
	}
	result := jsplugin.NativePolicyResult{Allowed: decision == nil || !decision.Blocked, Code: "distribution_risk_blocked", Message: "distribution risk policy rejected the request"}
	if decision != nil {
		result.Release = decision.Release
	}
	return result, nil
}

type nativeRequestPluginDefinition struct {
	Key           string
	Name          string
	NameZH        string
	Description   string
	DescriptionZH string
	HostHooks     []string
}

var nativeRequestPluginDefinitions = []nativeRequestPluginDefinition{
	{Key: "protocol-policy", Name: "Protocol policy", NameZH: "协议策略", Description: "Selects and converts compatible upstream protocols", DescriptionZH: "选择并转换兼容的上游协议", HostHooks: []string{jsplugin.NativeHookCandidate}},
	{Key: "client-policy", Name: "Client policy", NameZH: "客户端策略", Description: "Applies client identity and channel access policies", DescriptionZH: "应用客户端识别和频道访问策略", HostHooks: []string{jsplugin.NativeHookCandidate}},
	{Key: "prompt-audit", Name: "Prompt audit", NameZH: "提示词审计", Description: "Inspects prompts and model replies before delivery", DescriptionZH: "在发送前检查提示词和模型回复", HostHooks: []string{jsplugin.NativeHookPromptInput, jsplugin.NativeHookPromptOutput, jsplugin.NativeHookPromptRecord}},
	{Key: "prompt-wordlists", Name: "Prompt wordlists", NameZH: "提示词词库", Description: "Matches configured prompt wordlists", DescriptionZH: "匹配已配置的提示词词库", HostHooks: []string{jsplugin.NativeHookPromptInput}},
	{Key: "distribution-risk", Name: "Distribution risk", NameZH: "分发风控", Description: "Applies distribution risk holds and throttles", DescriptionZH: "应用分发风控的拦截和限流", HostHooks: []string{jsplugin.NativeHookRelay}},
}

// registerNativeRequestPlugins publishes the host adapters as factory plugins.
// They deliberately have no task or provider part and therefore never appear
// as channel providers. Their instances are managed by request_plugin_setting.
func registerNativeRequestPlugins() {
	for _, definition := range nativeRequestPluginDefinitions {
		meta := jsplugin.Meta{
			APIVersion:   jsplugin.APIVersion1,
			Key:          definition.Key,
			Name:         definition.Name,
			NameI18n:     jsplugin.LocalizedText{"zh-CN": definition.NameZH, "zh-TW": definition.NameZH},
			Description:  jsplugin.LocalizedText{"en": definition.Description, "zh-CN": definition.DescriptionZH, "zh-TW": definition.DescriptionZH},
			Version:      "1.0.0",
			Author:       jsplugin.AuthorMeta{Name: "new-api"},
			Models:       []string{},
			FetchMode:    "",
			AllowedHosts: []string{},
		}
		if _, err := jsplugin.DefaultRegistry.RegisterNativeRequestFactory(meta, definition.HostHooks, nativeRequestPlugin{key: definition.Key}); err != nil {
			panic(fmt.Sprintf("register native request plugin %s: %v", definition.Key, err))
		}
	}
}
