package requestplugin

import (
	"context"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
)

// NativePluginManaged reports whether a legacy host policy has been adopted
// by the request-plugin lifecycle. Its old entry point must then defer
// enablement to saved instances, including the case where an administrator
// deleted the migrated instance.
func NativePluginManaged(c *gin.Context, key string) bool {
	if c == nil {
		return request_plugin_setting.IsPluginManaged(key)
	}
	return planFor(c).IsManaged(key)
}

// NativePluginApplies reports whether an enabled native plugin instance is in
// scope for the request at stage.
func NativePluginApplies(c *gin.Context, key, stage, group, modelName string, channelType int, bound []string) bool {
	if c == nil {
		return false
	}
	p := planFor(c)
	if p == nil {
		return false
	}
	for _, instance := range p.nativeScope(nativeHookFor(key, stage), group, modelName, channelType, bound) {
		if instance.Plugin == key {
			return true
		}
	}
	return false
}

func nativeHookFor(plugin, stage string) string {
	switch plugin {
	case "protocol-policy", "client-policy":
		return jsplugin.NativeHookCandidate
	case "distribution-risk":
		return jsplugin.NativeHookRelay
	default:
		return stage
	}
}

// NativeCandidate runs candidate hooks for the concrete candidate, using the
// global/group/channel order already defined by the request-plugin planner.
func NativeCandidate(c *gin.Context, channel *model.Channel, format, modelName, upstreamModel string, features any, groups ...string) bool {
	if c == nil {
		return true
	}
	cache, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyNativeCandidateResults)
	if cache == nil {
		cache = make(map[string]bool)
	}
	p := planFor(c)
	if p == nil {
		return true
	}
	channelID, channelType := 0, 0
	var bound []string
	if channel != nil {
		channelID, channelType = channel.Id, channel.Type
		bound = channel.GetSetting().RequestPlugins
	}
	group := requestGroup(c)
	if len(groups) > 0 {
		group = groups[0]
	}
	cacheKey := fmt.Sprintf("%d:%d:%s:%s:%s", channelID, channelType, modelName, format, group)
	if result, exists := cache[cacheKey]; exists {
		return result
	}
	allowed := true
	// Candidate policies are fixed governance stages. The saved instance order
	// still controls repeated instances of one policy, while the two policy
	// kinds always run client admission before protocol eligibility.
	for _, policy := range []struct {
		key   string
		stage string
	}{
		{key: "client-policy", stage: StageClientPolicy},
		{key: "protocol-policy", stage: StageProtocolPolicy},
	} {
		policyAllowed := true
		for _, instance := range p.nativeScope(jsplugin.NativeHookCandidate, group, modelName, channelType, bound) {
			if instance.Plugin != policy.key {
				continue
			}
			plugin := p.plugins[instance.Plugin]
			if plugin == nil {
				continue
			}
			handler, ok := plugin.Native.(jsplugin.NativeCandidatePolicyHandler)
			if !ok {
				continue
			}
			result, err := handler.Candidate(c.Request.Context(), jsplugin.NativeCandidateContext{
				Host: c, Channel: channel, Features: features, Group: group, Path: c.Request.URL.Path, Model: modelName,
				Format: format, ChannelID: channelID, ChannelType: channelType,
				UpstreamModel: upstreamModel, Plugin: instance.Plugin,
				InstanceID: instance.ID, InstanceName: instance.Name,
				InstanceConfig: instance.Config,
			})
			if err != nil || !result.Allowed {
				if result.Code == "protocol_incompatible" && result.Message != "" {
					if _, exists := common.GetContextKeyType[string](c, constant.ContextKeyProtocolIncompatibleReason); !exists {
						common.SetContextKey(c, constant.ContextKeyProtocolIncompatibleReason, result.Message)
					}
				}
				policyAllowed = false
				break
			}
		}
		p.addTrace(policy.stage, map[bool]string{true: "allowed", false: "blocked"}[policyAllowed], "native_policy", !policyAllowed)
		if !policyAllowed {
			allowed = false
			break
		}
	}
	cache[cacheKey] = allowed
	common.SetContextKey(c, constant.ContextKeyNativeCandidateResults, cache)
	return allowed
}

// NativeRelay runs post-selection native policy hooks using the same instance
// list and scope rules as the other request-processing stages.
func NativeRelay(ctx context.Context, c *gin.Context, input jsplugin.NativeRelayContext, modelName, group string, channel *jsplugin.TransformChannel, bound []string) (*service.DistributionRiskDecision, error, bool) {
	protocol := ""
	if c.Request != nil && c.Request.URL != nil {
		protocol = c.Request.URL.Path
	}
	service.SetDistributionRiskRequest(c, group, modelName, protocol)
	p := planFor(c)
	if p == nil {
		return nil, nil, false
	}
	managed := p.IsManaged("distribution-risk")
	decision := &service.DistributionRiskDecision{}
	handled := managed
	checked := make(map[string]struct{})
	for _, instance := range p.nativeScope(jsplugin.NativeHookRelay, group, modelName, channelType(channel), bound) {
		if instance.Plugin != "distribution-risk" {
			continue
		}
		plugin := p.plugins[instance.Plugin]
		if plugin == nil {
			continue
		}
		if _, alreadyChecked := checked[instance.Plugin]; alreadyChecked {
			continue
		}
		handler, ok := plugin.Native.(jsplugin.NativeRelayPolicyHandler)
		if !ok {
			continue
		}
		checked[instance.Plugin] = struct{}{}
		handled = true
		input.Plugin, input.InstanceID, input.InstanceName = instance.Plugin, instance.ID, instance.Name
		input.InstanceConfig = instance.Config
		result, err := handler.Relay(ctx, input)
		if err != nil {
			p.addTrace(StageDistributionRisk, "failed", "native_policy", true)
			return decision, err, true
		}
		decision.Blocked = decision.Blocked || !result.Allowed
		if result.Release != nil {
			previous := decision.Release
			decision.Release = func() {
				if previous != nil {
					previous()
				}
				result.Release()
			}
		}
	}
	p.addTrace(StageDistributionRisk, map[bool]string{true: "blocked", false: "allowed"}[decision.Blocked], "native_policy", decision.Blocked)
	return decision, nil, handled
}

func channelType(channel *jsplugin.TransformChannel) int {
	if channel == nil {
		return 0
	}
	return channel.Type
}
