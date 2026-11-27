package model

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/samber/lo"
	"gorm.io/gorm"
)

const (
	ChannelAggregateBalanceModeSum    = "sum"
	ChannelAggregateBalanceModeShared = "shared"
)

type ChannelAggregate struct {
	Id                  int    `json:"id"`
	Name                string `json:"name" gorm:"type:varchar(191);not null;uniqueIndex"`
	BaseURL             string `json:"base_url" gorm:"column:base_url;type:text"`
	Remark              string `json:"remark" gorm:"type:varchar(255)"`
	BalanceMode         string `json:"balance_mode" gorm:"type:varchar(16)"`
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
		return errors.New("channel aggregate is required")
	}
	aggregate.Name = strings.TrimSpace(aggregate.Name)
	aggregate.BaseURL = strings.TrimRight(strings.TrimSpace(aggregate.BaseURL), "/")
	aggregate.Remark = strings.TrimSpace(aggregate.Remark)
	balanceMode := strings.ToLower(strings.TrimSpace(aggregate.BalanceMode))
	if balanceMode != "" && balanceMode != ChannelAggregateBalanceModeSum && balanceMode != ChannelAggregateBalanceModeShared {
		return errors.New("channel aggregate balance_mode must be sum or shared")
	}
	aggregate.BalanceMode = NormalizeChannelAggregateBalanceMode(balanceMode)
	aggregate.Proxy = strings.TrimSpace(aggregate.Proxy)
	aggregate.ClientPolicy = strings.TrimSpace(aggregate.ClientPolicy)
	aggregate.HeaderOverride = strings.TrimSpace(aggregate.HeaderOverride)

	if aggregate.Name == "" {
		return errors.New("channel aggregate name is required")
	}
	if len(aggregate.Name) > 191 {
		return errors.New("channel aggregate name is too long")
	}
	if len(aggregate.Remark) > 255 {
		return errors.New("channel aggregate remark is too long")
	}
	if aggregate.BaseURL != "" {
		parsed, err := url.Parse(aggregate.BaseURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
			parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
			return errors.New("channel aggregate base URL must be a valid HTTP or HTTPS URL")
		}
	}
	if aggregate.Proxy != "" {
		parsedProxy, err := common.ParseProxyURLStrict(aggregate.Proxy)
		if err != nil {
			return fmt.Errorf("invalid channel aggregate proxy: %w", err)
		}
		if parsedProxy != nil {
			aggregate.Proxy = parsedProxy.String()
		}
	}
	if aggregate.ClientPolicy != "" {
		var policy hostdto.ClientAccessPolicy
		if err := common.UnmarshalJsonStr(aggregate.ClientPolicy, &policy); err != nil {
			return fmt.Errorf("invalid channel aggregate client policy: %w", err)
		}
		if err := operation_setting.ValidateClientAccessPolicy(policy); err != nil {
			return fmt.Errorf("invalid channel aggregate client policy: %w", err)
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
			return errors.New("channel aggregate header_override must be a JSON object")
		}
		var headerOverride map[string]any
		if err := common.UnmarshalJsonStr(aggregate.HeaderOverride, &headerOverride); err != nil {
			return fmt.Errorf("channel aggregate header_override must be a JSON object: %w", err)
		}
		if len(headerOverride) == 0 {
			aggregate.HeaderOverride = ""
		}
	}
	return nil
}

func SaveChannelAggregate(aggregate *ChannelAggregate) error {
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
		return tx.Model(&ChannelAggregate{}).Where("id = ?", aggregate.Id).Updates(map[string]any{
			"name":            aggregate.Name,
			"base_url":        aggregate.BaseURL,
			"remark":          aggregate.Remark,
			"balance_mode":    aggregate.BalanceMode,
			"proxy":           aggregate.Proxy,
			"client_policy":   aggregate.ClientPolicy,
			"header_override": aggregate.HeaderOverride,
			"updated_at":      aggregate.UpdatedAt,
		}).Error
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
		return nil, errors.New("invalid channel aggregate id")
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
		return nil, errors.New("invalid channel aggregate id")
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
	}
	return nil
}

func ValidateChannelAggregateLink(channel *Channel) error {
	return validateChannelAggregateLinkWithTx(DB, channel, false)
}

func validateChannelAggregateLinkWithTx(tx *gorm.DB, channel *Channel, lock bool) error {
	if channel == nil {
		return errors.New("channel is required")
	}
	if channel.AggregateId == nil {
		if channel.InheritAggregateBaseURL ||
			channel.InheritAggregateProxy ||
			channel.InheritAggregateClientPolicy ||
			channel.InheritAggregateHeaderOverride {
			return errors.New("cannot inherit aggregate settings without an aggregate")
		}
		clearChannelAggregateSnapshots(channel)
		return nil
	}
	if *channel.AggregateId <= 0 {
		return errors.New("invalid channel aggregate id")
	}
	aggregate := &ChannelAggregate{}
	query := tx
	if lock {
		query = lockForUpdate(query)
	}
	err := query.First(aggregate, "id = ?", *channel.AggregateId).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("channel aggregate %d does not exist", *channel.AggregateId)
		}
		return err
	}
	applyChannelAggregateSnapshot(channel, *aggregate)
	return nil
}

type ChannelAggregateInheritOptions struct {
	InheritBaseURL       bool `json:"inherit_aggregate_base_url"`
	InheritProxy         bool `json:"inherit_aggregate_proxy"`
	InheritClientPolicy  bool `json:"inherit_aggregate_client_policy"`
	InheritHeaderOverride bool `json:"inherit_aggregate_header_override"`
}

func materializeAggregateConfigToChildUpdates(child *Channel, aggregate *ChannelAggregate) (map[string]any, error) {
	updates := map[string]any{
		"aggregate_id":                     nil,
		"inherit_aggregate_base_url":       false,
		"inherit_aggregate_proxy":          false,
		"inherit_aggregate_client_policy":  false,
		"inherit_aggregate_header_override": false,
	}
	if child == nil || aggregate == nil {
		return updates, nil
	}
	if child.InheritAggregateBaseURL && strings.TrimSpace(aggregate.BaseURL) != "" {
		updates["base_url"] = aggregate.BaseURL
	}
	if child.InheritAggregateProxy && strings.TrimSpace(aggregate.Proxy) != "" {
		setting := child.GetSetting()
		setting.Proxy = aggregate.Proxy
		encoded, err := common.Marshal(setting)
		if err != nil {
			return nil, err
		}
		updates["setting"] = string(encoded)
	}
	if child.InheritAggregateClientPolicy && strings.TrimSpace(aggregate.ClientPolicy) != "" {
		var policy hostdto.ClientAccessPolicy
		if err := common.UnmarshalJsonStr(aggregate.ClientPolicy, &policy); err == nil {
			otherSettings := child.GetOtherSettings()
			otherSettings.ClientPolicy = policy
			encoded, err := common.Marshal(otherSettings)
			if err != nil {
				return nil, err
			}
			updates["settings"] = string(encoded)
		}
	}
	if child.InheritAggregateHeaderOverride && strings.TrimSpace(aggregate.HeaderOverride) != "" {
		childCopy := *child
		childCopy.AggregateId = &aggregate.Id
		childCopy.AggregateHeaderOverride = aggregate.HeaderOverride
		merged := childCopy.GetHeaderOverride()
		if len(merged) > 0 {
			encoded, err := common.Marshal(merged)
			if err != nil {
				return nil, err
			}
			updates["header_override"] = string(encoded)
		}
	}
	return updates, nil
}

func UpdateChannelAggregateLink(channelId int, aggregateId *int, inheritBaseURL bool) error {
	if channelId <= 0 {
		return errors.New("invalid channel id")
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
		return nil, 0, errors.New("no target channels selected")
	}
	if (aggregateId == nil) == (newAggregate == nil) {
		return nil, 0, errors.New("select either an existing aggregate or a new aggregate")
	}

	opts := ChannelAggregateInheritOptions{InheritBaseURL: inheritBaseURL}
	if len(inheritOptions) > 0 {
		opts = inheritOptions[0]
		opts.InheritBaseURL = opts.InheritBaseURL || inheritBaseURL
	}

	var mergedAggregate *ChannelAggregate
	err := DB.Transaction(func(tx *gorm.DB) error {
		if aggregateId != nil {
			if *aggregateId <= 0 {
				return errors.New("invalid channel aggregate id")
			}
			mergedAggregate = &ChannelAggregate{}
			if err := lockForUpdate(tx).First(mergedAggregate, "id = ?", *aggregateId).Error; err != nil {
				return err
			}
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

		lockedCount := 0
		for _, chunk := range lo.Chunk(channelIds, 200) {
			channels := make([]Channel, 0, len(chunk))
			if err := lockForUpdate(tx.Model(&Channel{})).
				Select("id").
				Where("id IN ?", chunk).
				Order("id ASC").
				Find(&channels).Error; err != nil {
				return err
			}
			lockedCount += len(channels)
		}
		if lockedCount != len(channelIds) {
			return errors.New("one or more target channels no longer exist")
		}

		for _, chunk := range lo.Chunk(channelIds, 200) {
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
		return 0, errors.New("no target channels selected")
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
			return errors.New("one or more target channels no longer exist")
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
		return errors.New("invalid channel aggregate id")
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
