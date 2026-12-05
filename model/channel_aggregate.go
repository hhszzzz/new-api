package model

import (
	"errors"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/samber/lo"
	"gorm.io/gorm"
)

const (
	ChannelAggregateBalanceModeSum    = "sum"
	ChannelAggregateBalanceModeShared = "shared"
)

// ChannelAggregateRateLimits is the effective, shared rate-limit policy for
// all channels in one aggregate. Positive aggregate and member limits use the
// strictest value; the highest configured per-user priority is used for queue
// ordering.
type ChannelAggregateRateLimits struct {
	RPMLimit         int
	ConcurrencyLimit int
	UserRateLimits   ChannelUserRateLimits
}

type ChannelAggregate struct {
	Id                  int    `json:"id"`
	Name                string `json:"name" gorm:"type:varchar(191);not null;uniqueIndex"`
	BaseURL             string `json:"base_url" gorm:"column:base_url;type:text"`
	Remark              string `json:"remark" gorm:"type:varchar(255)"`
	BalanceMode         string `json:"balance_mode" gorm:"type:varchar(16)"`
	RPMLimit            *int   `json:"rpm_limit" gorm:"column:rpm_limit"`
	ConcurrencyLimit    *int   `json:"concurrency_limit" gorm:"column:concurrency_limit"`
	Proxy               string `json:"proxy" gorm:"type:text"`
	ClientPolicy        string `json:"client_policy" gorm:"type:text"`
	HeaderOverride      string `json:"header_override" gorm:"type:text"`
	CreatedAt           int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt           int64  `json:"updated_at" gorm:"bigint"`
	ChildCount          int64  `json:"child_count" gorm:"-"`
	ActiveCount         int64  `json:"active_count" gorm:"-"`
	AutoDisabledCount   int64  `json:"auto_disabled_count" gorm:"-"`
	ManualDisabledCount int64  `json:"manual_disabled_count" gorm:"-"`
}

func NormalizeChannelAggregateBalanceMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ChannelAggregateBalanceModeShared:
		return ChannelAggregateBalanceModeShared
	default:
		return ChannelAggregateBalanceModeSum
	}
}

func normalizeChannelAggregate(aggregate *ChannelAggregate) error {
	if aggregate == nil {
		return common.NewMessage("Channel aggregate is required")
	}
	aggregate.Name = strings.TrimSpace(aggregate.Name)
	aggregate.BaseURL = strings.TrimRight(strings.TrimSpace(aggregate.BaseURL), "/")
	aggregate.Remark = strings.TrimSpace(aggregate.Remark)
	balanceMode := strings.ToLower(strings.TrimSpace(aggregate.BalanceMode))
	if balanceMode != "" && balanceMode != ChannelAggregateBalanceModeSum && balanceMode != ChannelAggregateBalanceModeShared {
		return common.NewMessage("Balance mode must be Sum or Shared")
	}
	aggregate.BalanceMode = NormalizeChannelAggregateBalanceMode(balanceMode)
	aggregate.Proxy = strings.TrimSpace(aggregate.Proxy)
	aggregate.ClientPolicy = strings.TrimSpace(aggregate.ClientPolicy)
	aggregate.HeaderOverride = strings.TrimSpace(aggregate.HeaderOverride)
	if err := validatePositiveInt32Limit("rpm_limit", aggregate.RPMLimit); err != nil {
		return i18n.NewError(i18n.MsgChannelLimitOutOfRange, map[string]any{
			"Name": "rpm_limit",
			"Max":  math.MaxInt32,
		})
	}
	if err := validatePositiveInt32Limit("concurrency_limit", aggregate.ConcurrencyLimit); err != nil {
		return i18n.NewError(i18n.MsgChannelLimitOutOfRange, map[string]any{
			"Name": "concurrency_limit",
			"Max":  math.MaxInt32,
		})
	}

	if aggregate.Name == "" {
		return common.NewMessage("Channel aggregate name is required")
	}
	if len(aggregate.Name) > 191 {
		return common.NewMessage("Channel aggregate name is too long")
	}
	if len(aggregate.Remark) > 255 {
		return common.NewMessage("Channel aggregate remark is too long")
	}
	if aggregate.BaseURL != "" {
		parsed, err := url.Parse(aggregate.BaseURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
			parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
			return common.NewMessage("Channel aggregate base URL must be a valid HTTP or HTTPS URL")
		}
	}
	if aggregate.Proxy != "" {
		parsedProxy, err := common.ParseProxyURLStrict(aggregate.Proxy)
		if err != nil {
			return common.NewMessage("Invalid channel aggregate proxy")
		}
		if parsedProxy != nil {
			aggregate.Proxy = parsedProxy.String()
		}
	}
	if aggregate.ClientPolicy != "" {
		var policy hostdto.ClientAccessPolicy
		if err := common.UnmarshalJsonStr(aggregate.ClientPolicy, &policy); err != nil {
			return common.NewMessage("Invalid channel aggregate client policy")
		}
		if err := operation_setting.ValidateClientAccessPolicy(policy); err != nil {
			return common.NewMessage("Invalid channel aggregate client policy")
		}
		policy.Mode = operation_setting.NormalizeClientPolicyMode(policy.Mode)
		if policy.Mode == operation_setting.ClientPolicyModeUnrestricted && len(policy.Clients) == 0 {
			aggregate.ClientPolicy = ""
		} else {
			encoded, err := common.Marshal(policy)
			if err != nil {
				return err
			}
			aggregate.ClientPolicy = string(encoded)
		}
	}
	if aggregate.HeaderOverride != "" {
		if common.GetJsonType([]byte(aggregate.HeaderOverride)) != "object" {
			return common.NewMessage("Channel aggregate header override must be a JSON object")
		}
		var headerOverride map[string]any
		if err := common.UnmarshalJsonStr(aggregate.HeaderOverride, &headerOverride); err != nil {
			return common.NewMessage("Channel aggregate header override must be a JSON object")
		}
		if len(headerOverride) == 0 {
			aggregate.HeaderOverride = ""
		}
	}
	return nil
}

func SaveChannelAggregate(aggregate *ChannelAggregate) error {
	return saveChannelAggregate(aggregate, true, true)
}

// UpdateChannelAggregate saves an existing aggregate and updates each rate-limit
// column only when its corresponding flag is true.
func UpdateChannelAggregate(aggregate *ChannelAggregate, updateRPMLimit bool, updateConcurrencyLimit bool) error {
	if aggregate == nil || aggregate.Id <= 0 {
		return common.NewMessage("Invalid channel aggregate ID")
	}
	return saveChannelAggregate(aggregate, updateRPMLimit, updateConcurrencyLimit)
}

func saveChannelAggregate(aggregate *ChannelAggregate, updateRPMLimit bool, updateConcurrencyLimit bool) error {
	if err := normalizeChannelAggregate(aggregate); err != nil {
		return err
	}
	now := common.GetTimestamp()
	aggregate.UpdatedAt = now
	if aggregate.Id == 0 {
		aggregate.CreatedAt = now
		if err := DB.Create(aggregate).Error; err != nil {
			return err
		}
		BumpSyncTopic(SyncTopicChannels)
		return nil
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing ChannelAggregate
		if err := lockForUpdate(tx).Select("id").First(&existing, "id = ?", aggregate.Id).Error; err != nil {
			return err
		}
		updates := map[string]any{
			"name":            aggregate.Name,
			"base_url":        aggregate.BaseURL,
			"remark":          aggregate.Remark,
			"balance_mode":    aggregate.BalanceMode,
			"proxy":           aggregate.Proxy,
			"client_policy":   aggregate.ClientPolicy,
			"header_override": aggregate.HeaderOverride,
			"updated_at":      aggregate.UpdatedAt,
		}
		if updateRPMLimit {
			updates["rpm_limit"] = aggregate.RPMLimit
		}
		if updateConcurrencyLimit {
			updates["concurrency_limit"] = aggregate.ConcurrencyLimit
		}
		return tx.Model(&ChannelAggregate{}).Where("id = ?", aggregate.Id).Updates(updates).Error
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

func hydrateChannelAggregateStats(aggregates []*ChannelAggregate) error {
	if len(aggregates) == 0 {
		return nil
	}
	ids := make([]int, 0, len(aggregates))
	byId := make(map[int]*ChannelAggregate, len(aggregates))
	for _, aggregate := range aggregates {
		if aggregate == nil {
			continue
		}
		aggregate.BalanceMode = NormalizeChannelAggregateBalanceMode(aggregate.BalanceMode)
		aggregate.ChildCount = 0
		aggregate.ActiveCount = 0
		aggregate.AutoDisabledCount = 0
		aggregate.ManualDisabledCount = 0
		ids = append(ids, aggregate.Id)
		byId[aggregate.Id] = aggregate
	}
	if len(ids) == 0 {
		return nil
	}
	type aggregateStatusRow struct {
		AggregateId int   `gorm:"column:aggregate_id"`
		Status      int   `gorm:"column:status"`
		Count       int64 `gorm:"column:count"`
	}
	rows := make([]aggregateStatusRow, 0)
	if err := DB.Model(&Channel{}).
		Select("aggregate_id, status, count(*) AS count").
		Where("aggregate_id IN ?", ids).
		Group("aggregate_id, status").
		Scan(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		aggregate := byId[row.AggregateId]
		if aggregate == nil {
			continue
		}
		aggregate.ChildCount += row.Count
		switch row.Status {
		case common.ChannelStatusEnabled:
			aggregate.ActiveCount += row.Count
		case common.ChannelStatusAutoDisabled:
			aggregate.AutoDisabledCount += row.Count
		case common.ChannelStatusManuallyDisabled:
			aggregate.ManualDisabledCount += row.Count
		}
	}
	return nil
}

func GetChannelAggregateById(id int) (*ChannelAggregate, error) {
	if id <= 0 {
		return nil, common.NewMessage("Invalid channel aggregate ID")
	}
	aggregate := &ChannelAggregate{}
	if err := DB.First(aggregate, "id = ?", id).Error; err != nil {
		return nil, err
	}
	if err := hydrateChannelAggregateStats([]*ChannelAggregate{aggregate}); err != nil {
		return nil, err
	}
	return aggregate, nil
}

func GetChannelAggregates() ([]*ChannelAggregate, error) {
	aggregates := make([]*ChannelAggregate, 0)
	if err := DB.Order("name asc, id asc").Find(&aggregates).Error; err != nil {
		return nil, err
	}
	if err := hydrateChannelAggregateStats(aggregates); err != nil {
		return nil, err
	}
	return aggregates, nil
}

func GetChannelAggregateChannels(id int) ([]*Channel, error) {
	if id <= 0 {
		return nil, common.NewMessage("Invalid channel aggregate ID")
	}
	var aggregate ChannelAggregate
	if err := DB.Select("id").First(&aggregate, "id = ?", id).Error; err != nil {
		return nil, err
	}
	channels := make([]*Channel, 0)
	if err := DB.Where("aggregate_id = ?", id).
		Order("priority desc, id asc").
		Omit("key").
		Find(&channels).Error; err != nil {
		return nil, err
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		return nil, err
	}
	return channels, nil
}

func clearChannelAggregateSnapshots(channel *Channel) {
	if channel == nil {
		return
	}
	channel.AggregateName = ""
	channel.AggregateBaseURL = ""
	channel.AggregateRemark = ""
	channel.AggregateBalanceMode = ""
	channel.AggregateProxy = ""
	channel.AggregateClientPolicy = ""
	channel.AggregateHeaderOverride = ""
	channel.AggregateRateLimits = nil
}

func applyChannelAggregateSnapshot(channel *Channel, aggregate ChannelAggregate) {
	if channel == nil {
		return
	}
	channel.AggregateName = aggregate.Name
	channel.AggregateBaseURL = aggregate.BaseURL
	channel.AggregateRemark = aggregate.Remark
	channel.AggregateBalanceMode = NormalizeChannelAggregateBalanceMode(aggregate.BalanceMode)
	channel.AggregateProxy = aggregate.Proxy
	channel.AggregateClientPolicy = aggregate.ClientPolicy
	channel.AggregateHeaderOverride = aggregate.HeaderOverride
}

func HydrateChannelAggregateSnapshots(channels []*Channel) error {
	ids := make([]int, 0)
	seen := make(map[int]struct{})
	for _, channel := range channels {
		if channel == nil || channel.AggregateId == nil || *channel.AggregateId <= 0 {
			clearChannelAggregateSnapshots(channel)
			continue
		}
		if _, ok := seen[*channel.AggregateId]; ok {
			continue
		}
		seen[*channel.AggregateId] = struct{}{}
		ids = append(ids, *channel.AggregateId)
	}
	if len(ids) == 0 {
		return nil
	}
	aggregates := make([]ChannelAggregate, 0, len(ids))
	if err := DB.Where("id IN ?", ids).Find(&aggregates).Error; err != nil {
		return err
	}
	aggregateRateLimits := make(map[int]*ChannelAggregateRateLimits, len(ids))
	for _, id := range ids {
		aggregateRateLimits[id] = &ChannelAggregateRateLimits{
			UserRateLimits: make(ChannelUserRateLimits, 0),
		}
	}
	for _, aggregate := range aggregates {
		policy := aggregateRateLimits[aggregate.Id]
		if policy == nil {
			continue
		}
		if aggregate.RPMLimit != nil && *aggregate.RPMLimit > 0 {
			policy.RPMLimit = *aggregate.RPMLimit
		}
		if aggregate.ConcurrencyLimit != nil && *aggregate.ConcurrencyLimit > 0 {
			policy.ConcurrencyLimit = *aggregate.ConcurrencyLimit
		}
	}
	var members []Channel
	if err := DB.Model(&Channel{}).
		Select("aggregate_id, rpm_limit, concurrency_limit, user_rate_limits").
		Where("aggregate_id IN ?", ids).
		Find(&members).Error; err != nil {
		return err
	}
	aggregateUserLimits := make(map[int]map[int]ChannelUserRateLimit, len(ids))
	for _, id := range ids {
		aggregateUserLimits[id] = make(map[int]ChannelUserRateLimit)
	}
	for index := range members {
		member := &members[index]
		if member.AggregateId == nil {
			continue
		}
		aggregateID := *member.AggregateId
		policy := aggregateRateLimits[aggregateID]
		if policy == nil {
			continue
		}
		if member.RpmLimit != nil && *member.RpmLimit > 0 && (policy.RPMLimit == 0 || *member.RpmLimit < policy.RPMLimit) {
			policy.RPMLimit = *member.RpmLimit
		}
		if member.ConcurrencyLimit != nil && *member.ConcurrencyLimit > 0 && (policy.ConcurrencyLimit == 0 || *member.ConcurrencyLimit < policy.ConcurrencyLimit) {
			policy.ConcurrencyLimit = *member.ConcurrencyLimit
		}
		for _, limit := range member.UserRateLimits {
			limitsByUser := aggregateUserLimits[aggregateID]
			merged, exists := limitsByUser[limit.UserId]
			if !exists {
				merged = ChannelUserRateLimit{UserId: limit.UserId, Priority: limit.Priority}
			} else {
				merged.Priority = max(merged.Priority, limit.Priority)
			}
			if limit.RPMLimit != nil && *limit.RPMLimit > 0 && (merged.RPMLimit == nil || *limit.RPMLimit < *merged.RPMLimit) {
				merged.RPMLimit = common.GetPointer(*limit.RPMLimit)
			}
			if limit.ConcurrencyLimit != nil && *limit.ConcurrencyLimit > 0 && (merged.ConcurrencyLimit == nil || *limit.ConcurrencyLimit < *merged.ConcurrencyLimit) {
				merged.ConcurrencyLimit = common.GetPointer(*limit.ConcurrencyLimit)
			}
			limitsByUser[limit.UserId] = merged
		}
	}
	for aggregateID, limitsByUser := range aggregateUserLimits {
		policy := aggregateRateLimits[aggregateID]
		for _, limit := range limitsByUser {
			policy.UserRateLimits = append(policy.UserRateLimits, limit)
		}
		slices.SortFunc(policy.UserRateLimits, func(left, right ChannelUserRateLimit) int {
			switch {
			case left.UserId < right.UserId:
				return -1
			case left.UserId > right.UserId:
				return 1
			default:
				return 0
			}
		})
	}
	byId := make(map[int]ChannelAggregate, len(aggregates))
	for _, aggregate := range aggregates {
		byId[aggregate.Id] = aggregate
	}
	for _, channel := range channels {
		if channel == nil || channel.AggregateId == nil {
			continue
		}
		aggregate, ok := byId[*channel.AggregateId]
		if !ok {
			clearChannelAggregateSnapshots(channel)
			continue
		}
		applyChannelAggregateSnapshot(channel, aggregate)
		channel.AggregateRateLimits = aggregateRateLimits[aggregate.Id]
	}
	return nil
}

func ValidateChannelAggregateLink(channel *Channel) error {
	return validateChannelAggregateLinkWithTx(DB, channel, false)
}

func validateChannelAggregateLinkWithTx(tx *gorm.DB, channel *Channel, lock bool) error {
	if channel == nil {
		return common.NewMessage("Channel is required")
	}
	if channel.AggregateId == nil {
		if channel.InheritAggregateBaseURL ||
			channel.InheritAggregateProxy ||
			channel.InheritAggregateClientPolicy ||
			channel.InheritAggregateHeaderOverride {
			return common.NewMessage("Cannot inherit aggregate settings without an aggregate")
		}
		clearChannelAggregateSnapshots(channel)
		return nil
	}
	if *channel.AggregateId <= 0 {
		return common.NewMessage("Invalid channel aggregate ID")
	}
	aggregate := &ChannelAggregate{}
	query := tx
	if lock {
		query = lockForUpdate(query)
	}
	err := query.First(aggregate, "id = ?", *channel.AggregateId).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return common.NewMessage("Channel aggregate {{id}} does not exist", map[string]any{"id": *channel.AggregateId})
		}
		return err
	}
	applyChannelAggregateSnapshot(channel, *aggregate)
	return nil
}

type ChannelAggregateInheritOptions struct {
	InheritBaseURL        bool `json:"inherit_aggregate_base_url"`
	InheritProxy          bool `json:"inherit_aggregate_proxy"`
	InheritClientPolicy   bool `json:"inherit_aggregate_client_policy"`
	InheritHeaderOverride bool `json:"inherit_aggregate_header_override"`
}

// MaterializeAggregateInheritance copies the effective shared settings onto a
// child channel so it can keep serving the same requests after inheritance ends.
func MaterializeAggregateInheritance(child *Channel, aggregate *ChannelAggregate) error {
	if child == nil || aggregate == nil {
		return nil
	}
	applyChannelAggregateSnapshot(child, *aggregate)
	if child.InheritAggregateBaseURL && strings.TrimSpace(aggregate.BaseURL) != "" {
		baseURL := aggregate.BaseURL
		child.BaseURL = &baseURL
	}
	if child.InheritAggregateProxy && strings.TrimSpace(aggregate.Proxy) != "" {
		setting := child.GetSetting()
		setting.Proxy = aggregate.Proxy
		child.SetSetting(setting)
	}
	if child.InheritAggregateClientPolicy && strings.TrimSpace(aggregate.ClientPolicy) != "" {
		var policy hostdto.ClientAccessPolicy
		if err := common.UnmarshalJsonStr(aggregate.ClientPolicy, &policy); err != nil {
			return err
		}
		otherSettings := child.GetOtherSettings()
		otherSettings.ClientPolicy = policy
		child.SetOtherSettings(otherSettings)
	}
	if child.InheritAggregateHeaderOverride && strings.TrimSpace(aggregate.HeaderOverride) != "" {
		merged := child.GetHeaderOverride()
		if len(merged) > 0 {
			encoded, err := common.Marshal(merged)
			if err != nil {
				return err
			}
			headerOverride := string(encoded)
			child.HeaderOverride = &headerOverride
		}
	}
	return nil
}

func materializeAggregateConfigToChildUpdates(child *Channel, aggregate *ChannelAggregate) (map[string]any, error) {
	updates := map[string]any{
		"aggregate_id":                      nil,
		"inherit_aggregate_base_url":        false,
		"inherit_aggregate_proxy":           false,
		"inherit_aggregate_client_policy":   false,
		"inherit_aggregate_header_override": false,
	}
	if child == nil || aggregate == nil {
		return updates, nil
	}
	materialized := *child
	if err := MaterializeAggregateInheritance(&materialized, aggregate); err != nil {
		return nil, err
	}
	if child.InheritAggregateBaseURL && strings.TrimSpace(aggregate.BaseURL) != "" {
		updates["base_url"] = materialized.BaseURL
	}
	if child.InheritAggregateProxy && strings.TrimSpace(aggregate.Proxy) != "" {
		updates["setting"] = materialized.Setting
	}
	if child.InheritAggregateClientPolicy && strings.TrimSpace(aggregate.ClientPolicy) != "" {
		updates["settings"] = materialized.OtherSettings
	}
	if child.InheritAggregateHeaderOverride && strings.TrimSpace(aggregate.HeaderOverride) != "" {
		if materialized.HeaderOverride != nil {
			updates["header_override"] = materialized.HeaderOverride
		}
	}
	return updates, nil
}

func UpdateChannelAggregateLink(channelId int, aggregateId *int, inheritBaseURL bool) error {
	if channelId <= 0 {
		return common.NewMessage("Invalid channel ID")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		channel := &Channel{Id: channelId, AggregateId: aggregateId, InheritAggregateBaseURL: inheritBaseURL}
		// Lock the aggregate before the channel, matching DeleteChannelAggregate.
		// This makes link and delete operations serialize without a lock-order cycle.
		if err := validateChannelAggregateLinkWithTx(tx, channel, true); err != nil {
			return err
		}
		var existing Channel
		if err := lockForUpdate(tx).Select("id").First(&existing, "id = ?", channelId).Error; err != nil {
			return err
		}
		updates := map[string]any{
			"aggregate_id":               aggregateId,
			"inherit_aggregate_base_url": inheritBaseURL,
		}
		if aggregateId == nil {
			updates["inherit_aggregate_proxy"] = false
			updates["inherit_aggregate_client_policy"] = false
			updates["inherit_aggregate_header_override"] = false
		}
		return tx.Model(&Channel{}).Where("id = ?", channelId).Updates(updates).Error
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

func MergeChannelsIntoAggregate(
	channelIds []int,
	aggregateId *int,
	newAggregate *ChannelAggregate,
	inheritBaseURL bool,
	inheritOptions ...ChannelAggregateInheritOptions,
) (*ChannelAggregate, int, error) {
	channelIds = normalizeChannelBatchIDs(channelIds)
	if len(channelIds) == 0 {
		return nil, 0, common.NewMessage("No target channels selected")
	}
	if (aggregateId == nil) == (newAggregate == nil) {
		return nil, 0, common.NewMessage("Select either an existing aggregate or a new aggregate")
	}

	opts := ChannelAggregateInheritOptions{InheritBaseURL: inheritBaseURL}
	if len(inheritOptions) > 0 {
		opts = inheritOptions[0]
		opts.InheritBaseURL = opts.InheritBaseURL || inheritBaseURL
	}

	var mergedAggregate *ChannelAggregate
	err := DB.Transaction(func(tx *gorm.DB) error {
		createdDestination := aggregateId == nil
		if aggregateId != nil {
			if *aggregateId <= 0 {
				return common.NewMessage("Invalid channel aggregate ID")
			}
			mergedAggregate = &ChannelAggregate{Id: *aggregateId}
		} else {
			candidate := *newAggregate
			candidate.Id = 0
			candidate.ChildCount = 0
			if err := normalizeChannelAggregate(&candidate); err != nil {
				return err
			}
			now := common.GetTimestamp()
			candidate.CreatedAt = now
			candidate.UpdatedAt = now
			if err := tx.Create(&candidate).Error; err != nil {
				return err
			}
			mergedAggregate = &candidate
		}

		type aggregateChannelRef struct {
			ID          int  `gorm:"column:id"`
			AggregateId *int `gorm:"column:aggregate_id"`
		}
		channelRefs := make([]aggregateChannelRef, 0, len(channelIds))
		if err := tx.Model(&Channel{}).
			Select("id", "aggregate_id").
			Where("id IN ?", channelIds).
			Find(&channelRefs).Error; err != nil {
			return err
		}
		if len(channelRefs) != len(channelIds) {
			return common.NewMessage("One or more target channels no longer exist")
		}

		aggregateIDs := []int{mergedAggregate.Id}
		seenAggregateIDs := map[int]struct{}{mergedAggregate.Id: {}}
		for _, channel := range channelRefs {
			if channel.AggregateId == nil || *channel.AggregateId <= 0 {
				continue
			}
			if _, exists := seenAggregateIDs[*channel.AggregateId]; exists {
				continue
			}
			seenAggregateIDs[*channel.AggregateId] = struct{}{}
			aggregateIDs = append(aggregateIDs, *channel.AggregateId)
		}
		slices.Sort(aggregateIDs)
		aggregatesByID := make(map[int]*ChannelAggregate, len(aggregateIDs))
		for _, id := range aggregateIDs {
			if createdDestination && id == mergedAggregate.Id {
				aggregatesByID[id] = mergedAggregate
				continue
			}
			aggregate := &ChannelAggregate{}
			if err := lockForUpdate(tx).First(aggregate, "id = ?", id).Error; err != nil {
				if !createdDestination && id == mergedAggregate.Id {
					return err
				}
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				return err
			}
			aggregatesByID[id] = aggregate
			if id == mergedAggregate.Id {
				mergedAggregate = aggregate
			}
		}

		lockedChannels := make([]Channel, 0, len(channelIds))
		for _, chunk := range lo.Chunk(channelIds, 200) {
			channels := make([]Channel, 0, len(chunk))
			if err := lockForUpdate(tx.Model(&Channel{})).
				Where("id IN ?", chunk).
				Order("id ASC").
				Find(&channels).Error; err != nil {
				return err
			}
			lockedChannels = append(lockedChannels, channels...)
		}
		if len(lockedChannels) != len(channelIds) {
			return common.NewMessage("One or more target channels no longer exist")
		}

		bulkChannelIDs := make([]int, 0, len(lockedChannels))
		for _, channel := range lockedChannels {
			if channel.AggregateId == nil || *channel.AggregateId <= 0 {
				bulkChannelIDs = append(bulkChannelIDs, channel.Id)
				continue
			}
			oldAggregate := aggregatesByID[*channel.AggregateId]
			if oldAggregate == nil {
				return common.NewMessage("Channel aggregate membership changed; retry the operation")
			}
			aggregateChanged := *channel.AggregateId != mergedAggregate.Id
			needsMaterialization :=
				channel.InheritAggregateBaseURL && (aggregateChanged || !opts.InheritBaseURL) ||
					channel.InheritAggregateProxy && (aggregateChanged || !opts.InheritProxy) ||
					channel.InheritAggregateClientPolicy && (aggregateChanged || !opts.InheritClientPolicy) ||
					channel.InheritAggregateHeaderOverride && (aggregateChanged || !opts.InheritHeaderOverride)
			if !needsMaterialization {
				bulkChannelIDs = append(bulkChannelIDs, channel.Id)
				continue
			}
			updates, err := materializeAggregateConfigToChildUpdates(&channel, oldAggregate)
			if err != nil {
				return err
			}
			maps.Copy(updates, map[string]any{
				"aggregate_id":                      mergedAggregate.Id,
				"inherit_aggregate_base_url":        opts.InheritBaseURL,
				"inherit_aggregate_proxy":           opts.InheritProxy,
				"inherit_aggregate_client_policy":   opts.InheritClientPolicy,
				"inherit_aggregate_header_override": opts.InheritHeaderOverride,
			})
			if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).Updates(updates).Error; err != nil {
				return err
			}
		}

		for _, chunk := range lo.Chunk(bulkChannelIDs, 200) {
			if err := tx.Model(&Channel{}).
				Where("id IN ?", chunk).
				Updates(map[string]any{
					"aggregate_id":                      mergedAggregate.Id,
					"inherit_aggregate_base_url":        opts.InheritBaseURL,
					"inherit_aggregate_proxy":           opts.InheritProxy,
					"inherit_aggregate_client_policy":   opts.InheritClientPolicy,
					"inherit_aggregate_header_override": opts.InheritHeaderOverride,
				}).Error; err != nil {
				return err
			}
		}

		return tx.Model(&Channel{}).
			Where("aggregate_id = ?", mergedAggregate.Id).
			Count(&mergedAggregate.ChildCount).Error
	})
	if err != nil {
		return nil, 0, err
	}
	BumpSyncTopic(SyncTopicChannels)
	return mergedAggregate, len(channelIds), nil
}

func DetachChannelsFromAggregates(channelIds []int) (int, error) {
	channelIds = normalizeChannelBatchIDs(channelIds)
	if len(channelIds) == 0 {
		return 0, common.NewMessage("No target channels selected")
	}

	detached := 0
	err := DB.Transaction(func(tx *gorm.DB) error {
		lockedChannels := make([]Channel, 0, len(channelIds))
		for _, chunk := range lo.Chunk(channelIds, 200) {
			channels := make([]Channel, 0, len(chunk))
			if err := lockForUpdate(tx.Model(&Channel{})).
				Where("id IN ?", chunk).
				Order("id ASC").
				Find(&channels).Error; err != nil {
				return err
			}
			lockedChannels = append(lockedChannels, channels...)
		}
		if len(lockedChannels) != len(channelIds) {
			return common.NewMessage("One or more target channels no longer exist")
		}

		aggIdSet := make(map[int]struct{})
		aggIds := make([]int, 0)
		for _, ch := range lockedChannels {
			if ch.AggregateId != nil && *ch.AggregateId > 0 {
				if _, ok := aggIdSet[*ch.AggregateId]; !ok {
					aggIdSet[*ch.AggregateId] = struct{}{}
					aggIds = append(aggIds, *ch.AggregateId)
				}
			}
		}
		aggById := make(map[int]ChannelAggregate, len(aggIds))
		if len(aggIds) > 0 {
			var aggregates []ChannelAggregate
			if err := tx.Where("id IN ?", aggIds).Find(&aggregates).Error; err != nil {
				return err
			}
			for _, agg := range aggregates {
				aggById[agg.Id] = agg
			}
		}

		for _, ch := range lockedChannels {
			if ch.AggregateId == nil {
				continue
			}
			var aggPtr *ChannelAggregate
			if agg, ok := aggById[*ch.AggregateId]; ok {
				aggCopy := agg
				aggPtr = &aggCopy
			}
			updates, err := materializeAggregateConfigToChildUpdates(&ch, aggPtr)
			if err != nil {
				return err
			}
			result := tx.Model(&Channel{}).Where("id = ? AND aggregate_id IS NOT NULL", ch.Id).Updates(updates)
			if result.Error != nil {
				return result.Error
			}
			detached += int(result.RowsAffected)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if detached > 0 {
		BumpSyncTopic(SyncTopicChannels)
	}
	return detached, nil
}

func DeleteChannelAggregate(id int) error {
	if id <= 0 {
		return common.NewMessage("Invalid channel aggregate ID")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		aggregate := &ChannelAggregate{}
		if err := lockForUpdate(tx).First(aggregate, "id = ?", id).Error; err != nil {
			return err
		}
		children := make([]Channel, 0)
		if err := lockForUpdate(tx).Where("aggregate_id = ?", id).Find(&children).Error; err != nil {
			return err
		}
		for _, child := range children {
			updates, err := materializeAggregateConfigToChildUpdates(&child, aggregate)
			if err != nil {
				return err
			}
			if err := tx.Model(&Channel{}).Where("id = ?", child.Id).Updates(updates).Error; err != nil {
				return err
			}
		}
		if err := cleanupUserModelRouteAggregatesWithTx(tx, id); err != nil {
			return err
		}
		return tx.Delete(aggregate).Error
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

func mergeHeaderOverrideMaps(base map[string]any, overlay map[string]any) map[string]any {
	if len(base) == 0 && len(overlay) == 0 {
		return make(map[string]any)
	}
	merged := make(map[string]any, len(base)+len(overlay))
	maps.Copy(merged, base)
	maps.Copy(merged, overlay)
	return merged
}
