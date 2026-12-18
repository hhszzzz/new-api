package controller

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/channelcompat"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

func GetUserModelRoutes(c *gin.Context) {
	userId, user, ok := getManageableRouteUser(c)
	if !ok {
		return
	}
	routes, err := model.GetUserModelRoutes(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	_ = user
	common.ApiSuccess(c, routes)
}

func getUserModelRouteApplicableGroups(userGroups []string) []string {
	usableGroups := service.GetAuthorizedUserGroups(userGroups)
	groups := make([]string, 0, len(usableGroups))
	for group := range usableGroups {
		group = strings.TrimSpace(group)
		if group == "" || group == "auto" || !ratio_setting.ContainsGroupRatio(group) {
			continue
		}
		groups = append(groups, group)
	}
	sort.Strings(groups)
	return groups
}

func GetUserModelRouteCandidates(c *gin.Context) {
	_, user, ok := getManageableRouteUser(c)
	if !ok {
		return
	}

	sourceSet := make(map[string]struct{})
	for _, pricing := range model.GetPricing() {
		modelName := strings.TrimSpace(pricing.ModelName)
		if modelName != "" {
			sourceSet[modelName] = struct{}{}
		}
	}
	sourceModels := make([]string, 0, len(sourceSet))
	for modelName := range sourceSet {
		sourceModels = append(sourceModels, modelName)
	}
	sort.Strings(sourceModels)

	targetModels, err := model.GetUserModelRouteTargetModels()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	executionGroups := make([]string, 0)
	for group := range ratio_setting.GetGroupRatioCopy() {
		if group != "auto" {
			executionGroups = append(executionGroups, group)
		}
	}
	sort.Strings(executionGroups)

	channels := make([]model.UserModelRouteCandidateChannel, 0)
	channelCounts := make(map[string]int64)
	recommendedExecutionGroup := ""
	targetModel := strings.TrimSpace(c.Query("target_model"))
	requestedExecutionGroups := make([]string, 0)
	executionGroupQuery := strings.TrimSpace(c.Query("execution_groups"))
	if executionGroupQuery == "" {
		executionGroupQuery = strings.TrimSpace(c.Query("execution_group"))
	}
	seenExecutionGroups := make(map[string]struct{})
	for _, group := range strings.Split(executionGroupQuery, ",") {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if group == "auto" || !ratio_setting.ContainsGroupRatio(group) {
			common.ApiErrorI18n(c, i18n.MsgUserExecutionGroupNotExists, map[string]any{"Group": group})
			return
		}
		if _, exists := seenExecutionGroups[group]; exists {
			continue
		}
		seenExecutionGroups[group] = struct{}{}
		requestedExecutionGroups = append(requestedExecutionGroups, group)
	}
	if targetModel != "" {
		channelCounts, err = model.GetUserModelRouteExecutionGroupChannelCounts(targetModel)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		for _, group := range executionGroups {
			if channelCounts[group] > 0 {
				recommendedExecutionGroup = group
				break
			}
		}
	}
	if targetModel != "" && len(requestedExecutionGroups) > 0 {
		channels, err = model.GetUserModelRouteCandidateChannelsForGroups(requestedExecutionGroups, targetModel)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		for i := range channels {
			candidate := &channels[i]
			channel := &model.Channel{
				Id:                      candidate.Id,
				Name:                    candidate.Name,
				Type:                    candidate.Type,
				BaseURL:                 candidate.BaseURL,
				OtherSettings:           candidate.OtherSettings,
				AggregateId:             candidate.AggregateId,
				AggregateName:           candidate.AggregateName,
				AggregateBaseURL:        candidate.AggregateBaseURL,
				InheritAggregateBaseURL: candidate.InheritAggregateURL,
			}
			matrix := channelcompat.Matrix(channel, targetModel)
			candidate.ProtocolCompatibility = make(map[string]string, len(matrix))
			for protocol, compatibility := range matrix {
				candidate.ProtocolCompatibility[protocol] = string(compatibility.Status)
			}
		}
	}

	common.ApiSuccess(c, gin.H{
		"source_models":                  sourceModels,
		"target_models":                  targetModels,
		"applicable_groups":              getUserModelRouteApplicableGroups(user.Groups),
		"execution_groups":               executionGroups,
		"execution_group_channel_counts": channelCounts,
		"recommended_execution_group":    recommendedExecutionGroup,
		"channels":                       channels,
	})
}

func CreateUserModelRoute(c *gin.Context) {
	userId, user, ok := getManageableRouteUser(c)
	if !ok {
		return
	}
	var route model.UserModelRoute
	if err := common.DecodeJson(c.Request.Body, &route); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	route.Id = 0
	route.UserId = userId
	if !validateUserModelRoute(c, user, &route) {
		return
	}
	if err := model.SaveUserModelRoute(&route); err != nil {
		if errors.Is(err, model.ErrUserModelRouteConflict) {
			common.ApiErrorI18n(c, i18n.MsgUserModelRouteOverlap)
			return
		}
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, userId, "user.model_route.create", map[string]interface{}{
		"route_id": route.Id,
		"source":   route.SourceModel,
	})
	common.ApiSuccess(c, &route)
}

func UpdateUserModelRoute(c *gin.Context) {
	userId, user, ok := getManageableRouteUser(c)
	if !ok {
		return
	}
	routeId, err := strconv.Atoi(c.Param("route_id"))
	if err != nil || routeId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var route model.UserModelRoute
	if err := common.DecodeJson(c.Request.Body, &route); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	route.Id = routeId
	route.UserId = userId
	if !validateUserModelRoute(c, user, &route) {
		return
	}
	if err := model.SaveUserModelRoute(&route); err != nil {
		if errors.Is(err, model.ErrUserModelRouteConflict) {
			common.ApiErrorI18n(c, i18n.MsgUserModelRouteOverlap)
			return
		}
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, userId, "user.model_route.update", map[string]interface{}{
		"route_id": route.Id,
		"source":   route.SourceModel,
	})
	common.ApiSuccess(c, &route)
}

type setUserModelRouteEnabledRequest struct {
	Enabled *bool `json:"enabled"`
}

func SetUserModelRouteEnabled(c *gin.Context) {
	userId, user, ok := getManageableRouteUser(c)
	if !ok {
		return
	}
	routeId, err := strconv.Atoi(c.Param("route_id"))
	if err != nil || routeId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var request setUserModelRouteEnabledRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.Enabled == nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if *request.Enabled {
		route, err := model.GetUserModelRoute(userId, routeId)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if !validateUserModelRoute(c, user, route) {
			return
		}
	}
	route, err := model.SetUserModelRouteEnabled(userId, routeId, *request.Enabled)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, userId, "user.model_route.status", map[string]interface{}{
		"route_id": route.Id,
		"enabled":  route.Enabled,
	})
	common.ApiSuccess(c, route)
}

type replaceUserModelRoutesRequest struct {
	Routes []*model.UserModelRoute `json:"routes"`
}

// ReplaceUserModelRoutes swaps the user's whole route set atomically; it backs
// the JSON editing mode of the admin route dialog.
func ReplaceUserModelRoutes(c *gin.Context) {
	userId, user, ok := getManageableRouteUser(c)
	if !ok {
		return
	}
	var request replaceUserModelRoutesRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	for _, route := range request.Routes {
		if route == nil {
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		route.Id = 0
		route.UserId = userId
		if !validateUserModelRoute(c, user, route) {
			return
		}
	}
	if err := model.ReplaceUserModelRoutes(userId, request.Routes); err != nil {
		if errors.Is(err, model.ErrUserModelRouteConflict) {
			common.ApiErrorI18n(c, i18n.MsgUserModelRouteOverlap)
			return
		}
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, userId, "user.model_route.replace", map[string]interface{}{
		"count": len(request.Routes),
	})
	routes, err := model.GetUserModelRoutes(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, routes)
}

func DeleteUserModelRoute(c *gin.Context) {
	userId, _, ok := getManageableRouteUser(c)
	if !ok {
		return
	}
	routeId, err := strconv.Atoi(c.Param("route_id"))
	if err != nil || routeId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := model.DeleteUserModelRoute(userId, routeId); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, userId, "user.model_route.delete", map[string]interface{}{
		"route_id": routeId,
	})
	common.ApiSuccess(c, nil)
}

func getManageableRouteUser(c *gin.Context) (int, *model.User, bool) {
	userId, err := strconv.Atoi(c.Param("id"))
	if err != nil || userId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return 0, nil, false
	}
	user, err := model.GetUserById(userId, false)
	if err != nil {
		common.ApiError(c, err)
		return 0, nil, false
	}
	if !canManageTargetRole(c.GetInt("role"), user.Role) {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return 0, nil, false
	}
	return userId, user, true
}

func validateUserModelRoute(c *gin.Context, user *model.User, route *model.UserModelRoute) bool {
	if user == nil || route == nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return false
	}
	if err := validateUserModelRouteForUser(user, route); err != nil {
		common.ApiError(c, err)
		return false
	}
	return true
}

// validateUserModelRouteForUser normalizes the route in place and checks it
// against the target user's authorized groups and the current channel state.
func validateUserModelRouteForUser(user *model.User, route *model.UserModelRoute) error {
	route.SourceModel = strings.TrimSpace(route.SourceModel)
	route.TargetModel = strings.TrimSpace(route.TargetModel)
	route.PoolName = strings.TrimSpace(route.PoolName)
	model.NormalizeUserModelRouteExecutionGroups(route)
	route.InjectPrompt = strings.TrimSpace(route.InjectPrompt)
	if route.SourceModel == "" || route.TargetModel == "" || len(route.ExecutionGroups) == 0 || (len(route.ChannelIds) == 0 && len(route.AggregateIds) == 0) {
		return i18n.NewError(i18n.MsgUserModelRouteIncomplete, nil)
	}
	if !model.IsConcreteUserModelRouteTarget(route.TargetModel) {
		return i18n.NewError(i18n.MsgUserModelRouteTargetConcrete, nil)
	}
	if utf8.RuneCountInString(route.InjectPrompt) > model.UserModelRouteMaxInjectPrompt {
		return i18n.NewError(i18n.MsgUserModelRouteInjectPromptTooLong, map[string]any{"Max": model.UserModelRouteMaxInjectPrompt})
	}
	publicModels := make(map[string]struct{})
	for _, pricing := range model.GetPricing() {
		publicModels[pricing.ModelName] = struct{}{}
	}
	if _, exists := publicModels[route.SourceModel]; !exists {
		return i18n.NewError(i18n.MsgUserModelRouteSourceNotPublic, map[string]any{"Model": route.SourceModel})
	}
	for _, executionGroup := range route.ExecutionGroups {
		if executionGroup == "auto" || !ratio_setting.ContainsGroupRatio(executionGroup) {
			return i18n.NewError(i18n.MsgUserExecutionGroupNotExists, map[string]any{"Group": executionGroup})
		}
	}
	if route.AllGroups {
		route.Groups = []string{}
	} else {
		if len(route.Groups) == 0 {
			return i18n.NewError(i18n.MsgUserModelRouteGroupRequired, nil)
		}
		applicableGroups := make(map[string]struct{})
		for _, group := range getUserModelRouteApplicableGroups(user.Groups) {
			applicableGroups[group] = struct{}{}
		}
		for _, group := range route.Groups {
			group = strings.TrimSpace(group)
			if _, ok := applicableGroups[group]; !ok {
				return i18n.NewError(i18n.MsgUserModelRouteGroupNotAuthorized, map[string]any{"Group": group})
			}
		}
	}
	for _, aggregateId := range route.AggregateIds {
		if aggregateId <= 0 {
			return i18n.NewError(i18n.MsgInvalidParams, nil)
		}
		if _, err := model.GetChannelAggregateById(aggregateId); err != nil {
			return i18n.NewError(i18n.MsgInvalidParams, nil)
		}
	}
	for _, channelId := range route.ChannelIds {
		channel, err := model.GetChannelById(channelId, false)
		if err != nil || channel == nil || channel.Status != common.ChannelStatusEnabled {
			return i18n.NewError(i18n.MsgUserModelRouteChannelUnavailable, map[string]any{"ChannelId": channelId})
		}
		if !model.IsChannelEnabledForAnyGroupModel(route.ExecutionGroups, route.TargetModel, channelId) {
			return i18n.NewError(i18n.MsgUserModelRouteChannelModelUnsupported, map[string]any{"ChannelId": channelId, "Model": route.TargetModel})
		}
	}
	return nil
}
