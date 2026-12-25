package service

import (
	"container/list"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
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

func TestDistributionRiskHoldCachePrunesExpiredEntriesAndEnforcesCapacity(t *testing.T) {
	resetDistributionRiskHoldCache()
	t.Cleanup(resetDistributionRiskHoldCache)

	now := time.Now()
	storeDistributionRiskHoldCache(1, distributionRiskHoldCacheEntry{held: true, expiresAt: now.Add(-time.Second)})
	pruneDistributionRiskHoldCache(now)
	_, expiredExists := cachedDistributionRiskHoldValueAt(1, now)
	assert.False(t, expiredExists)

	for tokenID := 1; tokenID <= distributionRiskHoldCacheMaxEntries; tokenID++ {
		expiresAt := now.Add(2 * time.Hour)
		if tokenID == 1 {
			expiresAt = now.Add(time.Hour)
		}
		storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{held: tokenID%2 == 0, expiresAt: expiresAt})
	}
	storeDistributionRiskHoldCache(distributionRiskHoldCacheMaxEntries+1, distributionRiskHoldCacheEntry{
		held:      true,
		expiresAt: now.Add(2 * time.Hour),
	})

	distributionRiskHoldCacheMu.Lock()
	cacheSize := distributionRiskHoldCacheSize
	distributionRiskHoldCacheMu.Unlock()

	_, oldestExists := cachedDistributionRiskHoldValueAt(1, now)
	_, newestExists := cachedDistributionRiskHoldValueAt(distributionRiskHoldCacheMaxEntries+1, now)
	assert.Equal(t, distributionRiskHoldCacheMaxEntries, cacheSize)
	assert.False(t, oldestExists)
	assert.True(t, newestExists)
}

func resetDistributionRiskHoldCache() {
	distributionRiskHoldCacheMu.Lock()
	defer distributionRiskHoldCacheMu.Unlock()
	distributionRiskHoldCache.Range(func(key, _ any) bool {
		distributionRiskHoldCache.LoadAndDelete(key)
		return true
	})
	distributionRiskHoldCacheSize = 0
	distributionRiskHoldCacheOrder.Init()
	distributionRiskHoldCacheOrderIndex = make(map[int]*list.Element)
	distributionRiskHoldCacheLastPrune.Store(0)
}

func TestAssessDistributionRiskCategory(t *testing.T) {
	tests := []struct {
		name  string
		value int
		p95   int
		p99   int
		floor int
		want  int
	}{
		{name: "below floor and baseline", value: 3, p95: 4, p99: 8, floor: 10, want: 0},
		{name: "p95 deviation", value: 5, p95: 4, p99: 8, floor: 10, want: 15},
		{name: "absolute floor", value: 10, p95: 4, p99: 11, floor: 10, want: 15},
		{name: "p99 deviation", value: 9, p95: 4, p99: 8, floor: 10, want: 30},
		{name: "twice the floor", value: 20, p95: 4, p99: 11, floor: 10, want: 30},
		{name: "more than twice p99", value: 17, p95: 4, p99: 8, floor: 10, want: 50},
		{name: "three times the floor", value: 30, p95: 4, p99: 8, floor: 10, want: 50},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, assessDistributionRiskCategory(test.value, test.p95, test.p99, test.floor))
		})
	}
}

func TestDistributionRiskPercentilesUseNearestRank(t *testing.T) {
	samples := []distributionRiskSample{
		{IPs: 1}, {IPs: 2}, {IPs: 3}, {IPs: 4}, {IPs: 5},
	}
	p95, p99 := distributionRiskPercentiles(samples, func(sample distributionRiskSample) int { return sample.IPs })
	assert.Equal(t, 5, p95)
	assert.Equal(t, 5, p99)
}

func TestDistributionRiskFutureStartTimeDoesNotSkipShadowMode(t *testing.T) {
	previous := distribution_risk_setting.GetSnapshot()
	t.Cleanup(func() {
		_, err := config.GlobalConfig.Update("distribution_risk_setting", map[string]string{
			"enabled": strconv.FormatBool(previous.Enabled), "started_at": strconv.FormatInt(previous.StartedAt, 10),
			"ip_floor": strconv.Itoa(previous.IPFloor), "user_agent_floor": strconv.Itoa(previous.UserAgentFloor),
			"session_floor": strconv.Itoa(previous.SessionFloor), "requests_per_minute_floor": strconv.Itoa(previous.RequestsPerMinute),
			"concurrency_floor": strconv.Itoa(previous.ConcurrencyFloor), "min_requests": strconv.Itoa(previous.MinRequests),
			"min_active_days": strconv.Itoa(previous.MinActiveDays),
		})
		require.NoError(t, err)
	})

	_, err := config.GlobalConfig.Update("distribution_risk_setting", map[string]string{
		"enabled": "true", "started_at": strconv.FormatInt(int64(^uint64(0)>>1), 10),
		"ip_floor": "3", "user_agent_floor": "3", "session_floor": "5",
		"requests_per_minute_floor": "60", "concurrency_floor": "20",
		"min_requests": "100", "min_active_days": "3",
	})
	require.NoError(t, err)
	assert.Equal(t, distribution_risk_setting.ModeShadow, distribution_risk_setting.CurrentMode())
}

func TestDistributionRiskCachesNegativeHoldChecks(t *testing.T) {
	previousDB := model.DB
	previousRedisEnabled := common.RedisEnabled
	tokenID := 980_001
	model.DB = nil
	common.RedisEnabled = false
	storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{
		held: false, expiresAt: time.Now().Add(distributionRiskDBCacheTTL),
	})
	t.Cleanup(func() {
		deleteDistributionRiskHoldCache(tokenID)
		model.DB = previousDB
		common.RedisEnabled = previousRedisEnabled
	})

	blocked, err := distributionRiskTokenBlocked(context.Background(), tokenID)
	require.NoError(t, err)
	assert.False(t, blocked)
}

func TestMaybePruneDistributionRiskDataRateLimitsMissedDistributedLock(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RDB
	previousRedisEnabled := common.RedisEnabled
	previousLastPrune := distributionRiskLastPrune.Load()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	model.DB = db
	common.RDB = client
	common.RedisEnabled = true
	distributionRiskLastPrune.Store(0)
	require.NoError(t, client.Set(context.Background(), "dr:v1:prune-lock", "another-node", time.Hour).Err())
	t.Cleanup(func() {
		assert.NoError(t, client.Close())
		server.Close()
		assert.NoError(t, sqlDB.Close())
		model.DB = previousDB
		common.RDB = previousRedis
		common.RedisEnabled = previousRedisEnabled
		distributionRiskLastPrune.Store(previousLastPrune)
	})

	maybePruneDistributionRiskData()
	firstAttempt := distributionRiskLastPrune.Load()
	assert.NotZero(t, firstAttempt, "a missed distributed lock must still rate-limit this node's next attempt")
	maybePruneDistributionRiskData()
	assert.Equal(t, firstAttempt, distributionRiskLastPrune.Load())
}

func TestHashDistributionRiskSessionDoesNotStoreClientValue(t *testing.T) {
	previousSecret := common.SessionSecret
	common.SessionSecret = "test-distribution-risk-secret"
	t.Cleanup(func() { common.SessionSecret = previousSecret })

	first := hashDistributionRiskSession("client-session-value")
	assert.NotEmpty(t, first)
	assert.NotContains(t, first, "client-session-value")
	assert.Equal(t, first, hashDistributionRiskSession(" client-session-value "))
	assert.NotEqual(t, first, hashDistributionRiskSession("another-client-session"))
	assert.Empty(t, hashDistributionRiskSession(strings.Repeat("x", 4097)))
}

func TestDistributionRiskBoundsAndLabelsEvidenceSamples(t *testing.T) {
	previousRedis := common.RDB
	previousRedisEnabled := common.RedisEnabled
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RDB = client
	common.RedisEnabled = true
	t.Cleanup(func() {
		assert.NoError(t, client.Close())
		server.Close()
		common.RDB = previousRedis
		common.RedisEnabled = previousRedisEnabled
	})

	ctx := context.Background()
	now := time.Now().Unix()
	staleBefore := now - int64((36*time.Hour)/time.Second)
	keys := []string{
		"dr:v1:{user:7}:day:20261124:stats",
		"dr:v1:{user:7}:minute:1",
		"dr:v1:{user:7}:inflight:active",
		"dr:v1:{user:7}:day:20261124:ips",
		"dr:v1:{user:7}:day:20261124:agents",
		"dr:v1:{user:7}:day:20261124:sessions",
		"dr:v1:{user:7}:day:20261124:tokens",
		"dr:v1:{user:7}:day:20261124:ips:overflow",
		"dr:v1:{user:7}:day:20261124:agents:overflow",
		"dr:v1:{user:7}:day:20261124:sessions:overflow",
		"dr:v1:{user:7}:day:20261124:tokens:overflow",
	}
	require.NoError(t, client.ZAdd(ctx, keys[2], &redis.Z{Score: float64(staleBefore - 1), Member: "stale-request"}).Err())
	for index := range 3 {
		_, err := client.Eval(ctx, distributionRiskObserveScript, keys,
			120, int(distributionRiskEvidenceTTL.Seconds()), int((36 * time.Hour).Seconds()),
			fmt.Sprintf("ip-%d", index), fmt.Sprintf("agent-%d", index), fmt.Sprintf("session-%d", index), index+1, "user",
			2, 2, 2, 2,
			now, staleBefore, fmt.Sprintf("request-%d", index),
		).Result()
		require.NoError(t, err)
	}
	assert.EqualValues(t, 3, client.ZCard(ctx, keys[2]).Val(), "stale leases must be removed before measuring concurrency")
	assert.Equal(t, "3", client.HGet(ctx, keys[0], "peak_concurrent").Val())
	assert.NoError(t, client.Eval(ctx, distributionRiskReleaseScript, []string{keys[2]}, "request-1").Err())
	assert.EqualValues(t, 2, client.ZCard(ctx, keys[2]).Val(), "releasing a request must remove only its own lease")
	for _, key := range keys[3:7] {
		assert.EqualValues(t, 2, client.SCard(ctx, key).Val(), "evidence set %s must stop at its configured cap", key)
	}
	for _, key := range keys[7:] {
		assert.EqualValues(t, 1, client.Exists(ctx, key).Val(), "overflow marker %s must disclose omitted values", key)
	}
	storedIPs, truncated, err := distributionRiskSetValues(ctx, keys[3], keys[7])
	require.NoError(t, err)
	assert.Len(t, storedIPs, 2)
	assert.True(t, truncated)
	tokenIDs, tokenIDsTruncated, err := distributionRiskUserTokenIDs(ctx, "dr:v1:{user:7}:day:20261124", 99)
	require.NoError(t, err)
	assert.Equal(t, []int{1, 2, 99}, tokenIDs)
	assert.True(t, tokenIDsTruncated)

	values := make([]any, distributionRiskEvidenceSample+5)
	for index := range values {
		values[index] = fmt.Sprintf("sample-%03d", index)
	}
	require.NoError(t, client.SAdd(ctx, "distribution-risk:sample", values...).Err())
	sampledValues, truncated, err := distributionRiskSetValues(ctx, "distribution-risk:sample", "distribution-risk:sample:overflow")
	require.NoError(t, err)
	assert.Len(t, sampledValues, distributionRiskEvidenceSample)
	assert.True(t, truncated, "a capped event sample must disclose that some evidence is omitted")
}

func TestDistributionRiskPersistenceDatabaseMatrix(t *testing.T) {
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
			prefix := fmt.Sprintf("drt_%d_", time.Now().UnixNano())
			db, err := gorm.Open(test.open(dsn), &gorm.Config{
				NamingStrategy: schema.NamingStrategy{TablePrefix: prefix},
			})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousDB := model.DB
			previousDatabaseType := common.MainDatabaseType()
			previousRedisEnabled := common.RedisEnabled
			model.DB = db
			common.SetMainDatabaseType(common.DatabaseType(test.name))
			common.RedisEnabled = false
			t.Cleanup(func() {
				model.DB = previousDB
				common.SetMainDatabaseType(previousDatabaseType)
				common.RedisEnabled = previousRedisEnabled
				assert.NoError(t, db.Migrator().DropTable(&model.DistributionRiskHold{}, &model.DistributionRiskEvent{}, &model.Token{}, &model.User{}))
				assert.NoError(t, sqlDB.Close())
			})

			// User and token rows stand in for the records referenced by risk events.
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}))
			user := model.User{Id: 7, Username: "matrix-user", Password: "matrix-password"}
			require.NoError(t, db.Create(&user).Error)
			token := model.Token{Id: 41, UserId: user.Id, Key: "distribution-risk-matrix-token", Name: "matrix-token", Status: common.TokenStatusEnabled, ExpiredTime: -1}
			require.NoError(t, db.Create(&token).Error)
			require.NoError(t, db.AutoMigrate(&model.DistributionRiskEvent{}, &model.DistributionRiskHold{}))
			require.NoError(t, db.AutoMigrate(&model.DistributionRiskEvent{}, &model.DistributionRiskHold{}), "repeated migration must be idempotent")
			var preserved model.Token
			require.NoError(t, db.First(&preserved, token.Id).Error)
			assert.Equal(t, token.Key, preserved.Key)

			largeTokenIDs := make([]int, distributionRiskMaxUserTokens)
			for index := range largeTokenIDs {
				largeTokenIDs[index] = 100_000_000 + index
			}
			largeEvidence := `{"padding":"` + strings.Repeat("x", 70*1024) + `"}`
			largeEvent := &model.DistributionRiskEvent{UserID: 7, Evidence: model.DistributionRiskJSON(largeEvidence)}
			require.NoError(t, model.CreateDistributionRiskEvent(largeEvent, true, largeTokenIDs))
			var roundTripped model.DistributionRiskEvent
			require.NoError(t, db.First(&roundTripped, largeEvent.ID).Error)
			assert.Greater(t, len(roundTripped.TokenIDs), 64*1024)
			assert.Equal(t, largeEvidence, string(roundTripped.Evidence))
			var largeHoldCount int64
			require.NoError(t, db.Model(&model.DistributionRiskHold{}).Where("event_id = ?", largeEvent.ID).Count(&largeHoldCount).Error)
			assert.EqualValues(t, len(largeTokenIDs), largeHoldCount)

			falsePositive := &model.DistributionRiskEvent{UserID: 7, Score: 65, Level: "medium", Evidence: `{"ips":["192.0.2.1"]}`}
			require.NoError(t, model.CreateDistributionRiskEvent(falsePositive, true, []int{41}))
			secondIncident := &model.DistributionRiskEvent{UserID: 7, ScopeKind: "token", Score: 90, Level: "high", Evidence: `{"ips":["192.0.2.2"]}`}
			require.NoError(t, model.CreateDistributionRiskEvent(secondIncident, true, []int{41}))
			displayNames, err := model.GetDistributionRiskEventDisplayNames([]model.DistributionRiskEvent{*secondIncident})
			require.NoError(t, err)
			assert.Equal(t, "matrix-user", displayNames.Usernames[user.Id])
			assert.Equal(t, "matrix-token", displayNames.TokenNames[token.Id])
			filteredEvents, filteredTotal, err := model.ListDistributionRiskEvents(model.DistributionRiskEventFilters{
				Status:    model.DistributionRiskPending,
				Level:     "high",
				ScopeKind: "token",
				Username:  "matrix",
				StartTime: secondIncident.CreatedAt - 1,
				EndTime:   secondIncident.CreatedAt + 1,
			}, 0, 20)
			require.NoError(t, err)
			assert.Equal(t, int64(1), filteredTotal)
			require.Len(t, filteredEvents, 1)
			assert.Equal(t, secondIncident.ID, filteredEvents[0].ID)
			held, err := model.IsDistributionRiskTokenHeld(41)
			require.NoError(t, err)
			assert.True(t, held)
			reviewedTokens, err := model.ReviewDistributionRiskEvent(falsePositive.ID, model.DistributionRiskFalsePositive, 9, "shared office network")
			require.NoError(t, err)
			assert.Equal(t, []int{41}, reviewedTokens)
			held, err = model.IsDistributionRiskTokenHeld(41)
			require.NoError(t, err)
			assert.True(t, held, "reviewing one incident must retain a separate incident hold")
			_, err = model.ReviewDistributionRiskEvent(secondIncident.ID, model.DistributionRiskFalsePositive, 9, "second review")
			require.NoError(t, err)
			held, err = model.IsDistributionRiskTokenHeld(41)
			require.NoError(t, err)
			assert.False(t, held)

			confirmed := &model.DistributionRiskEvent{UserID: 7, Score: 90, Level: "high", Evidence: `{"user_agents":["client"]}`}
			require.NoError(t, model.CreateDistributionRiskEvent(confirmed, true, []int{41}))
			_, err = model.ReviewDistributionRiskEvent(confirmed.ID, model.DistributionRiskConfirmed, 9, "confirmed downstream resale")
			require.NoError(t, err)
			require.NoError(t, db.First(&preserved, token.Id).Error)
			assert.Equal(t, common.TokenStatusDisabled, preserved.Status)
			held, err = model.IsDistributionRiskTokenHeld(41)
			require.NoError(t, err)
			assert.False(t, held)

			manyTokenIDs := append(slices.Clone(largeTokenIDs), token.Id)
			largeConfirmed := &model.DistributionRiskEvent{UserID: user.Id, Score: 90, Level: "high"}
			require.NoError(t, model.CreateDistributionRiskEvent(largeConfirmed, false, manyTokenIDs))
			reviewedTokens, err = model.ReviewDistributionRiskEvent(largeConfirmed.ID, model.DistributionRiskConfirmed, 9, "large incident review")
			require.NoError(t, err)
			assert.Equal(t, manyTokenIDs, reviewedTokens)
			require.NoError(t, db.First(&preserved, token.Id).Error)
			assert.Equal(t, common.TokenStatusDisabled, preserved.Status)

			now := time.Now().Unix()
			resolved := model.DistributionRiskEvent{
				UserID: 7, Status: model.DistributionRiskFalsePositive,
				CreatedAt: now - int64(200*24*time.Hour/time.Second), Evidence: `{"ips":["198.51.100.8"]}`,
			}
			pending := model.DistributionRiskEvent{
				UserID: 8, Status: model.DistributionRiskPending,
				CreatedAt: now - int64(200*24*time.Hour/time.Second), Evidence: `{"ips":["198.51.100.9"]}`,
			}
			require.NoError(t, db.Create(&resolved).Error)
			require.NoError(t, db.Create(&pending).Error)
			require.NoError(t, model.PruneDistributionRiskData(time.Unix(now, 0)))
			var retained model.DistributionRiskEvent
			require.NoError(t, db.First(&retained, pending.ID).Error)
			assert.Empty(t, retained.Evidence)
			var resolvedCount int64
			require.NoError(t, db.Model(&model.DistributionRiskEvent{}).Where("id = ?", resolved.ID).Count(&resolvedCount).Error)
			assert.Zero(t, resolvedCount)
		})
	}
}

func TestCheckDistributionRiskEnforcesAndKeepsPersistedHoldWithoutRedis(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RDB
	previousRedisEnabled := common.RedisEnabled
	previousDatabaseType := common.MainDatabaseType()
	previousSetting := distribution_risk_setting.GetSnapshot()
	previousLastPrune := distributionRiskLastPrune.Load()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/distribution-risk.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.DistributionRiskEvent{}, &model.DistributionRiskHold{}))
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RDB = client
	common.RedisEnabled = true
	deleteDistributionRiskHoldCache(41)
	distributionRiskLastPrune.Store(0)

	_, err = config.GlobalConfig.Update("distribution_risk_setting", map[string]string{
		"enabled": "true", "started_at": strconv.FormatInt(time.Now().Unix(), 10),
		"ip_floor": "2", "user_agent_floor": "2", "session_floor": "2",
		"requests_per_minute_floor": "100000", "concurrency_floor": "10000",
		"min_requests": "100", "min_active_days": "3",
	})
	require.NoError(t, err)
	require.Equal(t, distribution_risk_setting.ModeShadow, distribution_risk_setting.CurrentMode())

	t.Cleanup(func() {
		_, restoreErr := config.GlobalConfig.Update("distribution_risk_setting", map[string]string{
			"enabled": strconv.FormatBool(previousSetting.Enabled), "started_at": strconv.FormatInt(previousSetting.StartedAt, 10),
			"ip_floor": strconv.Itoa(previousSetting.IPFloor), "user_agent_floor": strconv.Itoa(previousSetting.UserAgentFloor),
			"session_floor":             strconv.Itoa(previousSetting.SessionFloor),
			"requests_per_minute_floor": strconv.Itoa(previousSetting.RequestsPerMinute),
			"concurrency_floor":         strconv.Itoa(previousSetting.ConcurrencyFloor),
			"min_requests":              strconv.Itoa(previousSetting.MinRequests), "min_active_days": strconv.Itoa(previousSetting.MinActiveDays),
		})
		assert.NoError(t, restoreErr)
		assert.NoError(t, client.Close())
		server.Close()
		assert.NoError(t, sqlDB.Close())
		model.DB = previousDB
		common.RDB = previousRedis
		common.RedisEnabled = previousRedisEnabled
		common.SetMainDatabaseType(previousDatabaseType)
		deleteDistributionRiskHoldCache(41)
		distributionRiskLastPrune.Store(previousLastPrune)
	})

	now := time.Now().UTC()
	ctx := context.Background()
	for daysAgo := 1; daysAgo <= 3; daysAgo++ {
		dayKey := now.AddDate(0, 0, -daysAgo).Format("20060102")
		for _, scopeKey := range []string{"dr:v1:{user:7}", "dr:v1:{token:41}"} {
			key := scopeKey + ":day:" + dayKey
			require.NoError(t, client.HSet(ctx, key+":stats", "requests", 40, "peak_rate", 1, "peak_concurrent", 1).Err())
			require.NoError(t, client.SAdd(ctx, key+":ips", "baseline-ip").Err())
			require.NoError(t, client.SAdd(ctx, key+":agents", "baseline-agent").Err())
			require.NoError(t, client.SAdd(ctx, key+":sessions", "baseline-session").Err())
		}
	}

	for _, input := range []struct{ ip, agent, session string }{
		{"baseline-ip", "baseline-agent", "baseline-session"},
		{"192.0.2.1", "agent-1", "session-1"},
	} {
		decision, err := CheckDistributionRisk(newDistributionRiskTestContext(), 7, 41, input.ip, input.agent, input.session)
		require.NoError(t, err)
		assert.False(t, decision.Blocked)
		if decision.Release != nil {
			decision.Release()
		}
	}
	shadowDecision, err := CheckDistributionRisk(newDistributionRiskTestContext(), 7, 41, "192.0.2.2", "agent-2", "session-2")
	require.NoError(t, err)
	assert.False(t, shadowDecision.Blocked, "shadow mode must never enforce a new restriction")
	shadowDecision.Release()
	held, err := model.IsDistributionRiskTokenHeld(41)
	require.NoError(t, err)
	assert.False(t, held, "shadow mode must not create durable holds")

	_, err = config.GlobalConfig.Update("distribution_risk_setting", map[string]string{
		"enabled": "true", "started_at": strconv.FormatInt(time.Now().Add(-8*24*time.Hour).Unix(), 10),
		"ip_floor": "2", "user_agent_floor": "2", "session_floor": "2",
		"requests_per_minute_floor": "100000", "concurrency_floor": "10000",
		"min_requests": "100", "min_active_days": "3",
	})
	require.NoError(t, err)
	blockedDecision, err := CheckDistributionRisk(newDistributionRiskTestContext(), 7, 41, "192.0.2.3", "agent-3", "session-3")
	require.NoError(t, err)
	assert.True(t, blockedDecision.Blocked)
	require.NotNil(t, blockedDecision.Release)
	blockedDecision.Release()
	held, err = model.IsDistributionRiskTokenHeld(41)
	require.NoError(t, err)
	assert.True(t, held)

	storeDistributionRiskHoldCache(41, distributionRiskHoldCacheEntry{
		held: false, expiresAt: time.Now().Add(time.Hour),
	})
	server.Close()
	stillBlocked, err := CheckDistributionRisk(newDistributionRiskTestContext(), 7, 41, "192.0.2.4", "agent-4", "session-4")
	require.NoError(t, err)
	assert.True(t, stillBlocked.Blocked, "persisted high-risk holds must survive Redis failure")
}

func TestRefreshDistributionRiskHoldCacheRetainsOtherPendingIncident(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RDB
	previousRedisEnabled := common.RedisEnabled
	previousDatabaseType := common.MainDatabaseType()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/distribution-risk-holds.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.DistributionRiskEvent{}, &model.DistributionRiskHold{}))
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RDB = client
	common.RedisEnabled = true
	storeDistributionRiskHoldCache(41, distributionRiskHoldCacheEntry{held: false, expiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, client.SAdd(context.Background(), distributionRiskHoldEventsKey(41), "legacy-pending-hold").Err())
	t.Cleanup(func() {
		assert.NoError(t, client.Close())
		server.Close()
		assert.NoError(t, sqlDB.Close())
		model.DB = previousDB
		common.RDB = previousRedis
		common.RedisEnabled = previousRedisEnabled
		common.SetMainDatabaseType(previousDatabaseType)
		deleteDistributionRiskHoldCache(41)
	})

	first := &model.DistributionRiskEvent{UserID: 7, ScopeKind: "token", ScopeID: 41}
	second := &model.DistributionRiskEvent{UserID: 7, ScopeKind: "user", ScopeID: 7}
	require.NoError(t, model.CreateDistributionRiskEvent(first, true, []int{41}))
	require.NoError(t, model.CreateDistributionRiskEvent(second, true, []int{41}))
	_, err = model.ReviewDistributionRiskEvent(first.ID, model.DistributionRiskFalsePositive, 9, "shared network")
	require.NoError(t, err)

	RefreshDistributionRiskHoldCache([]int{41}, first.ID)
	blocked, err := distributionRiskTokenBlocked(context.Background(), 41)
	require.NoError(t, err)
	assert.True(t, blocked, "reviewing one incident must leave the token blocked by the other pending incident")
}

func TestDistributionRiskEscalationCreatesReviewableHighRiskEvent(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RDB
	previousRedisEnabled := common.RedisEnabled
	previousDatabaseType := common.MainDatabaseType()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/distribution-risk-escalation.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.DistributionRiskEvent{}, &model.DistributionRiskHold{}))
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RDB = client
	common.RedisEnabled = true
	t.Cleanup(func() {
		assert.NoError(t, client.Close())
		server.Close()
		assert.NoError(t, sqlDB.Close())
		model.DB = previousDB
		common.RDB = previousRedis
		common.RedisEnabled = previousRedisEnabled
		common.SetMainDatabaseType(previousDatabaseType)
	})

	scopeKey := "dr:v1:{user:7}"
	medium := distributionRiskScopeResult{
		ScopeKey: scopeKey, DayKey: scopeKey + ":day:20261124", ScopeKind: "user", ScopeID: 7,
		UserID: 7, TriggerTokenID: 41, Score: 65, Level: "medium",
		CategoryScores: map[string]int{"network": 30, "activity": 30}, TokenIDs: []int{41},
	}
	mediumID, created, err := persistDistributionRiskEvent(context.Background(), &medium, distribution_risk_setting.ModeEnforce, false)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Positive(t, mediumID)

	high := medium
	high.Score, high.Level = 90, "high"
	high.CategoryScores = map[string]int{"network": 50, "activity": 50}
	highID, created, err := persistDistributionRiskEvent(context.Background(), &high, distribution_risk_setting.ModeEnforce, true)
	require.NoError(t, err)
	assert.True(t, created, "a same-day escalation must not be suppressed by the earlier medium event")
	assert.NotEqual(t, mediumID, highID)
	held, err := model.IsDistributionRiskTokenHeld(41)
	require.NoError(t, err)
	assert.True(t, held)
	assert.Equal(t, int64(1), client.SCard(context.Background(), distributionRiskHoldEventsKey(41)).Val())
}

func TestCheckDistributionRiskReappliesThrottleForDuplicateEvent(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RDB
	previousRedisEnabled := common.RedisEnabled
	previousDatabaseType := common.MainDatabaseType()
	previousSetting := distribution_risk_setting.GetSnapshot()
	previousLastPrune := distributionRiskLastPrune.Load()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/distribution-risk-duplicate.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.DistributionRiskEvent{}, &model.DistributionRiskHold{}))
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RDB = client
	common.RedisEnabled = true
	distributionRiskLastPrune.Store(0)
	t.Cleanup(func() {
		_, restoreErr := config.GlobalConfig.Update("distribution_risk_setting", map[string]string{
			"enabled": strconv.FormatBool(previousSetting.Enabled), "started_at": strconv.FormatInt(previousSetting.StartedAt, 10),
			"ip_floor": strconv.Itoa(previousSetting.IPFloor), "user_agent_floor": strconv.Itoa(previousSetting.UserAgentFloor),
			"session_floor":             strconv.Itoa(previousSetting.SessionFloor),
			"requests_per_minute_floor": strconv.Itoa(previousSetting.RequestsPerMinute),
			"concurrency_floor":         strconv.Itoa(previousSetting.ConcurrencyFloor),
			"min_requests":              strconv.Itoa(previousSetting.MinRequests), "min_active_days": strconv.Itoa(previousSetting.MinActiveDays),
		})
		assert.NoError(t, restoreErr)
		assert.NoError(t, client.Close())
		server.Close()
		assert.NoError(t, sqlDB.Close())
		model.DB = previousDB
		common.RDB = previousRedis
		common.RedisEnabled = previousRedisEnabled
		common.SetMainDatabaseType(previousDatabaseType)
		deleteDistributionRiskHoldCache(41)
		distributionRiskLastPrune.Store(previousLastPrune)
	})

	now := time.Now().UTC()
	_, err = config.GlobalConfig.Update("distribution_risk_setting", map[string]string{
		"enabled": "true", "started_at": strconv.FormatInt(now.Add(-8*24*time.Hour).Unix(), 10),
		"ip_floor": "1000", "user_agent_floor": "1000", "session_floor": "1000",
		"requests_per_minute_floor": "100000", "concurrency_floor": "10000",
		"min_requests": "100", "min_active_days": "3",
	})
	require.NoError(t, err)
	require.Equal(t, distribution_risk_setting.ModeEnforce, distribution_risk_setting.CurrentMode())

	baseline, err := common.Marshal(distributionRiskBaseline{
		Days: 3, Requests: 300,
		P95IPs: 100, P99IPs: 100, P95UserAgents: 100, P99UserAgents: 100,
		P95Sessions: 100, P99Sessions: 100,
	})
	require.NoError(t, err)
	ctx := context.Background()
	date := now.Format("20060102")
	ipValues, userAgentValues := make([]any, 100), make([]any, 100)
	for index := range 100 {
		ipValues[index] = fmt.Sprintf("baseline-ip-%d", index)
		userAgentValues[index] = fmt.Sprintf("baseline-agent-%d", index)
	}
	for _, scopeKey := range []string{"dr:v1:{user:7}", "dr:v1:{token:41}"} {
		require.NoError(t, client.Set(ctx, scopeKey+":baseline", baseline, 10*time.Minute).Err())
		dayKey := scopeKey + ":day:" + date
		require.NoError(t, client.SAdd(ctx, dayKey+":ips", ipValues...).Err())
		require.NoError(t, client.SAdd(ctx, dayKey+":agents", userAgentValues...).Err())
	}
	require.NoError(t, client.SAdd(ctx, "dr:v1:{user:7}:day:"+date+":tokens", 41).Err())

	first, err := CheckDistributionRisk(newDistributionRiskTestContext(), 7, 41, "new-ip-1", "new-agent-1", "session-1")
	require.NoError(t, err)
	assert.True(t, first.Blocked)
	require.NotNil(t, first.Release)
	first.Release()
	assert.NoError(t, client.Del(ctx, distributionRiskThrottleKey(41)).Err())

	second, err := CheckDistributionRisk(newDistributionRiskTestContext(), 7, 41, "new-ip-2", "new-agent-2", "session-2")
	require.NoError(t, err)
	assert.True(t, second.Blocked, "a deduplicated medium event must still reapply its throttle")
	require.NotNil(t, second.Release)
	second.Release()

	var eventCount int64
	require.NoError(t, db.Model(&model.DistributionRiskEvent{}).Count(&eventCount).Error)
	assert.EqualValues(t, 2, eventCount, "the duplicate signal must not create another event")
}

func newDistributionRiskTestContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	return c
}
