package model

import (
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestRankingAggregatesQuotaOnlyRowsAndScopedUserGroups(t *testing.T) {
	require.NoError(t, DB.Exec("DELETE FROM quota_data").Error)
	require.NoError(t, DB.Exec("DELETE FROM quota_data_scoped").Error)
	t.Cleanup(func() {
		DB.Exec("DELETE FROM quota_data")
		DB.Exec("DELETE FROM quota_data_scoped")
	})

	require.NoError(t, DB.Create(&QuotaData{
		UserID: 1, Username: "alice", ModelName: "legacy-secret", CreatedAt: 3600,
		UseGroup: "", TokenUsed: 0, Quota: 500000, Count: 1,
	}).Error)
	require.NoError(t, DB.Create(&[]ScopedQuotaData{
		{
			UserID: 2, Username: "bob", ModelName: "visible-model", ModelScope: QuotaModelScopeRequested,
			CreatedAt: 3600, UseGroup: "team", TokenUsed: 100, Quota: 250000, Count: 1,
		},
		{
			UserID: 2, Username: "bob", ModelName: "admin-only", ModelScope: QuotaModelScopeAdminOnly,
			CreatedAt: 3600, UseGroup: "secret", TokenUsed: 0, Quota: 750000, Count: 1,
		},
	}).Error)

	totals, err := GetRankingQuotaTotals(0, 7200, []string{"visible-model"}, false, nil)
	require.NoError(t, err)
	require.Len(t, totals, 2)
	assert.Equal(t, "visible-model", totals[0].ModelName)
	assert.Equal(t, int64(100), totals[0].TotalTokens)
	assert.Equal(t, int64(250000), totals[0].TotalQuota)
	assert.Equal(t, "", totals[1].ModelName)
	assert.Equal(t, int64(0), totals[1].TotalTokens)
	assert.Equal(t, int64(1250000), totals[1].TotalQuota)

	buckets, err := GetRankingQuotaBuckets(0, 7200, 3600, 0, []string{"visible-model"}, false, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1500000), sumRankingTestQuota(buckets))

	users, err := GetRankingUserQuotaTotals(0, 7200, nil, true, nil)
	require.NoError(t, err)
	require.Len(t, users, 3)
	var userQuota int64
	for _, row := range users {
		userQuota += row.TotalQuota
	}
	assert.Equal(t, int64(1500000), userQuota)
}

func TestRankingUserQuotaTotalsResolvesMissingUsernameAndDropsUnattributedRows(t *testing.T) {
	require.NoError(t, DB.Exec("DELETE FROM quota_data").Error)
	require.NoError(t, DB.Exec("DELETE FROM quota_data_scoped").Error)
	const userID = 909001
	require.NoError(t, DB.Unscoped().Delete(&User{}, userID).Error)
	require.NoError(t, DB.Create(&User{Id: userID, Username: "resolved-user", Password: "password"}).Error)
	t.Cleanup(func() {
		DB.Exec("DELETE FROM quota_data")
		DB.Exec("DELETE FROM quota_data_scoped")
		DB.Unscoped().Delete(&User{}, userID)
	})

	require.NoError(t, DB.Create(&[]ScopedQuotaData{
		{UserID: userID, Username: "", CreatedAt: 3600, UseGroup: "default", Quota: 100, Count: 1},
		{UserID: 0, Username: "", CreatedAt: 3600, UseGroup: "default", Quota: 200, Count: 1},
		{UserID: 0, Username: "legacy-user", CreatedAt: 3600, UseGroup: "default", Quota: 300, Count: 1},
	}).Error)

	rows, err := GetRankingUserQuotaTotals(0, 7200, nil, true, nil)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	quotaByUsername := make(map[string]int64, len(rows))
	for _, row := range rows {
		quotaByUsername[row.Username] += row.TotalQuota
	}
	assert.Equal(t, int64(100), quotaByUsername["resolved-user"])
	assert.Equal(t, int64(300), quotaByUsername["legacy-user"])
	assert.NotContains(t, quotaByUsername, "")
}

func TestRankingUserQuotaTotalsOmitsUsersWhoHideFromRankings(t *testing.T) {
	require.NoError(t, DB.Exec("DELETE FROM quota_data").Error)
	require.NoError(t, DB.Exec("DELETE FROM quota_data_scoped").Error)
	t.Cleanup(func() {
		DB.Exec("DELETE FROM quota_data")
		DB.Exec("DELETE FROM quota_data_scoped")
	})

	hiddenSetting, err := common.Marshal(struct {
		HideFromRankings bool `json:"hide_from_rankings"`
	}{HideFromRankings: true})
	require.NoError(t, err)
	users := []User{
		{Username: "ranking-hidden", Password: "password", AffCode: "ranking-hidden-aff", Setting: string(hiddenSetting)},
		{Username: "ranking-visible", Password: "password", AffCode: "ranking-visible-aff"},
		{Username: "ranking-legacy-hidden", Password: "password", AffCode: "ranking-legacy-hidden-aff", Setting: string(hiddenSetting)},
	}
	require.NoError(t, DB.Create(&users).Error)
	t.Cleanup(func() {
		for _, user := range users {
			DB.Unscoped().Delete(&User{}, user.Id)
		}
	})
	require.NoError(t, DB.Create(&[]ScopedQuotaData{
		{UserID: users[0].Id, Username: users[0].Username, CreatedAt: 3600, UseGroup: "default", Quota: 900, Count: 1},
		{UserID: users[1].Id, Username: users[1].Username, CreatedAt: 3600, UseGroup: "default", Quota: 500, Count: 1},
	}).Error)
	require.NoError(t, DB.Create(&QuotaData{
		Username: users[2].Username, CreatedAt: 3600, UseGroup: "default", Quota: 250, Count: 1,
	}).Error)

	rows, err := GetRankingUserQuotaTotals(0, 7200, nil, true, nil)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	hideByUsername := make(map[string]bool, len(rows))
	userIDByUsername := make(map[string]int, len(rows))
	for _, row := range rows {
		hideByUsername[row.Username] = row.HideFromRankings
		userIDByUsername[row.Username] = row.UserID
	}
	assert.True(t, hideByUsername["ranking-hidden"])
	assert.False(t, hideByUsername["ranking-visible"])
	assert.True(t, hideByUsername["ranking-legacy-hidden"])
	assert.Equal(t, users[2].Id, userIDByUsername["ranking-legacy-hidden"])
}

func TestRankingQuotaBucketsCanAnchorToRequestedRangeStart(t *testing.T) {
	require.NoError(t, DB.Exec("DELETE FROM quota_data").Error)
	require.NoError(t, DB.Exec("DELETE FROM quota_data_scoped").Error)
	t.Cleanup(func() {
		DB.Exec("DELETE FROM quota_data")
		DB.Exec("DELETE FROM quota_data_scoped")
	})

	const start = int64(28_800)
	require.NoError(t, DB.Create(&[]QuotaData{
		{ModelName: "anchored-model", CreatedAt: start + 60, TokenUsed: 1, Count: 1},
		{ModelName: "anchored-model", CreatedAt: start + 3600 + 60, TokenUsed: 1, Count: 1},
	}).Error)

	buckets, err := GetRankingQuotaBuckets(start, start+7200, 3600, start, nil, true, nil)
	require.NoError(t, err)
	require.Len(t, buckets, 2)
	assert.Equal(t, start, buckets[0].Bucket)
	assert.Equal(t, start+3600, buckets[1].Bucket)
}

func TestRankingAggregatesConfiguredDatabases(t *testing.T) {
	tests := []struct {
		name      string
		env       string
		dbType    common.DatabaseType
		dialector func(string) gorm.Dialector
	}{
		{name: "mysql", env: "TEST_MYSQL_DSN", dbType: common.DatabaseTypeMySQL, dialector: func(dsn string) gorm.Dialector {
			return mysql.Open(dsn)
		}},
		{name: "postgres", env: "TEST_POSTGRES_DSN", dbType: common.DatabaseTypePostgreSQL, dialector: func(dsn string) gorm.Dialector {
			return postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(test.env))
			if dsn == "" {
				t.Skip(test.env + " is not configured")
			}
			db, err := gorm.Open(test.dialector(dsn), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)

			previousDB := DB
			previousMainType := common.MainDatabaseType()
			DB = db
			common.SetDatabaseTypes(test.dbType, common.LogDatabaseType())
			t.Cleanup(func() {
				_ = db.Migrator().DropTable(&ScopedQuotaData{}, &QuotaData{}, &User{})
				DB = previousDB
				common.SetDatabaseTypes(previousMainType, common.LogDatabaseType())
				_ = sqlDB.Close()
			})

			require.NoError(t, db.Migrator().DropTable(&ScopedQuotaData{}, &QuotaData{}, &User{}))
			require.NoError(t, db.AutoMigrate(&User{}, &QuotaData{}, &ScopedQuotaData{}))
			hiddenSetting, err := common.Marshal(dto.UserSetting{HideFromRankings: true})
			require.NoError(t, err)
			require.NoError(t, db.Create(&[]User{
				{Id: 901, Username: "resolved", Password: "password", AffCode: "ranking-resolved-aff"},
				{Id: 902, Username: "hidden", Password: "password", AffCode: "ranking-hidden-aff", Setting: string(hiddenSetting)},
			}).Error)
			require.NoError(t, db.Create(&[]QuotaData{
				{ModelName: "usage-window", CreatedAt: 3600, TokenUsed: 100, Count: 3},
				{ModelName: "usage-window", CreatedAt: 8000, TokenUsed: 50, Count: 4},
				{ModelName: "", CreatedAt: 3600, TokenUsed: 10, Count: 2},
			}).Error)
			require.NoError(t, db.Create(&[]ScopedQuotaData{
				{UserID: 901, Username: "", ModelName: "visible", ModelScope: QuotaModelScopeRequested, CreatedAt: 3600, UseGroup: "team", TokenUsed: 100, Quota: 250000, Count: 1},
				{UserID: 902, Username: "hidden", ModelName: "private", ModelScope: QuotaModelScopeAdminOnly, CreatedAt: 3600, UseGroup: "secret", TokenUsed: 0, Quota: 750000, Count: 1},
			}).Error)

			totals, err := GetRankingQuotaTotals(0, 7200, []string{"visible"}, false, nil)
			require.NoError(t, err)
			var totalQuota int64
			for _, row := range totals {
				totalQuota += row.TotalQuota
			}
			assert.Equal(t, int64(1000000), totalQuota)
			buckets, err := GetRankingQuotaBuckets(0, 7200, 3600, 0, []string{"visible"}, false, nil)
			require.NoError(t, err)
			assert.Equal(t, int64(1000000), sumRankingTestQuota(buckets))
			users, err := GetRankingUserQuotaTotals(0, 7200, nil, true, nil)
			require.NoError(t, err)
			require.Len(t, users, 2)
			hiddenByUsername := make(map[string]bool, len(users))
			for _, user := range users {
				hiddenByUsername[user.Username] = user.HideFromRankings
			}
			assert.False(t, hiddenByUsername["resolved"])
			assert.True(t, hiddenByUsername["hidden"])

			modelUsage, err := GetModelUsageTotals(0, 7200)
			require.NoError(t, err)
			assert.Equal(t, []ModelUsageTotal{{ModelName: "usage-window", Requests: 3, Tokens: 100}}, modelUsage)

			t.Run("group scope", TestRankingAggregatesScopeGroups)
		})
	}
}

func TestRankingAggregatesScopeGroups(t *testing.T) {
	require.NoError(t, DB.Exec("DELETE FROM quota_data").Error)
	require.NoError(t, DB.Exec("DELETE FROM quota_data_scoped").Error)
	t.Cleanup(func() {
		DB.Exec("DELETE FROM quota_data")
		DB.Exec("DELETE FROM quota_data_scoped")
	})
	require.NoError(t, DB.Create(&[]QuotaData{
		{Username: "legacy", ModelName: "visible", UseGroup: "team-a", CreatedAt: 3600, TokenUsed: 10, Quota: 100, Count: 1},
		{Username: "legacy", ModelName: "visible", UseGroup: "team-b", CreatedAt: 3600, TokenUsed: 20, Quota: 200, Count: 1},
		{Username: "legacy", ModelName: "visible", UseGroup: "secret", CreatedAt: 3600, TokenUsed: 100, Quota: 1000, Count: 1},
		{Username: "legacy", ModelName: "visible", CreatedAt: 3600, TokenUsed: 1000, Quota: 10000, Count: 1},
	}).Error)
	require.NoError(t, DB.Create(&[]ScopedQuotaData{
		{Username: "scoped", ModelName: "visible", ModelScope: QuotaModelScopeRequested, UseGroup: "team-a", CreatedAt: 3600, TokenUsed: 1, Quota: 10, Count: 1},
		{Username: "scoped", ModelName: "visible", ModelScope: QuotaModelScopeRequested, UseGroup: "team-b", CreatedAt: 3600, TokenUsed: 2, Quota: 20, Count: 1},
		{Username: "scoped", ModelName: "visible", ModelScope: QuotaModelScopeRequested, UseGroup: "secret", CreatedAt: 3600, TokenUsed: 100, Quota: 1000, Count: 1},
		{Username: "scoped", ModelName: "visible", ModelScope: QuotaModelScopeRequested, CreatedAt: 3600, TokenUsed: 1000, Quota: 10000, Count: 1},
		{Username: "scoped", ModelName: "private", ModelScope: QuotaModelScopeAdminOnly, UseGroup: "team-a", CreatedAt: 3600, TokenUsed: 3, Quota: 30, Count: 1},
	}).Error)

	for _, test := range []struct {
		name   string
		groups []string
		tokens int64
	}{
		{name: "unscoped", groups: nil, tokens: 2236},
		{name: "multiple groups", groups: []string{"team-a", "team-b"}, tokens: 36},
		{name: "single group", groups: []string{"team-b"}, tokens: 22},
		{name: "no groups", groups: []string{}},
		{name: "unassigned group", groups: []string{"missing"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			totals, err := GetRankingQuotaTotals(3600, 3600, []string{"visible"}, false, test.groups)
			require.NoError(t, err)
			var tokens, quota int64
			for _, row := range totals {
				tokens += row.TotalTokens
				quota += row.TotalQuota
			}
			assert.Equal(t, test.tokens, tokens)
			assert.Equal(t, test.tokens*10, quota)
			buckets, err := GetRankingQuotaBuckets(3600, 3600, 3600, 0, []string{"visible"}, false, test.groups)
			require.NoError(t, err)
			assert.Equal(t, test.tokens*10, sumRankingTestQuota(buckets))
			users, err := GetRankingUserQuotaTotals(3600, 3600, []string{"visible"}, false, test.groups)
			require.NoError(t, err)
			var userTokens, userQuota int64
			for _, row := range users {
				userTokens += row.TotalTokens
				userQuota += row.TotalQuota
				if test.groups != nil {
					assert.Contains(t, test.groups, row.UseGroup)
				}
			}
			assert.Equal(t, test.tokens, userTokens)
			assert.Equal(t, test.tokens*10, userQuota)
		})
	}
}

func sumRankingTestQuota(rows []RankingQuotaBucket) int64 {
	var total int64
	for _, row := range rows {
		total += row.Quota
	}
	return total
}
