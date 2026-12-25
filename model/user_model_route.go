package model

import (
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

var (
	ErrUserModelRouteConflict       = errors.New("user model route overlaps an existing rule")
	ErrUserModelRouteWildcardTarget = errors.New("user model route target must be a concrete model")
)

// UserModelRouteMaxInjectPrompt bounds the stored prompt so a single route
// cannot push an unbounded prefix into every upstream request.
const UserModelRouteMaxInjectPrompt = 8000

type UserModelRoute struct {
	Id          int    `json:"id"`
	UserId      int    `json:"user_id" gorm:"not null;index:idx_user_model_route_lookup,priority:1"`
	SourceModel string `json:"source_model" gorm:"type:varchar(191);not null;index:idx_user_model_route_lookup,priority:2"`
	TargetModel string `json:"target_model" gorm:"type:varchar(191);not null"`
	PoolName    string `json:"pool_name" gorm:"type:varchar(191);not null"`
	// InjectPrompt is prepended ahead of both the client system prompt and the
	// channel system prompt when the route is used, so a routed request can
	// state the identity the client asked for.
	InjectPrompt string `json:"inject_prompt" gorm:"type:text"`
	AllGroups    bool   `json:"all_groups"`
	// ExecutionGroup remains the first configured execution group for backward
	// compatibility with older clients and persisted rows. New callers should use
	// ExecutionGroups, which is hydrated from the ordered child table below.
	ExecutionGroup  string   `json:"execution_group" gorm:"type:varchar(64);not null"`
	Enabled         bool     `json:"enabled" gorm:"index:idx_user_model_route_lookup,priority:3"`
	CreatedAt       int64    `json:"created_at" gorm:"bigint"`
	UpdatedAt       int64    `json:"updated_at" gorm:"bigint"`
	Groups          []string `json:"groups" gorm:"-:all"`
	ExecutionGroups []string `json:"execution_groups" gorm:"-:all"`
	ChannelIds      []int    `json:"channel_ids" gorm:"-:all"`
	AggregateIds    []int    `json:"aggregate_ids" gorm:"-:all"`
}

type UserModelRouteGroup struct {
	Id        int    `json:"id"`
	RouteId   int    `json:"route_id" gorm:"not null;uniqueIndex:idx_user_model_route_group,priority:1"`
	GroupName string `json:"group_name" gorm:"type:varchar(64);not null;uniqueIndex:idx_user_model_route_group,priority:2;index"`
}

type UserModelRouteChannel struct {
	Id        int `json:"id"`
	RouteId   int `json:"route_id" gorm:"not null;uniqueIndex:idx_user_model_route_channel,priority:1"`
	ChannelId int `json:"channel_id" gorm:"not null;uniqueIndex:idx_user_model_route_channel,priority:2;index"`
}

type UserModelRouteAggregate struct {
	Id          int `json:"id"`
	RouteId     int `json:"route_id" gorm:"not null;uniqueIndex:idx_user_model_route_aggregate,priority:1"`
	AggregateId int `json:"aggregate_id" gorm:"not null;uniqueIndex:idx_user_model_route_aggregate,priority:2;index"`
}

type UserModelRouteExecutionGroup struct {
	Id        int    `json:"id"`
	RouteId   int    `json:"route_id" gorm:"not null;uniqueIndex:idx_user_model_route_execution_group,priority:1"`
	GroupName string `json:"group_name" gorm:"type:varchar(64);not null;uniqueIndex:idx_user_model_route_execution_group,priority:2;index"`
	Position  int    `json:"position" gorm:"not null"`
}

type UserModelRouteCandidateChannel struct {
	Id                    int               `json:"id"`
	Name                  string            `json:"name"`
	Type                  int               `json:"type"`
	Priority              *int64            `json:"priority"`
	Weight                uint              `json:"weight"`
	ExecutionGroups       []string          `json:"execution_groups" gorm:"-"`
	AggregateId           *int              `json:"aggregate_id,omitempty"`
	AggregateName         string            `json:"aggregate_name,omitempty"`
	ProtocolCompatibility map[string]string `json:"protocol_compatibility" gorm:"-"`
	BaseURL               *string           `json:"-"`
	OtherSettings         string            `json:"-"`
	InheritAggregateURL   bool              `json:"-"`
	AggregateBaseURL      string            `json:"-"`
}

func (route *UserModelRoute) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	if route.CreatedAt == 0 {
		route.CreatedAt = now
	}
	if route.UpdatedAt == 0 {
		route.UpdatedAt = now
	}
	return nil
}

func normalizeRouteChannelIds(channelIds []int) []int {
	seen := make(map[int]struct{}, len(channelIds))
	normalized := make([]int, 0, len(channelIds))
	for _, channelId := range channelIds {
		if channelId <= 0 {
			continue
		}
		if _, exists := seen[channelId]; exists {
			continue
		}
		seen[channelId] = struct{}{}
		normalized = append(normalized, channelId)
	}
	sort.Ints(normalized)
	return normalized
}

func hydrateUserModelRoutesWithTx(tx *gorm.DB, routes []*UserModelRoute) error {
	if len(routes) == 0 {
		return nil
	}
	routeById := make(map[int]*UserModelRoute, len(routes))
	ids := make([]int, 0, len(routes))
	for _, route := range routes {
		if route == nil || route.Id <= 0 {
			continue
		}
		route.Groups = []string{}
		route.ExecutionGroups = []string{}
		route.ChannelIds = []int{}
		route.AggregateIds = []int{}
		routeById[route.Id] = route
		ids = append(ids, route.Id)
	}
	if len(ids) == 0 {
		return nil
	}
	var groups []UserModelRouteGroup
	if err := tx.Where("route_id IN ?", ids).Order("group_name asc").Find(&groups).Error; err != nil {
		if policyTableMissing(err) {
			return nil
		}
		return err
	}
	for _, group := range groups {
		if route := routeById[group.RouteId]; route != nil {
			route.Groups = append(route.Groups, group.GroupName)
		}
	}
	var executionGroups []UserModelRouteExecutionGroup
	if err := tx.Where("route_id IN ?", ids).Order("route_id asc, position asc, id asc").Find(&executionGroups).Error; err != nil {
		if !policyTableMissing(err) {
			return err
		}
	} else {
		for _, group := range executionGroups {
			if route := routeById[group.RouteId]; route != nil {
				route.ExecutionGroups = append(route.ExecutionGroups, group.GroupName)
			}
		}
	}
	for _, route := range routes {
		if route == nil || len(route.ExecutionGroups) > 0 {
			continue
		}
		if legacyGroup := strings.TrimSpace(route.ExecutionGroup); legacyGroup != "" {
			route.ExecutionGroups = []string{legacyGroup}
		}
	}
	var channels []UserModelRouteChannel
	if err := tx.Where("route_id IN ?", ids).Order("channel_id asc").Find(&channels).Error; err != nil {
		if policyTableMissing(err) {
			return nil
		}
		return err
	}
	for _, channel := range channels {
		if route := routeById[channel.RouteId]; route != nil {
			route.ChannelIds = append(route.ChannelIds, channel.ChannelId)
		}
	}
	var routeAggregates []UserModelRouteAggregate
	if err := tx.Where("route_id IN ?", ids).Order("aggregate_id asc").Find(&routeAggregates).Error; err != nil {
		if !policyTableMissing(err) {
			return err
		}
	} else {
		for _, item := range routeAggregates {
			if route := routeById[item.RouteId]; route != nil {
				route.AggregateIds = append(route.AggregateIds, item.AggregateId)
			}
		}
	}
	return nil
}

func GetUserModelRoutes(userId int) ([]*UserModelRoute, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	var routes []*UserModelRoute
	if err := DB.Where("user_id = ?", userId).Order("source_model asc, all_groups asc, id asc").Find(&routes).Error; err != nil {
		if policyTableMissing(err) {
			return []*UserModelRoute{}, nil
		}
		return nil, err
	}
	if err := hydrateUserModelRoutesWithTx(DB, routes); err != nil {
		return nil, err
	}
	return routes, nil
}

func GetUserModelRoute(userId int, routeId int) (*UserModelRoute, error) {
	if userId <= 0 || routeId <= 0 {
		return nil, errors.New("invalid user model route")
	}
	route := &UserModelRoute{}
	if err := DB.Where("id = ? AND user_id = ?", routeId, userId).First(route).Error; err != nil {
		return nil, err
	}
	if err := hydrateUserModelRoutesWithTx(DB, []*UserModelRoute{route}); err != nil {
		return nil, err
	}
	return route, nil
}

// SetUserModelRouteEnabled changes only the route's runtime status. Keeping
// this separate from SaveUserModelRoute lets administrators disable a stale
// route even when its former channel or execution group is no longer valid.
func SetUserModelRouteEnabled(userId int, routeId int, enabled bool) (*UserModelRoute, error) {
	if userId <= 0 || routeId <= 0 {
		return nil, errors.New("invalid user model route")
	}
	var route *UserModelRoute
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		stored := &UserModelRoute{}
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", routeId, userId).First(stored).Error; err != nil {
			return err
		}
		stored.Enabled = enabled
		stored.UpdatedAt = common.GetTimestamp()
		if err := tx.Model(&UserModelRoute{}).
			Where("id = ? AND user_id = ?", routeId, userId).
			Updates(map[string]interface{}{
				"enabled":    stored.Enabled,
				"updated_at": stored.UpdatedAt,
			}).Error; err != nil {
			return err
		}
		if err := hydrateUserModelRoutesWithTx(tx, []*UserModelRoute{stored}); err != nil {
			return err
		}
		route = stored
		return nil
	})
	if err == nil {
		InvalidateUserModelRouteCache(userId)
	}
	return route, err
}

func GetApplicableUserModelRoute(userId int, sourceModel string, group string) (*UserModelRoute, error) {
	group = strings.TrimSpace(group)
	if group == "" {
		return nil, nil
	}
	return GetApplicableUserModelRouteForGroups(userId, sourceModel, []string{group})
}

// GetApplicableUserModelRouteForGroups resolves scoped rules in the supplied
// group order and uses an all-groups rule only as a fallback. This makes auto
// tokens deterministic for users with ordered memberships.
func GetApplicableUserModelRouteForGroups(userId int, sourceModel string, groups []string) (*UserModelRoute, error) {
	sourceModel = strings.TrimSpace(sourceModel)
	groups = normalizeOrderedPolicyValues(groups)
	if userId <= 0 || sourceModel == "" || len(groups) == 0 {
		return nil, nil
	}
	routes, err := enabledUserModelRouteCache.get(userId, func() ([]*UserModelRoute, error) {
		var enabledRoutes []*UserModelRoute
		if err := DB.Where("user_id = ? AND enabled = ?", userId, true).
			Order("all_groups asc, id asc").Find(&enabledRoutes).Error; err != nil {
			if policyTableMissing(err) {
				return []*UserModelRoute{}, nil
			}
			return nil, err
		}
		if err := hydrateUserModelRoutesWithTx(DB, enabledRoutes); err != nil {
			return nil, err
		}
		return enabledRoutes, nil
	})
	if err != nil {
		return nil, err
	}
	var fallback *UserModelRoute
	for _, route := range routes {
		if route == nil || route.SourceModel != sourceModel {
			continue
		}
		if route.AllGroups {
			if fallback == nil {
				fallback = route
			}
			continue
		}
	}
	for _, group := range groups {
		for _, route := range routes {
			if route.SourceModel == sourceModel && !route.AllGroups && userModelRouteAppliesToGroup(route, group) {
				return route, nil
			}
		}
	}
	return fallback, nil
}

func userModelRouteAppliesToGroup(route *UserModelRoute, group string) bool {
	if route == nil || strings.TrimSpace(group) == "" {
		return false
	}
	if route.AllGroups {
		return true
	}
	for _, routeGroup := range route.Groups {
		if routeGroup == group {
			return true
		}
	}
	return false
}

func GetEnabledUserModelRouteSources(userId int, groups []string) ([]string, error) {
	if userId <= 0 || len(groups) == 0 {
		return []string{}, nil
	}
	routes, err := GetUserModelRoutes(userId)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	sources := make([]string, 0)
	for _, route := range routes {
		if route == nil || !route.Enabled {
			continue
		}
		applies := false
		for _, group := range groups {
			if userModelRouteAppliesToGroup(route, group) {
				applies = true
				break
			}
		}
		if !applies {
			continue
		}
		if _, exists := seen[route.SourceModel]; exists {
			continue
		}
		seen[route.SourceModel] = struct{}{}
		sources = append(sources, route.SourceModel)
	}
	sort.Strings(sources)
	return sources, nil
}

func GetUserModelRouteTargetModels() ([]string, error) {
	models := make([]string, 0)
	err := DB.Table("abilities").
		Select("abilities.model").
		Joins("JOIN channels ON abilities.channel_id = channels.id").
		Where("abilities.enabled = ? AND channels.status = ? AND abilities.model <> ?", true, common.ChannelStatusEnabled, "").
		Distinct().
		Order("abilities.model asc").
		Pluck("abilities.model", &models).Error
	if err != nil {
		return nil, err
	}
	concreteModels := make([]string, 0, len(models))
	for _, modelName := range models {
		if IsConcreteUserModelRouteTarget(modelName) {
			concreteModels = append(concreteModels, modelName)
		}
	}
	return concreteModels, nil
}

func GetUserModelRouteCandidateChannels(group, modelName string) ([]UserModelRouteCandidateChannel, error) {
	group = strings.TrimSpace(group)
	modelName = strings.TrimSpace(modelName)
	if group == "" || !IsConcreteUserModelRouteTarget(modelName) {
		return []UserModelRouteCandidateChannel{}, nil
	}

	query := DB.Table("abilities").
		Select("channels.id AS id, channels.name AS name, channels.type AS type, abilities.priority AS priority, abilities.weight AS weight, channels.aggregate_id AS aggregate_id, channel_aggregates.name AS aggregate_name, channels.base_url AS base_url, channels.settings AS other_settings, channels.inherit_aggregate_base_url AS inherit_aggregate_url, channel_aggregates.base_url AS aggregate_base_url").
		Joins("JOIN channels ON abilities.channel_id = channels.id").
		Joins("LEFT JOIN channel_aggregates ON channel_aggregates.id = channels.aggregate_id").
		Where("abilities."+commonGroupCol+" = ? AND abilities.enabled = ? AND channels.status = ?", group, true, common.ChannelStatusEnabled).
		Order("abilities.priority DESC").
		Order("abilities.weight DESC").
		Order("channels.id ASC")

	channels := make([]UserModelRouteCandidateChannel, 0)
	if err := query.Where("abilities.model = ?", modelName).Scan(&channels).Error; err != nil {
		return nil, err
	}
	if len(channels) > 0 {
		return channels, nil
	}

	normalizedModel := ratio_setting.FormatMatchingModelName(modelName)
	if normalizedModel == "" || normalizedModel == modelName {
		return channels, nil
	}
	if err := query.Where("abilities.model = ?", normalizedModel).Scan(&channels).Error; err != nil {
		return nil, err
	}
	return channels, nil
}

// GetUserModelRouteCandidateChannelsForGroups returns the union of channels
// that can serve the target model in any configured execution group. A channel
// keeps the first group's priority/weight metadata because execution-group order
// is also the route's cross-group preference order.
func GetUserModelRouteCandidateChannelsForGroups(groups []string, modelName string) ([]UserModelRouteCandidateChannel, error) {
	groups = normalizeOrderedPolicyValues(groups)
	if len(groups) == 0 || !IsConcreteUserModelRouteTarget(modelName) {
		return []UserModelRouteCandidateChannel{}, nil
	}

	channels := make([]UserModelRouteCandidateChannel, 0)
	channelIndexes := make(map[int]int)
	for _, group := range groups {
		groupChannels, err := GetUserModelRouteCandidateChannels(group, modelName)
		if err != nil {
			return nil, err
		}
		for _, candidate := range groupChannels {
			if index, exists := channelIndexes[candidate.Id]; exists {
				channels[index].ExecutionGroups = append(channels[index].ExecutionGroups, group)
				continue
			}
			candidate.ExecutionGroups = []string{group}
			channelIndexes[candidate.Id] = len(channels)
			channels = append(channels, candidate)
		}
	}
	return channels, nil
}

func GetUserModelRouteExecutionGroupChannelCounts(modelName string) (map[string]int64, error) {
	modelName = strings.TrimSpace(modelName)
	counts := make(map[string]int64)
	if !IsConcreteUserModelRouteTarget(modelName) {
		return counts, nil
	}
	type groupCount struct {
		GroupName string
		Count     int64
	}
	load := func(candidateModel string) ([]groupCount, error) {
		rows := make([]groupCount, 0)
		err := DB.Table("abilities").
			Select("abilities."+commonGroupCol+" AS group_name, COUNT(DISTINCT abilities.channel_id) AS count").
			Joins("JOIN channels ON abilities.channel_id = channels.id").
			Where("abilities.model = ? AND abilities.enabled = ? AND channels.status = ?", candidateModel, true, common.ChannelStatusEnabled).
			Group("abilities." + commonGroupCol).
			Scan(&rows).Error
		return rows, err
	}
	exactRows, err := load(modelName)
	if err != nil {
		return nil, err
	}
	for _, row := range exactRows {
		counts[row.GroupName] = row.Count
	}
	normalizedModel := ratio_setting.FormatMatchingModelName(modelName)
	if normalizedModel != "" && normalizedModel != modelName {
		fallbackRows, err := load(normalizedModel)
		if err != nil {
			return nil, err
		}
		for _, row := range fallbackRows {
			if _, hasExactMatch := counts[row.GroupName]; !hasExactMatch {
				counts[row.GroupName] = row.Count
			}
		}
	}
	return counts, nil
}

func IsConcreteUserModelRouteTarget(modelName string) bool {
	modelName = strings.TrimSpace(modelName)
	return modelName != "" && !strings.Contains(modelName, "*")
}

func SaveUserModelRoute(route *UserModelRoute) error {
	if err := normalizeUserModelRouteForSave(route); err != nil {
		return err
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", route.UserId).First(&user).Error; err != nil {
			return err
		}
		return saveUserModelRouteWithTx(tx, route)
	})
	if err == nil {
		InvalidateUserModelRouteCache(route.UserId)
	}
	return err
}

// NormalizeUserModelRouteExecutionGroups keeps the ordered multi-group field
// authoritative while preserving the legacy singular field for compatibility.
func NormalizeUserModelRouteExecutionGroups(route *UserModelRoute) {
	if route == nil {
		return
	}
	legacyGroup := strings.TrimSpace(route.ExecutionGroup)
	route.ExecutionGroups = normalizeOrderedPolicyValues(route.ExecutionGroups)
	if len(route.ExecutionGroups) == 0 && legacyGroup != "" {
		route.ExecutionGroups = []string{legacyGroup}
	}
	if len(route.ExecutionGroups) == 0 {
		route.ExecutionGroup = ""
		return
	}
	route.ExecutionGroup = route.ExecutionGroups[0]
}

// ReplaceUserModelRoutes swaps the user's complete route set in one
// transaction: every existing route is removed and the payload is written
// through the same per-route validation and conflict checks as single saves,
// so an overlapping pair inside the payload rolls the whole replace back.
func ReplaceUserModelRoutes(userId int, routes []*UserModelRoute) error {
	if userId <= 0 {
		return errors.New("invalid user id")
	}
	for _, route := range routes {
		if route == nil {
			return errors.New("invalid user model route")
		}
		route.Id = 0
		route.UserId = userId
		if err := normalizeUserModelRouteForSave(route); err != nil {
			return err
		}
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		var routeIds []int
		if err := tx.Model(&UserModelRoute{}).Where("user_id = ?", userId).Pluck("id", &routeIds).Error; err != nil {
			return err
		}
		if len(routeIds) > 0 {
			if err := tx.Where("route_id IN ?", routeIds).Delete(&UserModelRouteGroup{}).Error; err != nil {
				return err
			}
			if err := tx.Where("route_id IN ?", routeIds).Delete(&UserModelRouteExecutionGroup{}).Error; err != nil {
				return err
			}
			if err := tx.Where("route_id IN ?", routeIds).Delete(&UserModelRouteChannel{}).Error; err != nil {
				return err
			}
			if err := tx.Where("route_id IN ?", routeIds).Delete(&UserModelRouteAggregate{}).Error; err != nil && !policyTableMissing(err) {
				return err
			}
			if err := tx.Where("user_id = ?", userId).Delete(&UserModelRoute{}).Error; err != nil {
				return err
			}
		}
		for _, route := range routes {
			if err := saveUserModelRouteWithTx(tx, route); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		InvalidateUserModelRouteCache(userId)
	}
	return err
}

func normalizeUserModelRouteForSave(route *UserModelRoute) error {
	if route == nil || route.UserId <= 0 {
		return errors.New("invalid user model route")
	}
	route.SourceModel = strings.TrimSpace(route.SourceModel)
	route.TargetModel = strings.TrimSpace(route.TargetModel)
	route.PoolName = strings.TrimSpace(route.PoolName)
	if route.PoolName == "" {
		route.PoolName = route.SourceModel + " → " + route.TargetModel
	}
	NormalizeUserModelRouteExecutionGroups(route)
	route.InjectPrompt = strings.TrimSpace(route.InjectPrompt)
	route.Groups = normalizePolicyValues(route.Groups)
	route.ChannelIds = normalizeRouteChannelIds(route.ChannelIds)
	route.AggregateIds = normalizeRouteChannelIds(route.AggregateIds)
	if route.SourceModel == "" || route.TargetModel == "" || len(route.ExecutionGroups) == 0 || (len(route.ChannelIds) == 0 && len(route.AggregateIds) == 0) {
		return errors.New("incomplete user model route")
	}
	if !IsConcreteUserModelRouteTarget(route.TargetModel) {
		return ErrUserModelRouteWildcardTarget
	}
	if len(route.PoolName) > 191 {
		return errors.New("user model route pool name is too long")
	}
	if utf8.RuneCountInString(route.InjectPrompt) > UserModelRouteMaxInjectPrompt {
		return errors.New("user model route inject prompt is too long")
	}
	if !route.AllGroups && len(route.Groups) == 0 {
		return errors.New("a scoped user model route requires groups")
	}
	return nil
}

func saveUserModelRouteWithTx(tx *gorm.DB, route *UserModelRoute) error {
	if route.Id > 0 {
		var existing UserModelRoute
		if err := tx.Where("id = ? AND user_id = ?", route.Id, route.UserId).First(&existing).Error; err != nil {
			return err
		}
	}

	conflictQuery := tx.Model(&UserModelRoute{}).
		Where("user_id = ? AND source_model = ?", route.UserId, route.SourceModel)
	if route.Id > 0 {
		conflictQuery = conflictQuery.Where("user_model_routes.id <> ?", route.Id)
	}
	var conflictCount int64
	if route.AllGroups {
		// An all-groups rule owns the source model for every scope. It must
		// therefore conflict with both existing all-groups and scoped rules.
		if err := conflictQuery.Count(&conflictCount).Error; err != nil {
			return err
		}
	} else {
		// Use a LEFT JOIN so an existing all-groups rule (which has no child
		// rows) is still considered a conflict. Distinct avoids counting one
		// route more than once when several selected groups overlap.
		conflictQuery = conflictQuery.
			Joins("LEFT JOIN user_model_route_groups ON user_model_route_groups.route_id = user_model_routes.id").
			Where("user_model_routes.all_groups = ? OR user_model_route_groups.group_name IN ?", true, route.Groups).
			Distinct("user_model_routes.id")
		if err := conflictQuery.Count(&conflictCount).Error; err != nil {
			return err
		}
	}
	if conflictCount > 0 {
		return ErrUserModelRouteConflict
	}

	route.UpdatedAt = common.GetTimestamp()
	if route.Id == 0 {
		if err := tx.Create(route).Error; err != nil {
			return err
		}
	} else if err := tx.Model(&UserModelRoute{}).Where("id = ? AND user_id = ?", route.Id, route.UserId).
		Updates(map[string]interface{}{
			"source_model":    route.SourceModel,
			"target_model":    route.TargetModel,
			"pool_name":       route.PoolName,
			"all_groups":      route.AllGroups,
			"execution_group": route.ExecutionGroup,
			"inject_prompt":   route.InjectPrompt,
			"enabled":         route.Enabled,
			"updated_at":      route.UpdatedAt,
		}).Error; err != nil {
		return err
	}
	if err := tx.Where("route_id = ?", route.Id).Delete(&UserModelRouteGroup{}).Error; err != nil {
		return err
	}
	if err := tx.Where("route_id = ?", route.Id).Delete(&UserModelRouteExecutionGroup{}).Error; err != nil {
		return err
	}
	if err := tx.Where("route_id = ?", route.Id).Delete(&UserModelRouteChannel{}).Error; err != nil {
		return err
	}
	if err := tx.Where("route_id = ?", route.Id).Delete(&UserModelRouteAggregate{}).Error; err != nil && !policyTableMissing(err) {
		return err
	}
	if !route.AllGroups {
		groups := make([]UserModelRouteGroup, 0, len(route.Groups))
		for _, group := range route.Groups {
			groups = append(groups, UserModelRouteGroup{RouteId: route.Id, GroupName: group})
		}
		if err := tx.Create(&groups).Error; err != nil {
			return err
		}
	}
	executionGroups := make([]UserModelRouteExecutionGroup, 0, len(route.ExecutionGroups))
	for position, group := range route.ExecutionGroups {
		executionGroups = append(executionGroups, UserModelRouteExecutionGroup{
			RouteId:   route.Id,
			GroupName: group,
			Position:  position,
		})
	}
	if err := tx.Create(&executionGroups).Error; err != nil {
		return err
	}
	if len(route.ChannelIds) > 0 {
		channels := make([]UserModelRouteChannel, 0, len(route.ChannelIds))
		for _, channelId := range route.ChannelIds {
			channels = append(channels, UserModelRouteChannel{RouteId: route.Id, ChannelId: channelId})
		}
		if err := tx.Create(&channels).Error; err != nil {
			return err
		}
	}
	if len(route.AggregateIds) > 0 {
		aggregates := make([]UserModelRouteAggregate, 0, len(route.AggregateIds))
		for _, aggregateId := range route.AggregateIds {
			aggregates = append(aggregates, UserModelRouteAggregate{RouteId: route.Id, AggregateId: aggregateId})
		}
		if err := tx.Create(&aggregates).Error; err != nil {
			return err
		}
	}
	return nil
}

func DeleteUserModelRoute(userId int, routeId int) error {
	if userId <= 0 || routeId <= 0 {
		return errors.New("invalid user model route")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		var route UserModelRoute
		if err := tx.Where("id = ? AND user_id = ?", routeId, userId).First(&route).Error; err != nil {
			return err
		}
		if err := tx.Where("route_id = ?", routeId).Delete(&UserModelRouteGroup{}).Error; err != nil {
			return err
		}
		if err := tx.Where("route_id = ?", routeId).Delete(&UserModelRouteExecutionGroup{}).Error; err != nil {
			return err
		}
		if err := tx.Where("route_id = ?", routeId).Delete(&UserModelRouteChannel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("route_id = ?", routeId).Delete(&UserModelRouteAggregate{}).Error; err != nil && !policyTableMissing(err) {
			return err
		}
		return tx.Delete(&route).Error
	})
	if err == nil {
		InvalidateUserModelRouteCache(userId)
	}
	return err
}

func cleanupUserModelRouteAggregatesWithTx(tx *gorm.DB, aggregateId int) error {
	if tx == nil || aggregateId <= 0 {
		return nil
	}
	if err := tx.Where("aggregate_id = ?", aggregateId).Delete(&UserModelRouteAggregate{}).Error; err != nil && !policyTableMissing(err) {
		return err
	}
	return nil
}

// ResolveUserModelRouteChannelIds merges explicitly bound channel IDs with
// current member channel IDs of any bound aggregates.
func ResolveUserModelRouteChannelIds(route *UserModelRoute) ([]int, error) {
	if route == nil {
		return []int{}, nil
	}
	seen := make(map[int]struct{}, len(route.ChannelIds))
	resolved := make([]int, 0, len(route.ChannelIds))
	for _, channelId := range route.ChannelIds {
		if channelId <= 0 {
			continue
		}
		if _, ok := seen[channelId]; ok {
			continue
		}
		seen[channelId] = struct{}{}
		resolved = append(resolved, channelId)
	}
	if len(route.AggregateIds) > 0 {
		var aggregateChannelIds []int
		if err := DB.Model(&Channel{}).
			Where("aggregate_id IN ?", route.AggregateIds).
			Pluck("id", &aggregateChannelIds).Error; err != nil {
			return nil, err
		}
		for _, channelId := range aggregateChannelIds {
			if channelId <= 0 {
				continue
			}
			if _, ok := seen[channelId]; ok {
				continue
			}
			seen[channelId] = struct{}{}
			resolved = append(resolved, channelId)
		}
	}
	sort.Ints(resolved)
	return resolved, nil
}
