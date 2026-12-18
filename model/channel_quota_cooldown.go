package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/service/modelmapping"
	"gorm.io/gorm"
)

const (
	quotaCooldownsOtherInfoKey    = "quota_cooldowns"
	manualScheduleOverrideInfoKey = "manual_schedule_override"
	quotaCooldownReason           = "Upstream quota exhausted"
)

type manualScheduleOverrideState struct {
	Active bool  `json:"active"`
	Until  int64 `json:"until,omitempty"`
}

func ChannelCredentialFingerprint(key string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (channel *Channel) QuotaCooldowns() []hostdto.ChannelQuotaCooldownState {
	if channel == nil {
		return nil
	}
	raw, ok := channel.GetOtherInfo()[quotaCooldownsOtherInfoKey]
	if !ok || raw == nil {
		return nil
	}
	encoded, err := common.Marshal(raw)
	if err != nil {
		return nil
	}
	var states []hostdto.ChannelQuotaCooldownState
	if err := common.Unmarshal(encoded, &states); err != nil {
		common.SysLog(common.LogText("failed to parse channel quota cooldowns: channel_id=%d, error=%v", channel.Id, err))
		return nil
	}
	return states
}

func (channel *Channel) ActiveQuotaCooldowns(now time.Time) []hostdto.ChannelQuotaCooldownState {
	states := channel.QuotaCooldowns()
	active := make([]hostdto.ChannelQuotaCooldownState, 0, len(states))
	for _, state := range states {
		if state.Until > now.Unix() {
			active = append(active, state)
		}
	}
	return active
}

func (channel *Channel) HasActiveQuotaCooldownAt(now time.Time) bool {
	return len(channel.ActiveQuotaCooldowns(now)) > 0
}

func (channel *Channel) IsQuotaCoolingAt(now time.Time) bool {
	for _, state := range channel.ActiveQuotaCooldowns(now) {
		if state.Scope == hostdto.ChannelQuotaCooldownScopeChannel {
			return true
		}
	}
	return false
}

func (channel *Channel) HasPartialQuotaCooldown(now time.Time) bool {
	for _, state := range channel.ActiveQuotaCooldowns(now) {
		if state.Scope != hostdto.ChannelQuotaCooldownScopeChannel {
			return true
		}
	}
	return false
}

func (channel *Channel) IsQuotaCoolingForModel(group string, modelName string, now time.Time) bool {
	if channel == nil {
		return false
	}
	for _, state := range channel.ActiveQuotaCooldowns(now) {
		if state.Scope == hostdto.ChannelQuotaCooldownScopeChannel || channel.quotaCooldownStateMatchesModel(state, group, modelName) {
			if state.Scope != hostdto.ChannelQuotaCooldownScopeCredential && state.Scope != hostdto.ChannelQuotaCooldownScopeModelCredential {
				return true
			}
		}
	}
	return !channel.HasQuotaCredentialForModel(group, modelName, now)
}

func (channel *Channel) quotaCooldownStateMatchesModel(state hostdto.ChannelQuotaCooldownState, group string, modelName string) bool {
	if modelName == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(state.Model), strings.TrimSpace(modelName)) ||
		strings.EqualFold(strings.TrimSpace(state.UpstreamModel), strings.TrimSpace(modelName)) {
		return state.Group == "" || group == "" || state.Group == group
	}
	mappedModel, err := modelmapping.Resolve(channel.GetModelMapping(), modelName)
	if err != nil || mappedModel.Model == modelName {
		return false
	}
	return (strings.EqualFold(strings.TrimSpace(state.Model), strings.TrimSpace(mappedModel.Model)) ||
		strings.EqualFold(strings.TrimSpace(state.UpstreamModel), strings.TrimSpace(mappedModel.Model))) &&
		(state.Group == "" || group == "" || state.Group == group)
}

func (channel *Channel) IsCredentialQuotaCooling(group string, modelName string, key string, now time.Time) bool {
	if channel == nil || key == "" {
		return false
	}
	fingerprint := ChannelCredentialFingerprint(key)
	for _, state := range channel.ActiveQuotaCooldowns(now) {
		switch state.Scope {
		case hostdto.ChannelQuotaCooldownScopeChannel:
			return true
		case hostdto.ChannelQuotaCooldownScopeModel:
			if channel.quotaCooldownStateMatchesModel(state, group, modelName) {
				return true
			}
		case hostdto.ChannelQuotaCooldownScopeCredential:
			if state.CredentialFingerprint == fingerprint && (state.Group == "" || group == "" || state.Group == group) {
				return true
			}
		case hostdto.ChannelQuotaCooldownScopeModelCredential:
			if state.CredentialFingerprint == fingerprint && channel.quotaCooldownStateMatchesModel(state, group, modelName) {
				return true
			}
		}
	}
	return false
}

func (channel *Channel) HasQuotaCredentialForModel(group string, modelName string, now time.Time) bool {
	if channel == nil {
		return false
	}
	keys := []string{channel.Key}
	if channel.ChannelInfo.IsMultiKey {
		keys = channel.GetKeys()
	}
	if len(keys) == 0 {
		return false
	}
	for i, key := range keys {
		if channel.ChannelInfo.IsMultiKey && channel.ChannelInfo.MultiKeyStatusList != nil {
			if status, exists := channel.ChannelInfo.MultiKeyStatusList[i]; exists && status != common.ChannelStatusEnabled {
				continue
			}
		}
		if !channel.IsCredentialQuotaCooling(group, modelName, key, now) {
			return true
		}
	}
	return false
}

func (channel *Channel) QuotaCooldownDisableReasons(now time.Time) []hostdto.ChannelDisableReason {
	states := channel.ActiveQuotaCooldowns(now)
	reasons := make([]hostdto.ChannelDisableReason, 0, len(states))
	for _, state := range states {
		reasons = append(reasons, hostdto.ChannelDisableReason{Source: "quota_cooldown", Scope: state.Scope, Model: state.Model, Until: state.Until, Reason: state.Reason})
	}
	return reasons
}

// AddChannelQuotaCooldown atomically upserts one cooldown scope. A newer
// refusal can extend an existing cooldown but cannot shorten it.
func AddChannelQuotaCooldown(channelID int, state hostdto.ChannelQuotaCooldownState) (bool, error) {
	if channelID <= 0 || state.Until <= time.Now().Unix() {
		return false, fmt.Errorf("invalid channel quota cooldown")
	}
	if state.Scope == "" {
		state.Scope = hostdto.ChannelQuotaCooldownScopeChannel
	}
	if state.Scope != hostdto.ChannelQuotaCooldownScopeChannel && state.Scope != hostdto.ChannelQuotaCooldownScopeModel &&
		state.Scope != hostdto.ChannelQuotaCooldownScopeCredential && state.Scope != hostdto.ChannelQuotaCooldownScopeModelCredential {
		return false, fmt.Errorf("invalid channel quota cooldown scope")
	}
	if (state.Scope == hostdto.ChannelQuotaCooldownScopeModel || state.Scope == hostdto.ChannelQuotaCooldownScopeModelCredential) && state.Model == "" {
		return false, fmt.Errorf("model-scoped quota cooldown requires a model")
	}
	if (state.Scope == hostdto.ChannelQuotaCooldownScopeCredential || state.Scope == hostdto.ChannelQuotaCooldownScopeModelCredential) && state.CredentialFingerprint == "" {
		return false, fmt.Errorf("credential-scoped quota cooldown requires a fingerprint")
	}
	if state.CreatedAt == 0 {
		state.CreatedAt = common.GetTimestamp()
	}
	if state.Reason == "" {
		state.Reason = quotaCooldownReason
	}

	written, err := UpdateChannelOtherInfo(channelID, func(_ *gorm.DB, channel *Channel) (map[string]any, error) {
		info := channel.GetOtherInfo()
		now := time.Now().Unix()
		states := make([]hostdto.ChannelQuotaCooldownState, 0, len(channel.QuotaCooldowns())+1)
		found := false
		changed := false
		for _, existing := range channel.QuotaCooldowns() {
			if existing.Until <= now {
				changed = true
				continue
			}
			if sameQuotaCooldownScope(existing, state) {
				previous := existing
				if state.Until >= existing.Until {
					existing.Until = state.Until
					existing.Reason = state.Reason
				}
				existing.CreatedAt = min(existing.CreatedAt, state.CreatedAt)
				state = existing
				found = true
				changed = changed || previous != existing
			}
			states = append(states, existing)
		}
		if !found {
			states = append(states, state)
			changed = true
		}
		if !changed {
			return nil, nil
		}
		slices.SortFunc(states, func(a, b hostdto.ChannelQuotaCooldownState) int {
			if a.Until < b.Until {
				return -1
			}
			if a.Until > b.Until {
				return 1
			}
			return strings.Compare(a.Scope+a.Group+a.Model+a.CredentialFingerprint, b.Scope+b.Group+b.Model+b.CredentialFingerprint)
		})
		info[quotaCooldownsOtherInfoKey] = states
		channel.SetOtherInfo(info)
		return map[string]any{}, nil
	})
	if err != nil || !written {
		return written, err
	}
	refreshQuotaCooldownChannelCache(channelID)
	BumpSyncTopic(SyncTopicChannels)
	InvalidatePricingCache()
	return true, nil
}

// PruneExpiredChannelQuotaCooldowns removes only expired cooldown entries and
// leaves manual, scheduled, and ordinary automatic disable state untouched.
func PruneExpiredChannelQuotaCooldowns(channelID int, now time.Time) (bool, error) {
	written, err := UpdateChannelOtherInfo(channelID, func(_ *gorm.DB, channel *Channel) (map[string]any, error) {
		states := channel.QuotaCooldowns()
		active := make([]hostdto.ChannelQuotaCooldownState, 0, len(states))
		for _, state := range states {
			if state.Until > now.Unix() {
				active = append(active, state)
			}
		}
		if len(active) == len(states) {
			return nil, nil
		}
		info := channel.GetOtherInfo()
		if len(active) == 0 {
			delete(info, quotaCooldownsOtherInfoKey)
		} else {
			info[quotaCooldownsOtherInfoKey] = active
		}
		channel.SetOtherInfo(info)
		return map[string]any{}, nil
	})
	if err == nil && written {
		refreshQuotaCooldownChannelCache(channelID)
		BumpSyncTopic(SyncTopicChannels)
		InvalidatePricingCache()
	}
	return written, err
}

func sameQuotaCooldownScope(a, b hostdto.ChannelQuotaCooldownState) bool {
	return a.Scope == b.Scope && a.Group == b.Group && strings.EqualFold(a.Model, b.Model) &&
		strings.EqualFold(a.UpstreamModel, b.UpstreamModel) && a.CredentialFingerprint == b.CredentialFingerprint
}

func ClearChannelQuotaCooldowns(channelID int) (bool, error) {
	written, err := UpdateChannelOtherInfo(channelID, func(_ *gorm.DB, channel *Channel) (map[string]any, error) {
		info := channel.GetOtherInfo()
		if _, exists := info[quotaCooldownsOtherInfoKey]; !exists {
			return nil, nil
		}
		delete(info, quotaCooldownsOtherInfoKey)
		channel.SetOtherInfo(info)
		return map[string]any{}, nil
	})
	if err != nil || !written {
		return written, err
	}
	refreshQuotaCooldownChannelCache(channelID)
	BumpSyncTopic(SyncTopicChannels)
	InvalidatePricingCache()
	return true, nil
}

func refreshQuotaCooldownChannelCache(channelID int) {
	if !common.MemoryCacheEnabled {
		return
	}
	channel, err := GetChannelById(channelID, true)
	if err != nil || channel == nil {
		return
	}
	CacheUpdateChannel(channel)
}

func (channel *Channel) manualScheduleOverride(now time.Time) (bool, int64) {
	if channel == nil {
		return false, 0
	}
	raw, ok := channel.GetOtherInfo()[manualScheduleOverrideInfoKey]
	if !ok || raw == nil {
		return false, 0
	}
	encoded, err := common.Marshal(raw)
	if err != nil {
		return false, 0
	}
	var state manualScheduleOverrideState
	if err := common.Unmarshal(encoded, &state); err != nil || !state.Active {
		return false, 0
	}
	if state.Until > 0 && now.Unix() >= state.Until {
		return false, 0
	}
	return true, state.Until
}

// ResetChannelDisableState is the explicit manual-enable action. It removes
// every current channel/model/key disable, clears quota cooldowns, and bypasses
// the current scheduled restriction until the next schedule transition while
// preserving the configured schedule.
func ResetChannelDisableState(channelID int, now time.Time) (bool, error) {
	written, err := UpdateChannelOtherInfo(channelID, func(_ *gorm.DB, channel *Channel) (map[string]any, error) {
		info := channel.GetOtherInfo()
		changed := channel.Status != common.ChannelStatusEnabled || len(channel.GetDisabledModels()) > 0 || len(channel.QuotaCooldowns()) > 0 || channel.hasKeyDisableState()
		if !channel.Schedule.IsAvailableAt(now) {
			state := channel.Schedule.StateAt(now)
			override := manualScheduleOverrideState{Active: true}
			if state.NextTransitionAt != nil {
				override.Until = *state.NextTransitionAt
			}
			info[manualScheduleOverrideInfoKey] = override
			changed = true
		} else if _, ok := info[manualScheduleOverrideInfoKey]; ok {
			delete(info, manualScheduleOverrideInfoKey)
			changed = true
		}
		if !changed {
			return nil, nil
		}
		channel.Status = common.ChannelStatusEnabled
		channel.ChannelInfo.MultiKeyStatusList = nil
		channel.ChannelInfo.MultiKeyDisabledReason = nil
		channel.ChannelInfo.MultiKeyDisabledTime = nil
		delete(info, disabledModelsOtherInfoKey)
		delete(info, quotaCooldownsOtherInfoKey)
		delete(info, "status_reason")
		info["status_time"] = common.GetTimestamp()
		channel.SetOtherInfo(info)
		return map[string]any{"status": common.ChannelStatusEnabled, "channel_info": channel.ChannelInfo}, nil
	})
	if err != nil || !written {
		return written, err
	}
	if err := UpdateAbilityStatus(channelID, true); err != nil {
		return false, err
	}
	refreshQuotaCooldownChannelCache(channelID)
	BumpSyncTopic(SyncTopicChannels)
	InvalidatePricingCache()
	return true, nil
}

func (channel *Channel) hasKeyDisableState() bool {
	if channel == nil {
		return false
	}
	return len(channel.ChannelInfo.MultiKeyStatusList) > 0
}

func ClearChannelScheduleOverride(channelID int) (bool, error) {
	written, err := UpdateChannelOtherInfo(channelID, func(_ *gorm.DB, channel *Channel) (map[string]any, error) {
		info := channel.GetOtherInfo()
		if _, exists := info[manualScheduleOverrideInfoKey]; !exists {
			return nil, nil
		}
		delete(info, manualScheduleOverrideInfoKey)
		channel.SetOtherInfo(info)
		return map[string]any{}, nil
	})
	if err == nil && written {
		refreshQuotaCooldownChannelCache(channelID)
		BumpSyncTopic(SyncTopicChannels)
	}
	return written, err
}
