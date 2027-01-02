package controller

import (
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/ai360"
	"github.com/QuantumNous/new-api/relay/channel/lingyiwanwu"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/relay/channel/moonshot"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

// https://platform.openai.com/docs/api-reference/models/list

var openAIModels []dto.OpenAIModels
var openAIModelsMap map[string]dto.OpenAIModels
var channelId2Models map[int][]string

func init() {
	// https://platform.openai.com/docs/models/model-endpoint-compatibility
	for i := range constant.APITypeDummy {
		if i == constant.APITypeAIProxyLibrary {
			continue
		}
		adaptor := relay.GetAdaptor(i)
		channelName := adaptor.GetChannelName()
		modelNames := adaptor.GetModelList()
		for _, modelName := range modelNames {
			openAIModels = append(openAIModels, dto.OpenAIModels{
				Id:      modelName,
				Object:  "model",
				Created: 1626777600,
				OwnedBy: channelName,
			})
		}
	}
	for _, modelName := range ai360.ModelList {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: ai360.ChannelName,
		})
	}
	for _, modelName := range moonshot.ModelList {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: moonshot.ChannelName,
		})
	}
	for _, modelName := range lingyiwanwu.ModelList {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: lingyiwanwu.ChannelName,
		})
	}
	for _, modelName := range minimax.ModelList {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: minimax.ChannelName,
		})
	}
	for modelName, _ := range constant.MidjourneyModel2Action {
		openAIModels = append(openAIModels, dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: "midjourney",
		})
	}
	openAIModelsMap = make(map[string]dto.OpenAIModels)
	for _, aiModel := range openAIModels {
		openAIModelsMap[aiModel.Id] = aiModel
	}
	channelId2Models = make(map[int][]string)
	for i := 1; i <= constant.ChannelTypeDummy; i++ {
		apiType, success := common.ChannelType2APIType(i)
		if !success || apiType == constant.APITypeAIProxyLibrary {
			if models := channelTypePluginModels(i); len(models) > 0 {
				channelId2Models[i] = models
			}
			continue
		}
		meta := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: i,
		}}
		adaptor := relay.GetAdaptor(apiType)
		adaptor.Init(meta)
		channelId2Models[i] = adaptor.GetModelList()
		if len(channelId2Models[i]) == 0 {
			if models := channelTypePluginModels(i); len(models) > 0 {
				channelId2Models[i] = models
			}
		}
	}
	openAIModels = lo.UniqBy(openAIModels, func(m dto.OpenAIModels) string {
		return m.Id
	})
}

// channelTypePluginModels lists the models of every plugin declaring a
// built-in channel type, each once, in plugin key order.
func channelTypePluginModels(channelType int) []string {
	var models []string
	for _, plugin := range jsplugin.DefaultRegistry.PluginsByChannelType(channelType) {
		for _, name := range plugin.Meta.Models {
			if !slices.Contains(models, name) {
				models = append(models, name)
			}
		}
	}
	return models
}

func channelOwnerName(channelType int) string {
	apiType, success := common.ChannelType2APIType(channelType)
	if !success {
		return strings.ToLower(constant.GetChannelTypeName(channelType))
	}
	adaptor := relay.GetAdaptor(apiType)
	if adaptor == nil {
		return strings.ToLower(constant.GetChannelTypeName(channelType))
	}
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType: channelType,
	}})
	if name := strings.TrimSpace(adaptor.GetChannelName()); name != "" {
		return name
	}
	return strings.ToLower(constant.GetChannelTypeName(channelType))
}

func getPreferredModelOwners(modelNames []string, groups []string) map[string]string {
	channelTypes, err := model.GetPreferredModelOwnerChannelTypes(modelNames, groups)
	if err != nil {
		common.SysLog(common.LogText("GetPreferredModelOwnerChannelTypes error: %v", err))
		return map[string]string{}
	}

	ownerByChannelType := make(map[int]string)
	owners := make(map[string]string, len(channelTypes))
	for modelName, channelType := range channelTypes {
		owner, ok := ownerByChannelType[channelType]
		if !ok {
			owner = channelOwnerName(channelType)
			ownerByChannelType[channelType] = owner
		}
		if owner != "" {
			owners[modelName] = owner
		}
	}
	return owners
}

func buildOpenAIModel(modelName string, ownerByModel map[string]string) dto.OpenAIModels {
	var oaiModel dto.OpenAIModels
	if staticModel, ok := openAIModelsMap[modelName]; ok {
		oaiModel = staticModel
	} else {
		oaiModel = dto.OpenAIModels{
			Id:      modelName,
			Object:  "model",
			Created: 1626777600,
			OwnedBy: "custom",
		}
	}
	if owner, ok := ownerByModel[modelName]; ok && owner != "" {
		oaiModel.OwnedBy = owner
	}
	oaiModel.SupportedEndpointTypes = model.GetModelSupportEndpointTypes(modelName)
	return oaiModel
}

type modelListGroups struct {
	userGroup   string
	tokenGroup  string
	ownerGroups []string
}

func getModelListGroups(c *gin.Context) (modelListGroups, error) {
	tokenGroup := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
	userGroups := common.GetContextKeyStringSlice(c, constant.ContextKeyUserGroups)
	if len(userGroups) == 0 {
		if legacyGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup); legacyGroup != "" {
			userGroups = []string{legacyGroup}
		}
	}
	if len(userGroups) == 0 && c.GetInt("id") > 0 {
		user, err := model.GetUserCache(c.GetInt("id"))
		if err != nil {
			return modelListGroups{}, err
		}
		userGroups = user.Groups
	}
	userGroup := ""
	if len(userGroups) > 0 {
		userGroup = userGroups[0]
	}
	ownerGroups := userGroups
	switch {
	case tokenGroup == "auto":
		ownerGroups = service.GetRequestAutoGroupsForGroups(c, userGroups)
	case tokenGroup != "" && service.GroupInUserUsableGroupsForGroups(userGroups, tokenGroup):
		ownerGroups = []string{tokenGroup}
	}
	return modelListGroups{
		userGroup:   userGroup,
		tokenGroup:  tokenGroup,
		ownerGroups: ownerGroups,
	}, nil
}

// modelListPolicy applies the same token and pricing visibility rules to
// the host model lists and to plugin-native model discovery.
type modelListPolicy struct {
	acceptUnsetPrice bool
	limited          bool
	models           map[string]bool
}

func requestModelListPolicy(c *gin.Context) modelListPolicy {
	acceptUnsetRatioModel := operation_setting.SelfUseModeEnabled
	if !acceptUnsetRatioModel {
		userId := c.GetInt("id")
		if userId > 0 {
			userSettings, _ := model.GetUserSetting(userId, false)
			if userSettings.AcceptUnsetRatioModel {
				acceptUnsetRatioModel = true
			}
		}
	}
	limits, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyTokenModelLimit)
	return modelListPolicy{
		acceptUnsetPrice: acceptUnsetRatioModel,
		limited:          common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled),
		models:           limits,
	}
}

func (p modelListPolicy) allows(name string, priced bool) bool {
	if p.limited && !p.models[name] && !p.models[ratio_setting.RoutingMatchModelName(name)] {
		return false
	}
	return p.acceptUnsetPrice || priced
}

func getAllowedModelNames(c *gin.Context, acceptUnsetRatioModel bool) ([]string, []string, error) {
	groups, err := getModelListGroups(c)
	if err != nil {
		return nil, nil, err
	}
	models := service.GetGroupsEnabledModels(groups.ownerGroups)
	if userId := c.GetInt("id"); userId > 0 {
		routeSources, routeErr := model.GetEnabledUserModelRouteSources(userId, groups.ownerGroups)
		if routeErr != nil {
			return nil, nil, routeErr
		}
		seen := make(map[string]struct{}, len(models)+len(routeSources))
		for _, modelName := range models {
			seen[modelName] = struct{}{}
		}
		for _, modelName := range routeSources {
			if _, exists := seen[modelName]; exists {
				continue
			}
			models = append(models, modelName)
			seen[modelName] = struct{}{}
		}
		sort.Strings(models)
	}
	userLimitEnabled := common.GetContextKeyBool(c, constant.ContextKeyUserModelLimitEnabled)
	userLimits, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyUserModelLimit)
	userBlocklistEnabled := common.GetContextKeyBool(c, constant.ContextKeyUserModelBlocklistEnabled)
	userBlocklist, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyUserModelBlocklist)
	tokenLimitEnabled := common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled)
	tokenLimits, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyTokenModelLimit)
	// A token allowlist has historically been able to expose a priced model
	// even when that model is not present in the selected group's channel
	// catalog (for example, a tiered-billing-only model). Keep that contract,
	// while still applying the user allowlist as an intersection below.
	if tokenLimitEnabled {
		seen := make(map[string]struct{}, len(models)+len(tokenLimits))
		for _, modelName := range models {
			seen[modelName] = struct{}{}
		}
		for modelName := range tokenLimits {
			modelName = strings.TrimSpace(modelName)
			if modelName == "" {
				continue
			}
			if _, exists := seen[modelName]; exists {
				continue
			}
			models = append(models, modelName)
			seen[modelName] = struct{}{}
		}
		sort.Strings(models)
	}

	taskPrices := map[string]bool{}
	if !acceptUnsetRatioModel {
		pin, _, _ := service.GetChannelConstraints(c).ResolvedPin()
		var pricingErr error
		taskPrices, pricingErr = model.PricedTaskModels(models, groups.ownerGroups, pin.ChannelId)
		if pricingErr != nil {
			return nil, nil, pricingErr
		}
	}
	allowed := make([]string, 0, len(models))
	for _, modelName := range models {
		if !acceptUnsetRatioModel && !helper.HasModelBillingConfig(modelName) && !taskPrices[modelName] {
			continue
		}
		matchName := ratio_setting.FormatMatchingModelName(modelName)
		if userLimitEnabled && !userLimits[matchName] {
			continue
		}
		if userBlocklistEnabled && userBlocklist[matchName] {
			continue
		}
		if tokenLimitEnabled && !tokenLimits[matchName] {
			continue
		}
		allowed = append(allowed, modelName)
	}
	return allowed, groups.ownerGroups, nil
}

// getListedModelContextLimits merges the global metadata declaration with the
// smallest channel-level declaration reachable by the given groups. Clients
// must compact before the smallest window they may land on, so the channel
// floor wins when it is stricter than the global value.
func getListedModelContextLimits(modelNames []string, groups []string) map[string]int {
	globalLimits, err := model.GetModelContextLimits(modelNames)
	if err != nil {
		common.SysError("failed to load model context limits: " + err.Error())
		globalLimits = nil
	}
	channelFloors, err := model.GetChannelContextLimitFloor(modelNames, groups)
	if err != nil {
		common.SysError("failed to load channel context limits: " + err.Error())
		channelFloors = nil
	}
	limits := make(map[string]int, len(modelNames))
	for _, name := range modelNames {
		limit, ok := globalLimits[name]
		if floor, exists := channelFloors[name]; exists && (!ok || floor < limit) {
			limit, ok = floor, true
		}
		if ok && limit > 0 {
			limits[name] = limit
		}
	}
	return limits
}

func ListModels(c *gin.Context, modelType int) {
	acceptUnsetRatioModel := operation_setting.SelfUseModeEnabled
	if !acceptUnsetRatioModel {
		userId := c.GetInt("id")
		if userId > 0 {
			userSettings, _ := model.GetUserSetting(userId, false)
			if userSettings.AcceptUnsetRatioModel {
				acceptUnsetRatioModel = true
			}
		}
	}

	userModelNames, ownerGroups, err := getAllowedModelNames(c, acceptUnsetRatioModel)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgModelGetUserGroupFailed),
		})
		return
	}
	policy := requestModelListPolicy(c)
	if !policy.acceptUnsetPrice {
		pin, _, _ := service.GetChannelConstraints(c).ResolvedPin()
		prices, priceErr := model.PricedTaskModels(userModelNames, ownerGroups, pin.ChannelId)
		if priceErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "get model pricing failed"})
			return
		}
		pricedNames := make([]string, 0, len(userModelNames))
		for _, modelName := range userModelNames {
			priced, scoped := prices[modelName]
			if !scoped {
				priced = helper.HasModelBillingConfig(modelName)
			}
			if policy.allows(modelName, priced) {
				pricedNames = append(pricedNames, modelName)
			}
		}
		userModelNames = pricedNames
	}
	ownerByModel := map[string]string{}
	if len(ownerGroups) > 0 {
		ownerByModel = getPreferredModelOwners(userModelNames, ownerGroups)
	}
	userOpenAiModels := make([]dto.OpenAIModels, 0, len(userModelNames))
	contextLimits := getListedModelContextLimits(userModelNames, ownerGroups)
	for _, modelName := range userModelNames {
		oaiModel := buildOpenAIModel(modelName, ownerByModel)
		if limit, ok := contextLimits[modelName]; ok {
			oaiModel.MaxInputTokens = limit
			oaiModel.ContextLength = limit
		}
		userOpenAiModels = append(userOpenAiModels, oaiModel)
	}

	switch modelType {
	case constant.ChannelTypeAnthropic:
		useranthropicModels := make([]dto.AnthropicModel, len(userOpenAiModels))
		for i, model := range userOpenAiModels {
			useranthropicModels[i] = dto.AnthropicModel{
				ID:             model.Id,
				CreatedAt:      time.Unix(int64(model.Created), 0).UTC().Format(time.RFC3339),
				DisplayName:    model.Id,
				Type:           "model",
				MaxInputTokens: model.MaxInputTokens,
			}
		}
		firstID := ""
		lastID := ""
		if len(useranthropicModels) > 0 {
			firstID = useranthropicModels[0].ID
			lastID = useranthropicModels[len(useranthropicModels)-1].ID
		}
		c.JSON(200, gin.H{
			"data":     useranthropicModels,
			"first_id": firstID,
			"has_more": false,
			"last_id":  lastID,
		})
	case constant.ChannelTypeGemini:
		userGeminiModels := make([]dto.GeminiModel, len(userOpenAiModels))
		for i, model := range userOpenAiModels {
			userGeminiModels[i] = dto.GeminiModel{
				Name:        model.Id,
				DisplayName: model.Id,
			}
		}
		c.JSON(200, gin.H{
			"models":        userGeminiModels,
			"nextPageToken": nil,
		})
	default:
		c.JSON(200, gin.H{
			"success": true,
			"data":    userOpenAiModels,
			"object":  "list",
		})
	}
}

func ChannelListModels(c *gin.Context) {
	c.JSON(200, gin.H{
		"success": true,
		"data":    openAIModels,
	})
}

func DashboardListModels(c *gin.Context) {
	modelsByChannel := make(map[int][]string, len(channelId2Models))
	for channelType, models := range channelId2Models {
		modelsByChannel[channelType] = append([]string(nil), models...)
	}
	for channelType := 1; channelType <= constant.ChannelTypeDummy; channelType++ {
		if models := channelTypePluginModels(channelType); len(models) > 0 {
			modelsByChannel[channelType] = models
		}
	}
	if c.GetInt("role") != common.RoleRootUser {
		acceptUnsetRatioModel := operation_setting.SelfUseModeEnabled
		if !acceptUnsetRatioModel {
			if userSettings, err := model.GetUserSetting(c.GetInt("id"), false); err == nil {
				acceptUnsetRatioModel = userSettings.AcceptUnsetRatioModel
			}
		}
		allowedModels, _, err := getAllowedModelNames(c, acceptUnsetRatioModel)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"message": common.TranslateMessage(c, i18n.MsgModelGetUserGroupFailed),
			})
			return
		}
		allowed := make(map[string]struct{}, len(allowedModels))
		for _, modelName := range allowedModels {
			allowed[modelName] = struct{}{}
		}
		for channelType, modelNames := range modelsByChannel {
			visible := make([]string, 0, len(modelNames))
			for _, modelName := range modelNames {
				if _, ok := allowed[modelName]; ok {
					visible = append(visible, modelName)
				}
			}
			modelsByChannel[channelType] = visible
		}
	}
	c.JSON(200, gin.H{
		"success": true,
		"data":    modelsByChannel,
	})
}

func EnabledListModels(c *gin.Context) {
	c.JSON(200, gin.H{
		"success": true,
		"data":    model.GetEnabledModels(),
	})
}

func RetrieveModel(c *gin.Context, modelType int) {
	modelId := c.Param("model")
	acceptUnsetRatioModel := operation_setting.SelfUseModeEnabled
	if !acceptUnsetRatioModel && c.GetInt("id") > 0 {
		if userSettings, err := model.GetUserSetting(c.GetInt("id"), false); err == nil {
			acceptUnsetRatioModel = userSettings.AcceptUnsetRatioModel
		}
	}
	allowedModels, ownerGroups, err := getAllowedModelNames(c, acceptUnsetRatioModel)
	if err == nil && common.StringsContains(allowedModels, modelId) {
		owners := getPreferredModelOwners([]string{modelId}, ownerGroups)
		aiModel := buildOpenAIModel(modelId, owners)
		if limit, ok := getListedModelContextLimits([]string{modelId}, ownerGroups)[modelId]; ok {
			aiModel.MaxInputTokens = limit
			aiModel.ContextLength = limit
		}
		switch modelType {
		case constant.ChannelTypeAnthropic:
			c.JSON(200, dto.AnthropicModel{
				ID:             aiModel.Id,
				CreatedAt:      time.Unix(int64(aiModel.Created), 0).UTC().Format(time.RFC3339),
				DisplayName:    aiModel.Id,
				Type:           "model",
				MaxInputTokens: aiModel.MaxInputTokens,
			})
		default:
			c.JSON(200, aiModel)
		}
	} else {
		openAIError := types.OpenAIError{
			Message: i18n.T(c, i18n.MsgModelDoesNotExist, map[string]any{"Model": modelId}),
			Type:    "invalid_request_error",
			Param:   "model",
			Code:    "model_not_found",
		}
		c.JSON(200, gin.H{
			"error": openAIError,
		})
	}
}
