package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	hostdto "github.com/QuantumNous/new-api/dto"
	hosttypes "github.com/QuantumNous/new-api/types"
	"math/rand"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service/modelmapping"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Channel struct {
	Id                 int     `json:"id"`
	Type               int     `json:"type" gorm:"default:0"`
	Key                string  `json:"key" gorm:"not null"`
	OpenAIOrganization *string `json:"openai_organization"`
	TestModel          *string `json:"test_model"`
	Status             int     `json:"status" gorm:"default:1"`
	Name               string  `json:"name" gorm:"index"`
	Weight             *uint   `json:"weight" gorm:"default:0"`
	CreatedTime        int64   `json:"created_time" gorm:"bigint"`
	TestTime           int64   `json:"test_time" gorm:"bigint"`
	ResponseTime       int     `json:"response_time"` // in milliseconds
	BaseURL            *string `json:"base_url" gorm:"column:base_url;default:''"`
	Other              string  `json:"other"`
	Balance            float64 `json:"balance"` // in USD
	BalanceUpdatedTime int64   `json:"balance_updated_time" gorm:"bigint"`
	Models             string  `json:"models"`
	Group              string  `json:"group" gorm:"type:varchar(64);default:'default'"`
	UsedQuota          int64   `json:"used_quota" gorm:"bigint;default:0"`
	ModelMapping       *string `json:"model_mapping" gorm:"type:text"`
	//MaxInputTokens     *int    `json:"max_input_tokens" gorm:"default:0"`
	StatusCodeMapping              *string               `json:"status_code_mapping" gorm:"type:varchar(1024);default:''"`
	Priority                       *int64                `json:"priority" gorm:"bigint;default:0"`
	RpmLimit                       *int                  `json:"rpm_limit" gorm:"column:rpm_limit"`
	ConcurrencyLimit               *int                  `json:"concurrency_limit" gorm:"column:concurrency_limit"`
	UserRateLimits                 ChannelUserRateLimits `json:"user_rate_limits" gorm:"type:text"`
	AutoBan                        *int                  `json:"auto_ban" gorm:"default:1"`
	OtherInfo                      string                `json:"other_info"`
	Tag                            *string               `json:"tag" gorm:"index"`
	Setting                        *string               `json:"setting" gorm:"type:text"` // 渠道额外设置
	ParamOverride                  *string               `json:"param_override" gorm:"type:text"`
	HeaderOverride                 *string               `json:"header_override" gorm:"type:text"`
	Remark                         *string               `json:"remark" gorm:"type:varchar(255)" validate:"max=255"`
	Schedule                       ChannelSchedule       `json:"schedule" gorm:"type:text"`
	AggregateId                    *int                  `json:"aggregate_id,omitempty" gorm:"index"`
	InheritAggregateBaseURL        bool                  `json:"inherit_aggregate_base_url"`
	InheritAggregateProxy          bool                  `json:"inherit_aggregate_proxy"`
	InheritAggregateClientPolicy   bool                  `json:"inherit_aggregate_client_policy"`
	InheritAggregateHeaderOverride bool                  `json:"inherit_aggregate_header_override"`
	// add after v0.8.5
	ChannelInfo ChannelInfo `json:"channel_info" gorm:"type:json"`

	OtherSettings string `json:"settings" gorm:"column:settings"` // 其他设置，存储azure版本等不需要检索的信息，详见dto.ChannelOtherSettings

	// cache info
	Keys                    []string                       `json:"-" gorm:"-"`
	AggregateName           string                         `json:"aggregate_name,omitempty" gorm:"-"`
	AggregateBaseURL        string                         `json:"aggregate_base_url,omitempty" gorm:"-"`
	AggregateRemark         string                         `json:"aggregate_remark,omitempty" gorm:"-"`
	AggregateBalanceMode    string                         `json:"aggregate_balance_mode,omitempty" gorm:"-"`
	AggregateProxy          string                         `json:"aggregate_proxy,omitempty" gorm:"-"`
	AggregateClientPolicy   string                         `json:"aggregate_client_policy,omitempty" gorm:"-"`
	AggregateHeaderOverride string                         `json:"aggregate_header_override,omitempty" gorm:"-"`
	AggregateRateLimits     *ChannelAggregateRateLimits    `json:"-" gorm:"-"`
	EffectiveStatus         string                         `json:"effective_status" gorm:"-"`
	ScheduleState           ChannelScheduleState           `json:"schedule_state" gorm:"-"`
	DisableReasons          []hostdto.ChannelDisableReason `json:"disable_reasons,omitempty" gorm:"-"`
	// BalanceDetail is the last balance query in channel responses; see
	// GetBalanceDetail.
	BalanceDetail *ChannelBalanceDetail `json:"balance_detail,omitempty" gorm:"-"`
}

const ChannelStatusReasonAllKeysDisabled = "All keys are disabled"

type ChannelInfo struct {
	IsMultiKey             bool                  `json:"is_multi_key"`                        // 是否多Key模式
	MultiKeySize           int                   `json:"multi_key_size"`                      // 多Key模式下的Key数量
	MultiKeyStatusList     map[int]int           `json:"multi_key_status_list"`               // key状态列表，key index -> status
	MultiKeyDisabledReason map[int]string        `json:"multi_key_disabled_reason,omitempty"` // key禁用原因列表，key index -> reason
	MultiKeyDisabledTime   map[int]int64         `json:"multi_key_disabled_time,omitempty"`   // key禁用时间列表，key index -> time
	MultiKeyPollingIndex   int                   `json:"multi_key_polling_index"`             // 多Key模式下轮询的key索引
	MultiKeyMode           constant.MultiKeyMode `json:"multi_key_mode"`
}

type ChannelSortOptions struct {
	SortBy    string
	SortOrder string
	IDSort    bool
}

var channelSortColumns = map[string]string{
	"id":            "id",
	"name":          "name",
	"priority":      "priority",
	"balance":       "balance",
	"response_time": "response_time",
	"test_time":     "test_time",
}

func NewChannelSortOptions(sortBy string, sortOrder string, idSort bool) ChannelSortOptions {
	normalizedSortBy := strings.ToLower(strings.TrimSpace(sortBy))
	normalizedSortOrder := strings.ToLower(strings.TrimSpace(sortOrder))
	if _, ok := channelSortColumns[normalizedSortBy]; !ok {
		normalizedSortBy = ""
		normalizedSortOrder = ""
	} else if normalizedSortOrder != "asc" {
		normalizedSortOrder = "desc"
	}

	return ChannelSortOptions{
		SortBy:    normalizedSortBy,
		SortOrder: normalizedSortOrder,
		IDSort:    idSort,
	}
}

func (options ChannelSortOptions) Apply(query *gorm.DB) *gorm.DB {
	columnName, descending := options.effectiveSort()
	if columnName == "priority" {
		// Keep NULL priorities at their effective value of zero on all supported
		// databases; PostgreSQL otherwise sorts NULL last for ascending order.
		direction := "ASC"
		if descending {
			direction = "DESC"
		}
		query = query.Order("COALESCE(priority, 0) " + direction)
	} else {
		query = query.Order(clause.OrderByColumn{
			Column: clause.Column{Name: columnName},
			Desc:   descending,
		})
	}
	if columnName == "id" {
		return query
	}
	return query.Order(clause.OrderByColumn{
		Column: clause.Column{Name: "id"},
		Desc:   true,
	}).Order(clause.OrderByColumn{Column: clause.Column{Name: "id"}, Desc: true})
}

func (options ChannelSortOptions) effectiveSort() (string, bool) {
	if columnName, ok := channelSortColumns[options.SortBy]; ok {
		return columnName, options.SortOrder != "asc"
	}
	if options.IDSort {
		return "id", true
	}
	return "priority", true
}

func resolveChannelSortOptions(idSort bool, sortOptions []ChannelSortOptions) ChannelSortOptions {
	if len(sortOptions) == 0 {
		return NewChannelSortOptions("", "", idSort)
	}
	options := sortOptions[0]
	options.IDSort = options.IDSort || idSort
	return options
}

func NormalizeChannelGroupFilter(group string) string {
	group = strings.TrimSpace(group)
	if group == "" || strings.EqualFold(group, "all") || strings.EqualFold(group, "null") {
		return ""
	}
	return group
}

func channelGroupFilterCondition() string {
	if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
		return `CONCAT(',', ` + commonGroupCol + `, ',') LIKE ? ESCAPE '!'`
	}
	return `(',' || ` + commonGroupCol + ` || ',') LIKE ? ESCAPE '!'`
}

func channelGroupFilterPattern(group string) string {
	group = strings.NewReplacer(
		"!", "!!",
		"%", "!%",
		"_", "!_",
	).Replace(group)
	return "%," + group + ",%"
}

func ApplyChannelGroupFilter(query *gorm.DB, group string) *gorm.DB {
	group = NormalizeChannelGroupFilter(group)
	if group == "" {
		return query
	}
	return query.Where(channelGroupFilterCondition(), channelGroupFilterPattern(group))
}

// Value implements driver.Valuer interface
// 必须返回 string 而非 []byte:PG simple protocol 下 []byte 参数按 bytea
// 编码,写 json 列会触发 SQLSTATE 22P02。
func (c ChannelInfo) Value() (driver.Value, error) {
	b, err := common.Marshal(&c)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner interface
func (c *ChannelInfo) Scan(value any) error {
	return common.Unmarshal(jsonScanBytes(value), c)
}

func (channel *Channel) GetKeys() []string {
	if channel.Key == "" {
		return []string{}
	}
	if len(channel.Keys) > 0 {
		return channel.Keys
	}
	trimmed := strings.TrimSpace(channel.Key)
	// If the key starts with '[', try to parse it as a JSON array (e.g., for Vertex AI scenarios)
	if strings.HasPrefix(trimmed, "[") {
		var arr []json.RawMessage
		if err := common.Unmarshal([]byte(trimmed), &arr); err == nil {
			res := make([]string, len(arr))
			for i, v := range arr {
				res[i] = string(v)
			}
			return res
		}
	}
	// Otherwise, fall back to splitting by newline
	keys := strings.Split(strings.Trim(channel.Key, "\n"), "\n")
	return keys
}

func (channel *Channel) GetNextEnabledKey() (string, int, *hosttypes.NewAPIError) {
	return channel.GetNextEnabledKeyForModel("", "", time.Now())
}

// GetNextEnabledKeyForModel chooses only credentials that are enabled and not
// cooling down for this request's model/group.
func (channel *Channel) GetNextEnabledKeyForModel(group string, modelName string, now time.Time) (string, int, *hosttypes.NewAPIError) {
	// If not in multi-key mode, return the original key string directly.
	if !channel.ChannelInfo.IsMultiKey {
		if channel.IsCredentialQuotaCooling(group, modelName, channel.Key, now) {
			return "", 0, hosttypes.NewErrorWithStatusCode(
				errors.New("channel credential is cooling down after quota exhaustion"),
				hosttypes.ErrorCodeRateLimitExceeded, http.StatusTooManyRequests, hosttypes.ErrOptionWithSkipRetry(),
			)
		}
		return channel.Key, 0, nil
	}

	// Obtain all keys (split by \n)
	keys := channel.GetKeys()
	if len(keys) == 0 {
		// No keys available, return error, should disable the channel
		return "", 0, hosttypes.NewError(errors.New("no keys available"), hosttypes.ErrorCodeChannelNoAvailableKey)
	}

	lock := GetChannelPollingLock(channel.Id)
	lock.Lock()
	defer lock.Unlock()

	statusList := channel.ChannelInfo.MultiKeyStatusList
	// helper to get key status, default to enabled when missing
	getStatus := func(idx int) int {
		if statusList == nil {
			return common.ChannelStatusEnabled
		}
		if status, ok := statusList[idx]; ok {
			return status
		}
		return common.ChannelStatusEnabled
	}

	// Collect indexes of enabled keys
	enabledIdx := make([]int, 0, len(keys))
	statusEnabledKeyFound := false
	quotaCoolingKeyFound := false
	for i := range keys {
		if getStatus(i) != common.ChannelStatusEnabled {
			continue
		}
		statusEnabledKeyFound = true
		if channel.IsCredentialQuotaCooling(group, modelName, keys[i], now) {
			quotaCoolingKeyFound = true
			continue
		}
		enabledIdx = append(enabledIdx, i)
	}
	// If no specific status list or none enabled, return an explicit error so caller can
	// properly handle a channel with no available keys (e.g. mark channel disabled).
	// Returning the first key here caused requests to keep using an already-disabled key.
	if len(enabledIdx) == 0 {
		if statusEnabledKeyFound && quotaCoolingKeyFound {
			return "", 0, hosttypes.NewErrorWithStatusCode(
				errors.New("channel credential is cooling down after quota exhaustion"),
				hosttypes.ErrorCodeRateLimitExceeded,
				http.StatusTooManyRequests,
				hosttypes.ErrOptionWithSkipRetry(),
			)
		}
		return "", 0, hosttypes.NewError(errors.New("no enabled keys"), hosttypes.ErrorCodeChannelNoAvailableKey)
	}

	switch channel.ChannelInfo.MultiKeyMode {
	case constant.MultiKeyModeRandom:
		// Randomly pick one enabled key
		selectedIdx := enabledIdx[rand.Intn(len(enabledIdx))]
		return keys[selectedIdx], selectedIdx, nil
	case constant.MultiKeyModePolling:
		// Use channel-specific lock to ensure thread-safe polling

		channelInfo, err := CacheGetChannelInfo(channel.Id)
		if err != nil {
			return "", 0, hosttypes.NewError(err, hosttypes.ErrorCodeGetChannelFailed, hosttypes.ErrOptionWithSkipRetry())
		}
		defer func() {
			if common.DebugEnabled {
				logger.LogDebug(nil, "channel %d polling index: %d", channel.Id, channel.ChannelInfo.MultiKeyPollingIndex)
			}
			if !common.MemoryCacheEnabled {
				_ = channel.SaveChannelInfo()
			} else {
				// CacheUpdateChannel(channel)
			}
		}()
		// Start from the saved polling index and look for the next enabled key
		start := channelInfo.MultiKeyPollingIndex
		if start < 0 || start >= len(keys) {
			start = 0
		}
		for i := range keys {
			idx := (start + i) % len(keys)
			if getStatus(idx) == common.ChannelStatusEnabled && !channel.IsCredentialQuotaCooling(group, modelName, keys[idx], now) {
				// update polling index for next call (point to the next position)
				channel.ChannelInfo.MultiKeyPollingIndex = (idx + 1) % len(keys)
				return keys[idx], idx, nil
			}
		}
		// Fallback – should not happen, but return first enabled key
		return keys[enabledIdx[0]], enabledIdx[0], nil
	default:
		// Unknown mode, default to first enabled key (or original key string)
		return keys[enabledIdx[0]], enabledIdx[0], nil
	}
}

func (channel *Channel) SaveChannelInfo() error {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		lock := sqliteChannelKeyLock(channel.Id)
		lock.Lock()
		defer lock.Unlock()
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var stored Channel
		if err := lockForUpdate(tx).Select("id, channel_info").First(&stored, "id = ?", channel.Id).Error; err != nil {
			return err
		}
		// A request only owns the polling cursor. Status updates and channel
		// edits can change the other ChannelInfo fields after this request read
		// its channel, so persist the cursor into the current row instead of
		// writing the request's stale JSON snapshot over them.
		stored.ChannelInfo.MultiKeyPollingIndex = channel.ChannelInfo.MultiKeyPollingIndex
		return tx.Model(&Channel{}).Where("id = ?", channel.Id).Update("channel_info", stored.ChannelInfo).Error
	})
}

func (channel *Channel) GetModels() []string {
	if channel.Models == "" {
		return []string{}
	}
	return strings.Split(strings.Trim(channel.Models, ","), ",")
}

func (channel *Channel) GetGroups() []string {
	if channel.Group == "" {
		return []string{}
	}
	groups := strings.Split(strings.Trim(channel.Group, ","), ",")
	for i, group := range groups {
		groups[i] = strings.TrimSpace(group)
	}
	return groups
}

func (channel *Channel) normalizeGroupNames() []string {
	groups := normalizeOrderedPolicyValues(channel.GetGroups())
	channel.Group = strings.Join(groups, ",")
	return groups
}

func (channel *Channel) GetOtherInfo() map[string]any {
	otherInfo := make(map[string]any)
	if channel.OtherInfo != "" {
		err := common.Unmarshal([]byte(channel.OtherInfo), &otherInfo)
		if err != nil {
			common.SysLog(common.LogText("failed to unmarshal other info: channel_id=%d, tag=%s, name=%s, error=%v", channel.Id, channel.GetTag(), channel.Name, err))
		}
	}
	return otherInfo
}

func (channel *Channel) SetOtherInfo(otherInfo map[string]any) {
	otherInfoBytes, err := common.Marshal(otherInfo)
	if err != nil {
		common.SysLog(common.LogText("failed to marshal other info: channel_id=%d, tag=%s, name=%s, error=%v", channel.Id, channel.GetTag(), channel.Name, err))
		return
	}
	channel.OtherInfo = string(otherInfoBytes)
}

func (channel *Channel) GetTag() string {
	if channel.Tag == nil {
		return ""
	}
	return *channel.Tag
}

const disabledModelsOtherInfoKey = "disabled_models"

// GetDisabledModels returns the (group, model) pairs currently disabled on this
// channel. The list lives in other_info so ordinary channel edits (which only
// rewrite settings) cannot silently clear it.
func (channel *Channel) GetDisabledModels() []hostdto.DisabledModelEntry {
	raw, ok := channel.GetOtherInfo()[disabledModelsOtherInfoKey]
	if !ok || raw == nil {
		return nil
	}
	encoded, err := common.Marshal(raw)
	if err != nil {
		return nil
	}
	var entries []hostdto.DisabledModelEntry
	if err := common.Unmarshal(encoded, &entries); err != nil {
		common.SysLog(fmt.Sprintf("failed to parse disabled models: channel_id=%d, error=%v", channel.Id, err))
		return nil
	}
	return entries
}

func disabledModelKey(group, model string) string {
	return strings.TrimSpace(group) + "\n" + strings.TrimSpace(model)
}

// disabledModelKeySet parses the disabled list once so ability rebuilds do not
// re-parse other_info per model/group pair.
func (channel *Channel) disabledModelKeySet() map[string]struct{} {
	entries := channel.GetDisabledModels()
	if len(entries) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		set[disabledModelKey(entry.Group, entry.Model)] = struct{}{}
	}
	return set
}

func isDisabledModelInSet(set map[string]struct{}, group, model string) bool {
	if len(set) == 0 {
		return false
	}
	if _, disabled := set[disabledModelKey(group, model)]; disabled {
		return true
	}
	// An entry with an empty group disables the model for every group.
	_, disabledEverywhere := set[disabledModelKey("", model)]
	return disabledEverywhere
}

// SetChannelModelDisabled records or clears one disabled (group, model) on a
// channel and keeps the matching ability rows in sync. A nil group applies to
// every group serving that model.
func SetChannelModelDisabled(channelId int, entry hostdto.DisabledModelEntry, disabled bool) error {
	lock := GetChannelPollingLock(channelId)
	lock.Lock()
	defer lock.Unlock()

	key := disabledModelKey(entry.Group, entry.Model)
	var enabled bool
	_, err := UpdateChannelOtherInfo(channelId, func(_ *gorm.DB, channel *Channel) (map[string]any, error) {
		next := make([]hostdto.DisabledModelEntry, 0, len(channel.GetDisabledModels())+1)
		for _, existing := range channel.GetDisabledModels() {
			if disabledModelKey(existing.Group, existing.Model) != key {
				next = append(next, existing)
			}
		}
		if disabled {
			next = append(next, entry)
		}

		info := channel.GetOtherInfo()
		if len(next) == 0 {
			delete(info, disabledModelsOtherInfoKey)
		} else {
			info[disabledModelsOtherInfoKey] = next
		}
		channel.SetOtherInfo(info)
		enabled = !disabled && channel.Status == common.ChannelStatusEnabled
		return map[string]any{}, nil
	})
	if err != nil {
		return err
	}

	return UpdateAbilityEnabledForModel(channelId, entry.Model, entry.Group, enabled)
}

func (channel *Channel) SetTag(tag string) {
	channel.Tag = &tag
}

func (channel *Channel) GetAutoBan() bool {
	if channel.AutoBan == nil {
		return false
	}
	return *channel.AutoBan == 1
}

// UpdateChannelOtherInfo runs update against a locked channel row and writes
// the other_info it leaves with the columns update returns. The database row
// lock serializes these short updates across MySQL/PostgreSQL nodes; the
// process lock does the same on SQLite, which serves one node. The callback
// runs once, must stay local, and returns nil to write nothing. Only its
// returned columns and other_info are written, so a stale channel copy never
// puts back the key, counters or settings.
func UpdateChannelOtherInfo(channelID int, update func(tx *gorm.DB, channel *Channel) (map[string]any, error)) (written bool, err error) {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		lock := sqliteChannelKeyLock(channelID)
		lock.Lock()
		defer lock.Unlock()
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		var channel Channel
		if err := lockForUpdate(tx).First(&channel, "id = ?", channelID).Error; err != nil {
			return err
		}
		read, readStatus := channel.OtherInfo, channel.Status
		updates, err := update(tx, &channel)
		if err != nil || updates == nil {
			return err
		}
		updates["other_info"] = channel.OtherInfo
		query := tx.Model(&Channel{}).Where("id = ?", channelID)
		// Keep status transitions conditional even after taking a row lock; a
		// stale callback must not overwrite a manual disable.
		_, writesStatus := updates["status"]
		if writesStatus {
			query = query.Where("status = ?", readStatus)
		}
		if read == "" {
			query = query.Where("(other_info IS NULL OR other_info = ?)", "")
		} else {
			query = query.Where("other_info = ?", read)
		}
		result := query.Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			written = true
			return nil
		}
		// MySQL only counts changed rows. A matching row with identical values
		// is still a successful no-op; a changed status is a lost transition.
		if common.UsingMainDatabase(common.DatabaseTypeMySQL) && channel.OtherInfo == read && channel.Status == readStatus {
			var stored Channel
			if err := tx.Select("other_info", "status").First(&stored, "id = ?", channelID).Error; err != nil {
				return err
			}
			written = stored.OtherInfo == read && (!writesStatus || stored.Status == readStatus)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return written, nil
}

func GetAllChannels(startIdx int, num int, selectAll bool, idSort bool, sortOptions ...ChannelSortOptions) ([]*Channel, error) {
	var channels []*Channel
	var err error
	order := resolveChannelSortOptions(idSort, sortOptions)
	if selectAll {
		err = order.Apply(DB).Find(&channels).Error
	} else {
		err = order.Apply(DB).Limit(num).Offset(startIdx).Omit("key").Find(&channels).Error
	}
	if err != nil {
		return nil, err
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		return nil, err
	}
	return channels, nil
}

type channelTopLevelRow struct {
	AggregateId *int `gorm:"column:aggregate_id"`
	ChannelId   int  `gorm:"column:channel_id"`
}

type channelTopLevelKey struct {
	AggregateId int
	ChannelId   int
}

// GetPaginatedTopLevelChannels paginates presentation rows before loading
// their children. A standalone channel is one row, while all matching
// channels with the same aggregate_id form one expandable row.
func GetPaginatedTopLevelChannels(query *gorm.DB, startIdx int, num int, sortOptions ChannelSortOptions) ([]*Channel, int64, error) {
	if query == nil {
		return nil, 0, errors.New("channel query is required")
	}
	if startIdx < 0 {
		startIdx = 0
	}

	var standaloneCount int64
	if err := query.Session(&gorm.Session{}).
		Where("aggregate_id IS NULL").
		Count(&standaloneCount).Error; err != nil {
		return nil, 0, err
	}
	var aggregateCount int64
	if err := query.Session(&gorm.Session{}).
		Where("aggregate_id IS NOT NULL").
		Distinct("aggregate_id").
		Count(&aggregateCount).Error; err != nil {
		return nil, 0, err
	}
	total := standaloneCount + aggregateCount
	if num <= 0 || int64(startIdx) >= total {
		return []*Channel{}, total, nil
	}

	sortColumn, descending := sortOptions.effectiveSort()
	sortExpression := sortColumn
	if sortColumn == "priority" {
		sortExpression = "COALESCE(priority, 0)"
	}
	aggregateFunction := "MIN"
	if descending {
		aggregateFunction = "MAX"
	}
	standaloneIdExpression := "CASE WHEN aggregate_id IS NULL THEN id ELSE 0 END"
	selectExpression := fmt.Sprintf(
		"aggregate_id, %s AS channel_id, %s(%s) AS sort_value, MAX(id) AS tie_id",
		standaloneIdExpression,
		aggregateFunction,
		sortExpression,
	)
	topRows := make([]channelTopLevelRow, 0, num)
	topQuery := query.Session(&gorm.Session{}).
		Select(selectExpression).
		Group("aggregate_id").
		Group(standaloneIdExpression).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "sort_value"}, Desc: descending}).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "tie_id"}, Desc: true}).
		Limit(num).
		Offset(startIdx)
	if err := topQuery.Scan(&topRows).Error; err != nil {
		return nil, 0, err
	}
	if len(topRows) == 0 {
		return []*Channel{}, total, nil
	}

	aggregateIds := make([]int, 0, len(topRows))
	channelIds := make([]int, 0, len(topRows))
	for _, row := range topRows {
		if row.AggregateId != nil {
			aggregateIds = append(aggregateIds, *row.AggregateId)
		} else {
			channelIds = append(channelIds, row.ChannelId)
		}
	}
	selectedQuery := query.Session(&gorm.Session{})
	switch {
	case len(aggregateIds) > 0 && len(channelIds) > 0:
		selectedQuery = selectedQuery.Where(
			"aggregate_id IN ? OR (aggregate_id IS NULL AND id IN ?)",
			aggregateIds,
			channelIds,
		)
	case len(aggregateIds) > 0:
		selectedQuery = selectedQuery.Where("aggregate_id IN ?", aggregateIds)
	default:
		selectedQuery = selectedQuery.Where("aggregate_id IS NULL AND id IN ?", channelIds)
	}

	selected := make([]*Channel, 0)
	if err := sortOptions.Apply(selectedQuery).Omit("key").Find(&selected).Error; err != nil {
		return nil, 0, err
	}
	buckets := make(map[channelTopLevelKey][]*Channel, len(topRows))
	for _, channel := range selected {
		key := channelTopLevelKey{ChannelId: channel.Id}
		if channel.AggregateId != nil {
			key = channelTopLevelKey{AggregateId: *channel.AggregateId}
		}
		buckets[key] = append(buckets[key], channel)
	}
	channels := make([]*Channel, 0, len(selected))
	for _, row := range topRows {
		key := channelTopLevelKey{ChannelId: row.ChannelId}
		if row.AggregateId != nil {
			key = channelTopLevelKey{AggregateId: *row.AggregateId}
		}
		channels = append(channels, buckets[key]...)
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		return nil, 0, err
	}
	return channels, total, nil
}

func GetChannelsByTag(tag string, idSort bool, selectAll bool, sortOptions ...ChannelSortOptions) ([]*Channel, error) {
	var channels []*Channel
	order := resolveChannelSortOptions(idSort, sortOptions)
	query := order.Apply(DB.Where("tag = ?", tag))
	if !selectAll {
		query = query.Omit("key")
	}
	if err := query.Find(&channels).Error; err != nil {
		return nil, err
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		return nil, err
	}
	return channels, nil
}

func BuildChannelSearchQuery(keyword string, group string, model string) *gorm.DB {
	modelsCol := "`models`"

	// 如果是 PostgreSQL，使用双引号
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		modelsCol = `"models"`
	}

	baseURLCol := "`base_url`"
	// 如果是 PostgreSQL，使用双引号
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		baseURLCol = `"base_url"`
	}

	baseQuery := DB.Model(&Channel{}).Omit("key")

	trimmedKeyword := strings.TrimSpace(keyword)
	likeKeyword := "%" + keyword + "%"
	whereClause := "(id = ? OR name LIKE ? OR " + commonKeyCol + " = ? OR " + baseURLCol + " LIKE ?"
	args := []any{common.String2Int(keyword), likeKeyword, keyword, likeKeyword}
	if trimmedKeyword != "" && DB.Migrator().HasTable(&ChannelAggregate{}) {
		whereClause += " OR EXISTS (SELECT 1 FROM channel_aggregates WHERE channel_aggregates.id = channels.aggregate_id AND (channel_aggregates.name LIKE ? OR channel_aggregates." + baseURLCol + " LIKE ? OR channel_aggregates.remark LIKE ?))"
		args = append(args, likeKeyword, likeKeyword, likeKeyword)
	}
	whereClause += ") AND " + modelsCol + " LIKE ?"
	args = append(args, "%"+model+"%")
	return ApplyChannelGroupFilter(baseQuery.Where(whereClause, args...), group)
}

func SearchChannels(keyword string, group string, model string, idSort bool, sortOptions ...ChannelSortOptions) ([]*Channel, error) {
	var channels []*Channel
	order := resolveChannelSortOptions(idSort, sortOptions)

	// 执行查询
	err := order.Apply(BuildChannelSearchQuery(keyword, group, model)).Find(&channels).Error
	if err != nil {
		return nil, err
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		return nil, err
	}
	return channels, nil
}

// GetChannelById loads a channel directly from the database, bypassing the
// in-memory channel cache.
//
// WARNING: do NOT call this on request hot paths (middleware, distribution,
// relay submit/retry, polling). Every call is a synchronous DB query and will
// not see cache-only state. Use CacheGetChannel instead: it serves from the
// in-memory cache and falls back to this function automatically when
// MemoryCacheEnabled is false. Direct use is appropriate only where fresh DB
// state is required, e.g. admin CRUD, channel testing, or cache (re)building.
func GetChannelById(id int, selectAll bool) (*Channel, error) {
	channel := &Channel{Id: id}
	var err error = nil
	if selectAll {
		err = DB.First(channel, "id = ?", id).Error
	} else {
		err = DB.Omit("key").First(channel, "id = ?", id).Error
	}
	if err != nil {
		return nil, err
	}
	if err := HydrateChannelAggregateSnapshots([]*Channel{channel}); err != nil {
		return nil, err
	}
	return channel, nil
}

func BatchInsertChannels(channels []Channel) error {
	if len(channels) == 0 {
		return nil
	}
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
			panic(r)
		}
	}()
	groupNames := make([]string, 0)
	for index := range channels {
		groupNames = append(groupNames, channels[index].normalizeGroupNames()...)
	}
	if err := lockGroupNamesWithTx(tx, groupNames); err != nil {
		tx.Rollback()
		return err
	}

	aggregateIds := make(map[int]struct{})
	for index := range channels {
		channel := &channels[index]
		if channel.AggregateId == nil {
			if channel.InheritAggregateBaseURL ||
				channel.InheritAggregateProxy ||
				channel.InheritAggregateClientPolicy ||
				channel.InheritAggregateHeaderOverride {
				tx.Rollback()
				return errors.New("cannot inherit aggregate settings without an aggregate")
			}
			continue
		}
		if *channel.AggregateId <= 0 {
			tx.Rollback()
			return errors.New("invalid channel aggregate id")
		}
		aggregateIds[*channel.AggregateId] = struct{}{}
	}
	orderedAggregateIds := make([]int, 0, len(aggregateIds))
	for aggregateId := range aggregateIds {
		orderedAggregateIds = append(orderedAggregateIds, aggregateId)
	}
	sort.Ints(orderedAggregateIds)
	for _, aggregateId := range orderedAggregateIds {
		var aggregate ChannelAggregate
		if err := lockForUpdate(tx).Select("id").First(&aggregate, "id = ?", aggregateId).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	// Keep each chunk backed by channels so generated IDs reach the caller.
	for chunk := range slices.Chunk(channels, 50) {
		if err := tx.Create(&chunk).Error; err != nil {
			tx.Rollback()
			return err
		}
		for _, channel_ := range chunk {
			if err := channel_.AddAbilities(tx); err != nil {
				tx.Rollback()
				return err
			}
		}
	}
	if err := tx.Commit().Error; err != nil {
		return err
	}
	InitChannelCache()
	if len(aggregateIds) > 0 {
		InvalidateAllUserModelRouteCache()
	}
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

func BatchDeleteChannels(ids []int) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	_, deletedCount, err := deleteChannels(false, func(tx *gorm.DB) ([]int, error) {
		channelIds := make([]int, 0, len(ids))
		for _, chunk := range lo.Chunk(ids, 200) {
			var existingIds []int
			query := lockForUpdate(tx.Model(&Channel{})).
				Where("id IN ?", chunk).
				Order("id ASC")
			if err := query.Pluck("id", &existingIds).Error; err != nil {
				return nil, err
			}
			channelIds = append(channelIds, existingIds...)
		}
		return channelIds, nil
	})
	return deletedCount, err
}

// BatchDeleteChannelsWithSnapshots returns the locked channel rows that were
// deleted so callers can clean up credentials from the exact values removed.
func BatchDeleteChannelsWithSnapshots(ids []int) ([]*Channel, int64, error) {
	if len(ids) == 0 {
		return nil, 0, nil
	}

	return deleteChannels(true, func(tx *gorm.DB) ([]int, error) {
		channelIds := make([]int, 0, len(ids))
		for _, chunk := range lo.Chunk(ids, 200) {
			var existingIds []int
			query := lockForUpdate(tx.Model(&Channel{})).
				Where("id IN ?", chunk).
				Order("id ASC")
			if err := query.Pluck("id", &existingIds).Error; err != nil {
				return nil, err
			}
			channelIds = append(channelIds, existingIds...)
		}
		return channelIds, nil
	})
}

// deleteChannels keeps channel rows and all channel-owned routing data in one
// transaction. The route-table checks happen before the transaction because a
// missing-table query aborts PostgreSQL transactions even when the error is
// otherwise safe to ignore during rolling upgrades and narrow model tests.
func deleteChannels(captureSnapshots bool, loadChannelIds func(tx *gorm.DB) ([]int, error)) ([]*Channel, int64, error) {
	hasRouteChannels := DB.Migrator().HasTable(&UserModelRouteChannel{})
	hasRoutes := hasRouteChannels && DB.Migrator().HasTable(&UserModelRoute{})
	var deletedCount int64
	var deletedChannels []*Channel

	err := DB.Transaction(func(tx *gorm.DB) error {
		channelIds, err := loadChannelIds(tx)
		if err != nil {
			return err
		}
		if len(channelIds) == 0 {
			return nil
		}

		sort.Ints(channelIds)
		channelIds = lo.Uniq(channelIds)
		for _, chunk := range lo.Chunk(channelIds, 200) {
			if captureSnapshots {
				var channels []*Channel
				if err := tx.Where("id IN ?", chunk).Order("id ASC").Find(&channels).Error; err != nil {
					return err
				}
				deletedChannels = append(deletedChannels, channels...)
			}
			if err := tx.Where("channel_id IN ?", chunk).Delete(&Ability{}).Error; err != nil {
				return err
			}
		}

		if hasRouteChannels {
			affectedRouteIds := make([]int, 0)
			for _, chunk := range lo.Chunk(channelIds, 200) {
				var routeIds []int
				if err := tx.Model(&UserModelRouteChannel{}).
					Where("channel_id IN ?", chunk).
					Distinct().
					Pluck("route_id", &routeIds).Error; err != nil {
					return err
				}
				affectedRouteIds = append(affectedRouteIds, routeIds...)
				if err := tx.Where("channel_id IN ?", chunk).Delete(&UserModelRouteChannel{}).Error; err != nil {
					return err
				}
			}

			if hasRoutes && len(affectedRouteIds) > 0 {
				sort.Ints(affectedRouteIds)
				affectedRouteIds = lo.Uniq(affectedRouteIds)
				for _, routeChunk := range lo.Chunk(affectedRouteIds, 200) {
					var routesWithChannels []int
					if err := tx.Model(&UserModelRouteChannel{}).
						Where("route_id IN ?", routeChunk).
						Distinct().
						Pluck("route_id", &routesWithChannels).Error; err != nil {
						return err
					}
					remaining := make(map[int]struct{}, len(routesWithChannels))
					for _, routeId := range routesWithChannels {
						remaining[routeId] = struct{}{}
					}
					emptyRouteIds := make([]int, 0, len(routeChunk))
					for _, routeId := range routeChunk {
						if _, ok := remaining[routeId]; !ok {
							emptyRouteIds = append(emptyRouteIds, routeId)
						}
					}
					if len(emptyRouteIds) > 0 {
						if err := tx.Model(&UserModelRoute{}).
							Where("id IN ?", emptyRouteIds).
							Updates(map[string]interface{}{
								"enabled":    false,
								"updated_at": common.GetTimestamp(),
							}).Error; err != nil {
							return err
						}
					}
				}
			}
		}

		for _, chunk := range lo.Chunk(channelIds, 200) {
			result := tx.Where("id IN ?", chunk).Delete(&Channel{})
			if result.Error != nil {
				return result.Error
			}
			deletedCount += result.RowsAffected
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	if deletedCount > 0 {
		InvalidatePricingCache()
		InvalidateAllUserModelRouteCache()
	}
	BumpSyncTopic(SyncTopicChannels)
	return deletedChannels, deletedCount, nil
}

func (channel *Channel) GetPriority() int64 {
	if channel.Priority == nil {
		return 0
	}
	return *channel.Priority
}

func (channel *Channel) GetWeight() uint {
	if channel.Weight == nil {
		return 0
	}
	return *channel.Weight
}

func (channel *Channel) GetBaseURL() string {
	if channel.AggregateId != nil && channel.InheritAggregateBaseURL {
		if aggregateBaseURL := strings.TrimSpace(channel.AggregateBaseURL); aggregateBaseURL != "" {
			return aggregateBaseURL
		}
	}
	if channel.BaseURL == nil {
		return ""
	}
	url := *channel.BaseURL
	if url == "" {
		url = constant.GetChannelBaseURL(channel.Type)
	}
	return url
}

func (channel *Channel) GetModelMapping() string {
	if channel.ModelMapping == nil {
		return ""
	}
	return *channel.ModelMapping
}

// MatchAdvancedCustomRoute uses the model before channel mapping at every selection
// boundary. CountTokens may use the generation route for local counting only, and
// the playground chat path reuses the chat-completions routes.
func (channel *Channel) MatchAdvancedCustomRoute(requestPath, modelName string, config *hostdto.AdvancedCustomConfig) (hostdto.AdvancedCustomRoute, bool) {
	if channel == nil || config == nil {
		return hostdto.AdvancedCustomRoute{}, false
	}
	if requestPath == "/v1/responses/compact" {
		modelName = strings.TrimSuffix(modelName, ratio_setting.CompactModelSuffix)
	}
	if requestPath == "/pg/chat/completions" {
		requestPath = "/v1/chat/completions"
	}
	if _, err := modelmapping.Resolve(channel.GetModelMapping(), modelName); err != nil {
		return hostdto.AdvancedCustomRoute{}, false
	}
	if route, ok := config.MatchPathForModel(requestPath, modelName); ok {
		return route, true
	}
	if requestPath == "/v1/messages/count_tokens" {
		return config.MatchPathForModel("/v1/messages", modelName)
	}
	if requestPath == "/v1/responses/compact" {
		return config.MatchPathForModel("/v1/responses", modelName)
	}
	return hostdto.AdvancedCustomRoute{}, false
}

func (channel *Channel) GetStatusCodeMapping() string {
	if channel.StatusCodeMapping == nil {
		return ""
	}
	return *channel.StatusCodeMapping
}

func (channel *Channel) Insert() error {
	groups := channel.normalizeGroupNames()
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockGroupNamesWithTx(tx, groups); err != nil {
			return err
		}
		if err := validateChannelAggregateLinkWithTx(tx, channel, true); err != nil {
			return err
		}
		if err := tx.Create(channel).Error; err != nil {
			return err
		}
		return channel.AddAbilities(tx)
	})
	if err != nil {
		return err
	}
	if channel.AggregateId != nil {
		InvalidateAllUserModelRouteCache()
	}
	InvalidatePricingCache()
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

func (channel *Channel) prepareMultiKeyState() {
	// If this is a multi-key channel, recalculate MultiKeySize based on the current key list to avoid inconsistency after editing keys
	// Update writes an edited channel, all but its key: a key changes only through
	// UpdateChannelLocked, so an edit never writes back a key a refresh replaced
	// after the edit read it.
	var keyStr string
	if existing, err := GetChannelById(channel.Id, true); err == nil {
		keyStr = existing.Key
	}
	channel.prepareMultiKeyStateFromKey(keyStr)
}

func (channel *Channel) prepareMultiKeyStateFromKey(keyStr string) {
	if !channel.ChannelInfo.IsMultiKey {
		return
	}
	keys := []string{}
	if keyStr != "" {
		trimmed := strings.TrimSpace(keyStr)
		if strings.HasPrefix(trimmed, "[") {
			var arr []json.RawMessage
			if err := common.Unmarshal([]byte(trimmed), &arr); err == nil {
				keys = make([]string, len(arr))
				for i, value := range arr {
					keys[i] = string(value)
				}
			}
		}
		if len(keys) == 0 {
			keys = strings.Split(strings.Trim(keyStr, "\n"), "\n")
		}
	}
	channel.ChannelInfo.MultiKeySize = len(keys)
	if channel.ChannelInfo.MultiKeyStatusList != nil {
		for index := range channel.ChannelInfo.MultiKeyStatusList {
			if index >= channel.ChannelInfo.MultiKeySize {
				delete(channel.ChannelInfo.MultiKeyStatusList, index)
			}
		}
	}
}

func (channel *Channel) update(includeAggregateLink bool) error {
	return channel.updateWithNullableLimits(includeAggregateLink, false, false, nil)
}

func (channel *Channel) updateWithNullableLimits(includeAggregateLink bool, setRpmLimit bool, setConcurrencyLimit bool, keyMutation func(stored *Channel) error) error {
	if keyMutation == nil {
		channel.prepareMultiKeyState()
	}
	if keyMutation != nil && common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		lock := sqliteChannelKeyLock(channel.Id)
		lock.Lock()
		defer lock.Unlock()
	}
	groups := channel.normalizeGroupNames()
	aggregateId := channel.AggregateId
	inheritAggregateBaseURL := channel.InheritAggregateBaseURL
	inheritAggregateProxy := channel.InheritAggregateProxy
	inheritAggregateClientPolicy := channel.InheritAggregateClientPolicy
	inheritAggregateHeaderOverride := channel.InheritAggregateHeaderOverride

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockGroupNamesWithTx(tx, groups); err != nil {
			return err
		}
		if includeAggregateLink {
			// Keep the same aggregate -> channel lock order as aggregate deletion.
			if err := validateChannelAggregateLinkWithTx(tx, channel, true); err != nil {
				return err
			}
		}
		var stored Channel
		if keyMutation != nil {
			if err := lockForUpdate(tx).First(&stored, "id = ?", channel.Id).Error; err != nil {
				return err
			}
			previousKey, previousOtherInfo := stored.Key, stored.OtherInfo
			if err := keyMutation(&stored); err != nil {
				return err
			}
			channel.Key = stored.Key
			if stored.Key != previousKey {
				stored.clearPluginKeyBalanceDetails()
				channel.OtherInfo = stored.OtherInfo
			}
			channel.prepareMultiKeyStateFromKey(stored.Key)
			if stored.Key != previousKey {
				updates := map[string]any{"key": stored.Key}
				if stored.OtherInfo != previousOtherInfo {
					updates["other_info"] = stored.OtherInfo
				}
				if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).Updates(updates).Error; err != nil {
					return err
				}
			}
		} else if includeAggregateLink {
			var existing Channel
			if err := lockForUpdate(tx).Select("id").First(&existing, "id = ?", channel.Id).Error; err != nil {
				return err
			}
		}

		// A generic update must not restore an aggregate relation from a stale
		// channel snapshot. Full edits opt in through UpdateWithAggregateLink.
		if err := tx.Model(channel).
			Omit(
				"key",
				"aggregate_id",
				"inherit_aggregate_base_url",
				"inherit_aggregate_proxy",
				"inherit_aggregate_client_policy",
				"inherit_aggregate_header_override",
			).
			Updates(channel).Error; err != nil {
			return err
		}
		if includeAggregateLink {
			if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).Updates(map[string]any{
				"aggregate_id":                      aggregateId,
				"inherit_aggregate_base_url":        inheritAggregateBaseURL,
				"inherit_aggregate_proxy":           inheritAggregateProxy,
				"inherit_aggregate_client_policy":   inheritAggregateClientPolicy,
				"inherit_aggregate_header_override": inheritAggregateHeaderOverride,
			}).Error; err != nil {
				return err
			}
			nullableLimits := map[string]any{}
			if setRpmLimit {
				nullableLimits["rpm_limit"] = channel.RpmLimit
			}
			if setConcurrencyLimit {
				nullableLimits["concurrency_limit"] = channel.ConcurrencyLimit
			}
			if len(nullableLimits) > 0 {
				if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).Updates(nullableLimits).Error; err != nil {
					return err
				}
			}
		}

		// Reload zero-value fields such as status before rebuilding abilities.
		if err := tx.First(channel, "id = ?", channel.Id).Error; err != nil {
			return err
		}
		return channel.UpdateAbilities(tx)
	})
	if err != nil {
		return err
	}
	if includeAggregateLink {
		InvalidateAllUserModelRouteCache()
	}
	InvalidatePricingCache()
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

func (channel *Channel) Update() error {
	return channel.update(false)
}

// UpdateWithAggregateLink atomically persists a complete channel edit,
// including its aggregate relation and derived abilities.
func (channel *Channel) UpdateWithAggregateLink() error {
	return channel.update(true)
}

// UpdateWithAggregateLinkAndNullableLimits persists a complete channel edit
// while preserving the distinction between an omitted nullable limit and an
// explicitly cleared one.
func (channel *Channel) UpdateWithAggregateLinkAndNullableLimits(setRpmLimit bool, setConcurrencyLimit bool) error {
	return channel.updateWithNullableLimits(true, setRpmLimit, setConcurrencyLimit, nil)
}

// UpdateWithAggregateLinkAndNullableLimitsAndKeyMutation persists a complete
// channel edit and a key mutation in one transaction. The callback sees the
// locked row so a concurrent credential refresh cannot make the edit restore
// an old key, and a failed edit cannot commit the key alone.
func (channel *Channel) UpdateWithAggregateLinkAndNullableLimitsAndKeyMutation(
	setRpmLimit bool,
	setConcurrencyLimit bool,
	keyMutation func(stored *Channel) error,
) error {
	return channel.updateWithNullableLimits(true, setRpmLimit, setConcurrencyLimit, keyMutation)
}

func (channel *Channel) UpdateResponseTime(responseTime int64) {
	err := DB.Model(channel).Select("response_time", "test_time").Updates(Channel{
		TestTime:     common.GetTimestamp(),
		ResponseTime: int(responseTime),
	}).Error
	if err != nil {
		common.SysLog(common.LogText("failed to update response time: channel_id=%d, error=%v", channel.Id, err))
	}
}

func (channel *Channel) UpdateBalance(balance float64) {
	err := DB.Model(channel).Select("balance_updated_time", "balance").Updates(Channel{
		BalanceUpdatedTime: common.GetTimestamp(),
		Balance:            balance,
	}).Error
	if err != nil {
		common.SysLog(common.LogText("failed to update balance: channel_id=%d, error=%v", channel.Id, err))
	}
}

func (channel *Channel) Delete() error {
	_, err := BatchDeleteChannels([]int{channel.Id})
	return err
}

var channelStatusLock sync.Mutex

// channelPollingLocks stores locks for each channel.id to ensure thread-safe polling
var channelPollingLocks sync.Map

// GetChannelPollingLock returns or creates a mutex for the given channel ID
func GetChannelPollingLock(channelId int) *sync.Mutex {
	if lock, exists := channelPollingLocks.Load(channelId); exists {
		return lock.(*sync.Mutex)
	}
	// Create new lock for this channel
	newLock := &sync.Mutex{}
	actual, _ := channelPollingLocks.LoadOrStore(channelId, newLock)
	return actual.(*sync.Mutex)
}

// CleanupChannelPollingLocks removes locks for channels that no longer exist
// This is optional and can be called periodically to prevent memory leaks
func CleanupChannelPollingLocks() {
	var activeChannelIds []int
	DB.Model(&Channel{}).Pluck("id", &activeChannelIds)

	activeChannelSet := make(map[int]bool)
	for _, id := range activeChannelIds {
		activeChannelSet[id] = true
	}

	channelPollingLocks.Range(func(key, value any) bool {
		channelId := key.(int)
		if !activeChannelSet[channelId] {
			channelPollingLocks.Delete(channelId)
		}
		return true
	})
}

// sqlitePluginRefreshLocks serialize the credential refreshes of a channel on
// SQLite, which serves one node: channel id -> chan struct{} of capacity one.
var sqlitePluginRefreshLocks sync.Map

// pluginRefreshLockSpace is the first key of the PostgreSQL advisory locks of
// credential refreshes; the channel id is the second.
const pluginRefreshLockSpace = 0x6e617069

// WithPluginCredentialRefreshLock runs refresh while no other node or
// goroutine refreshes a credential of the channel, so a refresh token goes out
// once even when several nodes need a fresh credential at the same time. MySQL
// holds a named lock and PostgreSQL a transaction advisory lock, each on a
// connection of its own, and SQLite, which serves one node, a process lock.
// None of them locks the channel row: no writer of the channel waits for the
// network call refresh makes. ctx bounds the wait for the lock only.
func WithPluginCredentialRefreshLock(ctx context.Context, channelID int, refresh func() error) error {
	switch {
	case common.UsingMainDatabase(common.DatabaseTypeMySQL):
		name := fmt.Sprintf("new-api:plugin-refresh:%d", channelID)
		wait := 0
		if deadline, ok := ctx.Deadline(); ok {
			wait = max(int(time.Until(deadline)/time.Second), 0)
		}
		db := DB.WithContext(ctx)
		var refreshErr error
		err := db.Connection(func(conn *gorm.DB) error {
			var acquired sql.NullInt64
			if err := conn.Raw("SELECT GET_LOCK(?, ?)", name, wait).Row().Scan(&acquired); err != nil {
				return err
			}
			if acquired.Int64 != 1 {
				refreshErr = ErrPluginRefreshLockTimeout
				return nil
			}
			// The lock belongs to this connection until released, whatever
			// happened to ctx meanwhile.
			defer conn.WithContext(context.Background()).Exec("DO RELEASE_LOCK(?)", name)
			refreshErr = refresh()
			return nil
		})
		if err != nil {
			return reportDirectDatabaseError(db, err)
		}
		return refreshErr
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		// The commit releases the lock; it must not fail because ctx ended
		// while refresh ran.
		return DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.WithContext(ctx).Exec("SELECT pg_advisory_xact_lock(?, ?)", pluginRefreshLockSpace, channelID).Error; err != nil {
				return err
			}
			return refresh()
		})
	default:
		value, _ := sqlitePluginRefreshLocks.LoadOrStore(channelID, make(chan struct{}, 1))
		lock := value.(chan struct{})
		select {
		case lock <- struct{}{}:
		case <-ctx.Done():
			return ErrPluginRefreshLockTimeout
		}
		defer func() { <-lock }()
		return refresh()
	}
}

// ErrPluginRefreshLockTimeout reports a credential refresh that waited for
// another refresh of the channel longer than it may.
var ErrPluginRefreshLockTimeout = errors.New("timed out waiting for another credential refresh of the channel")

func handlerMultiKeyUpdate(channel *Channel, usingKey string, status int, reason string) {
	keys := channel.GetKeys()
	if len(keys) == 0 {
		channel.Status = status
		return
	}
	keyIndex := -1
	for i, key := range keys {
		if key == usingKey {
			keyIndex = i
			break
		}
	}
	if keyIndex < 0 {
		if usingKey != "" {
			common.SysLog(common.LogText("failed to update multi-key status: channel_id=%d, using key not found", channel.Id))
			return
		}
		channel.Status = status
		info := channel.GetOtherInfo()
		info["status_reason"] = reason
		info["status_time"] = common.GetTimestamp()
		channel.SetOtherInfo(info)
		return
	}
	applyMultiKeyStatusAtIndex(channel, keys, keyIndex, status, reason)
}

func applyMultiKeyStatusAtIndex(channel *Channel, keys []string, keyIndex, status int, reason string) {
	if channel.ChannelInfo.MultiKeyStatusList == nil {
		channel.ChannelInfo.MultiKeyStatusList = make(map[int]int)
	}
	if status == common.ChannelStatusEnabled {
		delete(channel.ChannelInfo.MultiKeyStatusList, keyIndex)
	} else {
		channel.ChannelInfo.MultiKeyStatusList[keyIndex] = status
		if channel.ChannelInfo.MultiKeyDisabledReason == nil {
			channel.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
		}
		if channel.ChannelInfo.MultiKeyDisabledTime == nil {
			channel.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
		}
		channel.ChannelInfo.MultiKeyDisabledReason[keyIndex] = reason
		channel.ChannelInfo.MultiKeyDisabledTime[keyIndex] = common.GetTimestamp()
	}
	if !hasEnabledMultiKey(keys, channel.ChannelInfo.MultiKeyStatusList) {
		channel.Status = common.ChannelStatusAutoDisabled
		info := channel.GetOtherInfo()
		info["status_reason"] = ChannelStatusReasonAllKeysDisabled
		info["status_time"] = common.GetTimestamp()
		channel.SetOtherInfo(info)
	} else if status == common.ChannelStatusEnabled {
		channel.Status = common.ChannelStatusEnabled
	}
}

func hasEnabledMultiKey(keys []string, statusList map[int]int) bool {
	for i := range keys {
		if statusList == nil {
			return true
		}
		status, ok := statusList[i]
		if !ok || status == common.ChannelStatusEnabled {
			return true
		}
	}
	return false
}

func UpdateChannelStatus(channelId int, usingKey string, status int, reason string) bool {
	return updateChannelStatus(channelId, usingKey, status, reason, false)
}

// A manual disable may have arrived while the probe was in flight.
func RecoverAutoDisabledChannel(channelId int, usingKey string) bool {
	return updateChannelStatus(channelId, usingKey, common.ChannelStatusEnabled, "", true)
}

func updateChannelStatus(channelId int, usingKey string, status int, reason string, recovery bool) (changed bool) {
	// A status set by hand names no key and is never an automatic disable; it
	// reaches every node within seconds. An automatic change, a disable after a
	// failure or the re-enable after a test of the key it used, is left to the
	// periodic channel sync: the keys of busy channels change status often, and
	// each bump reloads the whole channel cache on every node.
	bump := usingKey == "" && status != common.ChannelStatusAutoDisabled
	// Runs after the ability update deferred below.
	defer func() {
		if changed && bump {
			BumpSyncTopic(SyncTopicChannels)
		}
	}()
	if common.MemoryCacheEnabled {
		channelStatusLock.Lock()
		defer channelStatusLock.Unlock()
	}

	// ChannelInfo stores both multi-key status and the polling cursor. Hold the
	// same per-channel lock from the first read through persistence so neither
	// writer can save a stale JSON snapshot over the other.
	pollingLock := GetChannelPollingLock(channelId)
	pollingLock.Lock()
	defer pollingLock.Unlock()

	if common.MemoryCacheEnabled && !recovery {
		channelCache, _ := CacheGetChannel(channelId)
		if channelCache == nil {
			return false
		}
		// A request failure must not replace an admin's manual disable;
		// otherwise automatic recovery could re-enable the channel later.
		if status == common.ChannelStatusAutoDisabled && channelCache.Status == common.ChannelStatusManuallyDisabled {
			return false
		}
		if channelCache.ChannelInfo.IsMultiKey {
			beforeStatus := channelCache.Status
			// 如果是多Key模式，更新缓存中的状态
			handlerMultiKeyUpdate(channelCache, usingKey, status, reason)
			if beforeStatus != channelCache.Status {
				CacheUpdateChannelStatus(channelId, channelCache.Status)
			}
			//CacheUpdateChannel(channelCache)
			//return true
		} else {
			// 如果缓存渠道存在，且状态已是目标状态，直接返回
			if channelCache.Status == status {
				return false
			}
			CacheUpdateChannelStatus(channelId, status)
		}
	}

	shouldUpdateAbilities := false
	defer func() {
		if shouldUpdateAbilities {
			err := UpdateAbilityStatus(channelId, status == common.ChannelStatusEnabled)
			if err != nil {
				common.SysLog(common.LogText("failed to update ability status: channel_id=%d, error=%v", channelId, err))
			}
		}
	}()
	// The status, the key statuses and the status reason are written from the
	// stored row, keeping what another writer stores in other_info meanwhile.
	written, err := UpdateChannelOtherInfo(channelId, func(_ *gorm.DB, channel *Channel) (map[string]any, error) {
		shouldUpdateAbilities = false
		// Check the stored row too, since this node's cache may be stale.
		if recovery && channel.Status != common.ChannelStatusAutoDisabled {
			return nil, nil
		}
		if status == common.ChannelStatusAutoDisabled && channel.Status == common.ChannelStatusManuallyDisabled {
			return nil, nil
		}
		// The master runs a plugin's scheduled hook when a key is disabled
		// automatically, so another node's disable reaches it within seconds.
		if status == common.ChannelStatusAutoDisabled && !common.IsMasterNode && channelPluginHasHook(channel, "scheduled") {
			bump = true
		}
		// A manual channel operation must replace the exhaustion reason even
		// when the status value is already manually disabled.
		overridesKeyExhaustion := channel.ChannelInfo.IsMultiKey && usingKey == "" &&
			status == common.ChannelStatusManuallyDisabled && reason != ChannelStatusReasonAllKeysDisabled &&
			channel.GetOtherInfo()["status_reason"] == ChannelStatusReasonAllKeysDisabled
		if channel.Status == status && !overridesKeyExhaustion {
			return nil, nil
		}

		if channel.ChannelInfo.IsMultiKey {
			beforeStatus := channel.Status
			handlerMultiKeyUpdate(channel, usingKey, status, reason)
			if recovery && channel.Status != common.ChannelStatusEnabled {
				return nil, nil
			}
			shouldUpdateAbilities = beforeStatus != channel.Status
		} else {
			info := channel.GetOtherInfo()
			info["status_reason"] = reason
			info["status_time"] = common.GetTimestamp()
			channel.SetOtherInfo(info)
			channel.Status = status
			shouldUpdateAbilities = true
		}
		updates := map[string]any{"status": channel.Status}
		if channel.ChannelInfo.IsMultiKey {
			updates["channel_info"] = channel.ChannelInfo
		}
		return updates, nil
	})
	shouldUpdateAbilities = shouldUpdateAbilities && written
	if recovery && written && common.MemoryCacheEnabled {
		if cached, _ := CacheGetChannel(channelId); cached != nil {
			if cached.ChannelInfo.IsMultiKey {
				handlerMultiKeyUpdate(cached, usingKey, status, reason)
			}
			CacheUpdateChannelStatus(channelId, status)
		}
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		common.SysLog(common.LogText("failed to update channel status: channel_id=%d, status=%d, error=%v", channelId, status, err))
	}
	if written {
		InvalidatePricingCache()
	}
	return written
}

// channelPluginHasHook reports a task plugin channel whose plugin exports
// hook. It reads the setting without GetSetting, which clears an invalid
// stored setting.
func channelPluginHasHook(ch *Channel, hook string) bool {
	var setting hostdto.ChannelSettings
	if ch.Type != constant.ChannelTypeTaskPlugin || ch.Setting == nil || common.UnmarshalJsonStr(*ch.Setting, &setting) != nil {
		return false
	}
	plugin, ok := jsplugin.DefaultRegistry.Get(setting.TaskPluginKey)
	return ok && plugin.HasProviderHook(hook)
}

func EnableChannelByTag(tag string) error {
	var channelIDs []int
	if err := DB.Model(&Channel{}).Where("tag = ?", tag).Pluck("id", &channelIDs).Error; err != nil {
		return err
	}
	now := time.Now()
	for _, channelID := range channelIDs {
		if _, err := ResetChannelDisableState(channelID, now); err != nil {
			return err
		}
	}
	InvalidatePricingCache()
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

func DisableChannelByTag(tag string) error {
	// Explicit tag-level disable also cancels automatic restoration for
	// channels that were already disabled because all keys were unavailable.
	var channels []Channel
	if err := DB.Where("tag = ?", tag).Find(&channels).Error; err != nil {
		return err
	}
	for _, channel := range channels {
		if channel.ChannelInfo.IsMultiKey && channel.GetOtherInfo()["status_reason"] == ChannelStatusReasonAllKeysDisabled {
			if !UpdateChannelStatus(channel.Id, "", common.ChannelStatusManuallyDisabled, "manual tag operation") {
				return fmt.Errorf("failed to disable channel #%d by tag", channel.Id)
			}
		}
	}
	err := DB.Model(&Channel{}).Where("tag = ?", tag).Update("status", common.ChannelStatusManuallyDisabled).Error
	if err != nil {
		return err
	}
	InvalidatePricingCache()
	defer BumpSyncTopic(SyncTopicChannels)
	err = UpdateAbilityStatusByTag(tag, false)
	return err
}

func EditChannelByTag(tag string, newTag *string, modelMapping *string, models *string, group *string, priority *int64, weight *uint, paramOverride *string, headerOverride *string) error {
	updateData := Channel{}
	shouldReCreateAbilities := false
	// 如果 newTag 不为空且不等于 tag，则更新 tag
	if newTag != nil && *newTag != tag {
		updateData.Tag = newTag
	}
	if modelMapping != nil {
		updateData.ModelMapping = modelMapping
	}
	if models != nil && *models != "" {
		shouldReCreateAbilities = true
		updateData.Models = *models
	}
	if group != nil && *group != "" {
		shouldReCreateAbilities = true
		groups := normalizeOrderedPolicyValues(strings.Split(*group, ","))
		if len(groups) == 0 {
			return errors.New("channel group cannot be empty")
		}
		normalizedGroup := strings.Join(groups, ",")
		updateData.Group = normalizedGroup
	}
	if priority != nil {
		updateData.Priority = priority
	}
	if weight != nil {
		updateData.Weight = weight
	}
	if paramOverride != nil {
		updateData.ParamOverride = paramOverride
	}
	if headerOverride != nil {
		updateData.HeaderOverride = headerOverride
	}

	if shouldReCreateAbilities {
		err := DB.Transaction(func(tx *gorm.DB) error {
			var candidates []Channel
			if err := tx.Where("tag = ?", tag).Order("id ASC").Find(&candidates).Error; err != nil {
				return err
			}
			if len(candidates) == 0 {
				return nil
			}
			groupNames := make([]string, 0)
			ids := make([]int, 0, len(candidates))
			for i := range candidates {
				ids = append(ids, candidates[i].Id)
				if updateData.Group != "" {
					candidates[i].Group = updateData.Group
				}
				groupNames = append(groupNames, candidates[i].normalizeGroupNames()...)
			}
			if err := lockGroupNamesWithTx(tx, groupNames); err != nil {
				return err
			}

			var channels []Channel
			if err := lockForUpdate(tx).
				Where("id IN ? AND tag = ?", ids, tag).
				Order("id ASC").
				Find(&channels).Error; err != nil {
				return err
			}
			if len(channels) != len(ids) {
				return errors.New("channels changed during tag update; retry the operation")
			}
			for i := range channels {
				if updateData.Group == "" && !groupNamesCovered(groupNames, channels[i].GetGroups()) {
					return errors.New("channel groups changed during tag update; retry the operation")
				}
				if updateData.Group != "" {
					channels[i].Group = updateData.Group
				}
				if err := tx.Model(&Channel{}).Where("id = ?", channels[i].Id).Updates(updateData).Error; err != nil {
					return err
				}
				if err := tx.First(&channels[i], "id = ?", channels[i].Id).Error; err != nil {
					return err
				}
				if err := channels[i].UpdateAbilities(tx); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		InvalidatePricingCache()
	} else {
		if err := DB.Model(&Channel{}).Where("tag = ?", tag).Updates(updateData).Error; err != nil {
			return err
		}
		err := UpdateAbilityByTag(tag, newTag, priority, weight)
		if err != nil {
			return err
		}
	}
	defer BumpSyncTopic(SyncTopicChannels)
	return nil
}

func UpdateChannelUsedQuota(id int, quota int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeChannelUsedQuota, id, quota)
		return
	}
	if err := updateChannelUsedQuota(DB, id, quota); err != nil {
		common.SysLog(common.LogText("failed to update channel used quota: channel_id=%d, delta_quota=%d, error=%v", id, quota, err))
	}
}

func updateChannelUsedQuota(db *gorm.DB, id, quota int) error {
	return db.Model(&Channel{}).Where("id = ?", id).Update("used_quota", gorm.Expr("used_quota + ?", quota)).Error
}

func DeleteChannelByStatus(status int64) (int64, error) {
	_, deletedCount, err := deleteChannels(false, func(tx *gorm.DB) ([]int, error) {
		var channelIds []int
		query := lockForUpdate(tx.Model(&Channel{})).
			Where("status = ?", status).
			Order("id ASC")
		if err := query.Pluck("id", &channelIds).Error; err != nil {
			return nil, err
		}
		return channelIds, nil
	})
	return deletedCount, err
}

func DeleteChannelByStatusWithSnapshots(status int64) ([]*Channel, int64, error) {
	return deleteChannels(true, func(tx *gorm.DB) ([]int, error) {
		var channelIds []int
		query := lockForUpdate(tx.Model(&Channel{})).
			Where("status = ?", status).
			Order("id ASC")
		if err := query.Pluck("id", &channelIds).Error; err != nil {
			return nil, err
		}
		return channelIds, nil
	})
}

func DeleteDisabledChannel() (int64, error) {
	_, deletedCount, err := deleteChannels(false, func(tx *gorm.DB) ([]int, error) {
		var channelIds []int
		query := lockForUpdate(tx.Model(&Channel{})).
			Where("status IN ?", []int{common.ChannelStatusAutoDisabled, common.ChannelStatusManuallyDisabled}).
			Order("id ASC")
		if err := query.Pluck("id", &channelIds).Error; err != nil {
			return nil, err
		}
		return channelIds, nil
	})
	return deletedCount, err
}

func DeleteDisabledChannelsWithSnapshots() ([]*Channel, int64, error) {
	return deleteChannels(true, func(tx *gorm.DB) ([]int, error) {
		var channelIds []int
		query := lockForUpdate(tx.Model(&Channel{})).
			Where("status IN ?", []int{common.ChannelStatusAutoDisabled, common.ChannelStatusManuallyDisabled}).
			Order("id ASC")
		if err := query.Pluck("id", &channelIds).Error; err != nil {
			return nil, err
		}
		return channelIds, nil
	})
}

func GetPaginatedTags(offset int, limit int) ([]*string, error) {
	return GetPaginatedChannelTags(DB.Model(&Channel{}), offset, limit)
}

func GetPaginatedChannelTags(query *gorm.DB, offset int, limit int) ([]*string, error) {
	var tags []*string
	err := query.
		Select("DISTINCT tag").
		Where("tag is not null AND tag != ''").
		Order(clause.OrderByColumn{Column: clause.Column{Name: "tag"}}).
		Offset(offset).
		Limit(limit).
		Find(&tags).Error
	return tags, err
}

func SearchTags(keyword string, group string, model string, idSort bool) ([]*string, error) {
	var tags []*string
	modelsCol := "`models`"

	// 如果是 PostgreSQL，使用双引号
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		modelsCol = `"models"`
	}

	baseURLCol := "`base_url`"
	// 如果是 PostgreSQL，使用双引号
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		baseURLCol = `"base_url"`
	}

	order := "priority desc"
	if idSort {
		order = "id desc"
	}

	// 构造基础查询
	baseQuery := DB.Model(&Channel{}).Omit("key")

	// 构造WHERE子句
	whereClause := "(id = ? OR name LIKE ? OR " + commonKeyCol + " = ? OR " + baseURLCol + " LIKE ?) AND " + modelsCol + " LIKE ?"
	args := []any{common.String2Int(keyword), "%" + keyword + "%", keyword, "%" + keyword + "%", "%" + model + "%"}
	baseQuery = ApplyChannelGroupFilter(baseQuery.Where(whereClause, args...), group)

	subQuery := baseQuery.
		Select("tag").
		Where("tag != ''").
		Order(order)

	err := DB.Table("(?) as sub", subQuery).
		Select("DISTINCT tag").
		Find(&tags).Error

	if err != nil {
		return nil, err
	}

	return tags, nil
}

func (channel *Channel) ValidateSettings() error {
	channelParams := &hostdto.ChannelSettings{}
	if channel.Setting != nil && *channel.Setting != "" {
		err := common.Unmarshal([]byte(*channel.Setting), channelParams)
		if err != nil {
			return err
		}
	}
	if _, err := common.ParseProxyURLStrict(channelParams.Proxy); err != nil {
		return fmt.Errorf("invalid channel proxy: %w", err)
	}
	if err := channelParams.ValidateHTTPTransport(); err != nil {
		return err
	}
	channelOtherSettings := &hostdto.ChannelOtherSettings{}
	if channel.OtherSettings != "" {
		err := common.UnmarshalJsonStr(channel.OtherSettings, channelOtherSettings)
		if err != nil {
			return err
		}
	}
	if err := channelOtherSettings.ValidateToolLossPolicy(); err != nil {
		return err
	}
	if err := channelOtherSettings.ValidateAdmissionControl(); err != nil {
		return err
	}
	if err := channelOtherSettings.ValidateModelConcurrencyLimits(); err != nil {
		return err
	}
	if err := channelOtherSettings.QuotaCooldown.Validate(); err != nil {
		return err
	}
	if err := channelOtherSettings.ValidateSensitivePromptReplacements(); err != nil {
		return err
	}
	if preset := common.GetAdvancedCustomPreset(channel.Type); preset != nil {
		channelOtherSettings.AdvancedCustom = preset
	}
	if constant.IsAdvancedCustomChannel(channel.Type) {
		if channelOtherSettings.AdvancedCustom == nil {
			return fmt.Errorf("advanced_custom is required")
		}
	}
	if channelOtherSettings.AdvancedCustom != nil {
		if err := channelOtherSettings.AdvancedCustom.Validate(); err != nil {
			return err
		}
	}
	if err := channelOtherSettings.ProtocolCapabilities.Validate(); err != nil {
		return err
	}
	if err := channelOtherSettings.ValidateContextLimits(); err != nil {
		return err
	}
	if err := channelOtherSettings.ProtocolPolicy.Validate(); err != nil {
		return err
	}
	if constant.IsAdvancedCustomChannel(channel.Type) && channelOtherSettings.UpstreamModelUpdateCheckEnabled {
		if _, ok := channelOtherSettings.AdvancedCustom.ModelListRoute(); !ok {
			return fmt.Errorf("advanced custom channels require a %s route when upstream model update checks are enabled", hostdto.AdvancedCustomModelListPath)
		}
	}
	if err := operation_setting.ValidateClientAccessPolicy(channelOtherSettings.ClientPolicy); err != nil {
		return fmt.Errorf("invalid channel client policy: %w", err)
	}
	return nil
}

func (channel *Channel) GetSetting() hostdto.ChannelSettings {
	setting := hostdto.ChannelSettings{}
	if channel.Setting != nil && *channel.Setting != "" {
		err := common.Unmarshal([]byte(*channel.Setting), &setting)
		if err != nil {
			common.SysLog(common.LogText("failed to unmarshal setting: channel_id=%d, error=%v", channel.Id, err))
			channel.Setting = nil // 清空设置以避免后续错误
			// Only the cleared column is written: the rest of this copy, its key
			// included, may be older than the stored channel.
			_ = DB.Model(&Channel{}).Where("id = ?", channel.Id).Update("setting", nil).Error
		}
	}
	if channel.AggregateId != nil && channel.InheritAggregateProxy {
		if aggregateProxy := strings.TrimSpace(channel.AggregateProxy); aggregateProxy != "" {
			setting.Proxy = aggregateProxy
		}
	}
	return setting
}

func (channel *Channel) GetEffectiveClientPolicy() operation_setting.ClientAccessPolicy {
	if channel == nil {
		return operation_setting.ClientAccessPolicy{}
	}
	if channel.AggregateId != nil && channel.InheritAggregateClientPolicy {
		rawPolicy := strings.TrimSpace(channel.AggregateClientPolicy)
		if rawPolicy != "" {
			var policy operation_setting.ClientAccessPolicy
			if err := common.UnmarshalJsonStr(rawPolicy, &policy); err == nil {
				return policy
			}
		}
	}
	return channel.GetOtherSettings().ClientPolicy
}

func (channel *Channel) SetSetting(setting hostdto.ChannelSettings) {
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		common.SysLog(common.LogText("failed to marshal setting: channel_id=%d, error=%v", channel.Id, err))
		return
	}
	channel.Setting = common.GetPointer[string](string(settingBytes))
}

func (channel *Channel) GetOtherSettings() hostdto.ChannelOtherSettings {
	setting := hostdto.ChannelOtherSettings{}
	if channel.OtherSettings != "" {
		err := common.UnmarshalJsonStr(channel.OtherSettings, &setting)
		if err != nil {
			common.SysLog(common.LogText("failed to unmarshal setting: channel_id=%d, error=%v", channel.Id, err))
			channel.OtherSettings = "{}" // 清空设置以避免后续错误
			// Only the cleared column is written, as in GetSetting.
			_ = DB.Model(&Channel{}).Where("id = ?", channel.Id).Update("settings", channel.OtherSettings).Error
		}
	}
	if preset := common.GetAdvancedCustomPreset(channel.Type); preset != nil {
		setting.AdvancedCustom = preset
	}
	return setting
}

func (channel *Channel) SetOtherSettings(setting hostdto.ChannelOtherSettings) {
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		common.SysLog(common.LogText("failed to marshal setting: channel_id=%d, error=%v", channel.Id, err))
		return
	}
	channel.OtherSettings = string(settingBytes)
}

func (channel *Channel) GetParamOverride() map[string]any {
	paramOverride := make(map[string]any)
	if channel.ParamOverride != nil && *channel.ParamOverride != "" {
		err := common.Unmarshal([]byte(*channel.ParamOverride), &paramOverride)
		if err != nil {
			common.SysLog(common.LogText("failed to unmarshal param override: channel_id=%d, error=%v", channel.Id, err))
		}
	}
	return paramOverride
}

func (channel *Channel) GetHeaderOverride() map[string]any {
	aggregateHeaders := make(map[string]any)
	if channel.AggregateId != nil && channel.InheritAggregateHeaderOverride {
		rawAggregateHeaders := strings.TrimSpace(channel.AggregateHeaderOverride)
		if rawAggregateHeaders != "" {
			if err := common.UnmarshalJsonStr(rawAggregateHeaders, &aggregateHeaders); err != nil {
				common.SysLog(common.LogText("failed to unmarshal aggregate header override: channel_id=%d, error=%v", channel.Id, err))
				aggregateHeaders = make(map[string]any)
			}
		}
	}
	headerOverride := make(map[string]any)
	if channel.HeaderOverride != nil && *channel.HeaderOverride != "" {
		err := common.Unmarshal([]byte(*channel.HeaderOverride), &headerOverride)
		if err != nil {
			common.SysLog(common.LogText("failed to unmarshal header override: channel_id=%d, error=%v", channel.Id, err))
		}
	}
	if len(aggregateHeaders) > 0 {
		return mergeHeaderOverrideMaps(aggregateHeaders, headerOverride)
	}
	return headerOverride
}

func GetChannelsByIds(ids []int) ([]*Channel, error) {
	var channels []*Channel
	err := DB.Where("id in (?)", ids).Find(&channels).Error
	if err != nil {
		return channels, err
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		return nil, err
	}
	return channels, nil
}

func BatchSetChannelTag(ids []int, tag *string) error {
	ids = normalizeChannelBatchIDs(ids)
	if len(ids) == 0 {
		return nil
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		var channels []Channel
		if err := tx.Model(&Channel{}).Select("id, "+commonGroupCol).Where("id IN ?", ids).Order("id ASC").Find(&channels).Error; err != nil {
			return err
		}
		if len(channels) != len(ids) {
			return errors.New("one or more target channels no longer exist")
		}
		groupNames := make([]string, 0)
		for i := range channels {
			groupNames = append(groupNames, channels[i].GetGroups()...)
		}
		if err := lockGroupNamesWithTx(tx, groupNames); err != nil {
			return err
		}

		channels = nil
		if err := lockForUpdate(tx.Model(&Channel{})).
			Select("id, models, status, priority, weight, tag, channel_info, other_info, "+commonGroupCol).
			Where("id IN ?", ids).
			Order("id ASC").
			Find(&channels).Error; err != nil {
			return err
		}
		if len(channels) != len(ids) {
			return errors.New("one or more target channels no longer exist")
		}
		for i := range channels {
			if !groupNamesCovered(groupNames, channels[i].GetGroups()) {
				return errors.New("channel groups changed during tag update; retry the operation")
			}
		}
		if err := tx.Model(&Channel{}).Where("id IN ?", ids).Update("tag", tag).Error; err != nil {
			return err
		}
		for i := range channels {
			channels[i].Tag = tag
			if err := channels[i].UpdateAbilities(tx); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

// CountAllChannels returns total channels in DB
func CountAllChannels() (int64, error) {
	var total int64
	err := DB.Model(&Channel{}).Count(&total).Error
	return total, err
}

// CountAllTags returns number of non-empty distinct tags
func CountAllTags() (int64, error) {
	return CountChannelTags(DB.Model(&Channel{}))
}

func CountChannelTags(query *gorm.DB) (int64, error) {
	var total int64
	err := query.Where("tag is not null AND tag != ''").Distinct("tag").Count(&total).Error
	return total, err
}

// Get channels of specified type with pagination
func GetChannelsByType(startIdx int, num int, idSort bool, channelType int) ([]*Channel, error) {
	var channels []*Channel
	order := "priority desc"
	if idSort {
		order = "id desc"
	}
	err := DB.Where("type = ?", channelType).Order(order).Limit(num).Offset(startIdx).Omit("key").Find(&channels).Error
	if err != nil {
		return channels, err
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		return nil, err
	}
	return channels, nil
}

// Count channels of specific type
func CountChannelsByType(channelType int) (int64, error) {
	var count int64
	err := DB.Model(&Channel{}).Where("type = ?", channelType).Count(&count).Error
	return count, err
}

// Return map[type]count for all channels
func CountChannelsGroupByType() (map[int64]int64, error) {
	type result struct {
		Type  int64 `gorm:"column:type"`
		Count int64 `gorm:"column:count"`
	}
	var results []result
	err := DB.Model(&Channel{}).Select("type, count(*) as count").Group("type").Find(&results).Error
	if err != nil {
		return nil, err
	}
	counts := make(map[int64]int64)
	for _, r := range results {
		counts[r.Type] = r.Count
	}
	return counts, nil
}
