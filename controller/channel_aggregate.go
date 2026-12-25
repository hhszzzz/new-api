package controller

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func GetChannelAggregates(c *gin.Context) {
	aggregates, err := model.GetChannelAggregates()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for _, aggregate := range aggregates {
		model.HydrateUserRateLimitUsernames(aggregate.UserRateLimits)
	}
	if !authz.Can(c.GetInt("id"), c.GetInt("role"), authz.ChannelSensitiveWrite) {
		for _, aggregate := range aggregates {
			aggregate.BaseURL = ""
			aggregate.Proxy = ""
			aggregate.ClientPolicy = ""
			aggregate.HeaderOverride = ""
		}
	}
	common.ApiSuccess(c, aggregates)
}

func CreateChannelAggregate(c *gin.Context) {
	aggregate := &model.ChannelAggregate{}
	if err := common.DecodeJson(c.Request.Body, aggregate); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	aggregate.Id = 0
	if err := model.SaveChannelAggregate(aggregate); err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	service.ResetProxyClientCache()
	recordManageAudit(c, "channel.aggregate.create", map[string]interface{}{
		"id":   aggregate.Id,
		"name": aggregate.Name,
	})
	common.ApiSuccess(c, aggregate)
}

func GetChannelAggregateChannels(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	channels, err := model.GetChannelAggregateChannels(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		common.ApiError(c, err)
		return
	}
	if err := model.HydrateChannelUpstreamModelSettingsForResponse(channels); err != nil {
		common.ApiError(c, err)
		return
	}
	canViewSensitiveConfig := authz.Can(c.GetInt("id"), c.GetInt("role"), authz.ChannelSensitiveWrite)
	for _, channel := range channels {
		clearChannelInfo(channel)
		if !canViewSensitiveConfig {
			channel.Key = ""
			channel.OpenAIOrganization = nil
			channel.BaseURL = nil
			channel.Other = ""
			channel.Setting = nil
			channel.ParamOverride = nil
			channel.HeaderOverride = nil
			channel.OtherSettings = ""
			channel.AggregateBaseURL = ""
			channel.AggregateProxy = ""
			channel.AggregateClientPolicy = ""
			channel.AggregateHeaderOverride = ""
		}
	}
	populateChannelScheduleStates(channels)
	common.ApiSuccess(c, channels)
}

func UpdateChannelAggregate(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	request := &channelAggregateUpdateRequest{}
	if err := common.DecodeJson(c.Request.Body, request); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	aggregate := &request.ChannelAggregate
	if !request.RPMLimit.Present || !request.ConcurrencyLimit.Present || !request.UserRateLimits.Present {
		existing, err := model.GetChannelAggregateById(id)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if !request.RPMLimit.Present {
			aggregate.RPMLimit = existing.RPMLimit
		}
		if !request.ConcurrencyLimit.Present {
			aggregate.ConcurrencyLimit = existing.ConcurrencyLimit
		}
		if !request.UserRateLimits.Present {
			aggregate.UserRateLimits = existing.UserRateLimits
		}
	}
	if request.RPMLimit.Present {
		aggregate.RPMLimit = request.RPMLimit.Value
	}
	if request.ConcurrencyLimit.Present {
		aggregate.ConcurrencyLimit = request.ConcurrencyLimit.Value
	}
	if request.UserRateLimits.Present {
		aggregate.UserRateLimits = request.UserRateLimits.Value
	}
	aggregate.Id = id
	if err := model.UpdateChannelAggregate(aggregate, request.RPMLimit.Present, request.ConcurrencyLimit.Present, request.UserRateLimits.Present); err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	service.ResetProxyClientCache()
	recordManageAudit(c, "channel.aggregate.update", map[string]interface{}{
		"id":   aggregate.Id,
		"name": aggregate.Name,
	})
	common.ApiSuccess(c, aggregate)
}

type channelAggregateUpdateRequest struct {
	model.ChannelAggregate
	RPMLimit         optionalAggregateLimit          `json:"rpm_limit"`
	ConcurrencyLimit optionalAggregateLimit          `json:"concurrency_limit"`
	UserRateLimits   optionalAggregateUserRateLimits `json:"user_rate_limits"`
}

type optionalAggregateLimit struct {
	Value   *int
	Present bool
}

func (limit *optionalAggregateLimit) UnmarshalJSON(data []byte) error {
	limit.Present = true
	if strings.TrimSpace(string(data)) == "null" {
		limit.Value = nil
		return nil
	}
	var value int
	if err := common.Unmarshal(data, &value); err != nil {
		return err
	}
	limit.Value = &value
	return nil
}

type optionalAggregateUserRateLimits struct {
	Value   model.ChannelUserRateLimits
	Present bool
}

func (limits *optionalAggregateUserRateLimits) UnmarshalJSON(data []byte) error {
	limits.Present = true
	if strings.TrimSpace(string(data)) == "null" {
		limits.Value = nil
		return nil
	}
	var value model.ChannelUserRateLimits
	if err := common.Unmarshal(data, &value); err != nil {
		return err
	}
	limits.Value = value
	return nil
}

type mergeChannelsIntoAggregateRequest struct {
	IDs                            []int                   `json:"ids"`
	AggregateID                    *int                    `json:"aggregate_id"`
	NewAggregate                   *model.ChannelAggregate `json:"new_aggregate"`
	InheritAggregateBaseURL        bool                    `json:"inherit_aggregate_base_url"`
	InheritAggregateProxy          bool                    `json:"inherit_aggregate_proxy"`
	InheritAggregateClientPolicy   bool                    `json:"inherit_aggregate_client_policy"`
	InheritAggregateHeaderOverride bool                    `json:"inherit_aggregate_header_override"`
}

func MergeChannelsIntoAggregate(c *gin.Context) {
	request := mergeChannelsIntoAggregateRequest{}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	aggregate, updated, err := model.MergeChannelsIntoAggregate(
		request.IDs,
		request.AggregateID,
		request.NewAggregate,
		request.InheritAggregateBaseURL,
		model.ChannelAggregateInheritOptions{
			InheritBaseURL:        request.InheritAggregateBaseURL,
			InheritProxy:          request.InheritAggregateProxy,
			InheritClientPolicy:   request.InheritAggregateClientPolicy,
			InheritHeaderOverride: request.InheritAggregateHeaderOverride,
		},
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	model.InitChannelCache()
	service.ResetProxyClientCache()
	recordManageAudit(c, "channel.aggregate.merge", map[string]interface{}{
		"aggregate_id":                      aggregate.Id,
		"aggregate_name":                    aggregate.Name,
		"count":                             updated,
		"created":                           request.NewAggregate != nil,
		"inherit_aggregate_base_url":        request.InheritAggregateBaseURL,
		"inherit_aggregate_proxy":           request.InheritAggregateProxy,
		"inherit_aggregate_client_policy":   request.InheritAggregateClientPolicy,
		"inherit_aggregate_header_override": request.InheritAggregateHeaderOverride,
	})
	common.ApiSuccess(c, gin.H{
		"aggregate": aggregate,
		"updated":   updated,
	})
}

type detachChannelsFromAggregatesRequest struct {
	IDs []int `json:"ids"`
}

func DetachChannelsFromAggregates(c *gin.Context) {
	request := detachChannelsFromAggregatesRequest{}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	updated, err := model.DetachChannelsFromAggregates(request.IDs)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	model.InitChannelCache()
	service.ResetProxyClientCache()
	recordManageAudit(c, "channel.aggregate.detach", map[string]interface{}{
		"count": updated,
	})
	common.ApiSuccess(c, gin.H{"updated": updated})
}

func DeleteChannelAggregate(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	aggregate, err := model.GetChannelAggregateById(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		common.ApiError(c, err)
		return
	}
	if err := model.DeleteChannelAggregate(id); err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	service.ResetProxyClientCache()
	recordManageAudit(c, "channel.aggregate.delete", map[string]interface{}{
		"id":             id,
		"name":           aggregate.Name,
		"detached_count": aggregate.ChildCount,
	})
	common.ApiSuccess(c, nil)
}
