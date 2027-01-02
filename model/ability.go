package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Ability struct {
	Group     string  `json:"group" gorm:"type:varchar(64);primaryKey;autoIncrement:false"`
	Model     string  `json:"model" gorm:"type:varchar(255);primaryKey;autoIncrement:false"`
	ChannelId int     `json:"channel_id" gorm:"primaryKey;autoIncrement:false;index"`
	Enabled   bool    `json:"enabled"`
	Priority  *int64  `json:"priority" gorm:"bigint;default:0;index"`
	Weight    uint    `json:"weight" gorm:"default:0;index"`
	Tag       *string `json:"tag" gorm:"index"`
}

type AbilityWithChannel struct {
	Ability
	ChannelType    int     `json:"channel_type"`
	TaskSetting    *string `json:"-"`
	PluginSettings *string `json:"-"`
}

type ChannelCandidateFilter func(channel *Channel) bool

type ChannelCandidateClass int

const (
	ChannelCandidateIncompatible ChannelCandidateClass = iota
	ChannelCandidateConvertible
	ChannelCandidateNative
)

type ChannelCandidateClassifier func(channel *Channel) ChannelCandidateClass

var ErrNoCompatibleChannel = errors.New("no channel supports the requested protocol or request features")

// ErrNoChannelSupportsRequestPath reports that channels exist for the group and
// model, but every one of them was rejected by the request-path filter (an
// Advanced Custom channel without a matching route). It is distinct from an
// empty result so callers can explain the failure accurately.
var ErrNoChannelSupportsRequestPath = errors.New("no channel supports the requested request path")

// channelSelectionTier is one priority level in channel selection. Native and
// convertible protocol classes share the same tier space: the configured
// priority number alone decides ordering; the classifier only removes
// incompatible candidates.
type channelSelectionTier struct {
	Priority int64
}

func GetAllEnableAbilityWithChannels() ([]AbilityWithChannel, error) {
	return enabledPricingAbilities(nil, nil)
}

func enabledPricingAbilities(models, groups []string) ([]AbilityWithChannel, error) {
	var abilities []AbilityWithChannel
	query := DB.Table("abilities")
	if len(models) > 0 && len(models) <= 1000 {
		query = query.Where("abilities.model IN ?", models)
	}
	if len(groups) > 0 {
		query = query.Where("abilities."+commonGroupCol+" IN ?", groups)
	}
	err := query.
		// Read bindings in the same snapshot as enabled groups. A later
		// channel-cache lookup can miss a just-enabled provider.
		Select("abilities.*, channels.type as channel_type, CASE WHEN channels.type IN (?, ?) THEN channels.setting END as task_setting, "+
			"CASE WHEN channels.type = ? THEN channels.settings END as plugin_settings",
			constant.ChannelTypeTaskPlugin, constant.ChannelTypeNewAPI, constant.ChannelTypeTaskPlugin).
		Joins("left join channels on abilities.channel_id = channels.id").
		Where("abilities.enabled = ?", true).
		Where("channels.status = ?", common.ChannelStatusEnabled).
		Scan(&abilities).Error
	return abilities, err
}

func GetGroupEnabledModels(group string) []string {
	var models []string
	// Find distinct models
	DB.Table("abilities").Where(commonGroupCol+" = ? and enabled = ?", group, true).Distinct("model").Pluck("model", &models)
	return models
}

// PluginReadChannels retains the channel and group behind each visible
// model. A model name alone cannot establish which plugin or project owns it.
func PluginReadChannels(ctx context.Context, groups []string, pinnedID int) ([]Channel, map[int][]Ability, error) {
	if len(groups) == 0 {
		return nil, nil, nil
	}
	db := DB.WithContext(ctx)
	channels := db.Model(&Channel{}).Where("type = ? AND status = ?", constant.ChannelTypeTaskPlugin, common.ChannelStatusEnabled)
	if pinnedID != 0 {
		channels = channels.Where("id = ?", pinnedID)
	}
	var abilities []Ability
	err := db.Select("group", "model", "channel_id").
		Where(map[string]any{"group": groups, "enabled": true}).
		Where("channel_id IN (?)", channels.Select("id")).Find(&abilities).Error
	if err != nil {
		return nil, nil, err
	}
	byChannel := make(map[int][]Ability)
	var ids []int
	for _, ability := range abilities {
		// Some database collations compare group names case-insensitively.
		if !slices.Contains(groups, ability.Group) {
			continue
		}
		if _, seen := byChannel[ability.ChannelId]; !seen {
			ids = append(ids, ability.ChannelId)
		}
		byChannel[ability.ChannelId] = append(byChannel[ability.ChannelId], ability)
	}
	if len(ids) == 0 {
		return nil, nil, nil
	}
	// Load credentials only for a selected upstream, never for discovery.
	var result []Channel
	err = channels.Select("id", "type", "base_url", "setting", "settings", "group", "models", "priority", "weight").
		Where("id IN ?", ids).Find(&result).Error
	return result, byChannel, err
}

// GetGroupEnabledAbilities returns every enabled ability row in one group.
// Callers that must explain or filter per-channel eligibility use these rows
// instead of the distinct model names.
func GetGroupEnabledAbilities(group string) []Ability {
	var abilities []Ability
	DB.Where(commonGroupCol+" = ? and enabled = ?", group, true).Find(&abilities)
	return abilities
}

// IsModelConfiguredForGroups checks enabled and disabled channel abilities for
// the requested model and its routing name.
func IsModelConfiguredForGroups(groups []string, modelName string) (bool, error) {
	names := []string{modelName}
	if normalized := ratio_setting.RoutingMatchModelName(modelName); normalized != "" && normalized != modelName {
		names = append(names, normalized)
	}
	var ability Ability
	result := DB.Select("channel_id").Where(map[string]any{"group": groups, "model": names}).Limit(1).Find(&ability)
	return result.RowsAffected > 0, result.Error
}

func GetEnabledModels() []string {
	var models []string
	// Find distinct models
	DB.Table("abilities").Where("enabled = ?", true).Distinct("model").Pluck("model", &models)
	return models
}

func GetAllEnableAbilities() []Ability {
	var abilities []Ability
	DB.Find(&abilities, "enabled = ?", true)
	return abilities
}

func getPriority(group string, model string, retry int, channelIds []int) (int, error) {
	var priorities []int
	query := DB.Model(&Ability{}).
		Select("DISTINCT(priority)").
		Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, model, true)
	if channelIds != nil {
		query = query.Where("channel_id IN ?", channelIds)
	}
	if err := query.Order("priority DESC").Pluck("priority", &priorities).Error; err != nil {
		return 0, err
	}
	if len(priorities) == 0 {
		return 0, errors.New("数据库一致性被破坏")
	}
	if retry >= len(priorities) {
		return priorities[len(priorities)-1], nil
	}
	return priorities[retry], nil
}

func getChannelQuery(group string, model string, retry int, channelIds []int) (*gorm.DB, error) {
	baseQuery := DB.Model(&Ability{}).
		Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, model, true)
	if channelIds != nil {
		baseQuery = baseQuery.Where("channel_id IN ?", channelIds)
	}
	if retry == 0 {
		maxPrioritySubQuery := baseQuery.Session(&gorm.Session{}).Select("MAX(priority)")
		return baseQuery.Where("priority = (?)", maxPrioritySubQuery), nil
	}
	priority, err := getPriority(group, model, retry, channelIds)
	if err != nil {
		return nil, err
	}
	return baseQuery.Where("priority = ?", priority), nil
}

func GetChannel(group string, model string, retry int, requestPath string) (*Channel, error) {
	return GetChannelInPool(group, model, retry, requestPath, nil)
}

func GetChannelInPool(group string, model string, retry int, requestPath string, channelIds []int) (*Channel, error) {
	return GetChannelInPoolWithFilter(group, model, retry, requestPath, channelIds, nil)
}

func GetChannelInPoolWithFilter(group string, modelName string, retry int, requestPath string, channelIds []int, candidateFilter ChannelCandidateFilter) (*Channel, error) {
	return GetChannelInPoolWithClassifier(group, modelName, retry, requestPath, channelIds, candidateFilter, nil)
}

func GetChannelInPoolWithClassifier(group string, modelName string, retry int, requestPath string, channelIds []int, candidateFilter ChannelCandidateFilter, candidateClassifier ChannelCandidateClassifier) (*Channel, error) {
	abilities, channels, pathUnsupported, err := findEligibleChannelAbilities(group, modelName, modelName, requestPath, channelIds, candidateFilter)
	if err != nil {
		return nil, err
	}
	if len(abilities) == 0 {
		normalizedModel := ratio_setting.RoutingMatchModelName(modelName)
		if normalizedModel != "" && normalizedModel != modelName {
			var normalizedPathUnsupported bool
			abilities, channels, normalizedPathUnsupported, err = findEligibleChannelAbilities(group, normalizedModel, modelName, requestPath, channelIds, candidateFilter)
			if err != nil {
				return nil, err
			}
			pathUnsupported = pathUnsupported || normalizedPathUnsupported
		}
	}
	if len(abilities) == 0 {
		if pathUnsupported {
			return nil, ErrNoChannelSupportsRequestPath
		}
		return nil, nil
	}

	eligibleAbilities := make([]Ability, 0, len(abilities))
	for _, ability := range abilities {
		channel := channels[ability.ChannelId]
		if channel == nil {
			return nil, fmt.Errorf("数据库一致性错误，渠道# %d 不存在，请联系管理员修复", ability.ChannelId)
		}
		if classifyChannel(channel, candidateClassifier) == ChannelCandidateIncompatible {
			continue
		}
		eligibleAbilities = append(eligibleAbilities, ability)
	}
	if len(eligibleAbilities) == 0 {
		if candidateClassifier != nil {
			return nil, ErrNoCompatibleChannel
		}
		return nil, nil
	}

	tiers := buildAbilitySelectionTiers(eligibleAbilities, channels, candidateClassifier)
	if retry >= len(tiers) {
		retry = len(tiers) - 1
	}
	if retry < 0 {
		retry = 0
	}
	targetTier := tiers[retry]
	targetAbilities := make([]Ability, 0, len(eligibleAbilities))
	for _, ability := range eligibleAbilities {
		priority := int64(0)
		if ability.Priority != nil {
			priority = *ability.Priority
		}
		if priority == targetTier.Priority {
			targetAbilities = append(targetAbilities, ability)
		}
	}
	if len(targetAbilities) == 0 {
		return nil, nil
	}

	targetChannels := make([]*Channel, 0, len(targetAbilities))
	for _, ability := range targetAbilities {
		channel := channels[ability.ChannelId]
		if channel == nil {
			return nil, fmt.Errorf("数据库一致性错误，渠道# %d 不存在，请联系管理员修复", ability.ChannelId)
		}
		targetChannels = append(targetChannels, channel)
	}
	channel := selectWeightedChannel(targetChannels)
	if channel == nil {
		return nil, errors.New("channel not found after weighted selection")
	}
	return channel, nil
}

func classifyChannel(channel *Channel, classifier ChannelCandidateClassifier) ChannelCandidateClass {
	if channel == nil {
		return ChannelCandidateIncompatible
	}
	if classifier == nil {
		return ChannelCandidateNative
	}
	class := classifier(channel)
	if class != ChannelCandidateNative && class != ChannelCandidateConvertible {
		return ChannelCandidateIncompatible
	}
	return class
}

func buildChannelSelectionTiers(channels []*Channel, classifier ChannelCandidateClassifier) []channelSelectionTier {
	priorities := make(map[int64]struct{})
	for _, channel := range channels {
		if classifyChannel(channel, classifier) == ChannelCandidateIncompatible {
			continue
		}
		priorities[channel.GetPriority()] = struct{}{}
	}

	return buildPriorityTiers(priorities)
}

func buildAbilitySelectionTiers(abilities []Ability, channels map[int]*Channel, classifier ChannelCandidateClassifier) []channelSelectionTier {
	priorities := make(map[int64]struct{})
	for _, ability := range abilities {
		if classifyChannel(channels[ability.ChannelId], classifier) == ChannelCandidateIncompatible {
			continue
		}
		priority := int64(0)
		if ability.Priority != nil {
			priority = *ability.Priority
		}
		priorities[priority] = struct{}{}
	}

	return buildPriorityTiers(priorities)
}

func buildPriorityTiers(priorities map[int64]struct{}) []channelSelectionTier {
	ordered := make([]int64, 0, len(priorities))
	for priority := range priorities {
		ordered = append(ordered, priority)
	}
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i] > ordered[j]
	})
	tiers := make([]channelSelectionTier, 0, len(ordered))
	for _, priority := range ordered {
		tiers = append(tiers, channelSelectionTier{Priority: priority})
	}
	return tiers
}

// findEligibleChannelAbilities loads all priorities first, then removes
// channels that cannot serve this request. Priority and weight selection must
// only run over the remaining legal candidates. The returned pathUnsupported
// flag reports that usable candidates existed but every one was rejected by
// the request-path check.
func findEligibleChannelAbilities(group, abilityModel, requestModel, requestPath string, channelIds []int, candidateFilter ChannelCandidateFilter) ([]Ability, map[int]*Channel, bool, error) {
	query := DB.Model(&Ability{}).
		Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, abilityModel, true)
	if channelIds != nil {
		query = query.Where("channel_id IN ?", channelIds)
	}
	abilities := make([]Ability, 0)
	if err := query.Order("priority DESC").Order("weight DESC").Find(&abilities).Error; err != nil {
		return nil, nil, false, err
	}
	if len(abilities) == 0 {
		return abilities, map[int]*Channel{}, false, nil
	}

	ids := make([]int, 0, len(abilities))
	seen := make(map[int]struct{}, len(abilities))
	for _, ability := range abilities {
		if _, ok := seen[ability.ChannelId]; ok {
			continue
		}
		seen[ability.ChannelId] = struct{}{}
		ids = append(ids, ability.ChannelId)
	}
	channelRows := make([]*Channel, 0, len(ids))
	if err := DB.Where("id IN ? AND status = ?", ids, common.ChannelStatusEnabled).Find(&channelRows).Error; err != nil {
		return nil, nil, false, err
	}
	if err := HydrateChannelAggregateSnapshots(channelRows); err != nil {
		return nil, nil, false, err
	}
	channels := make(map[int]*Channel, len(channelRows))
	for _, channel := range channelRows {
		if !channel.IsSchedulableAt(time.Now()) {
			continue
		}
		channels[channel.Id] = channel
	}

	filtered := make([]Ability, 0, len(abilities))
	usableCandidates := 0
	pathKept := 0
	for _, ability := range abilities {
		channel := channels[ability.ChannelId]
		if channel == nil {
			continue
		}
		usableCandidates++
		if requestPath != "" {
			pathMatches := true
			switch channel.Type {
			case constant.ChannelTypeAdvancedCustom:
				config := channel.GetOtherSettings().AdvancedCustom
				_, pathMatches = channel.MatchAdvancedCustomRoute(requestPath, requestModel, config)
			case constant.ChannelTypeTaskPlugin:
				if candidateFilter == nil {
					pathMatches = providerChannelServes(channel, requestPath, requestModel)
				}
			}
			if !pathMatches {
				continue
			}
			pathKept++
		}
		if candidateFilter != nil && !candidateFilter(channel) {
			continue
		}
		filtered = append(filtered, ability)
	}
	pathUnsupported := requestPath != "" && usableCandidates > 0 && pathKept == 0
	return filtered, channels, pathUnsupported, nil
}

// filterAbilitiesByRequestPathAndModel restricts candidates by request path and
// model for the DB (non-memory-cache) selection path. Only Advanced Custom
// (type 58) channels are path-checked: kept only when one of their routes matches
// requestPath and model; all other channel types always pass. When requestPath is
// empty, filtering is skipped.
func filterAbilitiesByRequestPathAndModel(abilities []Ability, requestPath string, model string) []Ability {
	if requestPath == "" || len(abilities) == 0 {
		return abilities
	}

	channelIds := make([]int, 0, len(abilities))
	seen := make(map[int]struct{}, len(abilities))
	for _, ability := range abilities {
		if _, ok := seen[ability.ChannelId]; ok {
			continue
		}
		seen[ability.ChannelId] = struct{}{}
		channelIds = append(channelIds, ability.ChannelId)
	}

	var channels []*Channel
	if err := DB.Where("id IN ?", channelIds).Find(&channels).Error; err != nil {
		// On error, fall back to unfiltered candidates to avoid blocking selection
		return abilities
	}

	advancedChannels := make(map[int]*Channel)
	for _, channel := range channels {
		if channel.Type == constant.ChannelTypeAdvancedCustom {
			advancedChannels[channel.Id] = channel
		}
	}

	filtered := make([]Ability, 0, len(abilities))
	for _, ability := range abilities {
		channel, isAdvancedCustom := advancedChannels[ability.ChannelId]
		if !isAdvancedCustom {
			filtered = append(filtered, ability)
			continue
		}
		if _, matched := channel.MatchAdvancedCustomRoute(requestPath, model, channel.GetOtherSettings().AdvancedCustom); matched {
			filtered = append(filtered, ability)
		}
	}
	return filtered
}

func (channel *Channel) AddAbilities(tx *gorm.DB) error {
	if tx == nil {
		return DB.Transaction(func(tx *gorm.DB) error {
			if err := lockGroupNamesWithTx(tx, channel.GetGroups()); err != nil {
				return err
			}
			return channel.AddAbilities(tx)
		})
	}
	if err := lockGroupNamesWithTx(tx, channel.GetGroups()); err != nil {
		return err
	}
	models_ := channel.GetModels()
	groups_ := channel.GetGroups()
	disabledSet := channel.disabledModelKeySet()
	abilitySet := make(map[string]struct{})
	abilities := make([]Ability, 0, len(models_))
	for _, model := range models_ {
		for _, group := range groups_ {
			key := group + "|" + model
			if _, exists := abilitySet[key]; exists {
				continue
			}
			abilitySet[key] = struct{}{}
			ability := Ability{
				Group:     group,
				Model:     model,
				ChannelId: channel.Id,
				Enabled:   channel.Status == common.ChannelStatusEnabled && !isDisabledModelInSet(disabledSet, group, model),
				Priority:  channel.Priority,
				Weight:    channel.GetWeight(),
				Tag:       channel.Tag,
			}
			abilities = append(abilities, ability)
		}
	}
	if len(abilities) == 0 {
		return nil
	}
	// choose DB or provided tx
	useDB := DB
	if tx != nil {
		useDB = tx
	}
	for _, chunk := range lo.Chunk(abilities, 50) {
		err := useDB.Clauses(clause.OnConflict{DoNothing: true}).Create(&chunk).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func (channel *Channel) DeleteAbilities() error {
	return DB.Where("channel_id = ?", channel.Id).Delete(&Ability{}).Error
}

// UpdateAbilities updates abilities of this channel.
// Make sure the channel is completed before calling this function.
func (channel *Channel) UpdateAbilities(tx *gorm.DB) error {
	isNewTx := false
	// 如果没有传入事务，创建新的事务
	if tx == nil {
		tx = DB.Begin()
		if tx.Error != nil {
			return tx.Error
		}
		isNewTx = true
		defer func() {
			if r := recover(); r != nil {
				tx.Rollback()
			}
		}()
	}
	if err := lockGroupNamesWithTx(tx, channel.GetGroups()); err != nil {
		if isNewTx {
			tx.Rollback()
		}
		return err
	}

	// First delete all abilities of this channel
	err := tx.Where("channel_id = ?", channel.Id).Delete(&Ability{}).Error
	if err != nil {
		if isNewTx {
			tx.Rollback()
		}
		return err
	}

	// Then add new abilities
	models_ := channel.GetModels()
	groups_ := channel.GetGroups()
	disabledSet := channel.disabledModelKeySet()
	abilitySet := make(map[string]struct{})
	abilities := make([]Ability, 0, len(models_))
	for _, model := range models_ {
		for _, group := range groups_ {
			key := group + "|" + model
			if _, exists := abilitySet[key]; exists {
				continue
			}
			abilitySet[key] = struct{}{}
			ability := Ability{
				Group:     group,
				Model:     model,
				ChannelId: channel.Id,
				Enabled:   channel.Status == common.ChannelStatusEnabled && !isDisabledModelInSet(disabledSet, group, model),
				Priority:  channel.Priority,
				Weight:    channel.GetWeight(),
				Tag:       channel.Tag,
			}
			abilities = append(abilities, ability)
		}
	}

	if len(abilities) > 0 {
		for _, chunk := range lo.Chunk(abilities, 50) {
			err = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&chunk).Error
			if err != nil {
				if isNewTx {
					tx.Rollback()
				}
				return err
			}
		}
	}

	// 如果是新创建的事务，需要提交
	if isNewTx {
		if err := tx.Commit().Error; err != nil {
			return err
		}
		InvalidatePricingCache()
	}

	return nil
}

// UpdateAbilityEnabledForModel toggles the ability rows for one model on a
// channel, optionally restricted to a single group. An empty group targets
// every group serving that model.
func UpdateAbilityEnabledForModel(channelId int, modelName string, group string, enabled bool) error {
	query := DB.Model(&Ability{}).Where("channel_id = ? AND model = ?", channelId, modelName)
	if strings.TrimSpace(group) != "" {
		query = query.Where(commonGroupCol+" = ?", group)
	}
	if err := query.Update("enabled", enabled).Error; err != nil {
		return err
	}
	InvalidatePricingCache()
	return nil
}

// reapplyDisabledModels re-disables ability rows recorded in the channel's
// disabled list. Channel-wide enable flows must not resurrect a (group, model)
// that an admin or the auto-disable policy turned off.
func reapplyDisabledModels(channelId int) error {
	channel, err := GetChannelById(channelId, false)
	if err != nil {
		return err
	}
	for _, entry := range channel.GetDisabledModels() {
		if err := UpdateAbilityEnabledForModel(channelId, entry.Model, entry.Group, false); err != nil {
			return err
		}
	}
	return nil
}

func UpdateAbilityStatus(channelId int, status bool) error {
	err := DB.Model(&Ability{}).Where("channel_id = ?", channelId).Select("enabled").Update("enabled", status).Error
	if err != nil {
		return err
	}
	if status {
		if err := reapplyDisabledModels(channelId); err != nil {
			return err
		}
	}
	InvalidatePricingCache()
	return nil
}

func UpdateAbilityStatusByTag(tag string, status bool) error {
	err := DB.Model(&Ability{}).Where("tag = ?", tag).Select("enabled").Update("enabled", status).Error
	if err != nil {
		return err
	}
	if status {
		var channelIds []int
		if err := DB.Model(&Channel{}).Where("tag = ?", tag).Pluck("id", &channelIds).Error; err != nil {
			return err
		}
		for _, channelId := range channelIds {
			if err := reapplyDisabledModels(channelId); err != nil {
				return err
			}
		}
	}
	InvalidatePricingCache()
	return nil
}

func UpdateAbilityByTag(tag string, newTag *string, priority *int64, weight *uint) error {
	ability := Ability{}
	if newTag != nil {
		ability.Tag = newTag
	}
	if priority != nil {
		ability.Priority = priority
	}
	if weight != nil {
		ability.Weight = *weight
	}
	return DB.Model(&Ability{}).Where("tag = ?", tag).Updates(ability).Error
}

var fixLock = sync.Mutex{}

func FixAbility() (int, int, error) {
	lock := fixLock.TryLock()
	if !lock {
		return 0, 0, common.NewMessage("A repair task is already running. Please try again later")
	}
	defer fixLock.Unlock()

	// truncate abilities table
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		err := DB.Exec("DELETE FROM abilities").Error
		if err != nil {
			common.SysLog(common.LogText("Delete abilities failed: %s", err.Error()))
			return 0, 0, err
		}
	} else {
		err := DB.Exec("TRUNCATE TABLE abilities").Error
		if err != nil {
			common.SysLog(common.LogText("Truncate abilities failed: %s", err.Error()))
			return 0, 0, err
		}
	}
	var channels []*Channel
	// Find all channels
	err := DB.Model(&Channel{}).Find(&channels).Error
	if err != nil {
		return 0, 0, err
	}
	if len(channels) == 0 {
		return 0, 0, nil
	}
	successCount := 0
	failCount := 0
	for _, chunk := range lo.Chunk(channels, 50) {
		ids := lo.Map(chunk, func(c *Channel, _ int) int { return c.Id })
		// Delete all abilities of this channel
		err = DB.Where("channel_id IN ?", ids).Delete(&Ability{}).Error
		if err != nil {
			common.SysLog(common.LogText("Delete abilities failed: %s", err.Error()))
			failCount += len(chunk)
			continue
		}
		// Then add new abilities
		for _, channel := range chunk {
			err = channel.AddAbilities(nil)
			if err != nil {
				common.SysLog(common.LogText("Add abilities for channel %d failed: %s", channel.Id, err.Error()))
				failCount++
			} else {
				successCount++
			}
		}
	}
	InitChannelCache()
	BumpSyncTopic(SyncTopicChannels)
	return successCount, failCount, nil
}
