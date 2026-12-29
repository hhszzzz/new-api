package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/ollama"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/service/protocolpolicy"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type OpenAIModel struct {
	ID         string         `json:"id"`
	Object     string         `json:"object"`
	Created    int64          `json:"created"`
	OwnedBy    string         `json:"owned_by"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	Permission []struct {
		ID                 string `json:"id"`
		Object             string `json:"object"`
		Created            int64  `json:"created"`
		AllowCreateEngine  bool   `json:"allow_create_engine"`
		AllowSampling      bool   `json:"allow_sampling"`
		AllowLogprobs      bool   `json:"allow_logprobs"`
		AllowSearchIndices bool   `json:"allow_search_indices"`
		AllowView          bool   `json:"allow_view"`
		AllowFineTuning    bool   `json:"allow_fine_tuning"`
		Organization       string `json:"organization"`
		Group              string `json:"group"`
		IsBlocking         bool   `json:"is_blocking"`
	} `json:"permission"`
	Root   string `json:"root"`
	Parent string `json:"parent"`
}

type OpenAIModelsResponse struct {
	Data    []OpenAIModel `json:"data"`
	Success bool          `json:"success"`
}

func parseStatusFilter(statusParam string) int {
	switch strings.ToLower(statusParam) {
	case "enabled", "1":
		return common.ChannelStatusEnabled
	case "disabled", "0":
		return 0
	default:
		return -1
	}
}

type channelResponse struct {
	model.Channel
	HasParamOverride bool `json:"has_param_override,omitempty"`
}

// Project a copy. The model getters can repair invalid settings in storage,
// which must never happen while listing channels.
func channelForReader(stored *model.Channel, sensitive bool) channelResponse {
	view := channelResponse{Channel: *stored}
	view.Key = ""
	view.OtherInfo = common.PublicErrorFieldsJSON(view.OtherInfo)
	view.BalanceDetail = view.GetBalanceDetail()
	view.ChannelInfo.MultiKeyDisabledReason = nil
	view.ChannelInfo.MultiKeyDisabledTime = nil
	view.HasParamOverride = view.ParamOverride != nil && strings.TrimSpace(*view.ParamOverride) != ""
	if sensitive {
		return view
	}
	view.HeaderOverride, view.ParamOverride, view.Setting = nil, nil, nil
	var routing struct {
		Plugin      string   `json:"task_plugin_key,omitempty"`
		Extensions  []string `json:"task_extend_plugin_keys,omitempty"`
		PassThrough bool     `json:"pass_through_body_enabled,omitempty"`
	}
	if stored.Setting != nil && common.UnmarshalJsonStr(*stored.Setting, &routing) == nil {
		if data, err := common.Marshal(routing); err == nil {
			view.Setting = new(string(data))
		}
	}
	view.OtherSettings = modelUpdateSettings(stored.OtherSettings)
	return view
}

func modelUpdateSettings(raw string) string {
	var updates struct {
		AllowServiceTier bool     `json:"allow_service_tier,omitempty"`
		Check     bool     `json:"upstream_model_update_check_enabled,omitempty"`
		Sync      bool     `json:"upstream_model_update_auto_sync_enabled,omitempty"`
		CheckedAt int64    `json:"upstream_model_update_last_check_time,omitempty"`
		Added     []string `json:"upstream_model_update_last_detected_models,omitempty"`
		Removed   []string `json:"upstream_model_update_last_removed_models,omitempty"`
		Ignored   []string `json:"upstream_model_update_ignored_models,omitempty"`
	}
	if raw == "" || common.UnmarshalJsonStr(raw, &updates) != nil {
		return ""
	}
	data, err := common.Marshal(updates)
	if err != nil {
		return ""
	}
	return string(data)
}

func channelsForReader(c *gin.Context, channels []*model.Channel) []channelResponse {
	sensitive := authz.Can(c.GetInt("id"), c.GetInt("role"), authz.ChannelSensitiveWrite)
	views := make([]channelResponse, 0, len(channels))
	for _, ch := range channels {
		views = append(views, channelForReader(ch, sensitive))
	}
	return views
}

func channelIDsFromChannels(channels []*model.Channel) []int {
	ids := make([]int, 0, len(channels))
	for _, channel := range channels {
		if channel != nil && channel.Id > 0 {
			ids = append(ids, channel.Id)
		}
	}
	return ids
}

func closeActiveChannelWebSockets(channelIDs []int) {
	service.CloseActiveWebSocketsForChannels(channelIDs, service.ChannelDisabledCloseReason)
}

func restoreMultiKeyChannelIfAvailable(channel *model.Channel) {
	if channel == nil {
		return
	}
	disabled := channel.Status == common.ChannelStatusManuallyDisabled || channel.Status == common.ChannelStatusAutoDisabled
	if !disabled || !hasEnabledMultiKey(channel) {
		return
	}
	info := channel.GetOtherInfo()
	if info["status_reason"] != model.ChannelStatusReasonAllKeysDisabled {
		return
	}
	channel.Status = common.ChannelStatusEnabled
	info["status_reason"] = ""
	info["status_time"] = common.GetTimestamp()
	channel.SetOtherInfo(info)
}

func hasEnabledMultiKey(channel *model.Channel) bool {
	if channel == nil || !channel.ChannelInfo.IsMultiKey {
		return true
	}
	keys := channel.GetKeys()
	if len(keys) == 0 {
		return false
	}
	for i := range keys {
		if channel.ChannelInfo.MultiKeyStatusList == nil {
			return true
		}
		if status, ok := channel.ChannelInfo.MultiKeyStatusList[i]; !ok || status == common.ChannelStatusEnabled {
			return true
		}
	}
	return false
}

func disableMultiKeyChannelIfUnavailable(channel *model.Channel) bool {
	if channel == nil || !channel.ChannelInfo.IsMultiKey || hasEnabledMultiKey(channel) {
		return false
	}
	if channel.Status != common.ChannelStatusEnabled {
		return true
	}
	channel.Status = common.ChannelStatusManuallyDisabled
	info := channel.GetOtherInfo()
	info["status_reason"] = "All keys are disabled"
	info["status_time"] = common.GetTimestamp()
	channel.SetOtherInfo(info)
	return true
}

// saveManagedKeyStatus runs change on the stored multi-key channel and writes
// the key statuses, channel status and status reason it leaves. A change
// another writer, on any node, makes to other_info meanwhile, such as a
// balance query, is kept.
func saveManagedKeyStatus(channelID int, change func(stored *model.Channel) error) error {
	statusChanged, enabled := false, false
	written, err := model.UpdateChannelOtherInfo(channelID, func(_ *gorm.DB, stored *model.Channel) (map[string]any, error) {
		status := stored.Status
		if err := change(stored); err != nil {
			return nil, err
		}
		statusChanged, enabled = stored.Status != status, stored.Status == common.ChannelStatusEnabled
		return map[string]any{"status": stored.Status, "channel_info": stored.ChannelInfo}, nil
	})
	if err != nil || !written {
		return err
	}
	model.BumpSyncTopic(model.SyncTopicChannels)
	if statusChanged {
		return model.UpdateAbilityStatus(channelID, enabled)
	}
	return nil
}

func applyChannelStatusFilter(query *gorm.DB, statusFilter int) *gorm.DB {
	if statusFilter == common.ChannelStatusEnabled {
		return query.Where("status = ?", common.ChannelStatusEnabled)
	}
	if statusFilter == 0 {
		return query.Where("status != ?", common.ChannelStatusEnabled)
	}
	return query
}

func buildChannelListQuery(group string, statusFilter int, typeFilter int, aggregateFilter ...*int) *gorm.DB {
	query := model.DB.Model(&model.Channel{})
	query = model.ApplyChannelGroupFilter(query, group)
	query = applyChannelStatusFilter(query, statusFilter)
	if typeFilter >= 0 {
		query = query.Where("type = ?", typeFilter)
	}
	if len(aggregateFilter) > 0 && aggregateFilter[0] != nil {
		if *aggregateFilter[0] == 0 {
			query = query.Where("aggregate_id IS NULL")
		} else if *aggregateFilter[0] > 0 {
			query = query.Where("aggregate_id = ?", *aggregateFilter[0])
		}
	}
	return query
}

func parseChannelAggregateFilter(raw string) (*int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "all") {
		return nil, nil
	}
	parsed, err := strconv.Atoi(trimmed)
	if err != nil || parsed < 0 {
		return nil, fmt.Errorf("invalid aggregate_id filter")
	}
	return &parsed, nil
}

func getChannelTypeCounts(query *gorm.DB) (map[int64]int64, error) {
	rows := make([]struct {
		Type  int64
		Count int64
	}, 0)
	if err := query.Select("type, count(*) as count").Group("type").Find(&rows).Error; err != nil {
		return nil, err
	}
	counts := make(map[int64]int64, len(rows))
	for _, row := range rows {
		counts[row.Type] = row.Count
	}
	return counts, nil
}

func GetChannelOps(c *gin.Context) {
	bridgePolicy := model_setting.GetGlobalSettings().ProtocolBridgePolicy
	snapshot := model.CurrentRequestPolicy()
	automaticDisable, source := snapshot.AutoDisable, "global"
	if value, present := c.GetQuery("auto_ban"); present {
		autoBan, err := strconv.ParseBool(value)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		automaticDisable = snapshot.AutoDisable && autoBan
		if snapshot.AutoDisable {
			source = "global_and_channel"
			if !autoBan {
				source = "channel"
			}
		}
	}
	common.ApiSuccess(c, gin.H{
		"retry_times":                              snapshot.RetryTimes,
		"request_policy":                           gin.H{"automatic_disable": automaticDisable, "source": source},
		"protocol_bridge_enabled":                  bridgePolicy.Enabled,
		"protocol_bridge_default_allow_conversion": bridgePolicy.DefaultAllowConversion,
	})
}

func GetChannelDefaultBaseURLs(c *gin.Context) {
	baseURLs := make(map[int]string)
	for channelType, baseURL := range constant.ChannelBaseURLs {
		if baseURL != "" {
			baseURLs[channelType] = baseURL
		}
	}
	common.ApiSuccess(c, baseURLs)
}

func GetAllChannels(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	channelData := make([]*model.Channel, 0)
	idSort, _ := strconv.ParseBool(c.Query("id_sort"))
	sortOptions := model.NewChannelSortOptions(c.Query("sort_by"), c.Query("sort_order"), idSort)
	enableTagMode, _ := strconv.ParseBool(c.Query("tag_mode"))
	aggregateMode, _ := strconv.ParseBool(c.Query("aggregate_mode"))
	groupFilter := model.NormalizeChannelGroupFilter(c.Query("group"))
	statusParam := c.Query("status")
	// statusFilter: -1 all, 1 enabled, 0 disabled (include auto & manual)
	statusFilter := parseStatusFilter(statusParam)
	// type filter
	typeStr := c.Query("type")
	typeFilter := -1
	if typeStr != "" {
		if t, err := strconv.Atoi(typeStr); err == nil {
			typeFilter = t
		}
	}
	aggregateFilter, err := parseChannelAggregateFilter(c.Query("aggregate_id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	var total int64

	if enableTagMode {
		tags, err := model.GetPaginatedChannelTags(buildChannelListQuery(groupFilter, statusFilter, typeFilter, aggregateFilter), pageInfo.GetStartIdx(), pageInfo.GetPageSize())
		if err != nil {
			common.SysError("failed to get paginated tags: " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgChannelGetTagsFailed)
			return
		}
		total, err = model.CountChannelTags(buildChannelListQuery(groupFilter, statusFilter, typeFilter, aggregateFilter))
		if err != nil {
			common.SysError("failed to count tags: " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgChannelGetTagsFailed)
			return
		}
		for _, tag := range tags {
			if tag == nil || *tag == "" {
				continue
			}
			var tagChannels []*model.Channel
			err := sortOptions.Apply(buildChannelListQuery(groupFilter, statusFilter, typeFilter, aggregateFilter).Where("tag = ?", *tag)).
				Omit("key").
				Find(&tagChannels).Error
			if err != nil {
				common.SysError("failed to get channels by tag: " + err.Error())
				common.ApiErrorI18n(c, i18n.MsgChannelGetListFailed)
				return
			}
			channelData = append(channelData, tagChannels...)
		}
	} else if aggregateMode {
		var err error
		channelData, total, err = model.GetPaginatedTopLevelChannels(
			buildChannelListQuery(groupFilter, statusFilter, typeFilter, aggregateFilter),
			pageInfo.GetStartIdx(),
			pageInfo.GetPageSize(),
			sortOptions,
		)
		if err != nil {
			common.SysError("failed to get aggregate-aware channel page: " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgChannelGetListFailed)
			return
		}
	} else {
		if err := buildChannelListQuery(groupFilter, statusFilter, typeFilter, aggregateFilter).Count(&total).Error; err != nil {
			common.SysError("failed to count channels: " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgChannelGetListFailed)
			return
		}

		err := sortOptions.Apply(buildChannelListQuery(groupFilter, statusFilter, typeFilter, aggregateFilter)).
			Limit(pageInfo.GetPageSize()).
			Offset(pageInfo.GetStartIdx()).
			Omit("key").
			Find(&channelData).Error
		if err != nil {
			common.SysError("failed to get channels: " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgChannelGetListFailed)
			return
		}
	}

	if err := model.HydrateChannelUpstreamModelSettingsForResponse(channelData); err != nil {
		common.ApiError(c, err)
		return
	}
	redactChannelReadSettings(c.GetInt("id"), c.GetInt("role"), channelData)
	if err := model.HydrateChannelAggregateSnapshots(channelData); err != nil {
		common.ApiError(c, err)
		return
	}
	populateChannelScheduleStates(channelData)

	typeCounts, err := getChannelTypeCounts(buildChannelListQuery(groupFilter, statusFilter, -1, aggregateFilter))
	if err != nil {
		common.SysError("failed to count channel types: " + err.Error())
		common.ApiErrorI18n(c, i18n.MsgChannelTypeStatsFailed)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":       channelsForReader(c, channelData),
		"total":       total,
		"page":        pageInfo.GetPage(),
		"page_size":   pageInfo.GetPageSize(),
		"type_counts": typeCounts,
	})
	return
}

func buildFetchModelsHeaders(channel *model.Channel, key string) (http.Header, error) {
	var headers http.Header
	switch channel.Type {
	case constant.ChannelTypeAnthropic:
		headers = GetClaudeAuthHeader(key)
	default:
		headers = GetAuthHeader(key)
	}

	if err := applyFetchModelsHeaderOverrides(channel, key, headers); err != nil {
		return nil, err
	}
	return headers, nil
}

func applyFetchModelsHeaderOverrides(channel *model.Channel, key string, headers http.Header) error {
	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiKey:          key,
			HeadersOverride: channel.GetHeaderOverride(),
		},
	}
	overrides, err := relaychannel.ResolveHeaderOverride(info, nil)
	if err != nil {
		return err
	}
	for name, value := range overrides {
		headers.Set(name, value)
	}

	return nil
}

func FetchUpstreamModels(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}

	channel, err := model.GetChannelById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	ids, err := fetchChannelUpstreamModelIDs(channel)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgModelFetchUpstreamListFailed, map[string]any{"Error": common.ErrorMessage(c, err)})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    ids,
	})
}

func FixChannelsAbilities(c *gin.Context) {
	success, fails, err := model.FixAbility()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"success": success,
			"fails":   fails,
		},
	})
}

func SearchChannels(c *gin.Context) {
	keyword := c.Query("keyword")
	group := c.Query("group")
	modelKeyword := c.Query("model")
	statusParam := c.Query("status")
	statusFilter := parseStatusFilter(statusParam)
	idSort, _ := strconv.ParseBool(c.Query("id_sort"))
	sortOptions := model.NewChannelSortOptions(c.Query("sort_by"), c.Query("sort_order"), idSort)
	enableTagMode, _ := strconv.ParseBool(c.Query("tag_mode"))
	aggregateMode, _ := strconv.ParseBool(c.Query("aggregate_mode"))
	aggregateFilter, err := parseChannelAggregateFilter(c.Query("aggregate_id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	channelData := make([]*model.Channel, 0)
	if aggregateMode && !enableTagMode {
		typeFilter := -1
		if typeParam := c.Query("type"); typeParam != "" {
			if parsedType, err := strconv.Atoi(typeParam); err == nil {
				typeFilter = parsedType
			}
		}
		searchQuery := applyChannelStatusFilter(
			model.BuildChannelSearchQuery(keyword, group, modelKeyword),
			statusFilter,
		)
		if aggregateFilter != nil {
			if *aggregateFilter == 0 {
				searchQuery = searchQuery.Where("aggregate_id IS NULL")
			} else {
				searchQuery = searchQuery.Where("aggregate_id = ?", *aggregateFilter)
			}
		}
		typeCounts, err := getChannelTypeCounts(searchQuery.Session(&gorm.Session{}))
		if err != nil {
			common.SysError("failed to count searched channel types: " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgChannelTypeStatsFailed)
			return
		}
		if typeFilter >= 0 {
			searchQuery = searchQuery.Where("type = ?", typeFilter)
		}
		pageInfo := common.GetPageQuery(c)
		channels, total, err := model.GetPaginatedTopLevelChannels(
			searchQuery,
			pageInfo.GetStartIdx(),
			pageInfo.GetPageSize(),
			sortOptions,
		)
		if err != nil {
			common.SysError("failed to search aggregate-aware channel page: " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgChannelQueryFailed)
			return
		}
		if err := model.HydrateChannelUpstreamModelSettingsForResponse(channels); err != nil {
			common.ApiError(c, err)
			return
		}
		redactChannelReadSettings(c.GetInt("id"), c.GetInt("role"), channels)
		populateChannelScheduleStates(channels)
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data": gin.H{
				"items":       channelsForReader(c, channels),
				"total":       total,
				"page":        pageInfo.GetPage(),
				"page_size":   pageInfo.GetPageSize(),
				"type_counts": typeCounts,
			},
		})
		return
	}
	if enableTagMode {
		tags, err := model.SearchTags(keyword, group, modelKeyword, idSort)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		for _, tag := range tags {
			if tag != nil && *tag != "" {
				var tagChannels []*model.Channel
				err := sortOptions.Apply(buildChannelListQuery(group, -1, -1, aggregateFilter).Where("tag = ?", *tag)).
					Omit("key").
					Find(&tagChannels).Error
				if err != nil {
					common.ApiError(c, err)
					return
				}
				channelData = append(channelData, tagChannels...)
			}
		}
	} else {
		channels, err := model.SearchChannels(keyword, group, modelKeyword, idSort, sortOptions)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if aggregateFilter != nil {
			filtered := make([]*model.Channel, 0, len(channels))
			for _, ch := range channels {
				if *aggregateFilter == 0 {
					if ch.AggregateId == nil {
						filtered = append(filtered, ch)
					}
				} else if ch.AggregateId != nil && *ch.AggregateId == *aggregateFilter {
					filtered = append(filtered, ch)
				}
			}
			channels = filtered
		}
		channelData = channels
	}

	if statusFilter == common.ChannelStatusEnabled || statusFilter == 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, ch := range channelData {
			if statusFilter == common.ChannelStatusEnabled && ch.Status != common.ChannelStatusEnabled {
				continue
			}
			if statusFilter == 0 && ch.Status == common.ChannelStatusEnabled {
				continue
			}
			filtered = append(filtered, ch)
		}
		channelData = filtered
	}

	// calculate type counts for search results
	typeCounts := make(map[int64]int64)
	for _, channel := range channelData {
		typeCounts[int64(channel.Type)]++
	}

	typeParam := c.Query("type")
	typeFilter := -1
	if typeParam != "" {
		if tp, err := strconv.Atoi(typeParam); err == nil {
			typeFilter = tp
		}
	}

	if typeFilter >= 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, ch := range channelData {
			if ch.Type == typeFilter {
				filtered = append(filtered, ch)
			}
		}
		channelData = filtered
	}

	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}

	total := len(channelData)
	startIdx := min((page-1)*pageSize, total)
	endIdx := min(startIdx+pageSize, total)

	pagedData := channelData[startIdx:endIdx]

	if err := model.HydrateChannelUpstreamModelSettingsForResponse(pagedData); err != nil {
		common.ApiError(c, err)
		return
	}
	redactChannelReadSettings(c.GetInt("id"), c.GetInt("role"), pagedData)
	populateChannelScheduleStates(pagedData)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"items":       channelsForReader(c, pagedData),
			"total":       total,
			"type_counts": typeCounts,
		},
	})
	return
}

func GetChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	channel, err := model.GetChannelById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if channel == nil {
		common.ApiSuccess(c, nil)
		return
	}
	if err := model.HydrateChannelUpstreamModelSettingsForResponse([]*model.Channel{channel}); err != nil {
		common.ApiError(c, err)
		return
	}
	redactChannelReadSettings(c.GetInt("id"), c.GetInt("role"), []*model.Channel{channel})
	channel.PopulateScheduleStateAt(time.Now())
	model.HydrateChannelUserRateLimitUsernames(channel)
	sensitive := authz.Can(c.GetInt("id"), c.GetInt("role"), authz.ChannelSensitiveWrite)
	common.ApiSuccess(c, channelForReader(channel, sensitive))
	return
}

func GetChannelAdmissionStats(c *gin.Context) {
	channelID, err := strconv.Atoi(c.Param("id"))
	if err != nil || channelID <= 0 {
		common.ApiErrorT(c, "Invalid channel ID")
		return
	}
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	end := time.Now()
	if endTimestamp > 0 {
		end = time.Unix(endTimestamp, 0)
	}
	var start time.Time
	if startTimestamp > 0 {
		start = time.Unix(startTimestamp, 0)
	}
	channel, err := model.CacheGetChannel(channelID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	stats, err := service.GetChannelAdmissionStatsForChannel(c.Request.Context(), channel, start, end)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, stats)
}

// GetChannelKey 获取渠道密钥（需要通过安全验证中间件）
// 此函数依赖 SecureVerificationRequired 中间件，确保用户已通过安全验证
func GetChannelKey(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil || channelId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgChannelIdFormatError)
		return
	}

	// 获取渠道信息（包含密钥）
	channel, err := model.GetChannelById(channelId, true)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiErrorT(c, "Channel does not exist")
		return
	}
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	// 记录操作审计日志（高危：查看渠道密钥）
	recordManageAudit(c, "channel.key_view", map[string]any{
		"id":   channelId,
		"name": channel.Name,
	})

	// 返回渠道密钥
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": common.TranslateMessage(c, i18n.MsgOperationSuccess),
		"data": map[string]any{
			"key": jsplugin.RedactCredentialLines(channel.Key),
		},
	})
}

// maxTaskExtendPluginKeys bounds the plugins one New API channel can be
// extended with; it comfortably covers every built-in and installed plugin.
const maxTaskExtendPluginKeys = 32

// normalizePluginConfig validates the plugin config in the channel's settings
// and stores it as the schema reads it: declared properties only, defaults
// left to the read. It keeps the plugin_routes entries that switch a relay
// route of the plugin away from its default.
func normalizePluginConfig(channel *model.Channel, plugin *jsplugin.LoadedPlugin) error {
	otherSettings := channel.GetOtherSettings()
	config, err := plugin.ValidateChannelConfig(otherSettings.PluginConfig)
	if err != nil {
		return common.NewMessage("Invalid plugin config: {{error}}", map[string]any{"error": err.Error()})
	}
	if plugin.Meta.ChannelConfig == nil || string(config) == "{}" {
		config = nil
	}
	routes := plugin.Meta.NormalizeRouteToggles(otherSettings.PluginRoutes)
	if !bytes.Equal(config, otherSettings.PluginConfig) || !maps.Equal(routes, otherSettings.PluginRoutes) {
		otherSettings.PluginConfig = config
		otherSettings.PluginRoutes = routes
		channel.SetOtherSettings(otherSettings)
	}
	return nil
}

// validateChannel 通用的渠道校验函数
func validateChannel(channel *model.Channel, isAdd bool) error {
	if channel == nil {
		return i18n.NewError(i18n.MsgChannelRequired, nil)
	}

	// 校验 channel settings
	if err := channel.ValidateSettings(); err != nil {
		return i18n.NewError(i18n.MsgChannelSettingsInvalid, map[string]any{"Error": err.Error()})
	}
	if model_setting.GetGlobalSettings().ProtocolPolicy != nil {
		settings, _, err := protocolpolicy.NormalizeChannel(channel, *model_setting.GetGlobalSettings())
		if err != nil {
			return err
		}
		channel.OtherSettings = settings
	}
	if err := channel.Schedule.Normalize(); err != nil {
		return i18n.NewError(i18n.MsgChannelScheduleInvalid, map[string]any{"Error": err.Error()})
	}
	for name, value := range map[string]*int{
		"rpm_limit":         channel.RpmLimit,
		"concurrency_limit": channel.ConcurrencyLimit,
	} {
		if value != nil && (*value < 1 || int64(*value) > math.MaxInt32) {
			return i18n.NewError(i18n.MsgChannelLimitOutOfRange, map[string]any{"Name": name, "Max": math.MaxInt32})
		}
	}
	if err := channel.UserRateLimits.Validate(); err != nil {
		return i18n.NewError(i18n.MsgChannelUserRateLimitInvalid, map[string]any{"Error": err.Error()})
	}
	if channel.UserRateLimits.HasPriorities() && channel.ConcurrencyLimit == nil {
		return i18n.NewError(i18n.MsgChannelUserRateLimitInvalid, map[string]any{
			"Error": "a positive channel concurrency_limit is required when user priorities are configured",
		})
	}
	if channel.Type == constant.ChannelTypeTaskPlugin {
		pluginKey := strings.TrimSpace(channel.GetSetting().TaskPluginKey)
		if pluginKey == "" {
			return i18n.NewError(i18n.MsgChannelTaskPluginKeyRequired, nil)
		}
		if len(pluginKey) > 30 {
			return i18n.NewError(i18n.MsgChannelTaskPluginKeyTooLong, map[string]any{"Max": 30})
		}
		plugin, ok := jsplugin.DefaultRegistry.Get(pluginKey)
		if !ok {
			return i18n.NewError(i18n.MsgChannelTaskPluginNotRegistered, map[string]any{"Key": pluginKey})
		}
		if !plugin.Meta.HasTaskPart() && !plugin.Meta.HasProviderPart() {
			return common.NewMessage("Plugin {{plugin}} only processes requests and cannot be a channel type", map[string]any{"plugin": pluginKey})
		}
		if strings.TrimSpace(channel.GetBaseURL()) == "" {
			// The plugin default is persisted onto the channel instead of being
			// resolved per request, so the destination host stays an auditable
			// channel property that only an administrator edit can change.
			if plugin.Meta.BaseURL == "" {
				return i18n.NewError(i18n.MsgChannelTaskPluginBaseURLRequired, nil)
			}
			defaultBaseURL := plugin.Meta.BaseURL
			channel.BaseURL = &defaultBaseURL
		}
		if err := normalizePluginConfig(channel, plugin); err != nil {
			return err
		}
	}

	setting := channel.GetSetting()
	if len(setting.RequestPlugins) > 0 {
		saved := map[string]bool{}
		for _, instance := range request_plugin_setting.GetInstances() {
			saved[instance.ID] = true
		}
		bound := make(map[string]bool, len(setting.RequestPlugins))
		for _, id := range setting.RequestPlugins {
			if !saved[id] {
				return common.NewMessage("Request plugin instance {{id}} does not exist", map[string]any{"id": id})
			}
			if bound[id] {
				return common.NewMessage("Request plugin instance {{id}} is bound more than once", map[string]any{"id": id})
			}
			bound[id] = true
		}
	}
	if channel.Type != constant.ChannelTypeNewAPI && len(setting.TaskExtendPluginKeys) > 0 {
		return i18n.NewError(i18n.MsgChannelTaskExtendNewAPIOnly, nil)
	}
	if channel.Type == constant.ChannelTypeNewAPI {
		if len(setting.TaskExtendPluginKeys) > maxTaskExtendPluginKeys {
			return i18n.NewError(i18n.MsgChannelTaskExtendTooMany, map[string]any{"Max": maxTaskExtendPluginKeys})
		}
		// The single key stays valid on a New API channel, so both bindings are
		// checked as one set.
		keys := setting.TaskExtendPluginKeys
		if setting.TaskPluginKey != "" {
			keys = append([]string{setting.TaskPluginKey}, keys...)
		}
		bound := make(map[string]struct{}, len(keys))
		for _, key := range keys {
			if key == "" || key != strings.TrimSpace(key) {
				return i18n.NewError(i18n.MsgChannelTaskPluginKeyInvalid, map[string]any{"Key": key})
			}
			if len(key) > 30 {
				return i18n.NewError(i18n.MsgChannelTaskPluginKeyTooLong, map[string]any{"Max": 30})
			}
			if _, duplicate := bound[key]; duplicate {
				return i18n.NewError(i18n.MsgChannelTaskPluginBoundTwice, map[string]any{"Key": key})
			}
			plugin, ok := jsplugin.DefaultRegistry.Get(key)
			if !ok {
				return i18n.NewError(i18n.MsgChannelTaskPluginNotRegistered, map[string]any{"Key": key})
			}
			if !plugin.Meta.SupportsUpstream(jsplugin.UpstreamKindNewAPI) {
				return i18n.NewError(i18n.MsgChannelTaskPluginNewAPIUnsupported, map[string]any{"Key": key})
			}
			bound[key] = struct{}{}
		}
	}

	if channel.Type == constant.ChannelTypeNewAPI && strings.TrimSpace(channel.GetBaseURL()) == "" {
		return i18n.NewError(i18n.MsgChannelBaseURLRequired, map[string]any{"Type": "New API"})
	}
	if channel.Type == constant.ChannelTypeVLLM && strings.TrimSpace(channel.GetBaseURL()) == "" {
		return i18n.NewError(i18n.MsgChannelBaseURLRequired, map[string]any{"Type": "vLLM"})
	}
	if channel.Type == constant.ChannelTypeSGLang && strings.TrimSpace(channel.GetBaseURL()) == "" {
		return i18n.NewError(i18n.MsgChannelBaseURLRequired, map[string]any{"Type": "SGLang"})
	}

	// 如果是添加操作，检查 channel 和 key 是否为空
	if isAdd {
		if channel.Key == "" {
			if !service.ChannelSupportsPluginLogin(channel) {
				return i18n.NewError(i18n.MsgChannelKeyRequired, nil)
			}
		}
		if err := service.CheckSubmittedPluginCredentials(channel.Type, channel.GetSetting().TaskPluginKey, channel.Key, ""); err != nil {
			return err
		}

		// 检查模型名称长度是否超过 255
		for _, m := range channel.GetModels() {
			if len(m) > 255 {
				return i18n.NewError(i18n.MsgChannelModelNameTooLong, map[string]any{"Model": m})
			}
		}
	}

	// VertexAI 特殊校验
	if channel.Type == constant.ChannelTypeVertexAi {
		if channel.Other == "" {
			return i18n.NewError(i18n.MsgChannelVertexRegionRequired, nil)
		}

		regionMap, err := common.StrToMap(channel.Other)
		if err != nil {
			return i18n.NewError(i18n.MsgChannelVertexRegionInvalidJSON, nil)
		}

		if regionMap["default"] == nil {
			return i18n.NewError(i18n.MsgChannelVertexRegionDefaultRequired, nil)
		}

		switch channel.GetOtherSettings().VertexAPIVersion {
		case "", "v1", "v1beta1":
		default:
			return common.NewMessage("Vertex AI API version must be v1 or v1beta1")
		}
	}

	// Codex OAuth key validation (optional, only when JSON object is provided)
	if channel.Type == constant.ChannelTypeCodex {
		trimmedKey := strings.TrimSpace(channel.Key)
		if isAdd || trimmedKey != "" {
			if !strings.HasPrefix(trimmedKey, "{") {
				return i18n.NewError(i18n.MsgChannelCodexKeyInvalidJSON, nil)
			}
			var keyMap map[string]any
			if err := common.Unmarshal([]byte(trimmedKey), &keyMap); err != nil {
				return i18n.NewError(i18n.MsgChannelCodexKeyInvalidJSON, nil)
			}
			if v, ok := keyMap["access_token"]; !ok || v == nil || strings.TrimSpace(fmt.Sprintf("%v", v)) == "" {
				return i18n.NewError(i18n.MsgCodexAccessTokenRequired, nil)
			}
			if v, ok := keyMap["account_id"]; !ok || v == nil || strings.TrimSpace(fmt.Sprintf("%v", v)) == "" {
				return i18n.NewError(i18n.MsgCodexAccountIdRequired, nil)
			}
		}
	}

	return nil
}

func RefreshCodexChannelCredential(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgChannelIdFormatError)
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	oauthKey, ch, err := service.RefreshCodexChannelCredential(ctx, channelId, service.CodexCredentialRefreshOptions{ResetCaches: true})
	if err != nil {
		common.SysError("failed to refresh codex channel credential: " + err.Error())
		common.ApiErrorI18n(c, i18n.MsgChannelRefreshCredentialFailed)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": common.TranslateMessage(c, i18n.MsgChannelCredentialRefreshed),
		"data": gin.H{
			"expires_at":   oauthKey.Expired,
			"last_refresh": oauthKey.LastRefresh,
			"account_id":   oauthKey.AccountID,
			"email":        oauthKey.Email,
			"channel_id":   ch.Id,
			"channel_type": ch.Type,
			"channel_name": ch.Name,
		},
	})
}

type AddChannelRequest struct {
	Mode                      string                `json:"mode"`
	MultiKeyMode              constant.MultiKeyMode `json:"multi_key_mode"`
	BatchAddSetKeyPrefix2Name bool                  `json:"batch_add_set_key_prefix_2_name"`
	Channel                   *model.Channel        `json:"channel"`
}

func getVertexArrayKeys(c *gin.Context, keys string) ([]string, []int, error) {
	if keys == "" {
		return nil, nil, nil
	}
	var keyArray []any
	err := common.Unmarshal([]byte(keys), &keyArray)
	if err != nil {
		return nil, nil, errors.New(i18n.T(c, i18n.MsgChannelVertexBatchKeysInvalid))
	}
	cleanKeys := make([]string, 0, len(keyArray))
	inputIndices := make([]int, 0, len(keyArray))
	for i, key := range keyArray {
		var keyStr string
		switch v := key.(type) {
		case string:
			keyStr = strings.TrimSpace(v)
		default:
			bytes, err := common.Marshal(v)
			if err != nil {
				return nil, nil, errors.New(i18n.T(c, i18n.MsgChannelVertexKeyEncodeFailed))
			}
			keyStr = string(bytes)
		}
		if keyStr != "" {
			cleanKeys = append(cleanKeys, keyStr)
			inputIndices = append(inputIndices, i)
		}
	}
	if len(cleanKeys) == 0 {
		return nil, nil, errors.New(i18n.T(c, i18n.MsgChannelVertexKeysEmpty))
	}
	return cleanKeys, inputIndices, nil
}

func AddChannel(c *gin.Context) {
	addChannelRequest := AddChannelRequest{}
	err := c.ShouldBindJSON(&addChannelRequest)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if err := model.ValidateChannelAggregateLink(addChannelRequest.Channel); err != nil {
		common.ApiError(c, err)
		return
	}
	// Binding a plugin needs the same permission on a New API channel as the
	// type-61 channel dedicated to it.
	if addChannelRequest.Channel != nil &&
		(addChannelRequest.Channel.Type == constant.ChannelTypeTaskPlugin || len(addChannelRequest.Channel.GetSetting().TaskPluginBindings()) > 0) &&
		!authz.Can(c.GetInt("id"), c.GetInt("role"), authz.TaskPluginBind) {
		common.ApiErrorI18n(c, i18n.MsgChannelTaskPluginBindPermissionRequired)
		return
	}

	baseURLFromPluginDefault := addChannelRequest.Channel != nil &&
		addChannelRequest.Channel.Type == constant.ChannelTypeTaskPlugin &&
		(addChannelRequest.Channel.BaseURL == nil || strings.TrimSpace(*addChannelRequest.Channel.BaseURL) == "")
	// 使用统一的校验函数
	if err := validateChannel(addChannelRequest.Channel, true); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": common.ErrorMessage(c, err),
		})
		return
	}
	if err := checkPluginChannelKeys(c, addChannelRequest.Channel, addChannelRequest.Channel.Key, ""); err != nil {
		common.ApiError(c, err)
		return
	}

	// A channel of a plugin that logs in may start without a key and wait for
	// a login; batch mode makes one channel per key, so it still needs keys.
	keyless := strings.TrimSpace(addChannelRequest.Channel.Key) == "" && service.ChannelSupportsPluginLogin(addChannelRequest.Channel)
	if keyless && addChannelRequest.Mode == "batch" {
		common.ApiError(c, fmt.Errorf("channel cannot be empty"))
		return
	}

	addChannelRequest.Channel.CreatedTime = common.GetTimestamp()
	keys := make([]string, 0)
	inputIndices := make([]int, 0)
	switch addChannelRequest.Mode {
	case "multi_to_single":
		addChannelRequest.Channel.ChannelInfo.IsMultiKey = true
		addChannelRequest.Channel.ChannelInfo.MultiKeyMode = addChannelRequest.MultiKeyMode
		if addChannelRequest.Channel.Type == constant.ChannelTypeVertexAi && addChannelRequest.Channel.GetOtherSettings().VertexKeyType != hostdto.VertexKeyTypeAPIKey {
			array, indices, err := getVertexArrayKeys(c, addChannelRequest.Channel.Key)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			addChannelRequest.Channel.ChannelInfo.MultiKeySize = len(array)
			addChannelRequest.Channel.Key = strings.Join(array, "\n")
			inputIndices = indices
		} else {
			cleanKeys := make([]string, 0)
			for i, key := range strings.Split(addChannelRequest.Channel.Key, "\n") {
				if key == "" {
					continue
				}
				key = strings.TrimSpace(key)
				cleanKeys = append(cleanKeys, key)
				inputIndices = append(inputIndices, i)
			}
			addChannelRequest.Channel.ChannelInfo.MultiKeySize = len(cleanKeys)
			addChannelRequest.Channel.Key = strings.Join(cleanKeys, "\n")
		}
		keys = []string{addChannelRequest.Channel.Key}
	case "batch":
		if addChannelRequest.Channel.Type == constant.ChannelTypeVertexAi && addChannelRequest.Channel.GetOtherSettings().VertexKeyType != hostdto.VertexKeyTypeAPIKey {
			// multi json
			keys, inputIndices, err = getVertexArrayKeys(c, addChannelRequest.Channel.Key)
			if err != nil {
				common.ApiError(c, err)
				return
			}
		} else {
			keys = strings.Split(addChannelRequest.Channel.Key, "\n")
			for i := range keys {
				inputIndices = append(inputIndices, i)
			}
		}
	case "single":
		keys = []string{addChannelRequest.Channel.Key}
		inputIndices = []int{0}
	default:
		common.ApiErrorI18n(c, i18n.MsgChannelUnsupportedAddMode)
		return
	}

	channels := make([]model.Channel, 0, len(keys))
	channelInputIndices := make([][]int, 0, len(keys))
	for i, key := range keys {
		if key == "" {
			continue
		}
		localChannel := addChannelRequest.Channel
		localChannel.Key = key
		if addChannelRequest.BatchAddSetKeyPrefix2Name && len(keys) > 1 {
			keyPrefix := localChannel.Key
			if len(localChannel.Key) > 8 {
				keyPrefix = localChannel.Key[:8]
			}
			localChannel.Name = fmt.Sprintf("%s %s", localChannel.Name, keyPrefix)
		}
		channels = append(channels, *localChannel)
		if addChannelRequest.Mode == "multi_to_single" {
			channelInputIndices = append(channelInputIndices, inputIndices)
		} else {
			channelInputIndices = append(channelInputIndices, []int{inputIndices[i]})
		}
	}
	if keyless && len(channels) == 0 {
		addChannelRequest.Channel.Key = ""
		service.PluginLoginNeededStatus(addChannelRequest.Channel)
		channels = append(channels, *addChannelRequest.Channel)
		channelInputIndices = append(channelInputIndices, nil)
	}
	err = model.BatchInsertChannels(channels)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	createAudit := map[string]any{
		"name":  addChannelRequest.Channel.Name,
		"type":  addChannelRequest.Channel.Type,
		"count": len(channels),
		"rate_limits": gin.H{
			"rpm_limit":         addChannelRequest.Channel.RpmLimit,
			"concurrency_limit": addChannelRequest.Channel.ConcurrencyLimit,
		},
		"user_rate_limit_users": addChannelRequest.Channel.UserRateLimits.UserIDs(),
	}
	if baseURLFromPluginDefault {
		createAudit["base_url_source"] = "plugin_default"
	}
	recordManageAudit(c, "channel.create", createAudit)
	ids := make([]int, len(channels))
	results := make([]gin.H, 0, len(inputIndices))
	for i, channel := range channels {
		ids[i] = channel.Id
		for _, inputIndex := range channelInputIndices[i] {
			results = append(results, gin.H{"input_index": inputIndex, "channel_id": channel.Id})
		}
	}
	data := gin.H{"ids": ids, "results": results}
	if len(ids) == 1 {
		data["id"] = ids[0]
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
	return
}

func DeleteChannel(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	channelName := ""
	channelProxy := ""
	deletedChannels, _, err := model.BatchDeleteChannelsWithSnapshots([]int{id})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if len(deletedChannels) > 0 {
		existing := deletedChannels[0]
		channelName = existing.Name
		channelProxy = existing.GetSetting().Proxy
	}
	service.RevokeDeletedChannelCredentials(deletedChannels)
	model.InitChannelCache()
	if len(deletedChannels) == 0 {
		service.ResetProxyClientCache()
	} else {
		service.InvalidateProxyClient(channelProxy)
	}
	recordManageAudit(c, "channel.delete", map[string]any{
		"id":   id,
		"name": channelName,
	})
	closeActiveChannelWebSockets([]int{id})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func DeleteDisabledChannel(c *gin.Context) {
	deletedChannels, rows, err := model.DeleteDisabledChannelsWithSnapshots()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	service.RevokeDeletedChannelCredentials(deletedChannels)
	model.InitChannelCache()
	if rows > 0 {
		service.ResetProxyClientCache()
	}
	recordManageAudit(c, "channel.delete_disabled", map[string]any{
		"count": rows,
	})
	deletedIDs := make([]int, len(deletedChannels))
	for index, channel := range deletedChannels {
		deletedIDs[index] = channel.Id
	}
	closeActiveChannelWebSockets(deletedIDs)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    rows,
	})
	return
}

type ChannelTag struct {
	Tag            string  `json:"tag"`
	NewTag         *string `json:"new_tag"`
	Priority       *int64  `json:"priority"`
	Weight         *uint   `json:"weight"`
	ModelMapping   *string `json:"model_mapping"`
	Models         *string `json:"models"`
	Groups         *string `json:"groups"`
	ParamOverride  *string `json:"param_override"`
	HeaderOverride *string `json:"header_override"`
}

func DisableTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil || channelTag.Tag == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	channels, err := model.GetChannelsByTag(channelTag.Tag, false, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	ids := channelIDsFromChannels(channels)
	err = model.DisableChannelByTag(channelTag.Tag)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.tag_disable", map[string]any{
		"tag": channelTag.Tag,
	})
	closeActiveChannelWebSockets(ids)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func EnableTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil || channelTag.Tag == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	err = model.EnableChannelByTag(channelTag.Tag)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.tag_enable", map[string]any{
		"tag": channelTag.Tag,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func EditTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if channelTag.Tag == "" {
		common.ApiErrorI18n(c, i18n.MsgChannelTagRequired)
		return
	}
	if (channelTag.ParamOverride != nil || channelTag.HeaderOverride != nil) &&
		!authz.Can(c.GetInt("id"), c.GetInt("role"), authz.ChannelSensitiveWrite) {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}
	if channelTag.ParamOverride != nil {
		trimmed := strings.TrimSpace(*channelTag.ParamOverride)
		if trimmed != "" && !json.Valid([]byte(trimmed)) {
			common.ApiErrorI18n(c, i18n.MsgChannelParamOverrideInvalidJson)
			return
		}
		channelTag.ParamOverride = common.GetPointer[string](trimmed)
	}
	if channelTag.HeaderOverride != nil {
		trimmed := strings.TrimSpace(*channelTag.HeaderOverride)
		if trimmed != "" && !json.Valid([]byte(trimmed)) {
			common.ApiErrorI18n(c, i18n.MsgChannelHeaderOverrideInvalidJson)
			return
		}
		channelTag.HeaderOverride = common.GetPointer[string](trimmed)
	}
	err = model.EditChannelByTag(channelTag.Tag, channelTag.NewTag, channelTag.ModelMapping, channelTag.Models, channelTag.Groups, channelTag.Priority, channelTag.Weight, channelTag.ParamOverride, channelTag.HeaderOverride)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.tag_edit", map[string]any{
		"tag": channelTag.Tag,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type ChannelBatch struct {
	Ids []int   `json:"ids"`
	Tag *string `json:"tag"`
}

func DeleteChannelBatch(c *gin.Context) {
	channelBatch := ChannelBatch{}
	err := c.ShouldBindJSON(&channelBatch)
	if err != nil || len(channelBatch.Ids) == 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	deletedChannels, deletedCount, err := model.BatchDeleteChannelsWithSnapshots(channelBatch.Ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	service.RevokeDeletedChannelCredentials(deletedChannels)
	model.InitChannelCache()
	if deletedCount > 0 {
		service.ResetProxyClientCache()
	}
	recordManageAudit(c, "channel.delete_batch", map[string]any{
		"count": deletedCount,
	})
	deletedIDs := make([]int, len(deletedChannels))
	for index, channel := range deletedChannels {
		deletedIDs[index] = channel.Id
	}
	closeActiveChannelWebSockets(deletedIDs)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    deletedCount,
	})
	return
}

type PatchChannel struct {
	model.Channel
	MultiKeyMode *string `json:"multi_key_mode"`
	KeyMode      *string `json:"key_mode"` // 多key模式下密钥覆盖或者追加
}

func materializeAggregateSettingsForChannelUpdate(updated, origin *model.Channel, requestData map[string]any) error {
	if updated == nil || origin == nil || origin.AggregateId == nil {
		return nil
	}
	aggregate := &model.ChannelAggregate{
		Id:             *origin.AggregateId,
		BaseURL:        origin.AggregateBaseURL,
		Proxy:          origin.AggregateProxy,
		ClientPolicy:   origin.AggregateClientPolicy,
		HeaderOverride: origin.AggregateHeaderOverride,
	}
	materialized := *origin
	if err := model.MaterializeAggregateInheritance(&materialized, aggregate); err != nil {
		return err
	}
	if origin.InheritAggregateBaseURL && !updated.InheritAggregateBaseURL && strings.TrimSpace(aggregate.BaseURL) != "" {
		_, baseURLProvided := requestData["base_url"]
		if !baseURLProvided || equalStringPtr(updated.BaseURL, origin.BaseURL) {
			updated.BaseURL = materialized.BaseURL
		}
	}

	if origin.InheritAggregateProxy && !updated.InheritAggregateProxy && strings.TrimSpace(aggregate.Proxy) != "" {
		storedSetting := hostdto.ChannelSettings{}
		if origin.Setting != nil && strings.TrimSpace(*origin.Setting) != "" {
			if err := common.UnmarshalJsonStr(*origin.Setting, &storedSetting); err != nil {
				return err
			}
		}
		updatedSetting := storedSetting
		_, settingProvided := requestData["setting"]
		if settingProvided {
			updatedSetting = hostdto.ChannelSettings{}
			if updated.Setting != nil && strings.TrimSpace(*updated.Setting) != "" {
				if err := common.UnmarshalJsonStr(*updated.Setting, &updatedSetting); err != nil {
					return err
				}
			}
		}
		if !settingProvided || strings.TrimSpace(updatedSetting.Proxy) == strings.TrimSpace(storedSetting.Proxy) {
			updatedSetting.Proxy = aggregate.Proxy
			encoded, err := common.Marshal(updatedSetting)
			if err != nil {
				return err
			}
			updated.Setting = common.GetPointer[string](string(encoded))
		}
	}

	_, settingsProvided := requestData["settings"]
	if origin.InheritAggregateClientPolicy && !updated.InheritAggregateClientPolicy && strings.TrimSpace(aggregate.ClientPolicy) != "" {
		storedOther := origin.GetOtherSettings()
		updatedOther := storedOther
		if settingsProvided {
			updatedOther = updated.GetOtherSettings()
		}
		if !settingsProvided || reflect.DeepEqual(updatedOther.ClientPolicy, storedOther.ClientPolicy) {
			updatedOther.ClientPolicy = materialized.GetOtherSettings().ClientPolicy
			updated.SetOtherSettings(updatedOther)
		}
	}

	if origin.InheritAggregateHeaderOverride && !updated.InheritAggregateHeaderOverride && strings.TrimSpace(aggregate.HeaderOverride) != "" {
		_, headerOverrideProvided := requestData["header_override"]
		headerOverrideUnchanged := equalStringPtr(updated.HeaderOverride, origin.HeaderOverride)
		if headerOverrideProvided && updated.HeaderOverride != nil && origin.HeaderOverride != nil {
			var updatedHeaders, originHeaders map[string]any
			if err := common.UnmarshalJsonStr(*updated.HeaderOverride, &updatedHeaders); err == nil {
				if err := common.UnmarshalJsonStr(*origin.HeaderOverride, &originHeaders); err == nil {
					headerOverrideUnchanged = reflect.DeepEqual(updatedHeaders, originHeaders)
				}
			}
		}
		if !headerOverrideProvided || headerOverrideUnchanged {
			updated.HeaderOverride = materialized.HeaderOverride
		}
	}
	return nil
}

type ChannelStatusRequest struct {
	Status int `json:"status"`
}

type ChannelStatusBatchRequest struct {
	Ids    []int `json:"ids"`
	Status int   `json:"status"`
}

func UpdateChannel(c *gin.Context) {
	channel := PatchChannel{}
	rawBody, err := c.GetRawData()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := common.Unmarshal(rawBody, &channel); err != nil {
		common.ApiError(c, err)
		return
	}
	var requestData map[string]any
	if err := common.Unmarshal(rawBody, &requestData); err != nil {
		common.ApiError(c, err)
		return
	}
	if _, ok := requestData["status"]; ok {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	clearChannelReadOnlyFields(&channel, requestData)

	if channel.Type == constant.ChannelTypeTaskPlugin &&
		!authz.Can(c.GetInt("id"), c.GetInt("role"), authz.TaskPluginBind) {
		common.ApiErrorI18n(c, i18n.MsgChannelTaskPluginBindPermissionRequired)
		return
	}
	originChannel, err := model.GetChannelById(channel.Id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.MigrateLegacyChannelUpstreamModelState(originChannel); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.StripLegacyChannelUpstreamModelStateFields(originChannel); err != nil {
		common.ApiError(c, err)
		return
	}
	if _, aggregateProvided := requestData["aggregate_id"]; !aggregateProvided {
		channel.AggregateId = originChannel.AggregateId
	}
	if _, inheritProvided := requestData["inherit_aggregate_base_url"]; !inheritProvided {
		channel.InheritAggregateBaseURL = originChannel.InheritAggregateBaseURL
	}
	if _, inheritProxyProvided := requestData["inherit_aggregate_proxy"]; !inheritProxyProvided {
		channel.InheritAggregateProxy = originChannel.InheritAggregateProxy
	}
	if _, inheritPolicyProvided := requestData["inherit_aggregate_client_policy"]; !inheritPolicyProvided {
		channel.InheritAggregateClientPolicy = originChannel.InheritAggregateClientPolicy
	}
	if _, inheritHeaderProvided := requestData["inherit_aggregate_header_override"]; !inheritHeaderProvided {
		channel.InheritAggregateHeaderOverride = originChannel.InheritAggregateHeaderOverride
	}
	if channel.AggregateId == nil {
		channel.InheritAggregateBaseURL = false
		channel.InheritAggregateProxy = false
		channel.InheritAggregateClientPolicy = false
		channel.InheritAggregateHeaderOverride = false
	}
	if err := materializeAggregateSettingsForChannelUpdate(&channel.Channel, originChannel, requestData); err != nil {
		common.ApiError(c, err)
		return
	}

	baseURLFromPluginDefault := channel.Type == constant.ChannelTypeTaskPlugin &&
		(channel.BaseURL == nil || strings.TrimSpace(*channel.BaseURL) == "")
	// 使用统一的校验函数
	if err := validateChannel(&channel.Channel, false); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": common.ErrorMessage(c, err),
		})
		return
	}
	// Preserve existing ChannelInfo to ensure multi-key channels keep correct state even if the client does not send ChannelInfo in the request.
	originProxy := originChannel.GetSetting().Proxy
	// A partial edit (models-only save, inline priority or weight change, ...) carries
	// no settings field. validateChannel already ran above and normalized that absent
	// value into a generated default policy, so keep the stored settings instead of
	// overwriting them: an advanced_custom channel needs advanced_custom to serve any
	// request at all, and its routes are exactly what such an edit would drop.
	canWriteSensitive := authz.Can(c.GetInt("id"), c.GetInt("role"), authz.ChannelSensitiveWrite)
	if value, provided := requestData["settings"]; !provided || value == nil {
		channel.OtherSettings = originChannel.OtherSettings
	}
	if !canWriteSensitive {
		if err := preserveUnspecifiedSensitivePromptReplacements(&channel, originChannel, requestData); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	_, rpmLimitProvided := requestData["rpm_limit"]
	_, concurrencyLimitProvided := requestData["concurrency_limit"]
	if !rpmLimitProvided {
		channel.RpmLimit = originChannel.RpmLimit
	}
	if !concurrencyLimitProvided {
		channel.ConcurrencyLimit = originChannel.ConcurrencyLimit
	}
	if _, userRateLimitsProvided := requestData["user_rate_limits"]; !userRateLimitsProvided {
		channel.UserRateLimits = originChannel.UserRateLimits
	}
	if _, scheduleProvided := requestData["schedule"]; !scheduleProvided {
		channel.Schedule = originChannel.Schedule
	}
	if err := materializeAggregateSettingsForChannelUpdate(&channel.Channel, originChannel, requestData); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.ValidateChannelAggregateLink(&channel.Channel); err != nil {
		common.ApiError(c, err)
		return
	}
	proxyChanged := false
	_, settingProvided := requestData["setting"]
	if settingProvided || !equalIntPtr(channel.AggregateId, originChannel.AggregateId) || channel.InheritAggregateProxy != originChannel.InheritAggregateProxy {
		newProxy, _ := service.NormalizeProxyURL(channel.GetSetting().Proxy)
		normalizedOriginProxy, originProxyErr := service.NormalizeProxyURL(originProxy)
		proxyChanged = originProxyErr != nil || normalizedOriginProxy != newProxy
	}
	// Changing which plugins a channel binds needs the bind permission on any
	// channel type; resubmitting an unchanged New API binding list does not, so
	// administrators without it can still edit the rest of a gateway channel.
	if settingProvided &&
		!slices.Equal(channel.GetSetting().TaskPluginBindings(), originChannel.GetSetting().TaskPluginBindings()) &&
		!authz.Can(c.GetInt("id"), c.GetInt("role"), authz.TaskPluginBind) {
		common.ApiErrorI18n(c, i18n.MsgChannelTaskPluginBindPermissionRequired)
		return
	}

	// Always copy the original ChannelInfo so that fields like IsMultiKey and MultiKeySize are retained.
	channel.ChannelInfo = originChannel.ChannelInfo

	if err := model.StripLegacyChannelUpstreamModelStateFields(&channel.Channel); err != nil {
		common.ApiError(c, err)
		return
	}
	if channelHasSensitiveChanges(&channel, originChannel, requestData) && !canWriteSensitive {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	// If the request explicitly specifies a new MultiKeyMode, apply it on top of the original info.
	if channel.MultiKeyMode != nil && *channel.MultiKeyMode != "" {
		channel.ChannelInfo.MultiKeyMode = constant.MultiKeyMode(*channel.MultiKeyMode)
	}

	// nextKey is the key the edit sets on a stored key: a submitted key replaces
	// it, and an empty one keeps it.
	nextKey := func(stored string) (string, error) { return channel.Key, nil }
	if channel.KeyMode != nil && *channel.KeyMode == "append" && channel.ChannelInfo.IsMultiKey {
		// 追加模式：将新密钥添加到现有密钥列表
		nextKey = func(stored string) (string, error) {
			if stored == "" {
				return channel.Key, nil
			}
			var newKeys []string
			var existingKeys []string

			// 解析现有密钥
			if strings.HasPrefix(strings.TrimSpace(stored), "[") {
				// JSON数组格式
				var arr []json.RawMessage
				if err := common.Unmarshal([]byte(strings.TrimSpace(stored)), &arr); err == nil {
					existingKeys = make([]string, len(arr))
					for i, v := range arr {
						existingKeys[i] = string(v)
					}
				}
			} else {
				// 换行分隔格式
				existingKeys = strings.Split(strings.Trim(stored, "\n"), "\n")
			}

			// 处理 Vertex AI 的特殊情况
			if channel.Type == constant.ChannelTypeVertexAi && channel.GetOtherSettings().VertexKeyType != hostdto.VertexKeyTypeAPIKey {
				// 尝试解析新密钥为JSON数组
				if strings.HasPrefix(strings.TrimSpace(channel.Key), "[") {
					array, _, err := getVertexArrayKeys(c, channel.Key)
					if err != nil {
						return "", common.NewMessage("Failed to parse appended keys: {{error}}", map[string]any{"error": err.Error()})
					}
					newKeys = array
				} else {
					// 单个JSON密钥
					newKeys = strings.Split(channel.Key, "\n")
				}
			} else {
				// 普通渠道的处理
				inputKeys := strings.SplitSeq(channel.Key, "\n")
				for key := range inputKeys {
					key = strings.TrimSpace(key)
					if key != "" {
						newKeys = append(newKeys, key)
					}
				}
			}

			seen := make(map[string]struct{}, len(existingKeys)+len(newKeys))
			for _, key := range existingKeys {
				normalized := strings.TrimSpace(key)
				if normalized == "" {
					continue
				}
				seen[normalized] = struct{}{}
			}
			dedupedNewKeys := make([]string, 0, len(newKeys))
			for _, key := range newKeys {
				normalized := strings.TrimSpace(key)
				if normalized == "" {
					continue
				}
				if _, ok := seen[normalized]; ok {
					continue
				}
				seen[normalized] = struct{}{}
				dedupedNewKeys = append(dedupedNewKeys, normalized)
			}

			allKeys := append(existingKeys, dedupedNewKeys...)
			return strings.Join(allKeys, "\n"), nil
		}
	}
	requestedKey, err := nextKey(originChannel.Key)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// An edit that leaves the key as it read it writes no key, so it cannot put
	// back a credential a refresh replaced meanwhile.
	keyRequested := requestedKey != "" && requestedKey != originChannel.Key
	keyChanged := false
	// A type or setting left out keeps the stored one.
	keptKey, keptType, keptPluginKey := originChannel.Key, channel.Type, channel.GetSetting().TaskPluginKey
	if keyRequested {
		keptKey = requestedKey
	}
	if keptType == 0 {
		keptType = originChannel.Type
	}
	if !settingProvided {
		keptPluginKey = originChannel.GetSetting().TaskPluginKey
	}
	if err := service.CheckSubmittedPluginCredentials(keptType, keptPluginKey, keptKey, originChannel.Key); err != nil {
		common.ApiError(c, err)
		return
	}
	// validateChannel checks the plugin config of a request that names type
	// 61; settings sent without the type are checked against the kept plugin.
	if channel.Type == 0 && keptType == constant.ChannelTypeTaskPlugin && channel.OtherSettings != "" {
		if plugin, ok := jsplugin.DefaultRegistry.Get(strings.TrimSpace(keptPluginKey)); ok {
			if err := normalizePluginConfig(&channel.Channel, plugin); err != nil {
				common.ApiError(c, err)
				return
			}
		}
	}
	if keyRequested && keptType == constant.ChannelTypeTaskPlugin {
		checked := channel.Channel
		checked.Type = keptType
		checked.SetSetting(hostdto.ChannelSettings{TaskPluginKey: keptPluginKey})
		if checked.OtherSettings == "" {
			checked.OtherSettings = originChannel.OtherSettings
		}
		if checked.BaseURL == nil {
			checked.BaseURL = originChannel.BaseURL
		}
		if err := checkPluginChannelKeys(c, &checked, keptKey, originChannel.Key); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	var keyBefore, keyAfter string
	var keyMutation func(stored *model.Channel) error
	if keyRequested {
		keyMutation = func(stored *model.Channel) error {
			next, err := nextKey(stored.Key)
			if err != nil {
				return err
			}
			if err := service.CheckSubmittedPluginCredentials(keptType, keptPluginKey, next, stored.Key); err != nil {
				return err
			}
			keyBefore, stored.Key = stored.Key, next
			return nil
		}
	}
	err = channel.UpdateWithAggregateLinkAndNullableLimitsAndKeyMutation(rpmLimitProvided, concurrencyLimitProvided, keyMutation)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if _, scheduleProvided := requestData["schedule"]; scheduleProvided {
		if _, clearErr := model.ClearChannelScheduleOverride(channel.Id); clearErr != nil {
			common.SysLog(common.LogText("failed to clear manual schedule override: channel_id=%d, error=%v", channel.Id, clearErr))
		}
	}
	if keyRequested {
		keyAfter = channel.Key
		keyChanged = keyBefore != keyAfter
	}
	if err := model.HydrateChannelAggregateSnapshots([]*model.Channel{&channel.Channel}); err != nil {
		common.ApiError(c, err)
		return
	}
	channel.PopulateScheduleStateAt(time.Now())
	model.InitChannelCache()
	if proxyChanged {
		service.InvalidateProxyClient(originProxy)
	}
	if keyChanged {
		service.RevokeRemovedChannelCredentials(originChannel, keyBefore, keyAfter)
	}
	// 记录变更的字段名（语言无关的字段标识），密钥仅记录"已更换"绝不记录内容。
	changedFields := make([]string, 0)
	if channel.Models != originChannel.Models {
		changedFields = append(changedFields, "models")
	}
	if channel.Group != originChannel.Group {
		changedFields = append(changedFields, "group")
	}
	if channel.Type != originChannel.Type {
		changedFields = append(changedFields, "type")
	}
	if !equalStringPtr(channel.BaseURL, originChannel.BaseURL) {
		changedFields = append(changedFields, "base_url")
	}
	if !equalIntPtr(channel.AggregateId, originChannel.AggregateId) {
		changedFields = append(changedFields, "aggregate_id")
	}
	if channel.InheritAggregateBaseURL != originChannel.InheritAggregateBaseURL {
		changedFields = append(changedFields, "inherit_aggregate_base_url")
	}
	if channel.InheritAggregateProxy != originChannel.InheritAggregateProxy {
		changedFields = append(changedFields, "inherit_aggregate_proxy")
	}
	if channel.InheritAggregateClientPolicy != originChannel.InheritAggregateClientPolicy {
		changedFields = append(changedFields, "inherit_aggregate_client_policy")
	}
	if channel.InheritAggregateHeaderOverride != originChannel.InheritAggregateHeaderOverride {
		changedFields = append(changedFields, "inherit_aggregate_header_override")
	}
	if keyChanged {
		changedFields = append(changedFields, "key")
	}
	if !equalIntPtr(channel.RpmLimit, originChannel.RpmLimit) {
		changedFields = append(changedFields, "rpm_limit")
	}
	if !equalIntPtr(channel.ConcurrencyLimit, originChannel.ConcurrencyLimit) {
		changedFields = append(changedFields, "concurrency_limit")
	}
	if !channel.UserRateLimits.Equal(originChannel.UserRateLimits) {
		changedFields = append(changedFields, "user_rate_limits")
	}
	updateAudit := map[string]any{
		"id":             channel.Id,
		"name":           channel.Name,
		"changed_fields": changedFields,
		"rate_limits": gin.H{
			"rpm_limit":         channel.RpmLimit,
			"concurrency_limit": channel.ConcurrencyLimit,
		},
		"user_rate_limit_users": channel.UserRateLimits.UserIDs(),
	}
	if baseURLFromPluginDefault {
		updateAudit["base_url_source"] = "plugin_default"
	}
	recordManageAudit(c, "channel.update", updateAudit)
	channel.Key = ""
	if err := model.HydrateChannelUpstreamModelSettingsForResponse([]*model.Channel{&channel.Channel}); err != nil {
		common.ApiError(c, err)
		return
	}
	if !canWriteSensitive {
		redactChannelSensitivePromptReplacements(&channel.Channel)
	}
	model.HydrateChannelUserRateLimitUsernames(&channel.Channel)
	channel.Channel = channelForReader(&channel.Channel, canWriteSensitive).Channel
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    channel,
	})
	return
}

func UpdateChannelStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req := ChannelStatusRequest{}
	if err := c.ShouldBindJSON(&req); err != nil || !isManageableChannelStatus(req.Status) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var changed bool
	if req.Status == common.ChannelStatusEnabled {
		changed, err = model.ResetChannelDisableState(id, time.Now())
		if err != nil {
			common.ApiError(c, err)
			return
		}
	} else {
		changed = model.UpdateChannelStatus(id, "", req.Status, "manual operation")
	}
	if changed {
		model.InitChannelCache()
		if req.Status != common.ChannelStatusEnabled {
			closeActiveChannelWebSockets([]int{id})
		}
	}
	recordManageAudit(c, "channel.status_update", map[string]any{
		"id":      id,
		"status":  req.Status,
		"changed": changed,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    changed,
	})
}

func BatchUpdateChannelStatus(c *gin.Context) {
	req := ChannelStatusBatchRequest{}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Ids) == 0 || !isManageableChannelStatus(req.Status) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	changedIDs := make([]int, 0, len(req.Ids))
	for _, id := range req.Ids {
		var changed bool
		if req.Status == common.ChannelStatusEnabled {
			var resetErr error
			changed, resetErr = model.ResetChannelDisableState(id, time.Now())
			if resetErr != nil {
				common.ApiError(c, resetErr)
				return
			}
		} else {
			changed = model.UpdateChannelStatus(id, "", req.Status, "manual batch operation")
		}
		if changed {
			changedIDs = append(changedIDs, id)
		}
	}
	changedCount := len(changedIDs)
	if changedCount > 0 {
		model.InitChannelCache()
		if req.Status != common.ChannelStatusEnabled {
			closeActiveChannelWebSockets(changedIDs)
		}
	}
	recordManageAudit(c, "channel.status_update_batch", map[string]any{
		"count":  changedCount,
		"total":  len(req.Ids),
		"status": req.Status,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    changedCount,
	})
}

func isManageableChannelStatus(status int) bool {
	return status == common.ChannelStatusEnabled || status == common.ChannelStatusManuallyDisabled
}

type ChannelModelStatusRequest struct {
	Group    string `json:"group"`
	Model    string `json:"model"`
	Disabled bool   `json:"disabled"`
	Reason   string `json:"reason"`
}

// channelServesModel guards model-level enable/disable against typos and stale
// clients: the (group, model) must exist on the channel today.
func channelServesModel(channel *model.Channel, group string, modelName string) bool {
	modelOK := false
	for _, served := range channel.GetModels() {
		if strings.TrimSpace(served) == modelName {
			modelOK = true
			break
		}
	}
	if !modelOK {
		return false
	}
	if group == "" {
		return true
	}
	for _, served := range channel.GetGroups() {
		if strings.TrimSpace(served) == group {
			return true
		}
	}
	return false
}

// UpdateChannelModelStatus enables or disables a single (group, model) on a
// channel without touching the channel-level status.
func UpdateChannelModelStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	req := ChannelModelStatusRequest{}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	group := strings.TrimSpace(req.Group)
	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	channel, err := model.GetChannelById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !channelServesModel(channel, group, modelName) {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if req.Disabled {
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "manual operation"
		}
		service.DisableChannelModel(id, group, modelName, reason, hostdto.DisabledModelSourceManual)
	} else {
		service.EnableChannelModel(id, group, modelName)
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.model_status_update", map[string]any{
		"id":       id,
		"group":    group,
		"model":    modelName,
		"disabled": req.Disabled,
	})
	updated, err := model.GetChannelById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"disabled_models": updated.GetDisabledModels(),
		},
	})
}

// equalStringPtr 比较两个 *string 是否相等（均为 nil 视为相等）。
func equalStringPtr(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

type fetchModelsRequest struct {
	ChannelID                      int     `json:"channel_id"`
	BaseURL                        *string `json:"base_url"`
	Type                           int     `json:"type"`
	Key                            string  `json:"key"`
	TaskPluginKey                  string  `json:"task_plugin_key"`
	AdvancedCustom                 *string `json:"advanced_custom"`
	HeaderOverride                 *string `json:"header_override"`
	Proxy                          *string `json:"proxy"`
	AggregateID                    *int    `json:"aggregate_id"`
	InheritAggregateBaseURL        bool    `json:"inherit_aggregate_base_url"`
	InheritAggregateProxy          bool    `json:"inherit_aggregate_proxy"`
	InheritAggregateHeaderOverride bool    `json:"inherit_aggregate_header_override"`
}

func buildAdvancedCustomModelPreviewChannel(req fetchModelsRequest) (*model.Channel, error) {
	var channel *model.Channel
	if req.ChannelID > 0 {
		savedChannel, err := model.GetChannelById(req.ChannelID, true)
		if err != nil {
			return nil, err
		}
		if savedChannel.Type != constant.ChannelTypeAdvancedCustom {
			return nil, fmt.Errorf("channel %d is not an advanced custom channel", req.ChannelID)
		}
		channel = savedChannel
	} else {
		key := strings.TrimSpace(req.Key)
		if key != "" {
			key = strings.Split(key, "\n")[0]
		}
		channel = &model.Channel{
			Type: req.Type,
			Key:  key,
		}
	}

	if channel.Type != constant.ChannelTypeAdvancedCustom {
		return nil, fmt.Errorf("channel type must be advanced custom")
	}
	if req.AggregateID != nil && *req.AggregateID > 0 {
		channel.AggregateId = req.AggregateID
	} else if req.AggregateID != nil && *req.AggregateID == 0 {
		channel.AggregateId = nil
	}
	channel.InheritAggregateBaseURL = req.InheritAggregateBaseURL
	channel.InheritAggregateProxy = req.InheritAggregateProxy
	channel.InheritAggregateHeaderOverride = req.InheritAggregateHeaderOverride
	if channel.AggregateId == nil {
		channel.InheritAggregateBaseURL = false
		channel.InheritAggregateProxy = false
		channel.InheritAggregateHeaderOverride = false
	}
	if err := model.ValidateChannelAggregateLink(channel); err != nil {
		return nil, err
	}
	if req.BaseURL != nil {
		baseURL := strings.TrimSpace(*req.BaseURL)
		channel.BaseURL = &baseURL
	}

	settings := channel.GetOtherSettings()
	if req.AdvancedCustom != nil {
		rawConfig := strings.TrimSpace(*req.AdvancedCustom)
		if rawConfig == "" {
			return nil, fmt.Errorf("advanced_custom is required")
		}
		var config hostdto.AdvancedCustomConfig
		if err := common.UnmarshalJsonStr(rawConfig, &config); err != nil {
			return nil, err
		}
		settings.AdvancedCustom = &config
	} else if req.ChannelID <= 0 {
		return nil, fmt.Errorf("advanced_custom is required")
	}
	channel.SetOtherSettings(settings)

	if req.HeaderOverride != nil {
		rawHeaderOverride := strings.TrimSpace(*req.HeaderOverride)
		if rawHeaderOverride != "" {
			var headerOverride map[string]any
			if err := common.UnmarshalJsonStr(rawHeaderOverride, &headerOverride); err != nil {
				return nil, fmt.Errorf("header_override must be a JSON object: %w", err)
			}
		}
		channel.HeaderOverride = &rawHeaderOverride
	}
	if req.Proxy != nil {
		channelSettings := channel.GetSetting()
		channelSettings.Proxy = strings.TrimSpace(*req.Proxy)
		channel.SetSetting(channelSettings)
	}

	if err := validateChannel(channel, false); err != nil {
		return nil, err
	}
	return channel, nil
}

// checkPluginChannelKeys runs the checkKey of a task plugin channel's plugin
// on the key lines an administrator typed in: those of key that storedKey
// does not hold.
func checkPluginChannelKeys(c *gin.Context, channel *model.Channel, key, storedKey string) error {
	if channel == nil || channel.Type != constant.ChannelTypeTaskPlugin {
		return nil
	}
	plugin, ok := jsplugin.DefaultRegistry.Get(channel.GetSetting().TaskPluginKey)
	if !ok {
		return nil
	}
	config := plugin.ChannelConfigFor(channel.GetOtherSettings().PluginConfig)
	return service.CheckPluginKeys(c.Request.Context(), plugin, channel.GetBaseURL(), config, key, storedKey, i18n.StatedLang(c))
}

// applyTaskPluginModelPreview sets up an unsaved task plugin channel for a
// model list preview as the Advanced Custom preview does: the plugin's
// meta.baseUrl stands in for an empty base URL, and the form's header
// override and proxy apply.
func applyTaskPluginModelPreview(channel *model.Channel, req fetchModelsRequest) error {
	pluginKey := strings.TrimSpace(req.TaskPluginKey)
	settings := hostdto.ChannelSettings{TaskPluginKey: pluginKey}
	if req.Proxy != nil {
		settings.Proxy = strings.TrimSpace(*req.Proxy)
	}
	channel.SetSetting(settings)
	if channel.GetBaseURL() == "" {
		if plugin, ok := jsplugin.DefaultRegistry.Get(pluginKey); ok && plugin.Meta.BaseURL != "" {
			baseURL := plugin.Meta.BaseURL
			channel.BaseURL = &baseURL
		}
	}
	if req.HeaderOverride != nil {
		rawHeaderOverride := strings.TrimSpace(*req.HeaderOverride)
		if rawHeaderOverride != "" {
			var headerOverride map[string]any
			if err := common.UnmarshalJsonStr(rawHeaderOverride, &headerOverride); err != nil {
				return fmt.Errorf("header_override must be a JSON object: %w", err)
			}
		}
		channel.HeaderOverride = &rawHeaderOverride
	}
	return nil
}

func FetchModels(c *gin.Context) {
	var req fetchModelsRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgInvalidParams),
		})
		return
	}

	var channel *model.Channel
	if req.Type == constant.ChannelTypeAdvancedCustom || req.ChannelID > 0 {
		var err error
		channel, err = buildAdvancedCustomModelPreviewChannel(req)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": common.ErrorMessage(c, err),
			})
			return
		}
	} else {
		baseURL := ""
		if req.BaseURL != nil {
			baseURL = strings.TrimSpace(*req.BaseURL)
		}
		if baseURL == "" {
			baseURL = constant.GetChannelBaseURL(req.Type)
		}

		key := strings.TrimSpace(req.Key)
		if req.Type != constant.ChannelTypeCodex {
			key = strings.Split(key, "\n")[0]
		}
		channel = &model.Channel{
			Type:                           req.Type,
			Key:                            key,
			BaseURL:                        &baseURL,
			AggregateId:                    req.AggregateID,
			InheritAggregateBaseURL:        req.InheritAggregateBaseURL,
			InheritAggregateProxy:          req.InheritAggregateProxy,
			InheritAggregateHeaderOverride: req.InheritAggregateHeaderOverride,
		}
		if channel.AggregateId != nil && *channel.AggregateId <= 0 {
			channel.AggregateId = nil
		}
		if channel.AggregateId == nil {
			channel.InheritAggregateBaseURL = false
			channel.InheritAggregateProxy = false
			channel.InheritAggregateHeaderOverride = false
		}
		if err := model.ValidateChannelAggregateLink(channel); err != nil {
			common.ApiError(c, err)
			return
		}
		if req.Proxy != nil {
			channelSettings := channel.GetSetting()
			channelSettings.Proxy = strings.TrimSpace(*req.Proxy)
			channel.SetSetting(channelSettings)
		}
		if req.HeaderOverride != nil {
			rawHeaderOverride := strings.TrimSpace(*req.HeaderOverride)
			channel.HeaderOverride = &rawHeaderOverride
		}
		if req.Type == constant.ChannelTypeTaskPlugin {
			if err := applyTaskPluginModelPreview(channel, req); err != nil {
				common.ApiError(c, err)
				return
			}
		}
	}

	models, err := fetchChannelUpstreamModelIDs(channel)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgModelFetchUpstreamListFailed, map[string]any{"Error": common.ErrorMessage(c, err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    models,
	})
}

func BatchSetChannelTag(c *gin.Context) {
	channelBatch := ChannelBatch{}
	err := c.ShouldBindJSON(&channelBatch)
	if err != nil || len(channelBatch.Ids) == 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	err = model.BatchSetChannelTag(channelBatch.Ids, channelBatch.Tag)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.tag_batch_set", map[string]any{
		"count": len(channelBatch.Ids),
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    len(channelBatch.Ids),
	})
	return
}

func GetTagModels(c *gin.Context) {
	tag := c.Query("tag")
	if tag == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelTagRequired),
		})
		return
	}

	channels, err := model.GetChannelsByTag(tag, false, false) // idSort=false, selectAll=false
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	var longestModels string
	maxLength := 0

	// Find the longest models string among all channels with the given tag
	for _, channel := range channels {
		if channel.Models != "" {
			currentModels := strings.Split(channel.Models, ",")
			if len(currentModels) > maxLength {
				maxLength = len(currentModels)
				longestModels = channel.Models
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    longestModels,
	})
	return
}

// CopyChannel handles cloning an existing channel with its key.
// POST /api/channel/copy/:id
// Optional query params:
//
//	suffix         - string appended to the original name (default "_copy")
//	reset_balance  - bool, when true will reset balance & used_quota to 0 (default true)
func CopyChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidId)
		return
	}

	suffix := c.DefaultQuery("suffix", "_copy")
	resetBalance := true
	if rbStr := c.DefaultQuery("reset_balance", "true"); rbStr != "" {
		if v, err := strconv.ParseBool(rbStr); err == nil {
			resetBalance = v
		}
	}

	// fetch original channel with key
	origin, err := model.GetChannelById(id, true)
	if err != nil {
		common.SysError("failed to get channel by id: " + err.Error())
		common.ApiErrorI18n(c, i18n.MsgChannelGetInfoFailed)
		return
	}
	if (origin.Type == constant.ChannelTypeTaskPlugin || len(origin.GetSetting().TaskPluginBindings()) > 0) &&
		!authz.Can(c.GetInt("id"), c.GetInt("role"), authz.TaskPluginBind) {
		common.ApiErrorI18n(c, i18n.MsgChannelTaskPluginBindPermissionRequired)
		return
	}

	// clone channel
	clone := *origin // shallow copy is sufficient as we will overwrite primitives
	clone.Id = 0     // let DB auto-generate
	clone.CreatedTime = common.GetTimestamp()
	clone.Name = origin.Name + suffix
	clone.TestTime = 0
	clone.ResponseTime = 0
	if resetBalance {
		clone.Balance = 0
		clone.UsedQuota = 0
	}
	aggregateMode := strings.ToLower(strings.TrimSpace(c.DefaultQuery("aggregate_mode", "keep")))
	switch aggregateMode {
	case "", "keep":
		// Keep original aggregate link and inherit flags
	case "detach":
		if clone.AggregateId != nil {
			aggregate := &model.ChannelAggregate{
				Id:             *clone.AggregateId,
				BaseURL:        clone.AggregateBaseURL,
				Proxy:          clone.AggregateProxy,
				ClientPolicy:   clone.AggregateClientPolicy,
				HeaderOverride: clone.AggregateHeaderOverride,
			}
			if err := model.MaterializeAggregateInheritance(&clone, aggregate); err != nil {
				common.SysError("failed to materialize aggregate settings while copying channel: " + err.Error())
				common.ApiErrorI18n(c, i18n.MsgChannelCopyFailed)
				return
			}
		}
		clone.AggregateId = nil
		clone.InheritAggregateBaseURL = false
		clone.InheritAggregateProxy = false
		clone.InheritAggregateClientPolicy = false
		clone.InheritAggregateHeaderOverride = false
	case "assign":
		targetAggregateID, parseErr := strconv.Atoi(strings.TrimSpace(c.Query("aggregate_id")))
		if parseErr != nil || targetAggregateID <= 0 {
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		clone.AggregateId = &targetAggregateID
	default:
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	service.DropPluginCredentials(&clone)

	if err := clone.ValidateSettings(); err != nil {
		common.SysError("failed to validate cloned channel: " + err.Error())
		common.ApiErrorI18n(c, i18n.MsgChannelCopyInvalidSettings)
		return
	}

	// insert
	if err := clone.Insert(); err != nil {
		common.SysError("failed to clone channel: " + err.Error())
		common.ApiErrorI18n(c, i18n.MsgChannelCopyFailed)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "channel.copy", map[string]any{
		"sourceId": id,
		"id":       clone.Id,
		"name":     clone.Name,
	})
	// success
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"id": clone.Id}})
}

// MultiKeyManageRequest represents the request for multi-key management operations
type MultiKeyManageRequest struct {
	ChannelId int    `json:"channel_id"`
	Action    string `json:"action"`              // "disable_key", "enable_key", "delete_key", "delete_disabled_keys", "get_key_status"
	KeyIndex  *int   `json:"key_index,omitempty"` // for disable_key, enable_key, and delete_key actions
	Page      int    `json:"page,omitempty"`      // for get_key_status pagination
	PageSize  int    `json:"page_size,omitempty"` // for get_key_status pagination
	Status    *int   `json:"status,omitempty"`    // for get_key_status filtering: 1=enabled, 2=manual_disabled, 3=auto_disabled, nil=all
}

// MultiKeyStatusResponse represents the response for key status query
type MultiKeyStatusResponse struct {
	Keys       []KeyStatus `json:"keys"`
	Total      int         `json:"total"`
	Page       int         `json:"page"`
	PageSize   int         `json:"page_size"`
	TotalPages int         `json:"total_pages"`
	// Statistics
	EnabledCount        int `json:"enabled_count"`
	ManualDisabledCount int `json:"manual_disabled_count"`
	AutoDisabledCount   int `json:"auto_disabled_count"`
}

type KeyStatus struct {
	Index        int    `json:"index"`
	Status       int    `json:"status"` // 1: enabled, 2: disabled
	DisabledTime int64  `json:"disabled_time,omitempty"`
	Reason       string `json:"reason,omitempty"`
	KeyPreview   string `json:"key_preview"`
}

// ManageMultiKeys handles multi-key management operations
func ManageMultiKeys(c *gin.Context) {
	request := MultiKeyManageRequest{}
	err := c.ShouldBindJSON(&request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// Key status shares channel_info with the polling cursor and
	// UpdateChannelStatus; read and write it under the same lock.
	lock := model.GetChannelPollingLock(request.ChannelId)
	lock.Lock()
	defer lock.Unlock()

	channel, err := model.GetChannelById(request.ChannelId, true)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgChannelNotExists)
		return
	}

	if !channel.ChannelInfo.IsMultiKey {
		common.ApiErrorI18n(c, i18n.MsgChannelNotMultiKey)
		return
	}
	if multiKeyActionRequiresSensitiveWrite(request.Action) &&
		!authz.Can(c.GetInt("id"), c.GetInt("role"), authz.ChannelSensitiveWrite) {
		common.ApiErrorT(c, "Unauthorized, insufficient privileges")
		return
	}

	// get_key_status 为只读查询，不记录审计；其余为修改操作，记录审计并跳过中间件兜底。
	if request.Action == "get_key_status" {
		markAuditLogged(c)
	} else {
		recordManageAudit(c, "channel.multi_key_manage", map[string]any{
			"action": request.Action,
			"id":     channel.Id,
		})
	}

	switch request.Action {
	case "get_key_status":
		keys := channel.GetKeys()

		// Default pagination parameters
		page := request.Page
		pageSize := request.PageSize
		if page <= 0 {
			page = 1
		}
		if pageSize <= 0 {
			pageSize = 50 // Default page size
		}

		// Statistics for all keys (unchanged by filtering)
		var enabledCount, manualDisabledCount, autoDisabledCount int

		// Build all key status data first
		var allKeyStatusList []KeyStatus
		for i, key := range keys {
			status := 1 // default enabled
			var disabledTime int64
			var reason string

			if channel.ChannelInfo.MultiKeyStatusList != nil {
				if s, exists := channel.ChannelInfo.MultiKeyStatusList[i]; exists {
					status = s
				}
			}

			// Count for statistics (all keys)
			switch status {
			case 1:
				enabledCount++
			case 2:
				manualDisabledCount++
			case 3:
				autoDisabledCount++
			}

			if status != 1 {
				if channel.ChannelInfo.MultiKeyDisabledTime != nil {
					disabledTime = channel.ChannelInfo.MultiKeyDisabledTime[i]
				}
				if channel.ChannelInfo.MultiKeyDisabledReason != nil {
					reason = channel.ChannelInfo.MultiKeyDisabledReason[i]
				}
			}

			// Status never returns a full key. Show only a short, valid prefix.
			keyPreview, labeled := service.PluginCredentialPreview(key)
			if !labeled {
				keyPreview = "****"
				if len(key) >= 16 && utf8.ValidString(key[:4]) {
					keyPreview = key[:4] + "****"
				}
			}

			allKeyStatusList = append(allKeyStatusList, KeyStatus{
				Index:        i,
				Status:       status,
				DisabledTime: disabledTime,
				Reason:       common.PublicErrorText(reason),
				KeyPreview:   keyPreview,
			})
		}

		// Apply status filter if specified
		var filteredKeyStatusList []KeyStatus
		if request.Status != nil {
			for _, keyStatus := range allKeyStatusList {
				if keyStatus.Status == *request.Status {
					filteredKeyStatusList = append(filteredKeyStatusList, keyStatus)
				}
			}
		} else {
			filteredKeyStatusList = allKeyStatusList
		}

		// Calculate pagination based on filtered results
		filteredTotal := len(filteredKeyStatusList)
		totalPages := (filteredTotal + pageSize - 1) / pageSize
		if totalPages == 0 {
			totalPages = 1
		}
		if page > totalPages {
			page = totalPages
		}

		// Calculate range for current page
		start := (page - 1) * pageSize
		end := min(start+pageSize, filteredTotal)

		// Get the page data
		var pageKeyStatusList []KeyStatus
		if start < filteredTotal {
			pageKeyStatusList = filteredKeyStatusList[start:end]
		}

		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data": MultiKeyStatusResponse{
				Keys:                pageKeyStatusList,
				Total:               filteredTotal, // Total of filtered results
				Page:                page,
				PageSize:            pageSize,
				TotalPages:          totalPages,
				EnabledCount:        enabledCount,        // Overall statistics
				ManualDisabledCount: manualDisabledCount, // Overall statistics
				AutoDisabledCount:   autoDisabledCount,   // Overall statistics
			},
		})
		return

	case "disable_key":
		if request.KeyIndex == nil {
			common.ApiErrorI18n(c, i18n.MsgChannelKeyIndexRequired)
			return
		}

		keyIndex := *request.KeyIndex
		if keyIndex < 0 || keyIndex >= channel.ChannelInfo.MultiKeySize {
			common.ApiErrorI18n(c, i18n.MsgChannelKeyIndexOutOfRange)
			return
		}

		shouldCloseWebSocket := false
		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			if keyIndex < 0 || keyIndex >= stored.ChannelInfo.MultiKeySize {
				return i18n.NewError(i18n.MsgChannelKeyIndexOutOfRange, nil)
			}
			if stored.ChannelInfo.MultiKeyStatusList == nil {
				stored.ChannelInfo.MultiKeyStatusList = make(map[int]int)
			}
			if stored.ChannelInfo.MultiKeyDisabledTime == nil {
				stored.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
			}
			if stored.ChannelInfo.MultiKeyDisabledReason == nil {
				stored.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
			}

			stored.ChannelInfo.MultiKeyStatusList[keyIndex] = 2 // disabled

			shouldCloseWebSocket = disableMultiKeyChannelIfUnavailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		if shouldCloseWebSocket {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": common.TranslateMessage(c, i18n.MsgChannelKeyDisabled),
		})
		return

	case "enable_key":
		if request.KeyIndex == nil {
			common.ApiErrorI18n(c, i18n.MsgChannelKeyIndexRequired)
			return
		}

		keyIndex := *request.KeyIndex
		if keyIndex < 0 || keyIndex >= channel.ChannelInfo.MultiKeySize {
			common.ApiErrorI18n(c, i18n.MsgChannelKeyIndexOutOfRange)
			return
		}

		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			if keyIndex < 0 || keyIndex >= stored.ChannelInfo.MultiKeySize {
				return i18n.NewError(i18n.MsgChannelKeyIndexOutOfRange, nil)
			}
			// 从状态列表中删除该密钥的记录，使其回到默认启用状态
			delete(stored.ChannelInfo.MultiKeyStatusList, keyIndex)
			delete(stored.ChannelInfo.MultiKeyDisabledTime, keyIndex)
			delete(stored.ChannelInfo.MultiKeyDisabledReason, keyIndex)
			restoreMultiKeyChannelIfAvailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": common.TranslateMessage(c, i18n.MsgChannelKeyEnabled),
		})
		return

	case "enable_all_keys":
		// 清空所有禁用状态，使所有密钥回到默认启用状态
		var enabledCount int
		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			enabledCount = len(stored.ChannelInfo.MultiKeyStatusList)
			stored.ChannelInfo.MultiKeyStatusList = make(map[int]int)
			stored.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
			stored.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
			restoreMultiKeyChannelIfAvailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": common.TranslateMessage(c, i18n.MsgChannelKeysEnabledCount, map[string]any{"Count": enabledCount}),
		})
		return

	case "disable_all_keys":
		// 禁用所有启用的密钥
		var disabledCount int
		shouldCloseWebSocket := false
		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			if stored.ChannelInfo.MultiKeyStatusList == nil {
				stored.ChannelInfo.MultiKeyStatusList = make(map[int]int)
			}
			if stored.ChannelInfo.MultiKeyDisabledTime == nil {
				stored.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
			}
			if stored.ChannelInfo.MultiKeyDisabledReason == nil {
				stored.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
			}

			disabledCount = 0
			for i := range stored.ChannelInfo.MultiKeySize {
				status := 1 // default enabled
				if s, exists := stored.ChannelInfo.MultiKeyStatusList[i]; exists {
					status = s
				}

				// 只禁用当前启用的密钥
				if status == 1 {
					stored.ChannelInfo.MultiKeyStatusList[i] = 2 // disabled
					disabledCount++
				}
			}

			if disabledCount == 0 {
				return i18n.NewError(i18n.MsgChannelNoKeyToDisable, nil)
			}
			shouldCloseWebSocket = disableMultiKeyChannelIfUnavailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		if shouldCloseWebSocket {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": common.TranslateMessage(c, i18n.MsgChannelKeysDisabledCount, map[string]any{"Count": disabledCount}),
		})
		return

	case "delete_key":
		if request.KeyIndex == nil {
			common.ApiErrorI18n(c, i18n.MsgChannelKeyIndexRequired)
			return
		}

		keyIndex := *request.KeyIndex
		if keyIndex < 0 || keyIndex >= channel.ChannelInfo.MultiKeySize {
			common.ApiErrorI18n(c, i18n.MsgChannelKeyIndexOutOfRange)
			return
		}
		// The keys change under the channel's key lock, from the stored ones: a
		// refresh may have replaced a credential since channel was read.
		var keyBefore string
		shouldCloseWebSocket := false
		stored, err := model.UpdateChannelLocked(channel.Id, func(stored *model.Channel) error {
			if keyIndex < 0 || keyIndex >= stored.ChannelInfo.MultiKeySize {
				return i18n.NewError(i18n.MsgChannelKeyIndexOutOfRange, nil)
			}

			keyBefore = stored.Key
			keys := stored.GetKeys()
			var remainingKeys []string
			var newStatusList = make(map[int]int)
			var newDisabledTime = make(map[int]int64)
			var newDisabledReason = make(map[int]string)

			newIndex := 0
			for i, key := range keys {
				// 跳过要删除的密钥
				if i == keyIndex {
					continue
				}

				remainingKeys = append(remainingKeys, key)

				// 保留其他密钥的状态信息，重新索引
				if stored.ChannelInfo.MultiKeyStatusList != nil {
					if status, exists := stored.ChannelInfo.MultiKeyStatusList[i]; exists && status != 1 {
						newStatusList[newIndex] = status
					}
				}
				if stored.ChannelInfo.MultiKeyDisabledTime != nil {
					if t, exists := stored.ChannelInfo.MultiKeyDisabledTime[i]; exists {
						newDisabledTime[newIndex] = t
					}
				}
				if stored.ChannelInfo.MultiKeyDisabledReason != nil {
					if r, exists := stored.ChannelInfo.MultiKeyDisabledReason[i]; exists {
						newDisabledReason[newIndex] = r
					}
				}
				newIndex++
			}

			if len(remainingKeys) == 0 {
				return i18n.NewError(i18n.MsgChannelCannotDeleteLastKey, nil)
			}

			// Update channel with remaining keys
			stored.Key = strings.Join(remainingKeys, "\n")
			stored.ChannelInfo.MultiKeySize = len(remainingKeys)
			stored.ChannelInfo.MultiKeyStatusList = newStatusList
			stored.ChannelInfo.MultiKeyDisabledTime = newDisabledTime
			stored.ChannelInfo.MultiKeyDisabledReason = newDisabledReason

			shouldCloseWebSocket = disableMultiKeyChannelIfUnavailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		service.RevokeRemovedChannelCredentials(stored, keyBefore, stored.Key)
		if shouldCloseWebSocket {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": common.TranslateMessage(c, i18n.MsgChannelKeyDeleted),
		})
		return

	case "delete_disabled_keys":
		// As delete_key, from the stored keys under the channel's key lock.
		var keyBefore string
		var deletedCount int
		shouldCloseWebSocket := false
		stored, err := model.UpdateChannelLocked(channel.Id, func(stored *model.Channel) error {
			keyBefore = stored.Key
			keys := stored.GetKeys()
			var remainingKeys []string
			var newStatusList = make(map[int]int)
			var newDisabledTime = make(map[int]int64)
			var newDisabledReason = make(map[int]string)

			newIndex := 0
			for i, key := range keys {
				status := 1 // default enabled
				if stored.ChannelInfo.MultiKeyStatusList != nil {
					if s, exists := stored.ChannelInfo.MultiKeyStatusList[i]; exists {
						status = s
					}
				}

				// 只删除自动禁用（status == 3）的密钥，保留启用（status == 1）和手动禁用（status == 2）的密钥
				if status == 3 {
					deletedCount++
				} else {
					remainingKeys = append(remainingKeys, key)
					// 保留非自动禁用密钥的状态信息，重新索引
					if status != 1 {
						newStatusList[newIndex] = status
						if stored.ChannelInfo.MultiKeyDisabledTime != nil {
							if t, exists := stored.ChannelInfo.MultiKeyDisabledTime[i]; exists {
								newDisabledTime[newIndex] = t
							}
						}
						if stored.ChannelInfo.MultiKeyDisabledReason != nil {
							if r, exists := stored.ChannelInfo.MultiKeyDisabledReason[i]; exists {
								newDisabledReason[newIndex] = r
							}
						}
					}
					newIndex++
				}
			}

			if deletedCount == 0 {
				return i18n.NewError(i18n.MsgChannelNoAutoDisabledKey, nil)
			}
			if len(remainingKeys) == 0 {
				return i18n.NewError(i18n.MsgChannelCannotDeleteLastKey, nil)
			}

			// Update channel with remaining keys
			stored.Key = strings.Join(remainingKeys, "\n")
			stored.ChannelInfo.MultiKeySize = len(remainingKeys)
			stored.ChannelInfo.MultiKeyStatusList = newStatusList
			stored.ChannelInfo.MultiKeyDisabledTime = newDisabledTime
			stored.ChannelInfo.MultiKeyDisabledReason = newDisabledReason

			shouldCloseWebSocket = disableMultiKeyChannelIfUnavailable(stored)
			return nil
		})
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		service.RevokeRemovedChannelCredentials(stored, keyBefore, stored.Key)
		if shouldCloseWebSocket {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": common.TranslateMessage(c, i18n.MsgChannelKeysDeletedAutoDisabled, map[string]any{"Count": deletedCount}),
			"data":    deletedCount,
		})
		return

	default:
		common.ApiErrorI18n(c, i18n.MsgChannelUnsupportedAction)
		return
	}
}

func multiKeyActionRequiresSensitiveWrite(action string) bool {
	return action == "delete_key" || action == "delete_disabled_keys"
}

// OllamaPullModel 拉取 Ollama 模型
func OllamaPullModel(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgInvalidParams),
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelIdAndModelRequired),
		})
		return
	}

	// 获取渠道信息
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelNotExists),
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelOllamaOnly),
		})
		return
	}

	baseURL := constant.GetChannelBaseURL(channel.Type)
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	err = ollama.PullOllamaModel(baseURL, key, req.ModelName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelOllamaPullFailed, map[string]any{"Error": common.PublicError(err).Error()}),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": i18n.T(c, i18n.MsgChannelOllamaPullSuccess, map[string]any{"Model": req.ModelName}),
	})
}

// OllamaPullModelStream 流式拉取 Ollama 模型
func OllamaPullModelStream(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgInvalidParams),
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelIdAndModelRequired),
		})
		return
	}

	// 获取渠道信息
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelNotExists),
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelOllamaOnly),
		})
		return
	}

	baseURL := constant.GetChannelBaseURL(channel.Type)
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	// 设置 SSE 头部
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("Access-Control-Allow-Origin", "*")

	key := strings.Split(channel.Key, "\n")[0]

	// 创建进度回调函数
	progressCallback := func(progress ollama.OllamaPullResponse) {
		progress.Status = common.PublicErrorText(progress.Status)
		data, _ := common.Marshal(progress)
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(data))
		c.Writer.Flush()
	}

	// 执行拉取
	err = ollama.PullOllamaModelStream(baseURL, key, req.ModelName, progressCallback)

	if err != nil {
		errorData, _ := common.Marshal(gin.H{
			"error": common.PublicError(err).Error(),
		})
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(errorData))
	} else {
		successData, _ := json.Marshal(gin.H{
			"message": i18n.T(c, i18n.MsgChannelOllamaPullSuccess, map[string]any{"Model": req.ModelName}),
		})
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(successData))
	}

	// 发送结束标志
	fmt.Fprintf(c.Writer, "data: [DONE]\n\n")
	c.Writer.Flush()
}

// OllamaDeleteModel 删除 Ollama 模型
func OllamaDeleteModel(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgInvalidParams),
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelIdAndModelRequired),
		})
		return
	}

	// 获取渠道信息
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelNotExists),
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelOllamaOnly),
		})
		return
	}

	baseURL := constant.GetChannelBaseURL(channel.Type)
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	err = ollama.DeleteOllamaModel(baseURL, key, req.ModelName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelOllamaDeleteFailed, map[string]any{"Error": common.PublicError(err).Error()}),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": i18n.T(c, i18n.MsgChannelOllamaDeleteSuccess, map[string]any{"Model": req.ModelName}),
	})
}

// OllamaVersion 获取 Ollama 服务版本信息
func OllamaVersion(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelIdFormatError),
		})
		return
	}

	channel, err := model.GetChannelById(id, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelNotExists),
		})
		return
	}

	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgChannelOllamaOnly),
		})
		return
	}

	baseURL := constant.GetChannelBaseURL(channel.Type)
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	version, err := ollama.FetchOllamaVersion(baseURL, key)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgChannelOllamaVersionFailed, map[string]any{"Error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"version": version,
		},
	})
}
