package model

import (
	"bytes"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"gorm.io/gorm"
)

// channelBalanceDetailKey is the other_info member of the last balance query.
const channelBalanceDetailKey = "balance_detail"

// ChannelBalanceDetail is the last balance query of a channel, kept in
// other_info: the result in its own currency, the last failure, and for a
// multi-key plugin channel the result of each key by its 0-based index.
type ChannelBalanceDetail struct {
	jsplugin.BalanceResult
	Error string                          `json:"error,omitempty"`
	Keys  map[string]ChannelBalanceDetail `json:"keys,omitempty"`
}

// GetBalanceDetail returns the channel's last balance query, nil before the
// first one.
func (channel *Channel) GetBalanceDetail() *ChannelBalanceDetail {
	value, ok := channel.GetOtherInfo()[channelBalanceDetailKey]
	if !ok || value == nil {
		return nil
	}
	encoded, err := common.Marshal(value)
	if err != nil {
		return nil
	}
	var detail ChannelBalanceDetail
	if err = common.Unmarshal(encoded, &detail); err != nil {
		return nil
	}
	return &detail
}

// clearPluginKeyBalanceDetails drops index-based results when a multi-key
// channel's keys change, so a stored result cannot be shown for another key.
func (channel *Channel) clearPluginKeyBalanceDetails() {
	detail := channel.GetBalanceDetail()
	if detail == nil || detail.Keys == nil {
		return
	}
	detail.Keys = nil
	info := channel.GetOtherInfo()
	info[channelBalanceDetailKey] = detail
	channel.SetOtherInfo(info)
}

func pluginBalanceChannelConfig(channel *Channel) (string, []byte, bool) {
	var setting hostdto.ChannelSettings
	if channel.Setting != nil && *channel.Setting != "" {
		if err := common.UnmarshalJsonStr(*channel.Setting, &setting); err != nil {
			return "", nil, false
		}
	}
	var otherSettings hostdto.ChannelOtherSettings
	if channel.OtherSettings != "" {
		if err := common.UnmarshalJsonStr(channel.OtherSettings, &otherSettings); err != nil {
			return "", nil, false
		}
	}
	return setting.TaskPluginKey, otherSettings.PluginConfig, true
}

// UpdateChannelBalanceDetailForPluginChannel stores a plugin balance query
// only while the channel still has the identity queried. A key edit or plugin
// rebind that finishes during the network call makes its result stale.
func UpdateChannelBalanceDetailForPluginChannel(
	queried *Channel,
	update func(stored *ChannelBalanceDetail) (*ChannelBalanceDetail, *float64),
) (*ChannelBalanceDetail, error) {
	if queried == nil {
		return nil, fmt.Errorf("channel is required")
	}
	var detail *ChannelBalanceDetail
	_, err := UpdateChannelOtherInfo(queried.Id, func(tx *gorm.DB, stored *Channel) (map[string]any, error) {
		if stored.AggregateId != nil {
			var aggregate ChannelAggregate
			if err := tx.Select("id", "base_url").First(&aggregate, "id = ?", *stored.AggregateId).Error; err != nil {
				return nil, err
			}
			stored.AggregateBaseURL = aggregate.BaseURL
		}
		storedPlugin, storedConfig, storedConfigOK := pluginBalanceChannelConfig(stored)
		queriedPlugin, queriedConfig, queriedConfigOK := pluginBalanceChannelConfig(queried)
		if stored.Type != queried.Type || stored.Key != queried.Key ||
			stored.ChannelInfo.IsMultiKey != queried.ChannelInfo.IsMultiKey ||
			!storedConfigOK || !queriedConfigOK || storedPlugin != queriedPlugin ||
			stored.GetBaseURL() != queried.GetBaseURL() ||
			!bytes.Equal(storedConfig, queriedConfig) {
			return nil, nil
		}
		var balance *float64
		detail, balance = update(stored.GetBalanceDetail())
		if detail == nil {
			return nil, nil
		}
		if detail.Windows == nil {
			detail.Windows = []jsplugin.BalanceWindow{}
		}
		info := stored.GetOtherInfo()
		info[channelBalanceDetailKey] = detail
		stored.SetOtherInfo(info)
		updates := map[string]any{}
		if detail.Error == "" {
			updates["balance_updated_time"] = common.GetTimestamp()
		}
		if balance != nil {
			updates["balance"] = *balance
		}
		return updates, nil
	})
	return detail, err
}

// UpdateChannelBalanceDetail stores a balance query of a channel. update gets
// the stored detail, nil before the first query, and returns the detail to
// store, or nil to store nothing, and the new USD balance, if any. When
// concurrent writers are serialized on the channel row, so the callback sees
// the latest stored detail (see UpdateChannelOtherInfo).
// The update time moves when the stored detail has no error, so it is the
// time of the last query that returned a balance.
func UpdateChannelBalanceDetail(channelID int, update func(stored *ChannelBalanceDetail) (*ChannelBalanceDetail, *float64)) (*ChannelBalanceDetail, error) {
	var detail *ChannelBalanceDetail
	_, err := UpdateChannelOtherInfo(channelID, func(_ *gorm.DB, channel *Channel) (map[string]any, error) {
		var balance *float64
		detail, balance = update(channel.GetBalanceDetail())
		if detail == nil {
			return nil, nil
		}
		if detail.Windows == nil {
			detail.Windows = []jsplugin.BalanceWindow{}
		}
		info := channel.GetOtherInfo()
		info[channelBalanceDetailKey] = detail
		channel.SetOtherInfo(info)
		updates := map[string]any{}
		if detail.Error == "" {
			updates["balance_updated_time"] = common.GetTimestamp()
		}
		if balance != nil {
			updates["balance"] = *balance
		}
		return updates, nil
	})
	return detail, err
}
