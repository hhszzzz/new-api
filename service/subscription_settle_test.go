package service

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func setupSubscriptionSettleTables(t *testing.T) {
	t.Helper()
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionPreConsumeRecord{}))
	t.Cleanup(func() {
		model.DB.Exec("DELETE FROM subscription_pre_consume_records")
		model.DB.Exec("DELETE FROM subscription_plans")
		_ = model.PurgeSubscriptionPlanCache()
	})
}

func seedSubscriptionPlanAndInstance(t *testing.T, userID int, total int64, used int64, allowWalletOverflow bool, endOffset time.Duration) *model.UserSubscription {
	t.Helper()
	plan := &model.SubscriptionPlan{
		Title:               fmt.Sprintf("Plan-%d", total),
		DurationUnit:        model.SubscriptionDurationDay,
		DurationValue:       1,
		TotalAmount:         total,
		QuotaResetPeriod:    model.SubscriptionResetNever,
		AllowWalletOverflow: common.GetPointer(allowWalletOverflow),
		Enabled:             true,
	}
	require.NoError(t, model.DB.Create(plan).Error)

	now := model.GetDBTimestamp()
	sub := &model.UserSubscription{
		UserId:              userID,
		PlanId:              plan.Id,
		AmountTotal:         total,
		AmountUsed:          used,
		StartTime:           now,
		EndTime:             now + int64(endOffset.Seconds()),
		Status:              "active",
		AllowWalletOverflow: allowWalletOverflow,
	}
	require.NoError(t, model.DB.Create(sub).Error)
	return sub
}

func newBillingTestContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

func TestSettleUserSubscriptionDelta(t *testing.T) {
	setupSubscriptionSettleTables(t)

	const userID = 901
	seedUser(t, userID, 0)

	t.Run("finite plan caps overrun and floors refund", func(t *testing.T) {
		sub := seedSubscriptionPlanAndInstance(t, userID, 100, 0, false, time.Hour)

		steps := []struct {
			name        string
			delta       int64
			wantApplied int64
			wantUsed    int64
		}{
			{name: "normal charge", delta: 40, wantApplied: 40, wantUsed: 40},
			{name: "overrun capped at total", delta: 75, wantApplied: 60, wantUsed: 100},
			{name: "full plan avoids int64 overflow", delta: math.MaxInt64, wantApplied: 0, wantUsed: 100},
			{name: "refund clamped at zero", delta: -500, wantApplied: -100, wantUsed: 0},
			{name: "zero delta is no-op", delta: 0, wantApplied: 0, wantUsed: 0},
		}

		for _, tc := range steps {
			applied, err := model.SettleUserSubscriptionDelta(sub.Id, tc.delta)
			require.NoError(t, err, tc.name)
			assert.Equal(t, tc.wantApplied, applied, tc.name)
			assert.Equal(t, tc.wantUsed, getSubscriptionUsed(t, sub.Id), tc.name)
		}
	})

	t.Run("unlimited plan saturates at MaxInt64 without overflow", func(t *testing.T) {
		sub := seedSubscriptionPlanAndInstance(t, userID, 0, math.MaxInt64-10, false, time.Hour)
		sub.Window5hAmount = 100
		sub.Window5hUsed = 50
		require.NoError(t, model.DB.Save(sub).Error)

		applied, err := model.SettleUserSubscriptionDelta(sub.Id, 100)
		require.NoError(t, err)
		assert.Equal(t, int64(10), applied)
		assert.Equal(t, int64(math.MaxInt64), getSubscriptionUsed(t, sub.Id))
		var settled model.UserSubscription
		require.NoError(t, model.DB.Select("amount_used", "window_5h_used").First(&settled, sub.Id).Error)
		assert.Equal(t, int64(60), settled.Window5hUsed, "usage windows advance by the saturated applied delta")

		applied, err = model.SettleUserSubscriptionDelta(sub.Id, 1)
		require.NoError(t, err)
		assert.Zero(t, applied)
		assert.Equal(t, int64(math.MaxInt64), getSubscriptionUsed(t, sub.Id))
		require.NoError(t, model.DB.Select("amount_used", "window_5h_used").First(&settled, sub.Id).Error)
		assert.Equal(t, int64(60), settled.Window5hUsed)
	})

	t.Run("invalid subscription id returns error", func(t *testing.T) {
		for _, id := range []int{0, -1} {
			applied, err := model.SettleUserSubscriptionDelta(id, 10)
			require.Error(t, err)
			assert.Zero(t, applied)
		}
	})
}

func TestSettleUserSubscriptionDeltaDatabaseMatrix(t *testing.T) {
	tests := []struct {
		name         string
		dsnEnv       string
		databaseType common.DatabaseType
		open         func(string) gorm.Dialector
		versionQuery string
	}{
		{
			name:         "sqlite",
			databaseType: common.DatabaseTypeSQLite,
			open:         func(string) gorm.Dialector { return sqlite.Open(":memory:") },
			versionQuery: "SELECT sqlite_version()",
		},
		{
			name:         "mysql",
			dsnEnv:       "TEST_MYSQL_DSN",
			databaseType: common.DatabaseTypeMySQL,
			open:         mysql.Open,
			versionQuery: "SELECT VERSION()",
		},
		{
			name:         "postgres",
			dsnEnv:       "TEST_POSTGRES_DSN",
			databaseType: common.DatabaseTypePostgreSQL,
			open: func(dsn string) gorm.Dialector {
				return postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			},
			versionQuery: "SELECT version()",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.dsnEnv)
			if tc.dsnEnv != "" && dsn == "" {
				t.Skipf("%s is not configured", tc.dsnEnv)
			}

			prefix := fmt.Sprintf("settle_%d_%x_", os.Getpid(), time.Now().UnixNano())
			db, err := gorm.Open(tc.open(dsn), &gorm.Config{
				NamingStrategy: schema.NamingStrategy{TablePrefix: prefix},
			})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			// Keep PostgreSQL's per-connection search_path and SQLite's in-memory
			// database stable across GORM operations.
			sqlDB.SetMaxOpenConns(1)

			previousDB := model.DB
			previousDatabaseType := common.MainDatabaseType()
			model.DB = db
			common.SetMainDatabaseType(tc.databaseType)
			schemaName := prefix + "schema"
			schemaCreated := false
			t.Cleanup(func() {
				model.DB = previousDB
				common.SetMainDatabaseType(previousDatabaseType)
				if db.Migrator().HasTable(&model.UserSubscription{}) {
					assert.NoError(t, db.Migrator().DropTable(&model.UserSubscription{}), "drop only this test's prefixed subscription table")
				}
				if schemaCreated {
					assert.NoError(t, db.Exec(fmt.Sprintf("DROP SCHEMA IF EXISTS \"%s\"", schemaName)).Error)
				}
				assert.NoError(t, sqlDB.Close())
			})

			if tc.databaseType == common.DatabaseTypePostgreSQL {
				require.NoError(t, db.Exec(fmt.Sprintf("CREATE SCHEMA \"%s\"", schemaName)).Error)
				schemaCreated = true
				require.NoError(t, db.Exec(fmt.Sprintf("SET search_path TO \"%s\"", schemaName)).Error)
			}

			require.NoError(t, db.AutoMigrate(&model.UserSubscription{}))
			var version string
			require.NoError(t, db.Raw(tc.versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)

			subscription := &model.UserSubscription{
				UserId:      1,
				PlanId:      1,
				AmountTotal: 100,
				AmountUsed:  80,
				Status:      "active",
			}
			require.NoError(t, db.Create(subscription).Error)

			steps := []struct {
				name        string
				delta       int64
				wantApplied int64
				wantUsed    int64
			}{
				{name: "positive delta", delta: 10, wantApplied: 10, wantUsed: 90},
				{name: "cap positive delta at plan total", delta: 25, wantApplied: 10, wantUsed: 100},
				{name: "refund under row lock", delta: -125, wantApplied: -100, wantUsed: 0},
			}
			for _, step := range steps {
				t.Run(step.name, func(t *testing.T) {
					applied, settleErr := model.SettleUserSubscriptionDelta(subscription.Id, step.delta)
					require.NoError(t, settleErr)
					assert.Equal(t, step.wantApplied, applied)
					var used int64
					require.NoError(t, db.Model(&model.UserSubscription{}).
						Select("amount_used").Where("id = ?", subscription.Id).Take(&used).Error)
					assert.Equal(t, step.wantUsed, used)
				})
			}

			unlimited := &model.UserSubscription{
				UserId: 1, PlanId: 1, AmountTotal: 0, AmountUsed: math.MaxInt64 - 10,
				Window5hAmount: 100, Window5hUsed: 50, Status: "active",
			}
			require.NoError(t, db.Create(unlimited).Error)
			applied, settleErr := model.SettleUserSubscriptionDelta(unlimited.Id, 100)
			require.NoError(t, settleErr)
			assert.Equal(t, int64(10), applied)
			var settled model.UserSubscription
			require.NoError(t, db.Select("amount_used", "window_5h_used").Where("id = ?", unlimited.Id).Take(&settled).Error)
			assert.Equal(t, int64(math.MaxInt64), settled.AmountUsed)
			assert.Equal(t, int64(60), settled.Window5hUsed)
		})
	}
}

func TestBillingSessionSubscriptionSettleOverrunSwitchesPlanAndRejects(t *testing.T) {
	setupSubscriptionSettleTables(t)

	const (
		userID            = 902
		tokenID           = 902
		tokenInitialQuota = 40_000_000
		planTotal         = int64(15_000_000)
		preConsume        = 5_000
		actualQuota       = 2_250_375
		fullDelta         = int64(actualQuota - preConsume)
		requestsPerPlan   = 7
		lastAppliedDelta  = planTotal - int64(requestsPerPlan-1)*int64(actualQuota) - int64(preConsume)
	)

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-overrun-switch", tokenInitialQuota)
	subA := seedSubscriptionPlanAndInstance(t, userID, planTotal, 0, false, time.Hour)
	subB := seedSubscriptionPlanAndInstance(t, userID, planTotal, 0, false, 2*time.Hour)

	runRequest := func(seq int) (*relaycommon.RelayInfo, *hosttypes.NewAPIError) {
		c := newBillingTestContext(t)
		info := &relaycommon.RelayInfo{
			RequestId:       fmt.Sprintf("req-sub-overrun-%d", seq),
			UserId:          userID,
			TokenId:         tokenID,
			TokenKey:        "sk-sub-overrun-switch",
			OriginModelName: "test-model",
			UserSetting: hostdto.UserSetting{
				BillingPreference:   "subscription_first",
				QuotaWarningEnabled: common.GetPointer(false),
			},
		}
		if apiErr := PreConsumeBilling(c, preConsume, info); apiErr != nil {
			return info, apiErr
		}
		require.NoError(t, SettleBilling(c, info, actualQuota))
		return info, nil
	}

	// Requests 1..7 exhaust subscription A; request 7 caps at planTotal.
	for i := range requestsPerPlan {
		info, apiErr := runRequest(i + 1)
		require.Nil(t, apiErr, "request %d should succeed on sub A", i+1)
		assert.Equal(t, subA.Id, info.SubscriptionId)
		if i < requestsPerPlan-1 {
			assert.Equal(t, fullDelta, info.SubscriptionPostDelta)
		} else {
			assert.Equal(t, lastAppliedDelta, info.SubscriptionPostDelta)
			require.NoError(t, info.Billing.Settle(actualQuota), "repeated settle must be idempotent")
			assert.Equal(t, lastAppliedDelta, info.SubscriptionPostDelta)
		}
	}
	assert.Equal(t, planTotal, getSubscriptionUsed(t, subA.Id))
	assert.Zero(t, getSubscriptionUsed(t, subB.Id))

	// Requests 8..14 automatically switch to subscription B and exhaust it.
	for i := range requestsPerPlan {
		info, apiErr := runRequest(requestsPerPlan + i + 1)
		require.Nil(t, apiErr, "request %d should succeed on sub B", requestsPerPlan+i+1)
		assert.Equal(t, subB.Id, info.SubscriptionId)
		if i == requestsPerPlan-1 {
			assert.Equal(t, lastAppliedDelta, info.SubscriptionPostDelta)
		}
	}
	assert.Equal(t, planTotal, getSubscriptionUsed(t, subB.Id))

	// Request 15 is rejected at pre-consume because both plans are full and wallet overflow is disabled.
	_, apiErr := runRequest(2*requestsPerPlan + 1)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	assert.Equal(t, hosttypes.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())

	// Token quota still accounts for the full actual cost of all 14 completed requests.
	assert.Equal(t, tokenInitialQuota-2*requestsPerPlan*actualQuota, getTokenRemainQuota(t, tokenID))
}

func TestPostConsumeQuotaRejectsSubscriptionOverrun(t *testing.T) {
	setupSubscriptionSettleTables(t)

	const (
		userID      = 903
		tokenID     = 903
		tokenRemain = 10_000
	)
	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-strict-post", tokenRemain)
	sub := seedSubscriptionPlanAndInstance(t, userID, 100, 90, false, time.Hour)

	info := &relaycommon.RelayInfo{
		UserId:         userID,
		TokenId:        tokenID,
		TokenKey:       "sk-sub-strict-post",
		BillingSource:  BillingSourceSubscription,
		SubscriptionId: sub.Id,
	}

	// PostConsumeQuota backs Realtime PreWssConsumeQuota and must stay strict.
	err := PostConsumeQuota(info, 25, 0, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "subscription used exceeds total")
	assert.Equal(t, int64(90), getSubscriptionUsed(t, sub.Id))
	assert.Zero(t, info.SubscriptionPostDelta)
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))
}

func TestRecalculateTaskQuota_SubscriptionOverrunCapsPlan(t *testing.T) {
	setupSubscriptionSettleTables(t)
	ctx := context.Background()

	const (
		userID      = 904
		tokenID     = 904
		channelID   = 904
		preConsumed = 50
		actualQuota = 200
		tokenRemain = 500
	)

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-task-overrun", tokenRemain)
	seedChannel(t, channelID)
	sub := seedSubscriptionPlanAndInstance(t, userID, 1000, 950, false, time.Hour)
	seedChargedAccounting(t, userID, channelID, tokenID, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceSubscription, sub.Id)
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, actualQuota, common.NewMessage("subscription overrun settle"))

	assert.Equal(t, int64(1000), getSubscriptionUsed(t, sub.Id))
	assert.Equal(t, actualQuota, task.Quota)
	assert.Equal(t, actualQuota, getTaskQuota(t, task.ID))
	assert.Equal(t, tokenRemain-(actualQuota-preConsumed), getTokenRemainQuota(t, tokenID))
	usedQuota, requestCount := getUserUsageAccounting(t, userID)
	assert.Equal(t, actualQuota, usedQuota)
	assert.Equal(t, 1, requestCount)
	assert.Equal(t, int64(actualQuota), getChannelUsedQuota(t, channelID))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, actualQuota-preConsumed, log.Quota)
}
