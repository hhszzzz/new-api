package model

import (
	"cmp"
	"errors"
	"fmt"
	hostdto "github.com/QuantumNous/new-api/dto"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

var group2model2channels map[string]map[string][]int // enabled channel
var channelsIDM map[int]*Channel                     // all channels include disabled
// channel2advancedCustomConfig caches parsed Advanced Custom (type 58) configs so
// path-aware selection avoids re-parsing JSON per request. Refreshed on full sync.
var channel2advancedCustomConfig map[int]*hostdto.AdvancedCustomConfig
var channelSyncLock sync.RWMutex

// channelCacheReloadLock runs one channel cache reload at a time, so a reload
// that read the database earlier never publishes over a later one.
var channelCacheReloadLock sync.Mutex

func InitChannelCache() {
	channelCacheReloadLock.Lock()
	defer channelCacheReloadLock.Unlock()
	if !common.MemoryCacheEnabled {
		InvalidatePricingCache()
		rebuildTaskAliasView()
		return
	}
	newChannelId2channel := make(map[int]*Channel)
	newChannel2advancedCustomConfig := make(map[int]*hostdto.AdvancedCustomConfig)
	var channels []*Channel
	if err := DB.Find(&channels).Error; err != nil {
		common.SysError(fmt.Sprintf("failed to load channels for cache: %v", err))
		return
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		common.SysError(fmt.Sprintf("failed to hydrate channel aggregates: %v", err))
		return
	}
	for _, channel := range channels {
		newChannelId2channel[channel.Id] = channel
		if channel.Type == constant.ChannelTypeAdvancedCustom {
			if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
				newChannel2advancedCustomConfig[channel.Id] = config
			}
		}
	}
	var abilities []*Ability
	abilitiesErr := DB.Find(&abilities).Error
	if abilitiesErr != nil {
		common.SysError(fmt.Sprintf("failed to load channel abilities for cache, building routes from channels only: %v", abilitiesErr))
	}
	groups := make(map[string]bool)
	abilitiesByChannel := make(map[int][]*Ability)
	for _, ability := range abilities {
		group := strings.TrimSpace(ability.Group)
		if group != "" {
			groups[group] = true
		}
		if abilitiesErr == nil && ability.Enabled {
			abilitiesByChannel[ability.ChannelId] = append(abilitiesByChannel[ability.ChannelId], ability)
		}
	}
	newGroup2model2channels := make(map[string]map[string][]int)
	for group := range groups {
		newGroup2model2channels[group] = make(map[string][]int)
	}
	appendRoute := func(group, model string, channelID int) {
		group, model = strings.TrimSpace(group), strings.TrimSpace(model)
		if group == "" || model == "" {
			return
		}
		if newGroup2model2channels[group] == nil {
			newGroup2model2channels[group] = make(map[string][]int)
		}
		newGroup2model2channels[group][model] = append(newGroup2model2channels[group][model], channelID)
	}
	if abilitiesErr == nil {
		for _, ability := range abilities {
			channel := newChannelId2channel[ability.ChannelId]
			if channel == nil || channel.Status != common.ChannelStatusEnabled || !ability.Enabled {
				continue
			}
			appendRoute(ability.Group, ability.Model, ability.ChannelId)
		}
	}

	// Sort once by priority so every group/model bucket inherits that order.
	enabledChannels := make([]*Channel, 0, len(newChannelId2channel))
	for _, channel := range newChannelId2channel {
		if channel.Status == common.ChannelStatusEnabled {
			enabledChannels = append(enabledChannels, channel)
			for group := range strings.SplitSeq(channel.Group, ",") {
				group = strings.TrimSpace(group)
				if group != "" && newGroup2model2channels[group] == nil {
					newGroup2model2channels[group] = make(map[string][]int)
				}
			}
		}
	}
	slices.SortFunc(enabledChannels, func(a, b *Channel) int {
		return cmp.Compare(b.GetPriority(), a.GetPriority())
	})
	for _, channel := range enabledChannels {
		for group := range strings.SplitSeq(channel.Group, ",") {
			group = strings.TrimSpace(group)
			if group == "" {
				continue
			}
			if abilitiesErr == nil {
				hasExactAbility := false
				for _, ability := range abilitiesByChannel[channel.Id] {
					if strings.TrimSpace(ability.Group) == group {
						hasExactAbility = true
						break
					}
				}
				if hasExactAbility || groups[group] {
					continue
				}
				// The channel and ability tables are read separately. A group that
				// appears only on the channel snapshot still inherits this channel's
				// enabled abilities until the next consistent reload.
				for _, ability := range abilitiesByChannel[channel.Id] {
					appendRoute(group, ability.Model, channel.Id)
				}
				continue
			}
			for _, model := range channel.GetModels() {
				appendRoute(group, model, channel.Id)
			}
		}
	}

	channelSyncLock.Lock()
	group2model2channels = newGroup2model2channels
	//channelsIDM = newChannelId2channel
	for i, channel := range newChannelId2channel {
		if channel.ChannelInfo.IsMultiKey {
			channel.Keys = channel.GetKeys()
			if channel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
				if oldChannel, ok := channelsIDM[i]; ok {
					// 存在旧的渠道，如果是多key且轮询，保留轮询索引信息
					if oldChannel.ChannelInfo.IsMultiKey && oldChannel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
						channel.ChannelInfo.MultiKeyPollingIndex = oldChannel.ChannelInfo.MultiKeyPollingIndex
					}
				}
			}
		}
	}
	channelsIDM = newChannelId2channel
	channel2advancedCustomConfig = newChannel2advancedCustomConfig
	channelSyncLock.Unlock()
	// Lock ordering: InvalidatePricingCache acquires updatePricingLock, and
	// GetPricing (holding updatePricingLock) nests channelSyncLock.RLock via
	// loadPricingAdvancedCustomConfigs. channelSyncLock MUST be released before
	// invalidating the pricing cache, otherwise the reversed order deadlocks.
	InvalidatePricingCache()
	rebuildTaskAliasView()
	common.SysLog(common.LogText("channels synced from database"))
}

func SyncChannelCache(frequency int) {
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		common.SysLog(common.LogText("syncing channels from database"))
		InitChannelCache()
	}
}

func GetRandomSatisfiedChannel(group string, model string, retry int, requestPath string) (*Channel, error) {
	return GetRandomSatisfiedChannelInPool(group, model, retry, requestPath, nil)
}

func GetRandomSatisfiedChannelInPool(group string, model string, retry int, requestPath string, allowedChannelIds []int) (*Channel, error) {
	return GetRandomSatisfiedChannelInPoolWithFilter(group, model, retry, requestPath, allowedChannelIds, nil)
}

func GetRandomSatisfiedChannelInPoolWithFilter(group string, model string, retry int, requestPath string, allowedChannelIds []int, candidateFilter ChannelCandidateFilter) (*Channel, error) {
	return GetRandomSatisfiedChannelInPoolWithClassifier(group, model, retry, requestPath, allowedChannelIds, candidateFilter, nil)
}

func GetRandomSatisfiedChannelInPoolWithClassifier(group string, model string, retry int, requestPath string, allowedChannelIds []int, candidateFilter ChannelCandidateFilter, candidateClassifier ChannelCandidateClassifier) (*Channel, error) {
	// if memory cache is disabled, get channel directly from database
	if !common.MemoryCacheEnabled {
		return GetChannelInPoolWithClassifier(group, model, retry, requestPath, allowedChannelIds, candidateFilter, candidateClassifier)
	}

	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	// First, try to find channels with the exact model name.
	channels := filterChannelIdsByPool(group2model2channels[group][model], allowedChannelIds)
	pathEligible := filterChannelsByRequestPathAndModel(channels, requestPath, model)
	pathUnsupported := requestPath != "" && len(pathEligible) == 0 && poolHasSchedulableChannel(channels)
	channels = filterChannelIdsByCandidate(pathEligible, candidateFilter)

	// If no channels found, try to find channels with the normalized model name.
	if len(channels) == 0 {
		normalizedModel := ratio_setting.RoutingMatchModelName(model)
		channels = filterChannelIdsByPool(group2model2channels[group][normalizedModel], allowedChannelIds)
		pathEligible = filterChannelsByRequestPathAndModel(channels, requestPath, model)
		if !pathUnsupported && requestPath != "" && len(pathEligible) == 0 && poolHasSchedulableChannel(channels) {
			pathUnsupported = true
		}
		channels = filterChannelIdsByCandidate(pathEligible, candidateFilter)
	}

	if len(channels) == 0 {
		if pathUnsupported {
			return nil, ErrNoChannelSupportsRequestPath
		}
		return nil, nil
	}
	now := time.Now()
	schedulableChannels := make([]int, 0, len(channels))
	for _, channelId := range channels {
		channel, ok := channelsIDM[channelId]
		if !ok {
			return nil, fmt.Errorf("database consistency error: channel #%d does not exist, please contact administrator", channelId)
		}
		if channel.IsSchedulableAt(now) {
			schedulableChannels = append(schedulableChannels, channelId)
		}
	}
	channels = schedulableChannels
	if len(channels) == 0 {
		return nil, nil
	}

	eligibleChannels := make([]*Channel, 0, len(channels))
	for _, channelId := range channels {
		if channel, ok := channelsIDM[channelId]; ok {
			if classifyChannel(channel, candidateClassifier) != ChannelCandidateIncompatible {
				eligibleChannels = append(eligibleChannels, channel)
			}
		} else {
			return nil, fmt.Errorf("database consistency error: channel #%d does not exist, please contact the administrator", channelId)
		}
	}
	if len(eligibleChannels) == 0 {
		if candidateClassifier != nil && len(channels) > 0 {
			return nil, ErrNoCompatibleChannel
		}
		return nil, nil
	}
	if len(eligibleChannels) == 1 {
		return eligibleChannels[0], nil
	}

	retry = max(retry, 0)
	targetPriority := eligibleChannels[0].GetPriority()
	sorted := true
	for i := 1; i < len(eligibleChannels); i++ {
		if eligibleChannels[i].GetPriority() > eligibleChannels[i-1].GetPriority() {
			sorted = false
			break
		}
	}
	if sorted {
		priorityBand := -1
		var previousPriority int64
		for index, channel := range eligibleChannels {
			priority := channel.GetPriority()
			if index == 0 || priority != previousPriority {
				priorityBand++
				previousPriority = priority
				targetPriority = priority
				if priorityBand == retry {
					break
				}
			}
		}
	} else {
		priorities := make([]int64, 0, len(eligibleChannels))
		for _, channel := range eligibleChannels {
			priorities = append(priorities, channel.GetPriority())
		}
		slices.SortFunc(priorities, func(a, b int64) int { return cmp.Compare(b, a) })
		priorities = slices.Compact(priorities)
		targetPriority = priorities[min(retry, len(priorities)-1)]
	}

	targetChannels := make([]*Channel, 0, len(eligibleChannels))
	for _, channel := range eligibleChannels {
		if channel.GetPriority() == targetPriority {
			targetChannels = append(targetChannels, channel)
		}
	}

	if len(targetChannels) == 0 {
		return nil, fmt.Errorf("no channel found, group: %s, model: %s, priority: %d", group, model, targetPriority)
	}
	channel := selectWeightedChannel(targetChannels)
	if channel == nil {
		return nil, fmt.Errorf("channel not found after weighted selection")
	}
	return channel, nil
}

// selectWeightedChannel preserves the established low-weight smoothing while
// avoiding integer overflow for administrator-configured uint weights.
func selectWeightedChannel(channels []*Channel) *Channel {
	if len(channels) == 0 {
		return nil
	}
	if len(channels) == 1 {
		return channels[0]
	}

	totalWeight := 0.0
	for _, channel := range channels {
		totalWeight += float64(channel.GetWeight())
	}

	smoothingFactor := 1.0
	smoothingAdjustment := 0.0
	if totalWeight == 0 {
		totalWeight = float64(len(channels)) * 100
		smoothingAdjustment = 100
	} else if totalWeight/float64(len(channels)) < 10 {
		smoothingFactor = 100
		totalWeight *= smoothingFactor
	}

	remainingWeight := rand.Float64() * totalWeight
	var fallback *Channel
	for _, channel := range channels {
		effectiveWeight := float64(channel.GetWeight())*smoothingFactor + smoothingAdjustment
		if effectiveWeight <= 0 {
			continue
		}
		fallback = channel
		remainingWeight -= effectiveWeight
		if remainingWeight < 0 {
			return channel
		}
	}
	return fallback
}

// PickWeightedChannel selects one channel using the same weight smoothing as
// channel routing. It lets callers that already built a candidate set preserve
// the gateway's standard weighted-selection behavior.
func PickWeightedChannel(channels []*Channel) (*Channel, error) {
	channel := selectWeightedChannel(channels)
	if channel == nil {
		return nil, errors.New("no channel available for weighted selection")
	}
	return channel, nil
}

func filterChannelIdsByCandidate(channelIds []int, candidateFilter ChannelCandidateFilter) []int {
	if candidateFilter == nil || len(channelIds) == 0 {
		return channelIds
	}
	filtered := make([]int, 0, len(channelIds))
	for _, channelId := range channelIds {
		channel, ok := channelsIDM[channelId]
		if ok && candidateFilter(channel) {
			filtered = append(filtered, channelId)
		}
	}
	return filtered
}

func filterChannelIdsByPool(channelIds []int, allowedChannelIds []int) []int {
	if allowedChannelIds == nil {
		return channelIds
	}
	if len(channelIds) == 0 || len(allowedChannelIds) == 0 {
		return []int{}
	}
	allowed := make(map[int]struct{}, len(allowedChannelIds))
	for _, channelId := range allowedChannelIds {
		allowed[channelId] = struct{}{}
	}
	filtered := make([]int, 0, len(channelIds))
	for _, channelId := range channelIds {
		if _, ok := allowed[channelId]; ok {
			filtered = append(filtered, channelId)
		}
	}
	return filtered
}

// filterChannelsByRequestPathAndModel restricts candidates by request path and
// model. Only Advanced Custom (type 58) channels are path-checked: they are kept
// only when one of their configured routes matches requestPath and model. All
// other channel types always pass. When requestPath is empty, filtering is skipped.
// Caller must hold channelSyncLock (read lock). The cached slice is never mutated.
func filterChannelsByRequestPathAndModel(channels []int, requestPath string, model string) []int {
	if requestPath == "" || len(channels) == 0 {
		return channels
	}
	filtered := make([]int, 0, len(channels))
	for _, channelId := range channels {
		channel, ok := channelsIDM[channelId]
		if !ok {
			// keep it so the downstream consistency error is raised as before
			filtered = append(filtered, channelId)
			continue
		}
		if channel.Type != constant.ChannelTypeAdvancedCustom {
			filtered = append(filtered, channelId)
			continue
		}
		if _, matched := channel.MatchAdvancedCustomRoute(requestPath, model, channel2advancedCustomConfig[channelId]); matched {
			filtered = append(filtered, channelId)
		}
	}
	return filtered
}

// poolHasSchedulableChannel reports whether any candidate id still refers to a
// schedulable channel. It mirrors the schedulability requirement of the
// database selection path so both paths judge request-path support on the same
// candidates. Caller must hold channelSyncLock (read lock).
func poolHasSchedulableChannel(channels []int) bool {
	if len(channels) == 0 {
		return false
	}
	now := time.Now()
	for _, channelId := range channels {
		if channel, ok := channelsIDM[channelId]; ok && channel.IsSchedulableAt(now) {
			return true
		}
	}
	return false
}

func CacheGetChannel(id int) (*Channel, error) {
	if !common.MemoryCacheEnabled {
		return GetChannelById(id, true)
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	c, ok := channelsIDM[id]
	if !ok {
		return nil, fmt.Errorf("channel #%d no longer exists", id)
	}
	return c, nil
}

func CacheGetChannelInfo(id int) (*ChannelInfo, error) {
	if !common.MemoryCacheEnabled {
		channel, err := GetChannelById(id, true)
		if err != nil {
			return nil, err
		}
		return &channel.ChannelInfo, nil
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	c, ok := channelsIDM[id]
	if !ok {
		return nil, fmt.Errorf("channel #%d no longer exists", id)
	}
	return &c.ChannelInfo, nil
}

func CacheUpdateChannelStatus(id int, status int) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	if channel, ok := channelsIDM[id]; ok {
		channel.Status = status
	}
	if status != common.ChannelStatusEnabled {
		// delete the channel from group2model2channels
		for group, model2channels := range group2model2channels {
			for model, channels := range model2channels {
				for i, channelId := range channels {
					if channelId == id {
						// remove the channel from the slice
						group2model2channels[group][model] = append(channels[:i], channels[i+1:]...)
						break
					}
				}
			}
		}
	}
}

func CacheUpdateChannel(channel *Channel) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	if channel == nil {
		channelSyncLock.Unlock()
		return
	}

	if channelsIDM == nil {
		channelsIDM = make(map[int]*Channel)
	}
	if oldChannel, ok := channelsIDM[channel.Id]; ok {
		logger.LogDebug(nil, "CacheUpdateChannel before: id=%d, name=%s, status=%d, polling_index=%d", channel.Id, channel.Name, channel.Status, oldChannel.ChannelInfo.MultiKeyPollingIndex)
	}
	channelsIDM[channel.Id] = channel
	if channel2advancedCustomConfig == nil {
		channel2advancedCustomConfig = make(map[int]*hostdto.AdvancedCustomConfig)
	}
	delete(channel2advancedCustomConfig, channel.Id)
	if channel.Type == constant.ChannelTypeAdvancedCustom {
		if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
			channel2advancedCustomConfig[channel.Id] = config
		}
	}
	logger.LogDebug(nil, "CacheUpdateChannel after: id=%d, name=%s, status=%d, polling_index=%d", channel.Id, channel.Name, channel.Status, channel.ChannelInfo.MultiKeyPollingIndex)
	// Lock ordering: do NOT hold channelSyncLock while calling
	// InvalidatePricingCache. GetPricing acquires updatePricingLock first and then
	// channelSyncLock.RLock (via loadPricingAdvancedCustomConfigs); acquiring
	// updatePricingLock while holding channelSyncLock would be an AB-BA deadlock.
	channelSyncLock.Unlock()
	InvalidatePricingCache()
}
