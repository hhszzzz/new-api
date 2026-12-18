package middleware

import (
	"fmt"
	hostdto "github.com/QuantumNous/new-api/dto"
	hosttypes "github.com/QuantumNous/new-api/types"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/service/channelcompat"
	"github.com/QuantumNous/new-api/service/clientpolicy"
	"github.com/QuantumNous/new-api/service/protocolstate"
	"github.com/gin-gonic/gin"
)

type autoProtocolAttempt struct {
	Channel                *model.Channel
	ChannelID              int
	EffectiveUpstreamModel string
	RequestProtocol        channelcompat.Protocol
	ProtocolOrder          []channelcompat.Protocol
	CurrentIndex           int
	RetryPending           bool
}

func BuildChannelCandidateFilter(c *gin.Context, modelName string, groups ...string) model.ChannelCandidateFilter {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return nil
	}
	protocol := channelcompat.DetectRequestProtocol(c.Request.URL.Path)
	requestPath := c.Request.URL.Path
	features := requestProtocolFeatures(c, protocol)
	modelName = strings.TrimSpace(modelName)
	client := requestClient(c)
	bridgeClassifierOwnsProtocolFiltering := protocol == channelcompat.ProtocolResponses || protocol == channelcompat.ProtocolMessages
	protocolManaged := requestplugin.NativePluginManaged(c, "protocol-policy")
	group := requestPluginGroup(c)
	if len(groups) > 0 {
		group = groups[0]
	}
	return func(channel *model.Channel) bool {
		pluginFormat := string(protocol)
		_, pinnedEndpoint := pinnedEndpointCandidateForChannel(c, channel, c.GetString("expected_task_plugin_key"))
		if pinnedEndpoint || providerPluginChannelServesRequest(channel, requestPath, modelName) {
			pluginFormat = ""
		}
		candidateGroup := group
		if group == "auto" {
			if resolvedGroup := requestPluginGroup(c); resolvedGroup != "" && resolvedGroup != "auto" {
				candidateGroup = resolvedGroup
			}
		}
		now := time.Now()
		if channel.IsQuotaCoolingForModel(candidateGroup, modelName, now) || !channel.HasQuotaCredentialForModel(candidateGroup, modelName, now) {
			return false
		}
		if !requestplugin.NativeCandidate(c, channel, pluginFormat, modelName, "", features, candidateGroup) {
			return false
		}
		if !requestplugin.NativePluginManaged(c, "client-policy") && !clientpolicy.IsChannelAllowed(channel, client) {
			// Remember that a candidate existed but the client policy removed it,
			// so an empty result can be explained instead of reported as a plain
			// "no available channel". Allow-list policies also contribute the
			// clients they would accept, which is what the caller needs to fix
			// the request.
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
			return false
		}
		if _, matched := pinnedEndpointCandidateForChannel(c, channel, c.GetString("expected_task_plugin_key")); matched {
			return true
		}
		if providerPluginChannelServesRequest(channel, requestPath, modelName) {
			return true
		}
		if bridgeClassifierOwnsProtocolFiltering && !protocolManaged {
			return true
		}
		if protocolManaged {
			if requestplugin.NativePluginApplies(c, "protocol-policy", requestplugin.StageIngress, candidateGroup, modelName, channel.Type, channel.GetSetting().RequestPlugins) {
				return true
			}
			plans := channelcompat.PlansForRequest(channel, protocol, modelName, requestPath, features)
			return slices.ContainsFunc(plans, func(plan channelcompat.ProtocolPlan) bool {
				return plan.Status == channelcompat.StatusNative
			})
		}
		return protocol == "" || channelcompat.PlanForRequest(channel, protocol, modelName, requestPath, features).Status != channelcompat.StatusIncompatible
	}
}

func BuildChannelCandidateClassifier(c *gin.Context, modelName string, groups ...string) model.ChannelCandidateClassifier {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return nil
	}
	protocol := channelcompat.DetectRequestProtocol(c.Request.URL.Path)
	if protocol != channelcompat.ProtocolResponses && protocol != channelcompat.ProtocolMessages {
		return nil
	}
	requestPath := c.Request.URL.Path
	features := requestProtocolFeatures(c, protocol)
	modelName = strings.TrimSpace(modelName)
	group := requestPluginGroup(c)
	if len(groups) > 0 {
		group = groups[0]
	}
	protocolManaged := requestplugin.NativePluginManaged(c, "protocol-policy")
	return func(channel *model.Channel) model.ChannelCandidateClass {
		if _, matched := pinnedEndpointCandidateForChannel(c, channel, c.GetString("expected_task_plugin_key")); matched {
			return model.ChannelCandidateNative
		}
		if providerPluginChannelServesRequest(channel, requestPath, modelName) {
			return model.ChannelCandidateNative
		}
		candidateGroup := group
		if group == "auto" {
			if resolvedGroup := requestPluginGroup(c); resolvedGroup != "" && resolvedGroup != "auto" {
				candidateGroup = resolvedGroup
			}
		}
		if !requestplugin.NativeCandidate(c, channel, string(protocol), modelName, "", features, candidateGroup) {
			return model.ChannelCandidateIncompatible
		}
		plans := channelcompat.PlansForRequest(channel, protocol, modelName, requestPath, features)
		if len(plans) == 0 {
			return model.ChannelCandidateIncompatible
		}
		if protocolManaged && !requestplugin.NativePluginApplies(c, "protocol-policy", requestplugin.StageIngress, candidateGroup, modelName, channel.Type, channel.GetSetting().RequestPlugins) {
			for _, plan := range plans {
				if plan.Status == channelcompat.StatusNative {
					return model.ChannelCandidateNative
				}
			}
			return model.ChannelCandidateIncompatible
		}
		plan := plans[0]
		if plan.SelectionMode == hostdto.ProtocolSelectionModeAuto && plan.Status != channelcompat.StatusIncompatible {
			if preferred, found := channelcompat.LookupProtocolAffinity(channel, plan.EffectiveUpstreamModel, protocol); found {
				if preferredPlan, ok := findAutomaticProtocolPlan(plans, preferred); ok {
					plan = preferredPlan
				}
			} else if capabilities := channel.GetOtherSettings().ProtocolCapabilities; capabilities != nil {
				configuredProtocols, _ := capabilities.Resolve(plan.EffectiveUpstreamModel)
				if len(configuredProtocols) == 0 {
					// An unprobed automatic channel has no evidence that the entry
					// protocol is native. Keep it eligible, but do not let it outrank
					// a channel that explicitly declares native support.
					return model.ChannelCandidateConvertible
				}
			}
		}
		switch plan.Status {
		case channelcompat.StatusNative:
			return model.ChannelCandidateNative
		case channelcompat.StatusConvertible:
			return model.ChannelCandidateConvertible
		default:
			// Selection reports a single aggregate error when every candidate is
			// incompatible; remember one concrete reason so the client sees why.
			if plan.Reason != "" {
				if _, exists := common.GetContextKeyType[string](c, constant.ContextKeyProtocolIncompatibleReason); !exists {
					common.SetContextKey(c, constant.ContextKeyProtocolIncompatibleReason, plan.Reason)
				}
			}
			return model.ChannelCandidateIncompatible
		}
	}
}

// providerPluginChannelServesRequest reports a task plugin channel whose
// provider plugin declares the exact client endpoint and model. Such a route
// owns protocol compatibility itself, like an advanced custom route.
func providerPluginChannelServesRequest(channel *model.Channel, requestPath, modelName string) bool {
	if channel == nil || channel.Type != constant.ChannelTypeTaskPlugin {
		return false
	}
	generation := jsplugin.DefaultRegistry.Generation()
	plugin, ok := generation.Get(channel.GetSetting().TaskPluginKey)
	if !ok || !plugin.Meta.HasProviderPart() {
		return false
	}
	_, ok = plugin.Meta.RelayRoute(requestPath, modelName)
	return ok
}

func requestProtocolFeatures(c *gin.Context, protocol channelcompat.Protocol) channelcompat.RequestFeatureSet {
	if c == nil || protocol == "" {
		return channelcompat.RequestFeatureSet{}
	}
	if cached, ok := common.GetContextKeyType[channelcompat.RequestFeatureSet](c, constant.ContextKeyRequestFeatureSet); ok {
		return cached
	}
	features := channelcompat.RequestFeatureSet{}
	storage, err := common.GetBodyStorage(c)
	if err == nil {
		if body, bytesErr := storage.Bytes(); bytesErr == nil {
			if extracted, extractErr := channelcompat.ExtractRequestFeatureSet(protocol, body); extractErr == nil {
				features = extracted
			}
		}
	}
	common.SetContextKey(c, constant.ContextKeyRequestFeatureSet, features)
	return features
}

func requestClient(c *gin.Context) string {
	if c == nil {
		return clientpolicy.ClientUnknown
	}
	if client := common.GetContextKeyString(c, constant.ContextKeyClientName); client != "" {
		return client
	}
	identity := clientpolicy.Identify(c.Request)
	common.SetContextKey(c, constant.ContextKeyClientName, identity.Client)
	common.SetContextKey(c, constant.ContextKeyClientDetectionRule, identity.Rule)
	return identity.Client
}

func requestPluginGroup(c *gin.Context) string {
	if group := common.GetContextKeyString(c, constant.ContextKeyAutoGroup); group != "" {
		return group
	}
	return common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
}

func groupAllowsRequestClient(c *gin.Context, group string) bool {
	return RequestPluginGroupAllowsClient(c, group, common.GetContextKeyString(c, constant.ContextKeyOriginalModel), "")
}

// RequestPluginGroupAllowsClient applies the managed client-policy plugin to a
// group check. An unmanaged installation retains the legacy policy behavior.
func RequestPluginGroupAllowsClient(c *gin.Context, group, modelName, client string) bool {
	clientWasSpecified := client != ""
	if client == "" {
		client = requestClient(c)
	}
	if c != nil && requestplugin.NativePluginManaged(c, "client-policy") {
		if clientWasSpecified {
			if !requestplugin.NativePluginApplies(c, "client-policy", requestplugin.StageIngress, group, modelName, 0, nil) {
				return true
			}
			return clientpolicy.IsGroupAllowed(group, client)
		}
		return requestplugin.NativeCandidate(c, nil, "", modelName, "", nil, group)
	}
	return clientpolicy.IsGroupAllowed(group, client)
}

// RequestPluginChannelAllowsClient applies the group and channel checks at
// channel scope, including instances bound directly to that channel.
func RequestPluginChannelAllowsClient(c *gin.Context, channel *model.Channel, group, modelName, client string) bool {
	if channel == nil {
		return false
	}
	clientWasSpecified := client != ""
	if client == "" {
		client = requestClient(c)
	}
	if c != nil && requestplugin.NativePluginManaged(c, "client-policy") {
		if !requestplugin.NativePluginApplies(c, "client-policy", requestplugin.StageIngress, group, modelName, channel.Type, channel.GetSetting().RequestPlugins) {
			return true
		}
		if !clientWasSpecified {
			return requestplugin.NativeCandidate(c, channel, "", modelName, "", nil, group)
		}
	}
	return clientpolicy.IsGroupAllowed(group, client) && clientpolicy.IsChannelAllowed(channel, client)
}

func applySelectedChannelCompatibility(c *gin.Context, channel *model.Channel, modelName string) error {
	if c == nil || c.Request == nil || c.Request.URL == nil || channel == nil {
		return nil
	}
	c.Request = c.Request.WithContext(relayconvert.WithProtocolBridgeContext(c.Request.Context()))
	common.SetContextKey(c, constant.ContextKeyProtocolResponseStreamState, nil)
	protocol := channelcompat.DetectRequestProtocol(c.Request.URL.Path)
	pluginFormat := string(protocol)
	_, pinnedEndpoint := pinnedEndpointCandidateForChannel(c, channel, c.GetString("expected_task_plugin_key"))
	if pinnedEndpoint || providerPluginChannelServesRequest(channel, c.Request.URL.Path, modelName) {
		pluginFormat = ""
	}
	features := requestProtocolFeatures(c, protocol)
	if !requestplugin.NativeCandidate(c, channel, pluginFormat, modelName, "", features, requestPluginGroup(c)) {
		return fmt.Errorf("request policy plugin rejected the request")
	}
	if !requestplugin.NativePluginManaged(c, "client-policy") && !clientpolicy.IsChannelAllowed(channel, requestClient(c)) {
		return fmt.Errorf("channel %d does not accept requests from %s", channel.Id, clientpolicy.DisplayName(requestClient(c)))
	}
	if _, matched := pinnedEndpointCandidateForChannel(c, channel, c.GetString("expected_task_plugin_key")); matched {
		// A prepared plugin endpoint implements its declared host protocol itself.
		// Ordinary channel protocol capabilities do not describe that endpoint.
		common.SetContextKey(c, constant.ContextKeyProtocolAutoAttempt, nil)
		common.SetContextKey(c, constant.ContextKeyProtocolPlan, nil)
		return nil
	}
	if protocol == "" {
		return nil
	}
	if providerPluginChannelServesRequest(channel, c.Request.URL.Path, modelName) {
		common.SetContextKey(c, constant.ContextKeyProtocolAutoAttempt, nil)
		common.SetContextKey(c, constant.ContextKeyProtocolPlan, nil)
		return nil
	}
	plans := channelcompat.PlansForRequest(channel, protocol, modelName, c.Request.URL.Path, features)
	if requestplugin.NativePluginManaged(c, "protocol-policy") && !requestplugin.NativePluginApplies(c, "protocol-policy", requestplugin.StageIngress, requestPluginGroup(c), modelName, channel.Type, channel.GetSetting().RequestPlugins) {
		for _, nativePlan := range plans {
			if nativePlan.Status == channelcompat.StatusNative {
				common.SetContextKey(c, constant.ContextKeyProtocolAutoAttempt, nil)
				setProtocolPlanContext(c, protocol, nativePlan)
				return nil
			}
		}
		return fmt.Errorf("channel %d does not support native %s requests for model %s", channel.Id, protocol, modelName)
	}
	plan := plans[0]
	if plan.SelectionMode == hostdto.ProtocolSelectionModeAuto && plan.Status != channelcompat.StatusIncompatible {
		plan = selectAutomaticProtocolPlan(c, channel, plans)
	} else {
		common.SetContextKey(c, constant.ContextKeyProtocolAutoAttempt, nil)
	}
	if plan.Status == channelcompat.StatusIncompatible {
		reason := plan.Reason
		if reason == "" {
			reason = "protocol or request features are incompatible"
		}
		return fmt.Errorf(
			"channel %d does not support %s requests for model %s: %s",
			channel.Id,
			protocol,
			modelName,
			reason,
		)
	}
	setProtocolPlanContext(c, protocol, plan)
	return nil
}

func setProtocolPlanContext(c *gin.Context, protocol channelcompat.Protocol, plan channelcompat.ProtocolPlan) {
	common.SetContextKey(c, constant.ContextKeyRequestProtocol, string(protocol))
	common.SetContextKey(c, constant.ContextKeyUpstreamProtocol, string(plan.UpstreamProtocol))
	common.SetContextKey(c, constant.ContextKeyProtocolConverter, plan.RequestConverter)
	common.SetContextKey(c, constant.ContextKeyProtocolLossyConversion, strings.Join(plan.LossyContentTypes, ","))
	common.SetContextKey(c, constant.ContextKeyProtocolStateMode, plan.StateMode)
	common.SetContextKey(c, constant.ContextKeyProtocolPlan, plan)
}

func selectAutomaticProtocolPlan(c *gin.Context, channel *model.Channel, plans []channelcompat.ProtocolPlan) channelcompat.ProtocolPlan {
	firstPlan := plans[0]
	if attempt, ok := common.GetContextKeyType[*autoProtocolAttempt](c, constant.ContextKeyProtocolAutoAttempt); ok &&
		attempt != nil && attempt.ChannelID == channel.Id &&
		attempt.EffectiveUpstreamModel == firstPlan.EffectiveUpstreamModel &&
		attempt.RequestProtocol == firstPlan.RequestProtocol &&
		attempt.CurrentIndex >= 0 && attempt.CurrentIndex < len(attempt.ProtocolOrder) {
		if plan, found := findAutomaticProtocolPlan(plans, attempt.ProtocolOrder[attempt.CurrentIndex]); found {
			attempt.Channel = channel
			attempt.RetryPending = false
			common.SetContextKey(c, constant.ContextKeyProtocolAutoAttempt, attempt)
			return plan
		}
	}

	protocolOrder := make([]channelcompat.Protocol, 0, len(plans))
	for _, plan := range plans {
		if plan.Status == channelcompat.StatusIncompatible {
			continue
		}
		protocolOrder = append(protocolOrder, plan.UpstreamProtocol)
	}
	if preferred, found := channelcompat.LookupProtocolAffinity(channel, firstPlan.EffectiveUpstreamModel, firstPlan.RequestProtocol); found {
		protocolOrder = prioritizeAutomaticProtocol(protocolOrder, preferred)
	}
	if binding, ok := common.GetContextKeyType[*protocolstate.SelectionBinding](c, constant.ContextKeyProtocolStateBinding); ok &&
		binding != nil && binding.ChannelID == channel.Id && binding.UpstreamProtocol != "" {
		protocolOrder = prioritizeAutomaticProtocol(protocolOrder, binding.UpstreamProtocol)
	}

	attempt := &autoProtocolAttempt{
		Channel:                channel,
		ChannelID:              channel.Id,
		EffectiveUpstreamModel: firstPlan.EffectiveUpstreamModel,
		RequestProtocol:        firstPlan.RequestProtocol,
		ProtocolOrder:          protocolOrder,
	}
	common.SetContextKey(c, constant.ContextKeyProtocolAutoAttempt, attempt)
	if len(protocolOrder) > 0 {
		if plan, found := findAutomaticProtocolPlan(plans, protocolOrder[0]); found {
			return plan
		}
	}
	return firstPlan
}

func prioritizeAutomaticProtocol(protocols []channelcompat.Protocol, preferred channelcompat.Protocol) []channelcompat.Protocol {
	for index, protocol := range protocols {
		if protocol != preferred || index == 0 {
			continue
		}
		reordered := make([]channelcompat.Protocol, 0, len(protocols))
		reordered = append(reordered, preferred)
		reordered = append(reordered, protocols[:index]...)
		reordered = append(reordered, protocols[index+1:]...)
		return reordered
	}
	return protocols
}

func findAutomaticProtocolPlan(plans []channelcompat.ProtocolPlan, protocol channelcompat.Protocol) (channelcompat.ProtocolPlan, bool) {
	for _, plan := range plans {
		if plan.Status != channelcompat.StatusIncompatible && plan.UpstreamProtocol == protocol {
			return plan, true
		}
	}
	return channelcompat.ProtocolPlan{}, false
}

func AdvanceAutoProtocolAttempt(c *gin.Context, apiError *hosttypes.NewAPIError) bool {
	if c == nil || c.Writer == nil || c.Writer.Written() || !channelcompat.IsProtocolUnsupportedError(apiError) {
		return false
	}
	attempt, ok := common.GetContextKeyType[*autoProtocolAttempt](c, constant.ContextKeyProtocolAutoAttempt)
	if !ok || attempt == nil || attempt.CurrentIndex < 0 || attempt.CurrentIndex >= len(attempt.ProtocolOrder) {
		return false
	}
	plan, ok := common.GetContextKeyType[channelcompat.ProtocolPlan](c, constant.ContextKeyProtocolPlan)
	if !ok || plan.SelectionMode != hostdto.ProtocolSelectionModeAuto || plan.UpstreamProtocol != attempt.ProtocolOrder[attempt.CurrentIndex] {
		return false
	}

	channelcompat.ForgetProtocolAffinity(attempt.Channel, attempt.EffectiveUpstreamModel, attempt.RequestProtocol)
	if attempt.CurrentIndex+1 >= len(attempt.ProtocolOrder) {
		return false
	}
	attempt.CurrentIndex++
	attempt.RetryPending = true
	common.SetContextKey(c, constant.ContextKeyProtocolAutoAttempt, attempt)
	return true
}

func PendingAutoProtocolRetryChannelID(c *gin.Context) (int, bool) {
	if c == nil {
		return 0, false
	}
	attempt, ok := common.GetContextKeyType[*autoProtocolAttempt](c, constant.ContextKeyProtocolAutoAttempt)
	if !ok || attempt == nil || !attempt.RetryPending || attempt.ChannelID <= 0 {
		return 0, false
	}
	return attempt.ChannelID, true
}

func CommitAutoProtocolAffinity(c *gin.Context) {
	if c == nil || !protocolstate.AttemptCompleted(c) {
		return
	}
	attempt, ok := common.GetContextKeyType[*autoProtocolAttempt](c, constant.ContextKeyProtocolAutoAttempt)
	if !ok || attempt == nil || attempt.CurrentIndex < 0 || attempt.CurrentIndex >= len(attempt.ProtocolOrder) {
		return
	}
	plan, ok := common.GetContextKeyType[channelcompat.ProtocolPlan](c, constant.ContextKeyProtocolPlan)
	if !ok || plan.SelectionMode != hostdto.ProtocolSelectionModeAuto || plan.UpstreamProtocol != attempt.ProtocolOrder[attempt.CurrentIndex] {
		return
	}
	channelcompat.RememberProtocolAffinity(attempt.Channel, attempt.EffectiveUpstreamModel, attempt.RequestProtocol, plan.UpstreamProtocol)
}
