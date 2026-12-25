package controller

import (
	"fmt"
	hostdto "github.com/QuantumNous/new-api/dto"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service/clientpolicy"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type listModelsResponse struct {
	Success bool               `json:"success"`
	Data    []dto.OpenAIModels `json:"data"`
	Object  string             `json:"object"`
}

type userModelsResponse struct {
	Success bool     `json:"success"`
	Data    []string `json:"data"`
}

func setupModelListControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousMainDatabaseType := common.MainDatabaseType()
	previousLogDatabaseType := common.LogDatabaseType()
	previousRedisEnabled := common.RedisEnabled
	previousGinMode := gin.Mode()

	initModelListColumnNames(t)

	gin.SetMode(gin.TestMode)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db

	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.ChannelUpstreamModelStateRecord{}, &model.Ability{}, &model.Model{}, &model.Vendor{}, &model.Option{}, &model.AuditLog{}, &model.UserSubscription{}))

	t.Cleanup(func() {
		model.InvalidatePricingCache()
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.SetDatabaseTypes(previousMainDatabaseType, previousLogDatabaseType)
		common.RedisEnabled = previousRedisEnabled
		gin.SetMode(previousGinMode)
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

func initModelListColumnNames(t *testing.T) {
	t.Helper()

	originalIsMasterNode := common.IsMasterNode
	originalSQLitePath := common.SQLitePath
	originalMainDatabaseType := common.MainDatabaseType()
	originalLogDatabaseType := common.LogDatabaseType()
	originalSQLDSN, hadSQLDSN := os.LookupEnv("SQL_DSN")
	defer func() {
		common.IsMasterNode = originalIsMasterNode
		common.SQLitePath = originalSQLitePath
		common.SetDatabaseTypes(originalMainDatabaseType, originalLogDatabaseType)
		if hadSQLDSN {
			require.NoError(t, os.Setenv("SQL_DSN", originalSQLDSN))
		} else {
			require.NoError(t, os.Unsetenv("SQL_DSN"))
		}
	}()

	common.IsMasterNode = false
	common.SQLitePath = fmt.Sprintf("file:%s_init?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, os.Setenv("SQL_DSN", "local"))

	require.NoError(t, model.InitDB())
	if model.DB != nil {
		sqlDB, err := model.DB.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	}
}

func withTieredBillingConfig(t *testing.T, modes map[string]string, exprs map[string]string) {
	t.Helper()

	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		if strings.HasPrefix(key, "billing_setting.") {
			saved[key] = value
		}
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
		model.InvalidatePricingCache()
	})

	modeBytes, err := common.Marshal(modes)
	require.NoError(t, err)
	exprBytes, err := common.Marshal(exprs)
	require.NoError(t, err)

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": string(modeBytes),
		"billing_setting.billing_expr": string(exprBytes),
	}))
	model.InvalidatePricingCache()
}

func withSelfUseModeDisabled(t *testing.T) {
	t.Helper()

	original := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = false
	t.Cleanup(func() {
		operation_setting.SelfUseModeEnabled = original
	})
}

func withSelfUseModeEnabled(t *testing.T) {
	t.Helper()

	original := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = true
	t.Cleanup(func() {
		operation_setting.SelfUseModeEnabled = original
	})
}

func decodeListModelsPayload(t *testing.T, recorder *httptest.ResponseRecorder) listModelsResponse {
	t.Helper()

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload listModelsResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	require.Equal(t, "list", payload.Object)
	return payload
}

func decodeListModelsResponse(t *testing.T, recorder *httptest.ResponseRecorder) map[string]struct{} {
	t.Helper()

	payload := decodeListModelsPayload(t, recorder)
	ids := make(map[string]struct{}, len(payload.Data))
	for _, item := range payload.Data {
		ids[item.Id] = struct{}{}
	}
	return ids
}

func pricingByModelName(pricings []model.Pricing) map[string]model.Pricing {
	byName := make(map[string]model.Pricing, len(pricings))
	for _, pricing := range pricings {
		byName[pricing.ModelName] = pricing
	}
	return byName
}

func modelSquareData[T any](t *testing.T, handler gin.HandlerFunc, path, userGroup string) T {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, path, nil)
	if userGroup != "" {
		common.SetContextKey(ctx, constant.ContextKeyUserGroup, userGroup)
		require.NoError(t, model.DB.AutoMigrate(&model.UserGroupMembership{}))
		username := fmt.Sprintf("model-square-%d", time.Now().UnixNano())
		user := model.User{
			Username: username,
			AffCode:  username,
			Group:    "default",
			Role:     common.RoleCommonUser,
			Status:   common.UserStatusEnabled,
		}
		require.NoError(t, model.DB.Create(&user).Error)
		manual := true
		groups := []string{"default"}
		if userGroup != "default" {
			groups = append(groups, userGroup)
		}
		memberships := make([]model.UserGroupMembership, 0, len(groups))
		for index, group := range groups {
			memberships = append(memberships, model.UserGroupMembership{
				UserId: user.Id, GroupName: group, SortOrder: index, Manual: &manual,
			})
		}
		require.NoError(t, model.DB.Create(&memberships).Error)
		ctx.Set("id", user.Id)
	}
	handler(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
		Data    T    `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	return response.Data
}

func TestModelSquareGroupVisibility(t *testing.T) {
	originalGroups := setting.UserUsableGroups2JSONString()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
	})

	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Public","internal":"Internal"}`))
			channel := model.Channel{
				Name:   "model-square-visibility",
				Type:   constant.ChannelTypeOpenAI,
				Key:    "test-key",
				Status: common.ChannelStatusEnabled,
				Models: "shared,private-only,wildcard",
				Group:  "default,internal,all",
			}
			require.NoError(t, db.Create(&channel).Error)
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"internal":2}`))
			require.NoError(t, db.Create(&[]model.Ability{
				{Model: "shared", Group: "default", ChannelId: channel.Id, Enabled: true},
				{Model: "shared", Group: "internal", ChannelId: channel.Id, Enabled: true},
				{Model: "private-only", Group: "internal", ChannelId: channel.Id, Enabled: true},
				{Model: "wildcard", Group: "all", ChannelId: channel.Id, Enabled: true},
				{Model: "wildcard", Group: "internal", ChannelId: channel.Id, Enabled: true},
			}).Error)
			model.InvalidatePricingCache()
			t.Cleanup(model.InvalidatePricingCache)

			guest := pricingByModelName(modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", ""))
			assert.Equal(t, []string{"default"}, guest["shared"].EnableGroup)
			assert.Equal(t, []string{"all"}, guest["wildcard"].EnableGroup)
			assert.NotContains(t, guest, "private-only")
			member := pricingByModelName(modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", "internal"))
			assert.ElementsMatch(t, []string{"default", "internal"}, member["shared"].EnableGroup)
			assert.Equal(t, []string{"internal"}, member["private-only"].EnableGroup)

			require.NoError(t, db.AutoMigrate(&model.PerfMetric{}, &model.PerfMetricInstance{}))
			ts := time.Now().Add(-time.Hour).Unix()
			require.NoError(t, db.Create(&[]model.PerfMetric{
				{ModelName: "shared", Group: "default", BucketTs: ts, RequestCount: 1, SuccessCount: 1},
				{ModelName: "shared", Group: "internal", BucketTs: ts, RequestCount: 1},
				{ModelName: "private-only", Group: "internal", BucketTs: ts, RequestCount: 1},
			}).Error)
			const detailPath = "/api/perf-metrics?model=shared"
			const summaryPath = "/api/perf-metrics/summary?recent_model=private-only"
			detail := modelSquareData[perfmetrics.QueryResult](t, GetPerfMetrics, detailPath, "")
			require.Len(t, detail.Groups, 1)
			assert.Equal(t, "default", detail.Groups[0].Group)
			deniedRecorder := httptest.NewRecorder()
			deniedContext, _ := gin.CreateTestContext(deniedRecorder)
			deniedContext.Request = httptest.NewRequest(http.MethodGet, detailPath+"&group=internal", nil)
			GetPerfMetrics(deniedContext)
			assert.Equal(t, http.StatusNotFound, deniedRecorder.Code)
			assert.NotContains(t, deniedRecorder.Body.String(), "internal")
			summary := modelSquareData[perfmetrics.SummaryAllResult](t, GetPerfMetricsSummary, summaryPath, "")
			require.Len(t, summary.Models, 1)
			assert.Equal(t, "shared", summary.Models[0].ModelName)
			assert.Equal(t, 100.0, summary.Models[0].SuccessRate)
			assert.NotContains(t, summary.RecentSuccessSeries, "private-only")
			allowed := modelSquareData[perfmetrics.QueryResult](t, GetPerfMetrics, detailPath+"&group=internal", "internal")
			require.Len(t, allowed.Groups, 1)
			assert.Equal(t, "internal", allowed.Groups[0].Group)

			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{}`))
			assert.Empty(t, modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", ""))
			revokedRecorder := httptest.NewRecorder()
			revokedContext, _ := gin.CreateTestContext(revokedRecorder)
			revokedContext.Request = httptest.NewRequest(http.MethodGet, detailPath, nil)
			GetPerfMetrics(revokedContext)
			assert.Equal(t, http.StatusNotFound, revokedRecorder.Code)
			assert.Empty(t, modelSquareData[perfmetrics.SummaryAllResult](t, GetPerfMetricsSummary, summaryPath, "").Models)
			dashboard := modelSquareData[perfmetrics.SummaryAllResult](t, GetDashboardPerfMetricsSummary, "/api/data/perf-metrics/summary", "")
			assert.Empty(t, dashboard.Models)
			assert.Nil(t, dashboard.Summary)
		})
	}
}

func TestModelSquareOrderFollowsSavedSetting(t *testing.T) {
	originalGroups := setting.UserUsableGroups2JSONString()
	originalOrder := *operation_setting.GetModelSquareSetting()
	originalDataExport := common.DataExportEnabled
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalGroups))
		*operation_setting.GetModelSquareSetting() = originalOrder
		common.DataExportEnabled = originalDataExport
	})

	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			// The service caches usage across databases, so usage ordering is
			// covered in the service tests and the query is checked directly below.
			common.DataExportEnabled = false
			*operation_setting.GetModelSquareSetting() = operation_setting.ModelSquareSetting{SortMode: "manual", SortMetric: "tokens", SortDays: 7, SortModels: []string{}}
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Public"}`))
			vendor := model.Vendor{Name: "Acme", Icon: "Acme.Color"}
			require.NoError(t, db.Create(&vendor).Error)
			require.NoError(t, db.Create(&model.Model{ModelName: "vip-only", Icon: "Vip.Color", VendorID: vendor.Id, Status: 1}).Error)
			channel := model.Channel{
				Name:   "model-square-order",
				Type:   constant.ChannelTypeOpenAI,
				Key:    "test-key",
				Status: common.ChannelStatusEnabled,
				Models: "alpha,gamma,vip-only",
				Group:  "default,vip",
			}
			require.NoError(t, db.Create(&channel).Error)
			require.NoError(t, db.Create(&[]model.Ability{
				{Model: "alpha", Group: "default", ChannelId: channel.Id, Enabled: true},
				{Model: "gamma", Group: "default", ChannelId: channel.Id, Enabled: true},
				{Model: "vip-only", Group: "vip", ChannelId: channel.Id, Enabled: true},
			}).Error)
			model.InvalidatePricingCache()
			t.Cleanup(model.InvalidatePricingCache)

			manual := []string{"gamma", "alpha"}
			for _, step := range []struct {
				key, value string
				rejected   bool
				want       []string
			}{
				{want: []string{}},
				{key: "model_square_setting.sort_models", value: `["gamma","vip-only","alpha","gamma"]`, want: manual},
				{key: "model_square_setting.sort_mode", value: "random", rejected: true, want: manual},
				{key: "model_square_setting.sort_metric", value: "cost", rejected: true, want: manual},
				{key: "model_square_setting.sort_days", value: "3", rejected: true, want: manual},
				{key: "model_square_setting.sort_models", value: `"gamma"`, rejected: true, want: manual},
			} {
				if step.key != "" {
					err := model.UpdateOption(step.key, step.value)
					if step.rejected {
						require.Error(t, err, step.key)
					} else {
						require.NoError(t, err, step.key)
					}
				}
				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
				GetPricing(ctx)
				require.Equal(t, http.StatusOK, recorder.Code)
				var response struct {
					ModelOrder map[string][]string `json:"model_order"`
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				assert.Equal(t, map[string][]string{"recommended": step.want, "requests": {}, "tokens": {}}, response.ModelOrder, step.key)
			}

			// The admin preview offers the models of every group.
			assert.ElementsMatch(t, []modelSquareUsage{
				{ModelName: "alpha"},
				{ModelName: "gamma"},
				{ModelName: "vip-only", Icon: "Vip.Color", VendorName: "Acme", VendorIcon: "Acme.Color"},
			}, modelSquareData[[]modelSquareUsage](t, GetModelSquareUsage, "/api/models/square_usage?days=7", ""))

			require.NoError(t, db.AutoMigrate(&model.QuotaData{}))
			now := time.Now().Unix()
			require.NoError(t, db.Create(&[]model.QuotaData{
				{UserID: 1, Username: "a", ModelName: "alpha", CreatedAt: now - 3600, Count: 3, TokenUsed: 100},
				{UserID: 2, Username: "b", ModelName: "alpha", CreatedAt: now - 7200, Count: 2},
				{UserID: 1, Username: "a", ModelName: "vip-only", CreatedAt: now - 3600, Count: 1},
				{UserID: 1, Username: "a", ModelName: "gamma", CreatedAt: now - 8*24*3600, Count: 9, TokenUsed: 900},
				{UserID: 1, Username: "a", ModelName: "", CreatedAt: now - 3600, Count: 4, TokenUsed: 40},
			}).Error)
			totals, err := model.GetModelUsageTotals(now-7*24*3600, now)
			require.NoError(t, err)
			assert.ElementsMatch(t, []model.ModelUsageTotal{
				{ModelName: "alpha", Requests: 5, Tokens: 100},
				{ModelName: "vip-only", Requests: 1},
			}, totals)
		})
	}
}

func decodeUserModelsResponse(t *testing.T, recorder *httptest.ResponseRecorder) []string {
	t.Helper()

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload userModelsResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	return payload.Data
}

func TestGetUserModelsFiltersByRequestedGroup(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1002,
		Username: "playground-model-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-default-only-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-disabled-model", ChannelId: 1, Enabled: false},
	}).Error)

	defaultRecorder := httptest.NewRecorder()
	defaultContext, _ := gin.CreateTestContext(defaultRecorder)
	defaultContext.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=default", nil)
	defaultContext.Set("id", 1002)

	GetUserModels(defaultContext)

	defaultModels := decodeUserModelsResponse(t, defaultRecorder)
	require.ElementsMatch(t, []string{"zz-default-only-model"}, defaultModels)

	vipRecorder := httptest.NewRecorder()
	vipContext, _ := gin.CreateTestContext(vipRecorder)
	vipContext.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=vip", nil)
	vipContext.Set("id", 1002)

	GetUserModels(vipContext)

	require.Empty(t, decodeUserModelsResponse(t, vipRecorder))
}

func TestGetUserModelsExcludesBlockedModels(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.UserGroupMembership{},
		&model.UserModelPermission{},
		&model.UserModelBlock{},
	))
	require.NoError(t, db.Create(&model.User{
		Id:                    1004,
		Username:              "blocked-model-user",
		Password:              "password",
		Group:                 "default",
		Status:                common.UserStatusEnabled,
		ModelBlocklistEnabled: true,
	}).Error)
	require.NoError(t, db.Create(&model.UserModelBlock{
		UserId:    1004,
		ModelName: "zz-blocked-model",
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-allowed-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-blocked-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=default", nil)
	context.Set("id", 1004)

	GetUserModels(context)

	assert.ElementsMatch(t, []string{"zz-allowed-model"}, decodeUserModelsResponse(t, recorder))
}

func TestGetUserModelsFiltersModelsByClientPolicy(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	previousMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = previousMemoryCacheEnabled })

	require.NoError(t, db.Create(&model.User{
		Id:       1005,
		Username: "client-policy-model-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	claudeOnly := &model.Channel{
		Id:     31,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "client-policy-claude-key",
		Name:   "client-policy-claude-channel",
		Group:  "default",
		Status: common.ChannelStatusEnabled,
		Models: "zz-claude-only-model",
	}
	claudeOnly.SetOtherSettings(hostdto.ChannelOtherSettings{
		ClientPolicy: operation_setting.ClientAccessPolicy{
			Mode:    operation_setting.ClientPolicyModeAllow,
			Clients: []string{clientpolicy.ClientClaudeCode},
		},
	})
	open := &model.Channel{
		Id:     32,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "client-policy-open-key",
		Name:   "client-policy-open-channel",
		Group:  "default",
		Status: common.ChannelStatusEnabled,
		Models: "zz-open-model",
	}
	require.NoError(t, db.Create([]*model.Channel{claudeOnly, open}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-claude-only-model", ChannelId: 31, Enabled: true},
		{Group: "default", Model: "zz-open-model", ChannelId: 32, Enabled: true},
	}).Error)

	modelsFor := func(query string) []string {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?"+query, nil)
		ctx.Set("id", 1005)
		GetUserModels(ctx)
		return decodeUserModelsResponse(t, recorder)
	}

	assert.ElementsMatch(t, []string{"zz-claude-only-model", "zz-open-model"}, modelsFor("group=default"))
	assert.ElementsMatch(t, []string{"zz-open-model"}, modelsFor("group=default&client=unknown"))
	assert.ElementsMatch(t, []string{"zz-claude-only-model", "zz-open-model"}, modelsFor("group=default&client=claude_code"))
}

func TestGetUserModelsExpandsAutoGroupsInConfiguredOrder(t *testing.T) {
	originalAutoGroups := setting.AutoGroups2JsonString()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalGroupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(originalAutoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalGroupRatios))
	})

	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["vip","default","unavailable"]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"自动分组","default":"默认分组","unavailable":"不可用分组"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"unavailable":1}`))

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserGroupMembership{}))
	require.NoError(t, db.Create(&model.User{
		Id:       1003,
		Username: "playground-auto-model-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	manual := true
	require.NoError(t, db.Create(&[]model.UserGroupMembership{
		{UserId: 1003, GroupName: "vip", SortOrder: 0, Manual: &manual},
		{UserId: 1003, GroupName: "default", SortOrder: 1, Manual: &manual},
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "vip", Model: "zz-vip-model", ChannelId: 1, Enabled: true},
		{Group: "vip", Model: "zz-shared-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-default-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-shared-model", ChannelId: 2, Enabled: true},
		{Group: "unavailable", Model: "zz-unavailable-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=auto", nil)
	context.Set("id", 1003)

	GetUserModels(context)

	models := decodeUserModelsResponse(t, recorder)
	require.Len(t, models, 3)
	assert.Equal(t, []string{"zz-default-model", "zz-shared-model", "zz-vip-model"}, models)
}

func TestListModelsIncludesTieredBillingModel(t *testing.T) {
	withSelfUseModeDisabled(t)
	withTieredBillingConfig(t, map[string]string{
		"zz-tiered-visible-model":      "tiered_expr",
		"zz-tiered-empty-expr-model":   "tiered_expr",
		"zz-tiered-missing-expr-model": "tiered_expr",
	}, map[string]string{
		"zz-tiered-visible-model":    `tier("base", p * 1 + c * 2)`,
		"zz-tiered-empty-expr-model": "   ",
	})

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1001,
		Username: "model-list-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id:     1,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "tiered-model-list-key",
		Name:   "tiered-model-list-channel",
		Status: common.ChannelStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-tiered-visible-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-tiered-empty-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-tiered-missing-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-unpriced-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1001)

	ListModels(ctx, constant.ChannelTypeOpenAI)

	ids := decodeListModelsResponse(t, recorder)
	require.Contains(t, ids, "zz-tiered-visible-model")
	require.NotContains(t, ids, "zz-tiered-empty-expr-model")
	require.NotContains(t, ids, "zz-tiered-missing-expr-model")
	require.NotContains(t, ids, "zz-unpriced-model")

	pricingByName := pricingByModelName(model.GetPricing())
	visiblePricing, ok := pricingByName["zz-tiered-visible-model"]
	require.True(t, ok)
	require.Equal(t, "tiered_expr", visiblePricing.BillingMode)
	require.NotEmpty(t, visiblePricing.BillingExpr)

	emptyExprPricing, ok := pricingByName["zz-tiered-empty-expr-model"]
	require.True(t, ok)
	require.Empty(t, emptyExprPricing.BillingMode)
	require.Empty(t, emptyExprPricing.BillingExpr)

	missingExprPricing, ok := pricingByName["zz-tiered-missing-expr-model"]
	require.True(t, ok)
	require.Empty(t, missingExprPricing.BillingMode)
	require.Empty(t, missingExprPricing.BillingExpr)
}

func TestListModelsUsesAdvancedCustomEndpointTypesFromPricingCache(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupModelListControllerTestDB(t)

	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		model.InvalidatePricingCache()
	})

	require.NoError(t, db.Create(&model.User{
		Id:       1003,
		Username: "advanced-custom-model-list-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	channel := &model.Channel{
		Id:     701,
		Type:   constant.ChannelTypeAdvancedCustom,
		Key:    "advanced-custom-key",
		Status: common.ChannelStatusEnabled,
		Name:   "advanced-custom-channel",
		Group:  "default",
		Models: "gemini-3.5-flash",
	}
	channel.SetOtherSettings(hostdto.ChannelOtherSettings{
		AdvancedCustom: &hostdto.AdvancedCustomConfig{
			Routes: []hostdto.AdvancedCustomRoute{
				{
					IncomingPath: "/v1/chat/completions",
					UpstreamPath: "/v1/chat/completions",
				},
				{
					IncomingPath: "/v1/responses",
					UpstreamPath: "/v1beta/models/{model}:generateContent",
					Converter:    "openai_responses_to_gemini_generate_content",
					Models:       []string{"re:^gemini-"},
				},
			},
		},
	})
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     "gemini-3.5-flash",
		ChannelId: 701,
		Enabled:   true,
	}).Error)

	model.InitChannelCache()
	model.GetPricing()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1003)

	ListModels(ctx, constant.ChannelTypeOpenAI)

	payload := decodeListModelsPayload(t, recorder)
	require.Len(t, payload.Data, 1)
	require.Equal(t, "gemini-3.5-flash", payload.Data[0].Id)
	require.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
	}, payload.Data[0].SupportedEndpointTypes)
}

func TestListModelsTokenLimitIncludesTieredBillingModel(t *testing.T) {
	withSelfUseModeDisabled(t)
	withTieredBillingConfig(t, map[string]string{
		"zz-token-tiered-visible-model":      "tiered_expr",
		"zz-token-tiered-empty-expr-model":   "tiered_expr",
		"zz-token-tiered-missing-expr-model": "tiered_expr",
	}, map[string]string{
		"zz-token-tiered-visible-model":    `tier("base", p * 1 + c * 2)`,
		"zz-token-tiered-empty-expr-model": "",
	})
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-token-tiered-visible-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-tiered-empty-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-tiered-missing-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-unpriced-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimit, map[string]bool{
		"zz-token-tiered-visible-model":      true,
		"zz-token-tiered-empty-expr-model":   true,
		"zz-token-tiered-missing-expr-model": true,
		"zz-token-unpriced-model":            true,
	})

	ListModels(ctx, constant.ChannelTypeOpenAI)

	ids := decodeListModelsResponse(t, recorder)
	require.Contains(t, ids, "zz-token-tiered-visible-model")
	require.NotContains(t, ids, "zz-token-tiered-empty-expr-model")
	require.NotContains(t, ids, "zz-token-tiered-missing-expr-model")
	require.NotContains(t, ids, "zz-token-unpriced-model")
}

func TestListModelsIntersectsUserAndTokenModelPermissions(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.Channel{
		Id:     704,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "model-permission-key",
		Name:   "model-permission-channel",
		Status: common.ChannelStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "permission-a", ChannelId: 704, Enabled: true},
		{Group: "default", Model: "permission-b", ChannelId: 704, Enabled: true},
		{Group: "default", Model: "permission-c", ChannelId: 704, Enabled: true},
	}).Error)
	model.InitChannelCache()

	tests := []struct {
		name                 string
		userLimits           map[string]bool
		userBlocklistEnabled bool
		userBlocklist        map[string]bool
		tokenLimit           bool
		tokenRules           map[string]bool
		want                 []string
	}{
		{
			name:       "enabled empty user permission denies every model",
			userLimits: map[string]bool{},
			want:       []string{},
		},
		{
			name:       "token permission can only narrow the user permission",
			userLimits: map[string]bool{"permission-a": true, "permission-b": true},
			tokenLimit: true,
			tokenRules: map[string]bool{"permission-b": true, "permission-c": true},
			want:       []string{"permission-b"},
		},
		{
			name:                 "user blocklist wins over user and token allowlists",
			userLimits:           map[string]bool{"permission-a": true, "permission-b": true},
			userBlocklistEnabled: true,
			userBlocklist:        map[string]bool{"permission-b": true},
			tokenLimit:           true,
			tokenRules:           map[string]bool{"permission-a": true, "permission-b": true},
			want:                 []string{"permission-a"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
			ctx.Set("role", common.RoleCommonUser)
			common.SetContextKey(ctx, constant.ContextKeyUserGroups, []string{"default"})
			common.SetContextKey(ctx, constant.ContextKeyUserModelLimitEnabled, true)
			common.SetContextKey(ctx, constant.ContextKeyUserModelLimit, test.userLimits)
			common.SetContextKey(ctx, constant.ContextKeyUserModelBlocklistEnabled, test.userBlocklistEnabled)
			common.SetContextKey(ctx, constant.ContextKeyUserModelBlocklist, test.userBlocklist)
			common.SetContextKey(ctx, constant.ContextKeyTokenModelLimitEnabled, test.tokenLimit)
			common.SetContextKey(ctx, constant.ContextKeyTokenModelLimit, test.tokenRules)

			ListModels(ctx, constant.ChannelTypeOpenAI)

			ids := decodeListModelsResponse(t, recorder)
			assert.Len(t, ids, len(test.want))
			for _, modelName := range test.want {
				assert.Contains(t, ids, modelName)
			}
		})
	}
}

func TestListModelsIncludesRoutedSourceForRootUser(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.UserModelRoute{},
		&model.UserModelRouteGroup{},
		&model.UserModelRouteExecutionGroup{},
		&model.UserModelRouteChannel{},
	))
	require.NoError(t, db.Create(&model.User{
		Id:       907,
		Username: "root-route-user",
		Role:     common.RoleRootUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}).Error)
	require.NoError(t, model.SaveUserModelRoute(&model.UserModelRoute{
		UserId:         907,
		SourceModel:    "root-routed-source",
		TargetModel:    "upstream-target",
		AllGroups:      true,
		ExecutionGroup: "internal",
		Enabled:        true,
		ChannelIds:     []int{701},
	}))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 907)
	ctx.Set("role", common.RoleRootUser)
	common.SetContextKey(ctx, constant.ContextKeyUserGroups, []string{"default"})

	ListModels(ctx, constant.ChannelTypeOpenAI)

	assert.Contains(t, decodeListModelsResponse(t, recorder), "root-routed-source")
}

func TestListModelsTokenLimitUsesResolvedCustomAutoGroups(t *testing.T) {
	withSelfUseModeEnabled(t)
	originalMax := setting.GetMaxTokenAutoGroups()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, setting.UpdateMaxTokenAutoGroups("5"))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateMaxTokenAutoGroups(fmt.Sprintf("%d", originalMax)))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
	})

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "vip", Model: "zz-vip-allowed", ChannelId: 1, Enabled: true},
		{Group: "vip", Model: "zz-vip-denied", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-default-outside-snapshot", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(ctx, constant.ContextKeyUserGroups, []string{"default", "vip"})
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "auto")
	common.SetContextKey(ctx, constant.ContextKeyTokenAutoGroups, []string{"vip"})
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimit, map[string]bool{
		"zz-vip-allowed": true,
	})

	ListModels(ctx, constant.ChannelTypeOpenAI)
	ids := decodeListModelsResponse(t, recorder)
	require.Equal(t, map[string]struct{}{"zz-vip-allowed": {}}, ids)

	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default"}`))
	emptyRecorder := httptest.NewRecorder()
	emptyCtx, _ := gin.CreateTestContext(emptyRecorder)
	emptyCtx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(emptyCtx, constant.ContextKeyUserGroups, []string{"default", "vip"})
	common.SetContextKey(emptyCtx, constant.ContextKeyTokenGroup, "auto")
	common.SetContextKey(emptyCtx, constant.ContextKeyTokenAutoGroups, []string{"vip"})
	common.SetContextKey(emptyCtx, constant.ContextKeyUserGroups, []string{"default"})
	common.SetContextKey(emptyCtx, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(emptyCtx, constant.ContextKeyTokenModelLimit, map[string]bool{})

	require.NotPanics(t, func() {
		ListModels(emptyCtx, constant.ChannelTypeAnthropic)
	})
	var anthropicResponse struct {
		Data    []dto.AnthropicModel `json:"data"`
		FirstID string               `json:"first_id"`
		LastID  string               `json:"last_id"`
	}
	require.NoError(t, common.Unmarshal(emptyRecorder.Body.Bytes(), &anthropicResponse))
	require.Empty(t, anthropicResponse.Data)
	require.Empty(t, anthropicResponse.FirstID)
	require.Empty(t, anthropicResponse.LastID)
}

func TestSetupLoginDoesNotTouchPasswordWhenPasswordFieldOmitted(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}, &model.UserSession{}, &model.TwoFA{}, &model.PasskeyCredential{}))

	hashedPassword, err := common.Password2Hash("CurrentPassword123")
	require.NoError(t, err)
	user := &model.User{
		Username: "twofa-user",
		Password: hashedPassword,
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}
	require.NoError(t, db.Create(user).Error)

	router := gin.New()
	router.GET("/", func(c *gin.Context) {
		setupLogin(&model.User{
			Id:          user.Id,
			AuthVersion: user.AuthVersion,
			Username:    user.Username,
			Role:        user.Role,
			Status:      user.Status,
			Group:       user.Group,
		}, nil, c)
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	var stored model.User
	require.NoError(t, db.First(&stored, user.Id).Error)
	assert.Equal(t, hashedPassword, stored.Password)
}

func TestListModelsAdvertisesContextLimits(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupModelListControllerTestDB(t)

	require.NoError(t, db.Create(&model.User{
		Id:       1101,
		Username: "context-limit-model-list-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	newChannel := func(id int, rules ...hostdto.ChannelContextLimitRule) *model.Channel {
		channel := &model.Channel{
			Id:     id,
			Type:   constant.ChannelTypeOpenAI,
			Key:    "context-limit-key",
			Name:   "context-limit-channel",
			Group:  "default",
			Status: common.ChannelStatusEnabled,
		}
		channel.SetOtherSettings(hostdto.ChannelOtherSettings{ContextLimits: rules})
		return channel
	}
	require.NoError(t, db.Create(newChannel(21,
		hostdto.ChannelContextLimitRule{ModelPattern: `^zz-ctx-floor-model$`, ContextLimit: 128000},
		hostdto.ChannelContextLimitRule{ModelPattern: `^zz-ctx-channel-only-model$`, ContextLimit: 96000},
	)).Error)
	require.NoError(t, db.Create(newChannel(22)).Error)

	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-ctx-floor-model", ChannelId: 21, Enabled: true},
		{Group: "default", Model: "zz-ctx-floor-model", ChannelId: 22, Enabled: true},
		{Group: "default", Model: "zz-ctx-global-model", ChannelId: 22, Enabled: true},
		{Group: "default", Model: "zz-ctx-channel-only-model", ChannelId: 21, Enabled: true},
		{Group: "default", Model: "zz-ctx-undeclared-model", ChannelId: 22, Enabled: true},
	}).Error)
	require.NoError(t, db.Create(&[]model.Model{
		{ModelName: "zz-ctx-floor-model", ContextLimit: 272000, Status: 1},
		{ModelName: "zz-ctx-global-model", ContextLimit: 200000, Status: 1},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1101)

	ListModels(ctx, constant.ChannelTypeOpenAI)

	payload := decodeListModelsPayload(t, recorder)
	limits := make(map[string]int, len(payload.Data))
	for _, item := range payload.Data {
		limits[item.Id] = int(item.MaxInputTokens)
		require.Equal(t, item.MaxInputTokens, item.ContextLength, "context_length mirrors max_input_tokens for %s", item.Id)
	}
	// A stricter channel declaration wins over the global metadata value.
	require.Equal(t, 128000, limits["zz-ctx-floor-model"])
	require.Equal(t, 200000, limits["zz-ctx-global-model"])
	require.Equal(t, 96000, limits["zz-ctx-channel-only-model"])
	require.Zero(t, limits["zz-ctx-undeclared-model"])

	var raw struct {
		Data []map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &raw))
	for _, item := range raw.Data {
		if item["id"] == "zz-ctx-undeclared-model" {
			require.NotContains(t, item, "max_input_tokens")
			require.NotContains(t, item, "context_length")
		}
	}

	anthropicRecorder := httptest.NewRecorder()
	anthropicCtx, _ := gin.CreateTestContext(anthropicRecorder)
	anthropicCtx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	anthropicCtx.Set("id", 1101)

	ListModels(anthropicCtx, constant.ChannelTypeAnthropic)

	var anthropicPayload struct {
		Data []dto.AnthropicModel `json:"data"`
	}
	require.NoError(t, common.Unmarshal(anthropicRecorder.Body.Bytes(), &anthropicPayload))
	anthropicLimits := make(map[string]int, len(anthropicPayload.Data))
	for _, item := range anthropicPayload.Data {
		anthropicLimits[item.ID] = int(item.MaxInputTokens)
	}
	require.Equal(t, 128000, anthropicLimits["zz-ctx-floor-model"])
	require.Equal(t, 200000, anthropicLimits["zz-ctx-global-model"])
}
