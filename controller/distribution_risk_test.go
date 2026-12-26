package controller

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestDistributionRiskEventsAndExemptionReviewAPI(t *testing.T) {
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousRedisEnabled, previousRedis := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = false, nil
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.AuditLog{}, &model.DistributionRiskEvent{}, &model.DistributionRiskHold{}, &model.DistributionRiskExemption{}, &model.DistributionRiskDailyStat{}))
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.RedisEnabled, common.RDB = previousRedisEnabled, previousRedis
		require.NoError(t, sqlDB.Close())
	})

	gin.SetMode(gin.TestMode)
	create := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(create)
	ctx.Request = httptest.NewRequest("POST", "/api/distribution-risk/exemptions", strings.NewReader(`{"scope_kind":"group","scope_key":"partner","reason":"verified reseller"}`))
	ctx.Set("id", 9)
	ctx.Set("username", "risk-admin")
	ctx.Set("role", 1)
	CreateDistributionRiskExemption(ctx)
	assert.Equal(t, 200, create.Code)
	var created struct {
		Success bool                            `json:"success"`
		Data    model.DistributionRiskExemption `json:"data"`
	}
	require.NoError(t, common.Unmarshal(create.Body.Bytes(), &created))
	assert.True(t, created.Success)
	assert.Equal(t, "partner", created.Data.ScopeKey)
	assert.Zero(t, created.Data.ExpiresAt)

	list := httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(list)
	ctx.Request = httptest.NewRequest("GET", "/api/distribution-risk/exemptions", nil)
	ListDistributionRiskExemptions(ctx)
	assert.Equal(t, 200, list.Code)
	assert.Contains(t, list.Body.String(), "verified reseller")

	event := &model.DistributionRiskEvent{UserID: 7, ScopeKind: "token", ScopeID: 41, Score: 90, Level: "high", ActionTaken: "hold", RuleHits: `[{"rule":"rpm","score":50}]`}
	require.NoError(t, model.CreateDistributionRiskEvent(event, true, []int{41}))
	review := httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(review)
	ctx.Request = httptest.NewRequest("PATCH", "/api/distribution-risk/events/"+strconv.FormatInt(event.ID, 10)+"/review", strings.NewReader(`{"decision":"false_positive","reason":"verified shared egress","false_positive_action":"exempt_temp"}`))
	ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(event.ID, 10)}}
	ctx.Set("id", 9)
	ctx.Set("username", "risk-admin")
	ctx.Set("role", 1)
	ReviewDistributionRiskEvent(ctx)
	assert.Equal(t, 200, review.Code, review.Body.String())
	var active []model.DistributionRiskExemption
	require.NoError(t, db.Find(&active).Error)
	require.Len(t, active, 2)
	var temporary model.DistributionRiskExemption
	for _, item := range active {
		if item.ScopeKind == "token" {
			temporary = item
		}
	}
	assert.Equal(t, "token", temporary.ScopeKind)
	assert.InDelta(t, time.Now().Add(7*24*time.Hour).Unix(), temporary.ExpiresAt, 5)
	held, err := model.IsDistributionRiskTokenHeld(41)
	require.NoError(t, err)
	assert.False(t, held)

	permanentEvent := &model.DistributionRiskEvent{UserID: 7, ScopeKind: "user", ScopeID: 7, ActionTaken: "hold"}
	require.NoError(t, model.CreateDistributionRiskEvent(permanentEvent, true, []int{42}))
	permanentReview := httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(permanentReview)
	ctx.Request = httptest.NewRequest("PATCH", "/api/distribution-risk/events/"+strconv.FormatInt(permanentEvent.ID, 10)+"/review", strings.NewReader(`{"decision":"false_positive","reason":"verified account","false_positive_action":"exempt_permanent"}`))
	ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(permanentEvent.ID, 10)}}
	ctx.Set("id", 9)
	ctx.Set("username", "risk-admin")
	ctx.Set("role", 1)
	ReviewDistributionRiskEvent(ctx)
	assert.Equal(t, 200, permanentReview.Code, permanentReview.Body.String())

	releaseEvent := &model.DistributionRiskEvent{UserID: 7, ScopeKind: "token", ScopeID: 43, ActionTaken: "hold"}
	require.NoError(t, model.CreateDistributionRiskEvent(releaseEvent, true, []int{43}))
	releaseReview := httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(releaseReview)
	ctx.Request = httptest.NewRequest("PATCH", "/api/distribution-risk/events/"+strconv.FormatInt(releaseEvent.ID, 10)+"/review", strings.NewReader(`{"decision":"false_positive","reason":"verified client","false_positive_action":"release_only"}`))
	ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(releaseEvent.ID, 10)}}
	ctx.Set("id", 9)
	ctx.Set("username", "risk-admin")
	ctx.Set("role", 1)
	ReviewDistributionRiskEvent(ctx)
	assert.Equal(t, 200, releaseReview.Code, releaseReview.Body.String())
	var exemptionCount int64
	require.NoError(t, db.Model(&model.DistributionRiskExemption{}).Count(&exemptionCount).Error)
	assert.EqualValues(t, 3, exemptionCount, "release_only must not create a whitelist entry")
	deleteResponse := httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(deleteResponse)
	ctx.Request = httptest.NewRequest("DELETE", "/api/distribution-risk/exemptions/"+strconv.FormatInt(created.Data.ID, 10), nil)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(created.Data.ID, 10)}}
	DeleteDistributionRiskExemption(ctx)
	assert.Equal(t, 200, deleteResponse.Code, deleteResponse.Body.String())
	require.NoError(t, db.Model(&model.DistributionRiskExemption{}).Count(&exemptionCount).Error)
	assert.EqualValues(t, 2, exemptionCount)
	missingDelete := httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(missingDelete)
	ctx.Request = httptest.NewRequest("DELETE", "/api/distribution-risk/exemptions/"+strconv.FormatInt(created.Data.ID, 10), nil)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(created.Data.ID, 10)}}
	DeleteDistributionRiskExemption(ctx)
	assert.Equal(t, 404, missingDelete.Code)

	get := httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(get)
	ctx.Request = httptest.NewRequest("GET", "/api/distribution-risk/events/"+strconv.FormatInt(event.ID, 10), nil)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(event.ID, 10)}}
	GetDistributionRiskEvent(ctx)
	assert.Equal(t, 200, get.Code)
	assert.Contains(t, get.Body.String(), `"action_taken":"hold"`)
	assert.Contains(t, get.Body.String(), `"window_seconds":0`)
	assert.Contains(t, get.Body.String(), `"rule_hits"`)
}

func TestDistributionRiskConfigReturnsV2Settings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("GET", "/api/distribution-risk/config", nil)
	GetDistributionRiskConfig(ctx)
	assert.Equal(t, 200, recorder.Code)
	for _, field := range []string{"short_window_minutes", "ip_prefix_threshold", "concurrent_ip_prefix_threshold", "client_family_threshold", "model_diversity_threshold", "rpm_threshold", "concurrency_threshold", "active_hours_threshold", "baseline_min_days", "baseline_min_requests", "baseline_multiplier", "alert_score", "rate_limit_score", "hold_score", "rate_limit_rpm", "rate_limit_concurrency", "rate_limit_ttl_minutes", "cascade_user_tokens"} {
		assert.Contains(t, recorder.Body.String(), `"`+field+`"`)
	}
}

func TestUpdateDistributionRiskConfigKeepsExplicitModeAfterSevenDays(t *testing.T) {
	previousDB := model.DB
	common.OptionMapRWMutex.Lock()
	previousOptionMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SystemTask{}))
	previous := config.GlobalConfig.Get("distribution_risk_setting")
	values, err := config.ConfigToMap(previous)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, restoreErr := config.GlobalConfig.Update("distribution_risk_setting", values)
		require.NoError(t, restoreErr)
		model.DB = previousDB
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptionMap
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, sqlDB.Close())
	})
	_, err = config.GlobalConfig.Update("distribution_risk_setting", map[string]string{"mode": "shadow", "started_at": "1"})
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("PUT", "/api/distribution-risk/config", strings.NewReader(`{"preset":"relaxed","ip_prefix_threshold":9}`))
	UpdateDistributionRiskConfig(ctx)
	assert.Equal(t, 200, recorder.Code, recorder.Body.String())
	var payload struct {
		Data struct {
			Mode              string `json:"mode"`
			Enabled           bool   `json:"enabled"`
			IPPrefixThreshold int    `json:"ip_prefix_threshold"`
			StartedAt         int64  `json:"started_at"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.Equal(t, "shadow", payload.Data.Mode)
	assert.True(t, payload.Data.Enabled)
	assert.Equal(t, 9, payload.Data.IPPrefixThreshold, "custom values override the selected preset")
	assert.Equal(t, int64(1), payload.Data.StartedAt)
}

func TestListDistributionRiskEventsResetsOverflowingPageOffset(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB; assert.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.DistributionRiskEvent{}))
	gin.SetMode(gin.TestMode)
	response := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(response)
	context.Request = httptest.NewRequest("GET", "/api/distribution-risk/events?page=9223372036854775807&page_size=100", nil)
	ListDistributionRiskEvents(context)
	assert.Equal(t, 200, response.Code)
	var payload struct {
		Data struct {
			Page int `json:"page"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	assert.Equal(t, 1, payload.Data.Page)
}
