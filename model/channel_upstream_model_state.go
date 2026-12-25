package model

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"gorm.io/gorm"
)

// ChannelUpstreamModelStateRecord stores detector output separately from
// administrator-controlled channel settings.
type ChannelUpstreamModelStateRecord struct {
	ChannelID          int    `gorm:"primaryKey;column:channel_id"`
	LastCheckTime      int64  `gorm:"bigint;not null;default:0"`
	DetectedModelsJSON string `gorm:"type:text;not null"`
	RemovedModelsJSON  string `gorm:"type:text;not null"`
}

func (ChannelUpstreamModelStateRecord) TableName() string { return "channel_upstream_model_states" }

func decodeModelStateList(raw string) []string {
	var models []string
	if strings.TrimSpace(raw) == "" || common.UnmarshalJsonStr(raw, &models) != nil {
		return nil
	}
	return models
}

func loadChannelUpstreamModelState(channelID int) (ChannelUpstreamModelStateRecord, bool) {
	if channelID <= 0 || DB == nil || !DB.Migrator().HasTable(&ChannelUpstreamModelStateRecord{}) {
		return ChannelUpstreamModelStateRecord{}, false
	}
	var state ChannelUpstreamModelStateRecord
	if err := DB.Where("channel_id = ?", channelID).Find(&state).Error; err != nil || state.ChannelID == 0 {
		return ChannelUpstreamModelStateRecord{}, false
	}
	return state, true
}

// GetChannelUpstreamModelState prefers the new row and falls back to legacy
// state serialized in channels.settings until a detector run writes a row.
func GetChannelUpstreamModelState(channel *Channel) hostdto.ChannelUpstreamModelState {
	if channel == nil {
		return hostdto.ChannelUpstreamModelState{}
	}
	return GetChannelUpstreamModelStates([]*Channel{channel})[channel.Id]
}

// MigrateLegacyChannelUpstreamModelState copies historical runtime JSON into
// the dedicated table before a settings edit can replace the legacy snapshot.
func MigrateLegacyChannelUpstreamModelState(channel *Channel) error {
	if channel == nil || channel.Id <= 0 || DB == nil || !DB.Migrator().HasTable(&ChannelUpstreamModelStateRecord{}) ||
		!strings.Contains(channel.OtherSettings, "upstream_model_update_last_") {
		return nil
	}
	if _, exists := loadChannelUpstreamModelState(channel.Id); exists {
		return nil
	}
	return SaveChannelUpstreamModelState(channel.Id, GetChannelUpstreamModelState(channel))
}

// StripLegacyChannelUpstreamModelStateFields removes request-supplied legacy
// detector values from static settings after the old stored values are migrated.
func StripLegacyChannelUpstreamModelStateFields(channel *Channel) error {
	if channel == nil || DB == nil || !DB.Migrator().HasTable(&ChannelUpstreamModelStateRecord{}) ||
		!strings.Contains(channel.OtherSettings, "upstream_model_update_last_") {
		return nil
	}
	var settings map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
		return err
	}
	delete(settings, "upstream_model_update_last_check_time")
	delete(settings, "upstream_model_update_last_detected_models")
	delete(settings, "upstream_model_update_last_removed_models")
	encoded, err := common.Marshal(settings)
	if err != nil {
		return err
	}
	channel.OtherSettings = string(encoded)
	return nil
}

// GetChannelUpstreamModelStates loads state rows in one query and applies the
// legacy JSON fallback for channels that have not yet been detected post-migration.
func GetChannelUpstreamModelStates(channels []*Channel) map[int]hostdto.ChannelUpstreamModelState {
	ids := make([]int, 0, len(channels))
	for _, channel := range channels {
		if channel != nil && channel.Id > 0 && !slices.Contains(ids, channel.Id) {
			ids = append(ids, channel.Id)
		}
	}
	rows := make(map[int]ChannelUpstreamModelStateRecord, len(ids))
	if DB != nil && len(ids) > 0 && DB.Migrator().HasTable(&ChannelUpstreamModelStateRecord{}) {
		var states []ChannelUpstreamModelStateRecord
		if DB.Where("channel_id IN ?", ids).Find(&states).Error == nil {
			for _, state := range states {
				rows[state.ChannelID] = state
			}
		}
	}
	result := make(map[int]hostdto.ChannelUpstreamModelState, len(ids))
	for _, channel := range channels {
		if channel == nil {
			continue
		}
		if state, ok := rows[channel.Id]; ok {
			result[channel.Id] = hostdto.ChannelUpstreamModelState{
				LastCheckTime: state.LastCheckTime, LastDetectedModels: decodeModelStateList(state.DetectedModelsJSON),
				LastRemovedModels: decodeModelStateList(state.RemovedModelsJSON),
			}
			continue
		}
		var legacy struct {
			LastCheckTime      int64    `json:"upstream_model_update_last_check_time"`
			LastDetectedModels []string `json:"upstream_model_update_last_detected_models"`
			LastRemovedModels  []string `json:"upstream_model_update_last_removed_models"`
		}
		if channel.OtherSettings != "" {
			_ = common.UnmarshalJsonStr(channel.OtherSettings, &legacy)
		}
		result[channel.Id] = hostdto.ChannelUpstreamModelState{
			LastCheckTime: legacy.LastCheckTime, LastDetectedModels: legacy.LastDetectedModels,
			LastRemovedModels: legacy.LastRemovedModels,
		}
	}
	return result
}

// HydrateChannelUpstreamModelSettingsForResponse copies state-table values into
// the legacy settings JSON exposed by channel APIs. It performs one query for
// the whole response and leaves legacy-only channels untouched.
func HydrateChannelUpstreamModelSettingsForResponse(channels []*Channel) error {
	if DB == nil || !DB.Migrator().HasTable(&ChannelUpstreamModelStateRecord{}) {
		return nil
	}
	ids := make([]int, 0, len(channels))
	for _, channel := range channels {
		if channel != nil && channel.Id > 0 && !slices.Contains(ids, channel.Id) {
			ids = append(ids, channel.Id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var states []ChannelUpstreamModelStateRecord
	if err := DB.Where("channel_id IN ?", ids).Find(&states).Error; err != nil {
		return err
	}
	stateByChannelID := make(map[int]ChannelUpstreamModelStateRecord, len(states))
	for _, state := range states {
		stateByChannelID[state.ChannelID] = state
	}
	for _, channel := range channels {
		if channel == nil {
			continue
		}
		state, ok := stateByChannelID[channel.Id]
		if !ok {
			continue
		}
		var settings map[string]json.RawMessage
		if strings.TrimSpace(channel.OtherSettings) != "" {
			if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
				settings = make(map[string]json.RawMessage)
			}
		}
		if settings == nil {
			settings = make(map[string]json.RawMessage)
		}
		for key, value := range map[string]any{
			"upstream_model_update_last_check_time":      state.LastCheckTime,
			"upstream_model_update_last_detected_models": decodeModelStateList(state.DetectedModelsJSON),
			"upstream_model_update_last_removed_models":  decodeModelStateList(state.RemovedModelsJSON),
		} {
			field, err := common.Marshal(value)
			if err != nil {
				return err
			}
			settings[key] = field
		}
		encoded, err := common.Marshal(settings)
		if err != nil {
			return err
		}
		channel.OtherSettings = string(encoded)
	}
	return nil
}

// SaveChannelUpstreamModelState atomically upserts the detector snapshot.
func SaveChannelUpstreamModelState(channelID int, state hostdto.ChannelUpstreamModelState) error {
	return SaveChannelUpstreamModelStateAndChannelUpdates(channelID, state, nil)
}

// SaveChannelUpstreamModelStateAndChannelUpdates commits detector state with
// any related channel columns in one transaction.
func SaveChannelUpstreamModelStateAndChannelUpdates(channelID int, state hostdto.ChannelUpstreamModelState, updates map[string]any) error {
	if channelID <= 0 || DB == nil {
		return nil
	}
	detected, err := common.Marshal(state.LastDetectedModels)
	if err != nil {
		return err
	}
	removed, err := common.Marshal(state.LastRemovedModels)
	if err != nil {
		return err
	}
	record := ChannelUpstreamModelStateRecord{
		ChannelID: channelID, LastCheckTime: state.LastCheckTime,
		DetectedModelsJSON: string(detected), RemovedModelsJSON: string(removed),
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&record).Error; err != nil {
			return err
		}
		if len(updates) == 0 {
			return nil
		}
		return tx.Model(&Channel{}).Where("id = ?", channelID).Updates(updates).Error
	})
}
