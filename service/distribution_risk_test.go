package service

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestDistributionRiskDualEngineAndBaselineANDGate(t *testing.T) {
	setting := distribution_risk_setting.Defaults()
	setting.Mode = distribution_risk_setting.ModeEnforce
	setting.BaselineMinDays, setting.BaselineMinRequests, setting.BaselineMultiplier = 3, 100, 3
	result := distributionRiskScopeResult{Current: distributionRiskSample{
		IPPrefixes: 100, ConcurrentIPPrefixes: 100, ClientFamilies: 100,
		Models: 100, PeakRate: 1000, PeakConcurrent: 200, ActiveHours: 24,
	}}
	// Cold-start short-window signals score immediately, without baseline data.
	evaluateDistributionRisk(&result, distributionRiskBaseline{}, setting)
	assert.Equal(t, 100, result.Score)
	assert.NotEmpty(t, result.RuleHits)
	assert.Contains(t, result.Summary, "Distinct network prefixes")

	// A populated baseline cannot raise a score when the absolute limit is not met.
	result = distributionRiskScopeResult{Current: distributionRiskSample{IPPrefixes: 3}}
	baseline := distributionRiskBaseline{Days: 30, Requests: 10000, IPPrefixes: 1}
	evaluateDistributionRisk(&result, baseline, setting)
	assert.Empty(t, result.RuleHits)
	assert.Zero(t, result.Score)

	// The baseline multiplier is only applied when both readiness and absolute gates pass.
	result = distributionRiskScopeResult{Current: distributionRiskSample{IPPrefixes: 12}}
	baseline = distributionRiskBaseline{Days: 2, Requests: 10000, IPPrefixes: 1}
	evaluateDistributionRisk(&result, baseline, setting)
	assert.Zero(t, result.CategoryScores["profile"], "unready baselines cannot add profile points")
	result = distributionRiskScopeResult{Current: distributionRiskSample{IPPrefixes: 12}}
	baseline.Days = 3
	evaluateDistributionRisk(&result, baseline, setting)
	assert.Contains(t, result.RuleHits, model.DistributionRiskRuleHit{Rule: "baseline_ip_prefixes", Category: "profile", Label: "Network prefix baseline deviation", Value: 12, Threshold: 3, Score: 10, Detail: "At least 4 and 3x clean-day P90"})

	result = distributionRiskScopeResult{Current: distributionRiskSample{ActiveHours: 20}}
	evaluateDistributionRisk(&result, distributionRiskBaseline{}, setting)
	assert.Equal(t, 60, result.Score)
	assert.Equal(t, "active_hours", result.RuleHits[0].Rule, "single-IP 24-hour distribution is a profile signal")
}

func TestDistributionRiskGradedActionsAndIPPrefixNormalization(t *testing.T) {
	setting := distribution_risk_setting.Defaults()
	assert.Equal(t, "observe", distributionRiskAction(distribution_risk_setting.ModeShadow, 100, setting))
	assert.Equal(t, "observe", distributionRiskAction(distribution_risk_setting.ModeEnforce, 59, setting))
	assert.Equal(t, "alert", distributionRiskAction(distribution_risk_setting.ModeEnforce, 60, setting))
	assert.Equal(t, "rate_limit", distributionRiskAction(distribution_risk_setting.ModeEnforce, 75, setting))
	assert.Equal(t, "hold", distributionRiskAction(distribution_risk_setting.ModeEnforce, 90, setting))
	assert.Equal(t, "192.0.2.0/24", distributionRiskIPPrefix("192.0.2.42"))
	assert.Equal(t, "2001:db8:1234:5600::/56", distributionRiskIPPrefix("2001:db8:1234:5678::1"))
	assert.Empty(t, distributionRiskIPPrefix("not-an-ip"))
}

func TestDistributionRiskWhitelistAndDailyStats(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.DistributionRiskExemption{}, &model.DistributionRiskDailyStat{}))
	t.Cleanup(func() { model.DB = previousDB; require.NoError(t, sqlDB.Close()) })

	permanent := &model.DistributionRiskExemption{ScopeKind: "user", ScopeID: 7, Reason: "reviewed", CreatedBy: 9}
	require.NoError(t, model.CreateDistributionRiskExemption(permanent))
	temporary := &model.DistributionRiskExemption{ScopeKind: "group", ScopeKey: "trial", Reason: "temporary", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, model.CreateDistributionRiskExemption(temporary))
	RefreshDistributionRiskExemptions()
	assert.True(t, distributionRiskExempt(7, 41, "default", time.Now().Unix()))
	assert.True(t, distributionRiskExempt(8, 42, "trial", time.Now().Unix()))
	assert.False(t, distributionRiskExempt(8, 42, "trial", time.Now().Add(2*time.Hour).Unix()))

	stat := model.DistributionRiskDailyStat{ScopeKind: "token", ScopeID: 41, Day: "20261226", Requests: 2, UniqueIPPrefixes: 3, UniqueClientFamilies: 2, ActiveHours: 4, PeakRPM: 12, PeakConcurrent: 5, UpdatedAt: time.Now().Unix()}
	require.NoError(t, model.AddDistributionRiskDailyStat(stat))
	stat.Requests, stat.UniqueIPPrefixes, stat.PeakRPM = 3, 2, 8
	require.NoError(t, model.AddDistributionRiskDailyStat(stat))
	stats, err := model.ListDistributionRiskBaselineDays("token", 41, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Len(t, stats, 1)
	assert.Equal(t, 5, stats[0].Requests)
	assert.Equal(t, 3, stats[0].UniqueIPPrefixes)
	assert.Equal(t, 12, stats[0].PeakRPM)
	stat.Flagged = true
	require.NoError(t, model.AddDistributionRiskDailyStat(stat))
	stats, err = model.ListDistributionRiskBaselineDays("token", 41, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Empty(t, stats, "flagged days must not poison the baseline")
}

func TestDistributionRiskAsyncQueueAndRateLimitLease(t *testing.T) {
	previousRedisEnabled, previousRedis := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = false, nil
	defer func() { common.RedisEnabled, common.RDB = previousRedisEnabled, previousRedis }()
	previous := distribution_risk_setting.GetSnapshot()
	setting := previous
	setting.Mode = distribution_risk_setting.ModeEnforce
	setting.RateLimitRPM, setting.RateLimitConcurrency, setting.RateLimitTTLMinutes = 1, 1, 15
	// A single lease is admitted, the next concurrent request is rejected, and
	// release clears the 180-second concurrency lease.
	blocked, _, release := acquireDistributionRiskRateLimitWithConfig(context.Background(), 90041, time.Now(), setting)
	assert.False(t, blocked)
	require.NotNil(t, release)
	blocked, _, _ = acquireDistributionRiskRateLimitWithConfig(context.Background(), 90041, time.Now(), setting)
	assert.True(t, blocked)
	release()
	blocked, _, release = acquireDistributionRiskRateLimitWithConfig(context.Background(), 90041, time.Now().Add(time.Minute), setting)
	assert.False(t, blocked)
	release()

	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { require.NoError(t, client.Close()); server.Close() })
	common.RedisEnabled, common.RDB = true, client
	blocked, _, release = acquireDistributionRiskRateLimitWithConfig(context.Background(), 90042, time.Now(), setting)
	assert.False(t, blocked)
	blocked, retryAfter, _ := acquireDistributionRiskRateLimitWithConfig(context.Background(), 90042, time.Now(), setting)
	assert.True(t, blocked)
	assert.GreaterOrEqual(t, retryAfter, 1)
	release()
	assert.Zero(t, client.ZCard(context.Background(), "dr:v2:rate:token:90042:leases").Val())

	gin.SetMode(gin.TestMode)
	previousSetting := distribution_risk_setting.GetSnapshot()
	configValues, err := config.ConfigToMap(&previousSetting)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, restoreErr := config.GlobalConfig.Update("distribution_risk_setting", configValues)
		require.NoError(t, restoreErr)
	})
	_, err = config.GlobalConfig.Update("distribution_risk_setting", map[string]string{"mode": distribution_risk_setting.ModeShadow, "started_at": "1"})
	require.NoError(t, err)
	previousAccepting := distributionRiskAccepting.Swap(true)
	t.Cleanup(func() {
		distributionRiskAccepting.Store(previousAccepting)
		select {
		case <-distributionRiskObservations:
		default:
		}
	})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	decision, err := CheckDistributionRisk(c, 1, 1, "192.0.2.2", "Unknown/1", "", DistributionRiskRequest{Group: "default", Model: "gpt", Protocol: "openai"})
	require.NoError(t, err)
	assert.False(t, decision.Blocked)
	assert.Equal(t, "observe", decision.Action)
	select {
	case observation := <-distributionRiskObservations:
		assert.Equal(t, "default", observation.Group)
		assert.Equal(t, "gpt", observation.Model)
		assert.Equal(t, "openai", observation.Protocol)
	default:
		t.Fatal("accepted request was not queued for asynchronous observation")
	}
}

func TestDistributionRiskWorkerPersistsColdStartHold(t *testing.T) {
	previousDB := model.DB
	previousRedisEnabled, previousRedis := common.RedisEnabled, common.RDB
	previousDatabaseType := common.MainDatabaseType()
	previousSetting := distribution_risk_setting.GetSnapshot()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RedisEnabled, common.RDB = true, client
	require.NoError(t, db.AutoMigrate(&model.DistributionRiskEvent{}, &model.DistributionRiskHold{}, &model.DistributionRiskDailyStat{}))
	configValues, err := config.ConfigToMap(&previousSetting)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, restoreErr := config.GlobalConfig.Update("distribution_risk_setting", configValues)
		require.NoError(t, restoreErr)
		model.DB = previousDB
		common.RedisEnabled, common.RDB = previousRedisEnabled, previousRedis
		common.SetMainDatabaseType(previousDatabaseType)
		require.NoError(t, client.Close())
		server.Close()
		require.NoError(t, sqlDB.Close())
	})
	_, err = config.GlobalConfig.Update("distribution_risk_setting", map[string]string{
		"mode": distribution_risk_setting.ModeEnforce, "preset": "custom", "short_window_minutes": "5",
		"ip_prefix_threshold": "2", "concurrent_ip_prefix_threshold": "2", "client_family_threshold": "2",
		"model_diversity_threshold": "2", "rpm_threshold": "10", "concurrency_threshold": "2",
		"active_hours_threshold": "20", "baseline_min_days": "3", "baseline_min_requests": "100",
		"baseline_multiplier": "3", "alert_score": "60", "rate_limit_score": "75", "hold_score": "90",
	})
	require.NoError(t, err)
	now := time.Now().UTC()
	worker := newDistributionRiskWorker()
	for index := range 2 {
		worker.observe(distributionRiskObservation{
			UserID: 90017, TokenID: 90041, IPPrefix: fmt.Sprintf("192.0.%d.0/24", index+1), RawIP: fmt.Sprintf("192.0.%d.1", index+1),
			ClientFamily: fmt.Sprintf("family-%d", index), Model: fmt.Sprintf("model-%d", index), Protocol: fmt.Sprintf("protocol-%d", index),
			Member: fmt.Sprintf("request-%d", index), Timestamp: now.Add(time.Duration(index) * time.Second), EndedAt: &atomic.Int64{},
		})
	}
	var event model.DistributionRiskEvent
	require.NoError(t, db.First(&event).Error)
	assert.Equal(t, "hold", event.ActionTaken)
	assert.Equal(t, 300, event.WindowSeconds)
	assert.Contains(t, event.Summary, "Distinct network prefixes")
	held, err := model.IsDistributionRiskTokenHeld(90041)
	require.NoError(t, err)
	assert.True(t, held)
	assert.EqualValues(t, 2, client.ZCard(context.Background(), "dr:v2:{token:90041}:prefixes").Val())
	assert.Greater(t, server.TTL("dr:v2:{token:90041}:prefixes"), time.Duration(0))
}

func TestDistributionRiskV2PersistenceDatabaseMatrix(t *testing.T) {
	tests := []struct {
		name string
		env  string
		open func(string) gorm.Dialector
	}{
		{name: "sqlite", open: func(string) gorm.Dialector { return sqlite.Open(":memory:") }},
		{name: "mysql", env: "TEST_MYSQL_DSN", open: mysql.Open},
		{name: "postgres", env: "TEST_POSTGRES_DSN", open: func(dsn string) gorm.Dialector {
			return postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dsn := ""
			if test.env != "" {
				dsn = strings.TrimSpace(os.Getenv(test.env))
				if dsn == "" {
					t.Skip(test.env + " is not configured")
				}
			}
			prefix := fmt.Sprintf("dr_v2_%d_", time.Now().UnixNano())
			db, err := gorm.Open(test.open(dsn), &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: prefix}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousDB, previousType := model.DB, common.MainDatabaseType()
			model.DB = db
			common.SetMainDatabaseType(common.DatabaseType(test.name))
			t.Cleanup(func() {
				model.DB = previousDB
				common.SetMainDatabaseType(previousType)
				assert.NoError(t, db.Migrator().DropTable(&model.DistributionRiskDailyStat{}, &model.DistributionRiskExemption{}, &model.DistributionRiskHold{}, &model.DistributionRiskEvent{}))
				assert.NoError(t, sqlDB.Close())
			})
			legacyTable := prefix + "distribution_risk_events"
			idColumn := "id INTEGER PRIMARY KEY AUTOINCREMENT"
			if test.name == "mysql" {
				idColumn = "id BIGINT AUTO_INCREMENT PRIMARY KEY"
			}
			if test.name == "postgres" {
				idColumn = "id BIGSERIAL PRIMARY KEY"
			}
			require.NoError(t, db.Exec("CREATE TABLE "+legacyTable+" ("+idColumn+", user_id INTEGER, scope_kind VARCHAR(16), scope_id INTEGER, token_ids TEXT, score INTEGER, level VARCHAR(16), category_scores TEXT, evidence TEXT, status VARCHAR(24), created_at BIGINT, reviewed_at BIGINT, reviewer_id INTEGER, review_reason VARCHAR(512))").Error)
			legacyEvidence := `{"ips":["192.0.2.1"]}`
			require.NoError(t, db.Exec("INSERT INTO "+legacyTable+" (id,user_id,scope_kind,scope_id,token_ids,score,level,category_scores,evidence,status,created_at,reviewed_at,reviewer_id,review_reason) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)", 71, 7, "token", 41, "[41]", 65, "medium", "{}", legacyEvidence, model.DistributionRiskPending, time.Now().Unix(), 0, 0, "").Error)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&model.DistributionRiskEvent{}, &model.DistributionRiskHold{}, &model.DistributionRiskExemption{}, &model.DistributionRiskDailyStat{}))
			}
			var upgraded model.DistributionRiskEvent
			require.NoError(t, db.First(&upgraded, 71).Error)
			assert.Equal(t, legacyEvidence, string(upgraded.Evidence))
			assert.Empty(t, upgraded.ActionTaken)
			assert.Empty(t, upgraded.RuleHits)
			stat := model.DistributionRiskDailyStat{ScopeKind: "token", ScopeID: 41, Day: "20261226", Requests: 2, UniqueIPPrefixes: 4, UniqueClientFamilies: 3, ActiveHours: 20, PeakRPM: 60, PeakConcurrent: 15, UpdatedAt: time.Now().Unix()}
			require.NoError(t, model.AddDistributionRiskDailyStat(stat))
			stat.Requests, stat.UniqueIPPrefixes = 3, 2
			require.NoError(t, model.AddDistributionRiskDailyStat(stat))
			stats, err := model.ListDistributionRiskBaselineDays("token", 41, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC))
			require.NoError(t, err)
			require.Len(t, stats, 1)
			assert.Equal(t, 5, stats[0].Requests)
			assert.Equal(t, 4, stats[0].UniqueIPPrefixes)
			exemption := &model.DistributionRiskExemption{ScopeKind: "token", ScopeID: 41, Reason: "matrix"}
			require.NoError(t, model.CreateDistributionRiskExemption(exemption))
			items, err := model.ListActiveDistributionRiskExemptions()
			require.NoError(t, err)
			require.Len(t, items, 1)
			require.NoError(t, model.DeleteDistributionRiskExemption(exemption.ID))
			event := &model.DistributionRiskEvent{UserID: 7, ScopeKind: "token", ScopeID: 41, ActionTaken: "hold", WindowSeconds: 300, Summary: "matrix", RuleHits: `[{"rule":"rpm"}]`}
			require.NoError(t, model.CreateDistributionRiskEvent(event, true, []int{41}))
			held, err := model.IsDistributionRiskTokenHeld(41)
			require.NoError(t, err)
			assert.True(t, held)
			reviewed, err := model.ReviewDistributionRiskEvent(event.ID, model.DistributionRiskFalsePositive, 9, "verified", &model.DistributionRiskExemption{Reason: "verified"})
			require.NoError(t, err)
			assert.Equal(t, []int{41}, reviewed)
			held, err = model.IsDistributionRiskTokenHeld(41)
			require.NoError(t, err)
			assert.False(t, held)
		})
	}
}
