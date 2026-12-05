package model

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type channelAggregateBeforeRateLimits struct {
	Id             int    `json:"id"`
	Name           string `json:"name" gorm:"type:varchar(191);not null;uniqueIndex"`
	BaseURL        string `json:"base_url" gorm:"column:base_url;type:text"`
	Remark         string `json:"remark" gorm:"type:varchar(255)"`
	BalanceMode    string `json:"balance_mode" gorm:"type:varchar(16)"`
	Proxy          string `json:"proxy" gorm:"type:text"`
	ClientPolicy   string `json:"client_policy" gorm:"type:text"`
	HeaderOverride string `json:"header_override" gorm:"type:text"`
	CreatedAt      int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt      int64  `json:"updated_at" gorm:"bigint"`
}

func (channelAggregateBeforeRateLimits) TableName() string {
	return "channel_aggregate_before_rate_limits"
}

func TestPaginatedTopLevelChannelsKeepsAggregateChildrenOnOnePage(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	firstAggregate := &ChannelAggregate{Name: "First aggregate"}
	secondAggregate := &ChannelAggregate{Name: "Second aggregate"}
	require.NoError(t, SaveChannelAggregate(firstAggregate))
	require.NoError(t, SaveChannelAggregate(secondAggregate))
	require.NoError(t, db.Create(&[]Channel{
		{Id: 1, Name: "first-high", Key: "secret-1", Status: common.ChannelStatusEnabled, Priority: common.GetPointer(int64(100)), AggregateId: &firstAggregate.Id},
		{Id: 2, Name: "first-low", Key: "secret-2", Status: common.ChannelStatusManuallyDisabled, Priority: common.GetPointer(int64(10)), AggregateId: &firstAggregate.Id},
		{Id: 3, Name: "second-high", Key: "secret-3", Status: common.ChannelStatusEnabled, Priority: common.GetPointer(int64(90)), AggregateId: &secondAggregate.Id},
		{Id: 4, Name: "second-low", Key: "secret-4", Status: common.ChannelStatusEnabled, Priority: common.GetPointer(int64(80)), AggregateId: &secondAggregate.Id},
		{Id: 5, Name: "standalone", Key: "secret-5", Status: common.ChannelStatusEnabled, Priority: common.GetPointer(int64(95))},
	}).Error)
	sortOptions := NewChannelSortOptions("priority", "desc", false)

	firstPage, total, err := GetPaginatedTopLevelChannels(db.Model(&Channel{}), 0, 2, sortOptions)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, firstPage, 3)
	assert.Equal(t, []int{1, 2, 5}, []int{firstPage[0].Id, firstPage[1].Id, firstPage[2].Id})
	assert.Equal(t, "First aggregate", firstPage[0].AggregateName)
	assert.Equal(t, "First aggregate", firstPage[1].AggregateName)
	assert.Empty(t, firstPage[0].Key)
	assert.Empty(t, firstPage[1].Key)
	assert.Empty(t, firstPage[2].Key)

	secondPage, total, err := GetPaginatedTopLevelChannels(db.Model(&Channel{}), 2, 2, sortOptions)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, secondPage, 2)
	assert.Equal(t, []int{3, 4}, []int{secondPage[0].Id, secondPage[1].Id})
	assert.Equal(t, "Second aggregate", secondPage[0].AggregateName)
	assert.Equal(t, "Second aggregate", secondPage[1].AggregateName)

	enabledOnly, total, err := GetPaginatedTopLevelChannels(
		db.Model(&Channel{}).Where("status = ?", common.ChannelStatusEnabled),
		0,
		3,
		sortOptions,
	)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	assert.Equal(t, []int{1, 5, 3, 4}, []int{enabledOnly[0].Id, enabledOnly[1].Id, enabledOnly[2].Id, enabledOnly[3].Id})
	for _, channel := range enabledOnly {
		assert.Equal(t, common.ChannelStatusEnabled, channel.Status)
	}
}

func TestChannelAggregateRateLimitsComeFromTheAggregateRowOnly(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	aggregate := &ChannelAggregate{
		Name:             "shared rate limit",
		RPMLimit:         common.GetPointer(4),
		ConcurrencyLimit: common.GetPointer(3),
		UserRateLimits: ChannelUserRateLimits{
			{UserId: 41, RPMLimit: common.GetPointer(6), ConcurrencyLimit: common.GetPointer(5), Priority: 1},
			{UserId: 45, Priority: -2},
		},
	}
	require.NoError(t, SaveChannelAggregate(aggregate))
	require.NoError(t, db.Create(&[]Channel{
		{
			Id:               901,
			Name:             "rate-limited child",
			Key:              "key-901",
			AggregateId:      &aggregate.Id,
			RpmLimit:         common.GetPointer(10),
			ConcurrencyLimit: common.GetPointer(3),
			UserRateLimits: ChannelUserRateLimits{
				{UserId: 41, RPMLimit: common.GetPointer(4), ConcurrencyLimit: common.GetPointer(2), Priority: 2},
				{UserId: 43, RPMLimit: common.GetPointer(7)},
				{UserId: 44, Priority: -5},
			},
		},
		{
			Id:          902,
			Name:        "tighter child",
			Key:         "key-902",
			AggregateId: &aggregate.Id,
			RpmLimit:    common.GetPointer(5),
			UserRateLimits: ChannelUserRateLimits{
				{UserId: 41, RPMLimit: common.GetPointer(2), ConcurrencyLimit: common.GetPointer(4), Priority: 5},
				{UserId: 44, Priority: -7},
			},
		},
		{
			Id:               903,
			Name:             "concurrency child",
			Key:              "key-903",
			AggregateId:      &aggregate.Id,
			ConcurrencyLimit: common.GetPointer(2),
			UserRateLimits: ChannelUserRateLimits{
				{UserId: 41, ConcurrencyLimit: common.GetPointer(1), Priority: 3},
			},
		},
		{Id: 904, Name: "standalone", Key: "key-904"},
	}).Error)

	first, err := GetChannelById(901, true)
	require.NoError(t, err)
	second, err := GetChannelById(902, true)
	require.NoError(t, err)
	third, err := GetChannelById(903, true)
	require.NoError(t, err)
	standalone, err := GetChannelById(904, true)
	require.NoError(t, err)

	// The aggregate layer is the aggregate row's own total; child limits never
	// tighten it and never leak into it.
	require.NotNil(t, first.AggregateRateLimits)
	require.NotNil(t, second.AggregateRateLimits)
	require.NotNil(t, third.AggregateRateLimits)
	assert.Equal(t, 4, first.AggregateRateLimits.RPMLimit)
	assert.Equal(t, 3, first.AggregateRateLimits.ConcurrencyLimit)
	assert.Equal(t, *first.AggregateId, *second.AggregateId)
	assert.Equal(t, first.AggregateRateLimits, second.AggregateRateLimits)
	assert.Equal(t, first.AggregateRateLimits, third.AggregateRateLimits)

	aggregateUserLimit, ok := first.AggregateRateLimits.UserRateLimits.ForUser(41)
	require.True(t, ok)
	require.NotNil(t, aggregateUserLimit.RPMLimit)
	require.NotNil(t, aggregateUserLimit.ConcurrencyLimit)
	assert.Equal(t, 6, *aggregateUserLimit.RPMLimit)
	assert.Equal(t, 5, *aggregateUserLimit.ConcurrencyLimit)
	assert.Equal(t, 1, aggregateUserLimit.Priority)
	_, ok = first.AggregateRateLimits.UserRateLimits.ForUser(43)
	assert.False(t, ok, "child-only user overrides must not leak into the aggregate layer")
	negativePriorityLimit, ok := first.AggregateRateLimits.UserRateLimits.ForUser(45)
	require.True(t, ok)
	assert.Equal(t, -2, negativePriorityLimit.Priority)
	assert.Nil(t, standalone.AggregateRateLimits)

	// Child channels keep their own limits: the aggregate layer never replaces
	// or folds them.
	require.NotNil(t, first.RpmLimit)
	assert.Equal(t, 10, *first.RpmLimit)
	require.NotNil(t, first.ConcurrencyLimit)
	assert.Equal(t, 3, *first.ConcurrencyLimit)
	childUserLimit, ok := first.UserRateLimits.ForUser(41)
	require.True(t, ok)
	require.NotNil(t, childUserLimit.RPMLimit)
	assert.Equal(t, 4, *childUserLimit.RPMLimit)
	require.NotNil(t, second.RpmLimit)
	assert.Equal(t, 5, *second.RpmLimit)

	// Clearing the aggregate row clears the aggregate layer even when children
	// still carry their own limits.
	aggregate.RPMLimit = nil
	aggregate.ConcurrencyLimit = nil
	aggregate.UserRateLimits = nil
	require.NoError(t, SaveChannelAggregate(aggregate))
	channels := []*Channel{first, second, third}
	require.NoError(t, HydrateChannelAggregateSnapshots(channels))
	assert.Zero(t, first.AggregateRateLimits.RPMLimit)
	assert.Zero(t, first.AggregateRateLimits.ConcurrencyLimit)
	assert.Empty(t, first.AggregateRateLimits.UserRateLimits)
	require.NotNil(t, first.RpmLimit)
	assert.Equal(t, 10, *first.RpmLimit)
}

func TestChannelAggregateRateLimitsRequirePositiveInt32Values(t *testing.T) {
	maxValue := int(math.MaxInt32)
	valid := &ChannelAggregate{
		Name:             "maximum aggregate limits",
		RPMLimit:         &maxValue,
		ConcurrencyLimit: &maxValue,
	}
	require.NoError(t, normalizeChannelAggregate(valid))

	zero := 0
	negative := -1
	tooLarge := int(math.MaxInt32) + 1
	tests := []struct {
		name       string
		rpm        *int
		concurrent *int
	}{
		{name: "zero rpm", rpm: &zero},
		{name: "negative rpm", rpm: &negative},
		{name: "rpm above int32", rpm: &tooLarge},
		{name: "zero concurrency", concurrent: &zero},
		{name: "negative concurrency", concurrent: &negative},
		{name: "concurrency above int32", concurrent: &tooLarge},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			aggregate := &ChannelAggregate{
				Name:             "invalid aggregate limits",
				RPMLimit:         test.rpm,
				ConcurrencyLimit: test.concurrent,
			}
			require.Error(t, normalizeChannelAggregate(aggregate))
		})
	}
}

func TestChannelAggregateRateLimitHydrationAcrossDatabases(t *testing.T) {
	tests := []struct {
		name       string
		dsnEnv     string
		versionSQL string
		open       func(*testing.T, string) (*gorm.DB, error)
	}{
		{
			name:       "sqlite",
			versionSQL: "SELECT sqlite_version()",
			open: func(t *testing.T, _ string) (*gorm.DB, error) {
				return gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "channel-aggregate-rate-limits.db")), &gorm.Config{})
			},
		},
		{
			name:       "mysql",
			dsnEnv:     "TEST_MYSQL_DSN",
			versionSQL: "SELECT VERSION()",
			open: func(_ *testing.T, dsn string) (*gorm.DB, error) {
				return gorm.Open(mysql.Open(dsn), &gorm.Config{})
			},
		},
		{
			name:       "postgres",
			dsnEnv:     "TEST_POSTGRES_DSN",
			versionSQL: "SHOW server_version",
			open: func(_ *testing.T, dsn string) (*gorm.DB, error) {
				return gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dsn := ""
			if test.dsnEnv != "" {
				dsn = strings.TrimSpace(os.Getenv(test.dsnEnv))
				if dsn == "" {
					t.Skipf("%s is not configured", test.dsnEnv)
				}
			}
			db, err := test.open(t, dsn)
			require.NoError(t, err)
			var version string
			require.NoError(t, db.Raw(test.versionSQL).Scan(&version).Error)
			t.Logf("%s database version: %s", test.name, version)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })

			freshTable := fmt.Sprintf("agg_fresh_%s_%d", test.name, time.Now().UnixNano())
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(freshTable))
			})
			freshDB := db.Table(freshTable)
			require.NoError(t, freshDB.AutoMigrate(&ChannelAggregate{}))
			require.True(t, freshDB.Migrator().HasColumn(&ChannelAggregate{}, "RPMLimit"))
			require.True(t, freshDB.Migrator().HasColumn(&ChannelAggregate{}, "ConcurrencyLimit"))
			require.True(t, freshDB.Migrator().HasColumn(&ChannelAggregate{}, "UserRateLimits"))
			freshAggregate := &ChannelAggregate{
				Name:             fmt.Sprintf("fresh aggregate %d", time.Now().UnixNano()),
				RPMLimit:         common.GetPointer(30),
				ConcurrencyLimit: common.GetPointer(4),
				UserRateLimits: ChannelUserRateLimits{
					{UserId: 71, RPMLimit: common.GetPointer(9), Priority: 4},
					{UserId: 72, ConcurrencyLimit: common.GetPointer(2)},
				},
			}
			require.NoError(t, freshDB.Create(freshAggregate).Error)
			var loadedFreshAggregate ChannelAggregate
			require.NoError(t, freshDB.First(&loadedFreshAggregate, "id = ?", freshAggregate.Id).Error)
			assert.Equal(t, freshAggregate.RPMLimit, loadedFreshAggregate.RPMLimit)
			assert.Equal(t, freshAggregate.ConcurrencyLimit, loadedFreshAggregate.ConcurrencyLimit)
			require.True(t, freshAggregate.UserRateLimits.Equal(loadedFreshAggregate.UserRateLimits))
			loadedUserLimit, ok := loadedFreshAggregate.UserRateLimits.ForUser(71)
			require.True(t, ok)
			require.NotNil(t, loadedUserLimit.RPMLimit)
			assert.Equal(t, 9, *loadedUserLimit.RPMLimit)

			migrationTable := fmt.Sprintf("agg_lim_%s_%d", test.name, time.Now().UnixNano())
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(migrationTable))
			})
			migrationDB := db.Table(migrationTable)
			require.NoError(t, migrationDB.AutoMigrate(&channelAggregateBeforeRateLimits{}))
			legacyAggregate := channelAggregateBeforeRateLimits{
				Name:           fmt.Sprintf("legacy aggregate %d", time.Now().UnixNano()),
				BaseURL:        "https://legacy.example/v1",
				Remark:         "preserve aggregate remark",
				BalanceMode:    ChannelAggregateBalanceModeShared,
				Proxy:          "http://127.0.0.1:7890",
				ClientPolicy:   `{"mode":"deny","clients":["legacy-client"]}`,
				HeaderOverride: `{"X-Legacy-Header":"preserve"}`,
				CreatedAt:      1700000000,
				UpdatedAt:      1700000001,
			}
			require.NoError(t, migrationDB.Create(&legacyAggregate).Error)
			require.NoError(t, migrationDB.AutoMigrate(&ChannelAggregate{}))
			migrationRecorder := &migrationSQLRecorder{}
			require.NoError(t, migrationDB.Session(&gorm.Session{Logger: migrationRecorder}).AutoMigrate(&ChannelAggregate{}))
			assert.Empty(t, migrationRecorder.schemaMutations(), "repeated startup must not change the aggregate schema")
			require.True(t, migrationDB.Migrator().HasColumn(&ChannelAggregate{}, "RPMLimit"))
			require.True(t, migrationDB.Migrator().HasColumn(&ChannelAggregate{}, "ConcurrencyLimit"))
			require.True(t, migrationDB.Migrator().HasColumn(&ChannelAggregate{}, "UserRateLimits"))
			var migratedAggregate ChannelAggregate
			require.NoError(t, migrationDB.First(&migratedAggregate, "id = ?", legacyAggregate.Id).Error)
			assert.Equal(t, legacyAggregate.Name, migratedAggregate.Name)
			assert.Equal(t, legacyAggregate.BaseURL, migratedAggregate.BaseURL)
			assert.Equal(t, legacyAggregate.Remark, migratedAggregate.Remark)
			assert.Equal(t, legacyAggregate.BalanceMode, migratedAggregate.BalanceMode)
			assert.Equal(t, legacyAggregate.Proxy, migratedAggregate.Proxy)
			assert.Equal(t, legacyAggregate.ClientPolicy, migratedAggregate.ClientPolicy)
			assert.Equal(t, legacyAggregate.HeaderOverride, migratedAggregate.HeaderOverride)
			assert.Equal(t, legacyAggregate.CreatedAt, migratedAggregate.CreatedAt)
			assert.Equal(t, legacyAggregate.UpdatedAt, migratedAggregate.UpdatedAt)
			assert.Nil(t, migratedAggregate.RPMLimit)
			assert.Nil(t, migratedAggregate.ConcurrencyLimit)
			assert.Empty(t, migratedAggregate.UserRateLimits)
			assert.Error(t, migrationDB.Exec(
				"INSERT INTO "+migrationTable+" (name) VALUES (?)",
				legacyAggregate.Name,
			).Error)
			require.NoError(t, db.Migrator().DropTable(migrationTable))

			require.NoError(t, db.AutoMigrate(&ChannelAggregate{}, &Channel{}))
			previousDB := DB
			DB = db
			t.Cleanup(func() { DB = previousDB })

			name := fmt.Sprintf("aggregate-rate-limit-%d", time.Now().UnixNano())
			aggregate := &ChannelAggregate{
				Name:             name,
				RPMLimit:         common.GetPointer(8),
				ConcurrencyLimit: common.GetPointer(1),
				UserRateLimits: ChannelUserRateLimits{
					{UserId: 42, RPMLimit: common.GetPointer(4), Priority: 2},
				},
			}
			require.NoError(t, db.Create(aggregate).Error)
			aggregate.RPMLimit = nil
			aggregate.ConcurrencyLimit = nil
			aggregate.UserRateLimits = nil
			aggregate.Name = name + " legacy update"
			require.NoError(t, UpdateChannelAggregate(aggregate, false, false, false))
			var preservedAggregate ChannelAggregate
			require.NoError(t, db.First(&preservedAggregate, "id = ?", aggregate.Id).Error)
			require.NotNil(t, preservedAggregate.RPMLimit)
			require.NotNil(t, preservedAggregate.ConcurrencyLimit)
			assert.Equal(t, 8, *preservedAggregate.RPMLimit)
			assert.Equal(t, 1, *preservedAggregate.ConcurrencyLimit)
			preservedUserLimit, ok := preservedAggregate.UserRateLimits.ForUser(42)
			require.True(t, ok)
			require.NotNil(t, preservedUserLimit.RPMLimit)
			assert.Equal(t, 4, *preservedUserLimit.RPMLimit)
			aggregate.RPMLimit = common.GetPointer(12)
			require.NoError(t, UpdateChannelAggregate(aggregate, true, false, false))
			require.NoError(t, db.First(&preservedAggregate, "id = ?", aggregate.Id).Error)
			require.NotNil(t, preservedAggregate.RPMLimit)
			require.NotNil(t, preservedAggregate.ConcurrencyLimit)
			assert.Equal(t, 12, *preservedAggregate.RPMLimit)
			assert.Equal(t, 1, *preservedAggregate.ConcurrencyLimit)
			_, ok = preservedAggregate.UserRateLimits.ForUser(42)
			require.True(t, ok, "omitting user_rate_limits must preserve the column")
			firstID := int(time.Now().UnixNano()%1_000_000_000) + 1_000_000_000
			t.Cleanup(func() {
				require.NoError(t, db.Where("id IN ?", []int{firstID, firstID + 1}).Delete(&Channel{}).Error)
				require.NoError(t, db.Delete(&ChannelAggregate{}, aggregate.Id).Error)
			})
			children := []Channel{
				{
					Id:               firstID,
					Name:             "rate-limited child",
					Key:              "aggregate-rate-limit-key-1",
					AggregateId:      &aggregate.Id,
					RpmLimit:         common.GetPointer(10),
					ConcurrencyLimit: common.GetPointer(4),
					UserRateLimits:   ChannelUserRateLimits{{UserId: 42, RPMLimit: common.GetPointer(6)}},
				},
				{
					Id:               firstID + 1,
					Name:             "tighter child",
					Key:              "aggregate-rate-limit-key-2",
					AggregateId:      &aggregate.Id,
					RpmLimit:         common.GetPointer(5),
					ConcurrencyLimit: common.GetPointer(2),
					UserRateLimits:   ChannelUserRateLimits{{UserId: 42, RPMLimit: common.GetPointer(3)}},
				},
			}
			require.NoError(t, db.Create(&children).Error)

			loaded, err := GetChannelById(firstID, true)
			require.NoError(t, err)
			require.NotNil(t, loaded.AggregateRateLimits)
			// The aggregate layer is the aggregate row (12/1), not the strictest
			// child value (5/2), and the children keep their own caps.
			assert.Equal(t, 12, loaded.AggregateRateLimits.RPMLimit)
			assert.Equal(t, 1, loaded.AggregateRateLimits.ConcurrencyLimit)
			aggregateUserLimit, ok := loaded.AggregateRateLimits.UserRateLimits.ForUser(42)
			require.True(t, ok)
			require.NotNil(t, aggregateUserLimit.RPMLimit)
			assert.Equal(t, 4, *aggregateUserLimit.RPMLimit)
			require.NotNil(t, loaded.RpmLimit)
			assert.Equal(t, 10, *loaded.RpmLimit)
			childUserLimit, ok := loaded.UserRateLimits.ForUser(42)
			require.True(t, ok)
			require.NotNil(t, childUserLimit.RPMLimit)
			assert.Equal(t, 6, *childUserLimit.RPMLimit)

			// An explicit nil user_rate_limits update clears the aggregate column
			// on every engine while leaving the other limit columns alone.
			aggregate.UserRateLimits = nil
			require.NoError(t, UpdateChannelAggregate(aggregate, false, false, true))
			require.NoError(t, db.First(&preservedAggregate, "id = ?", aggregate.Id).Error)
			assert.Empty(t, preservedAggregate.UserRateLimits)
			require.NotNil(t, preservedAggregate.RPMLimit)
			assert.Equal(t, 12, *preservedAggregate.RPMLimit)
		})
	}
}

func setupChannelAggregateTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB := DB
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "channel-aggregates.db")), &gorm.Config{})
	require.NoError(t, err)
	DB = db
	require.NoError(t, db.AutoMigrate(&ChannelAggregate{}, &Channel{}, &Ability{}))
	t.Cleanup(func() {
		DB = previousDB
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func TestChannelAggregateBaseURLInheritanceAndFallback(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	aggregate := &ChannelAggregate{Name: "dual protocol", BaseURL: "https://shared.example.com/v1/"}
	require.NoError(t, SaveChannelAggregate(aggregate))
	assert.Equal(t, "https://shared.example.com/v1", aggregate.BaseURL)

	childURL := "https://child.example.com/v1"
	children := []Channel{
		{Id: 1, Name: "inherited", Key: "key-1", AggregateId: &aggregate.Id, InheritAggregateBaseURL: true, BaseURL: &childURL},
		{Id: 2, Name: "override", Key: "key-2", AggregateId: &aggregate.Id, InheritAggregateBaseURL: false, BaseURL: &childURL},
	}
	require.NoError(t, db.Create(&children).Error)

	inherited, err := GetChannelById(1, true)
	require.NoError(t, err)
	assert.Equal(t, "dual protocol", inherited.AggregateName)
	assert.Equal(t, "https://shared.example.com/v1", inherited.GetBaseURL())

	override, err := GetChannelById(2, true)
	require.NoError(t, err)
	assert.Equal(t, childURL, override.GetBaseURL())

	aggregate.BaseURL = ""
	require.NoError(t, SaveChannelAggregate(aggregate))
	inherited, err = GetChannelById(1, true)
	require.NoError(t, err)
	assert.Equal(t, childURL, inherited.GetBaseURL())
}

func TestChannelAggregateRejectsBaseURLWithQueryOrFragment(t *testing.T) {
	setupChannelAggregateTestDB(t)

	for _, baseURL := range []string{
		"https://shared.example.com/v1?api-version=1",
		"https://shared.example.com/v1?",
		"https://shared.example.com/v1#fragment",
	} {
		t.Run(baseURL, func(t *testing.T) {
			err := SaveChannelAggregate(&ChannelAggregate{Name: "invalid address", BaseURL: baseURL})
			require.ErrorContains(t, err, "valid HTTP or HTTPS URL")
		})
	}
}

func TestBatchInsertChannelsRejectsMissingAggregate(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	missingAggregateId := 999

	err := BatchInsertChannels([]Channel{
		{
			Id:                      30,
			Name:                    "dangling child",
			Key:                     "key",
			AggregateId:             &missingAggregateId,
			InheritAggregateBaseURL: true,
		},
	})

	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	var count int64
	require.NoError(t, db.Model(&Channel{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestChannelInsertRejectsMissingAggregate(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	missingAggregateId := 999
	channel := &Channel{
		Id:                      31,
		Name:                    "dangling clone",
		Key:                     "key",
		AggregateId:             &missingAggregateId,
		InheritAggregateBaseURL: true,
	}

	err := channel.Insert()

	require.ErrorContains(t, err, "Channel aggregate 999 does not exist")
	var count int64
	require.NoError(t, db.Model(&Channel{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestDeleteChannelAggregateDetachesChildrenAndPreservesEffectiveAddress(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	aggregate := &ChannelAggregate{Name: "shared provider", BaseURL: "https://shared.example.com"}
	require.NoError(t, SaveChannelAggregate(aggregate))

	inheritedOriginal := "https://old-child.example.com"
	overrideURL := "https://override.example.com"
	require.NoError(t, db.Create(&[]Channel{
		{Id: 10, Name: "inherited", Key: "key-1", AggregateId: &aggregate.Id, InheritAggregateBaseURL: true, BaseURL: &inheritedOriginal},
		{Id: 11, Name: "override", Key: "key-2", AggregateId: &aggregate.Id, InheritAggregateBaseURL: false, BaseURL: &overrideURL},
	}).Error)

	require.NoError(t, DeleteChannelAggregate(aggregate.Id))

	var detached []Channel
	require.NoError(t, db.Order("id asc").Find(&detached).Error)
	require.Len(t, detached, 2)
	assert.Nil(t, detached[0].AggregateId)
	assert.False(t, detached[0].InheritAggregateBaseURL)
	require.NotNil(t, detached[0].BaseURL)
	assert.Equal(t, aggregate.BaseURL, *detached[0].BaseURL)
	assert.Nil(t, detached[1].AggregateId)
	assert.False(t, detached[1].InheritAggregateBaseURL)
	require.NotNil(t, detached[1].BaseURL)
	assert.Equal(t, overrideURL, *detached[1].BaseURL)

	var aggregateCount int64
	require.NoError(t, db.Model(&ChannelAggregate{}).Count(&aggregateCount).Error)
	assert.Zero(t, aggregateCount)
}

func TestDeleteEmptyAddressAggregateKeepsChildAddress(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	aggregate := &ChannelAggregate{Name: "metadata only"}
	require.NoError(t, SaveChannelAggregate(aggregate))
	childURL := "https://child.example.com"
	require.NoError(t, db.Create(&Channel{
		Id: 20, Name: "child", Key: "key", AggregateId: &aggregate.Id,
		InheritAggregateBaseURL: true, BaseURL: &childURL,
	}).Error)

	require.NoError(t, DeleteChannelAggregate(aggregate.Id))
	child, err := GetChannelById(20, true)
	require.NoError(t, err)
	require.NotNil(t, child.BaseURL)
	assert.Equal(t, childURL, *child.BaseURL)
}

func TestStaleChannelUpdateCannotRestoreDeletedAggregateLink(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	aggregate := &ChannelAggregate{Name: "soon deleted", BaseURL: "https://shared.example.com"}
	require.NoError(t, SaveChannelAggregate(aggregate))
	childURL := "https://child.example.com"
	stale := &Channel{
		Id:                      40,
		Name:                    "stale child",
		Key:                     "key",
		AggregateId:             &aggregate.Id,
		InheritAggregateBaseURL: true,
		BaseURL:                 &childURL,
	}
	require.NoError(t, db.Create(stale).Error)
	require.NoError(t, DeleteChannelAggregate(aggregate.Id))

	stale.Name = "updated after detach"
	require.NoError(t, stale.Update())

	var persisted Channel
	require.NoError(t, db.First(&persisted, stale.Id).Error)
	assert.Nil(t, persisted.AggregateId)
	assert.False(t, persisted.InheritAggregateBaseURL)
}

func TestChannelUpdateWithAggregateLinkRollsBackFieldsWhenAbilitiesFail(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	originalAggregate := &ChannelAggregate{Name: "original"}
	updatedAggregate := &ChannelAggregate{Name: "updated"}
	require.NoError(t, SaveChannelAggregate(originalAggregate))
	require.NoError(t, SaveChannelAggregate(updatedAggregate))

	channel := &Channel{
		Id:          41,
		Name:        "before",
		Key:         "key",
		Models:      "model-before",
		Group:       "default",
		Status:      common.ChannelStatusEnabled,
		AggregateId: &originalAggregate.Id,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(db))

	callbackName := "test:fail_channel_ability_create"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "abilities" {
			tx.AddError(errors.New("forced ability failure"))
		}
	}))
	t.Cleanup(func() {
		_ = db.Callback().Create().Remove(callbackName)
	})

	channel.Name = "after"
	channel.Models = "model-after"
	channel.AggregateId = &updatedAggregate.Id
	err := channel.UpdateWithAggregateLink()
	require.ErrorContains(t, err, "forced ability failure")

	var persisted Channel
	require.NoError(t, db.First(&persisted, channel.Id).Error)
	assert.Equal(t, "before", persisted.Name)
	assert.Equal(t, "model-before", persisted.Models)
	require.NotNil(t, persisted.AggregateId)
	assert.Equal(t, originalAggregate.Id, *persisted.AggregateId)

	var abilities []Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	require.Len(t, abilities, 1)
	assert.Equal(t, "model-before", abilities[0].Model)
}

func TestMergeChannelsIntoAggregateSupportsExistingAndNewTargets(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	existing := &ChannelAggregate{Name: "existing aggregate"}
	require.NoError(t, SaveChannelAggregate(existing))
	require.NoError(t, db.Create(&[]Channel{
		{Id: 51, Name: "first", Key: "key-1"},
		{Id: 52, Name: "second", Key: "key-2"},
		{Id: 53, Name: "third", Key: "key-3"},
	}).Error)

	merged, updated, err := MergeChannelsIntoAggregate(
		[]int{52, 51, 51},
		&existing.Id,
		nil,
		false,
	)
	require.NoError(t, err)
	assert.Equal(t, 2, updated)
	assert.Equal(t, existing.Id, merged.Id)
	assert.Equal(t, int64(2), merged.ChildCount)

	created, updated, err := MergeChannelsIntoAggregate(
		[]int{53},
		nil,
		&ChannelAggregate{
			Name:    "new aggregate",
			BaseURL: "https://shared.example.com/v1/",
		},
		true,
	)
	require.NoError(t, err)
	assert.Equal(t, 1, updated)
	assert.Positive(t, created.Id)
	assert.Equal(t, "https://shared.example.com/v1", created.BaseURL)
	assert.Equal(t, int64(1), created.ChildCount)

	var stored []Channel
	require.NoError(t, db.Where("id IN ?", []int{51, 52, 53}).Order("id asc").Find(&stored).Error)
	require.Len(t, stored, 3)
	for _, child := range stored[:2] {
		require.NotNil(t, child.AggregateId)
		assert.Equal(t, existing.Id, *child.AggregateId)
		assert.False(t, child.InheritAggregateBaseURL)
	}
	require.NotNil(t, stored[2].AggregateId)
	assert.Equal(t, created.Id, *stored[2].AggregateId)
	assert.True(t, stored[2].InheritAggregateBaseURL)
}

func TestMergeChannelsIntoAggregateMaterializesSourceInheritanceWhenDestinationDoesNotInherit(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	source := &ChannelAggregate{
		Name:           "source aggregate",
		BaseURL:        "https://source.example/v1",
		Proxy:          "http://source-proxy.example:8080",
		ClientPolicy:   `{"mode":"allow","clients":["agy_cli"]}`,
		HeaderOverride: `{"X-Shared":"source","X-Override":"source"}`,
	}
	destination := &ChannelAggregate{Name: "destination aggregate"}
	require.NoError(t, SaveChannelAggregate(source))
	require.NoError(t, SaveChannelAggregate(destination))
	childURL := "https://child.example/v1"
	childSetting := `{"proxy":"http://child-proxy.example:8080","http_protocol":"http1"}`
	childSettings := `{"client_policy":{"mode":"deny","clients":["child-only"]},"allow_speed":true}`
	childHeaders := `{"X-Override":"child","X-Child":"only"}`
	require.NoError(t, db.Create(&Channel{
		Id:                             91,
		Name:                           "moving child",
		Key:                            "key-91",
		BaseURL:                        &childURL,
		Setting:                        &childSetting,
		OtherSettings:                  childSettings,
		HeaderOverride:                 &childHeaders,
		AggregateId:                    &source.Id,
		InheritAggregateBaseURL:        true,
		InheritAggregateProxy:          true,
		InheritAggregateClientPolicy:   true,
		InheritAggregateHeaderOverride: true,
	}).Error)

	merged, updated, err := MergeChannelsIntoAggregate(
		[]int{91},
		&destination.Id,
		nil,
		false,
		ChannelAggregateInheritOptions{},
	)
	require.NoError(t, err)
	assert.Equal(t, 1, updated)
	assert.Equal(t, destination.Id, merged.Id)

	var stored Channel
	require.NoError(t, db.First(&stored, 91).Error)
	require.NotNil(t, stored.AggregateId)
	assert.Equal(t, destination.Id, *stored.AggregateId)
	assert.False(t, stored.InheritAggregateBaseURL)
	assert.False(t, stored.InheritAggregateProxy)
	assert.False(t, stored.InheritAggregateClientPolicy)
	assert.False(t, stored.InheritAggregateHeaderOverride)
	require.NotNil(t, stored.BaseURL)
	assert.Equal(t, source.BaseURL, *stored.BaseURL)
	assert.Equal(t, source.Proxy, stored.GetSetting().Proxy)
	assert.Equal(t, "http1", stored.GetSetting().HTTPProtocol)
	policyBytes, err := common.Marshal(stored.GetOtherSettings().ClientPolicy)
	require.NoError(t, err)
	assert.JSONEq(t, source.ClientPolicy, string(policyBytes))
	assert.True(t, stored.GetOtherSettings().AllowSpeed)
	var headers map[string]string
	require.NoError(t, common.Unmarshal([]byte(*stored.HeaderOverride), &headers))
	assert.Equal(t, map[string]string{"X-Shared": "source", "X-Override": "child", "X-Child": "only"}, headers)
}

func TestMergeChannelsIntoNewAggregateRollsBackWhenATargetIsMissing(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	require.NoError(t, db.Create(&Channel{Id: 61, Name: "existing", Key: "key"}).Error)

	merged, updated, err := MergeChannelsIntoAggregate(
		[]int{61, 999},
		nil,
		&ChannelAggregate{Name: "must roll back"},
		false,
	)
	require.ErrorContains(t, err, "One or more target channels no longer exist")
	assert.Nil(t, merged)
	assert.Zero(t, updated)

	var aggregateCount int64
	require.NoError(t, db.Model(&ChannelAggregate{}).Count(&aggregateCount).Error)
	assert.Zero(t, aggregateCount)
	var stored Channel
	require.NoError(t, db.First(&stored, "id = ?", 61).Error)
	assert.Nil(t, stored.AggregateId)
}

func TestDetachChannelsFromAggregatesIsAtomicAndKeepsStandaloneChannels(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	aggregate := &ChannelAggregate{
		Name:           "detachable aggregate",
		BaseURL:        "https://shared.example.com/v1",
		Proxy:          "http://shared-proxy.example:8080",
		ClientPolicy:   `{"mode":"allow","clients":["agy_cli"]}`,
		HeaderOverride: `{"X-Shared":"parent","X-Override":"parent"}`,
	}
	relatedAggregate := &ChannelAggregate{Name: "unselected aggregate"}
	require.NoError(t, SaveChannelAggregate(aggregate))
	require.NoError(t, SaveChannelAggregate(relatedAggregate))
	childURL := "https://child.example.com/v1"
	childSetting := `{"proxy":"http://child-proxy.example:8080","http_protocol":"http1"}`
	childSettings := `{"client_policy":{"mode":"deny","clients":["child-only"]},"allow_speed":true}`
	childHeaders := `{"X-Override":"child","X-Child":"only"}`
	require.NoError(t, db.Create(&[]Channel{
		{Id: 71, Name: "selected child", Key: "key-71", AggregateId: &aggregate.Id, InheritAggregateBaseURL: true, InheritAggregateProxy: true, InheritAggregateClientPolicy: true, InheritAggregateHeaderOverride: true, BaseURL: &childURL, Setting: &childSetting, OtherSettings: childSettings, HeaderOverride: &childHeaders},
		{Id: 72, Name: "selected standalone", Key: "key-72"},
		{Id: 73, Name: "unselected child", Key: "key-73", AggregateId: &relatedAggregate.Id, InheritAggregateBaseURL: true},
	}).Error)

	detached, err := DetachChannelsFromAggregates([]int{72, 71, 71})
	require.NoError(t, err)
	assert.Equal(t, 1, detached)

	var stored []Channel
	require.NoError(t, db.Order("id asc").Find(&stored).Error)
	require.Len(t, stored, 3)
	assert.Nil(t, stored[0].AggregateId)
	assert.False(t, stored[0].InheritAggregateBaseURL)
	assert.False(t, stored[0].InheritAggregateProxy)
	assert.False(t, stored[0].InheritAggregateClientPolicy)
	assert.False(t, stored[0].InheritAggregateHeaderOverride)
	require.NotNil(t, stored[0].BaseURL)
	assert.Equal(t, aggregate.BaseURL, *stored[0].BaseURL)
	assert.Equal(t, aggregate.Proxy, stored[0].GetSetting().Proxy)
	assert.Equal(t, "http1", stored[0].GetSetting().HTTPProtocol)
	policyBytes, err := common.Marshal(stored[0].GetOtherSettings().ClientPolicy)
	require.NoError(t, err)
	assert.JSONEq(t, aggregate.ClientPolicy, string(policyBytes))
	assert.True(t, stored[0].GetOtherSettings().AllowSpeed)
	var materializedHeaders map[string]string
	require.NoError(t, common.Unmarshal([]byte(*stored[0].HeaderOverride), &materializedHeaders))
	assert.Equal(t, map[string]string{"X-Shared": "parent", "X-Override": "child", "X-Child": "only"}, materializedHeaders)
	assert.Nil(t, stored[1].AggregateId)
	require.NotNil(t, stored[2].AggregateId)
	assert.Equal(t, relatedAggregate.Id, *stored[2].AggregateId)

	failedCount, err := DetachChannelsFromAggregates([]int{73, 999})
	require.ErrorContains(t, err, "One or more target channels no longer exist")
	assert.Zero(t, failedCount)
	require.NoError(t, db.First(&stored[2], 73).Error)
	require.NotNil(t, stored[2].AggregateId)
	assert.Equal(t, relatedAggregate.Id, *stored[2].AggregateId)
}

func TestChannelAggregateExtendedInheritedConfigAndSearch(t *testing.T) {
	db := setupChannelAggregateTestDB(t)
	agg := &ChannelAggregate{
		Name:           "shared-upstream",
		BaseURL:        "https://shared.example.com/v1/",
		Remark:         "edge-proxy-pool",
		BalanceMode:    ChannelAggregateBalanceModeShared,
		Proxy:          "http://127.0.0.1:8080",
		ClientPolicy:   `{"mode":"allow","clients":["claude_code"]}`,
		HeaderOverride: `{"X-Shared":"agg","X-Override":"from-agg"}`,
	}
	require.NoError(t, SaveChannelAggregate(agg))
	assert.Equal(t, "https://shared.example.com/v1", agg.BaseURL)
	assert.Equal(t, ChannelAggregateBalanceModeShared, agg.BalanceMode)

	childOwnURL := "https://child-only.example.com/v1"
	childHeader := `{"X-Override":"from-child","X-Child":"only"}`
	child := &Channel{
		Id:                             81,
		Name:                           "child-alpha",
		Key:                            "key-81",
		Status:                         common.ChannelStatusEnabled,
		BaseURL:                        &childOwnURL,
		HeaderOverride:                 &childHeader,
		AggregateId:                    &agg.Id,
		InheritAggregateBaseURL:        true,
		InheritAggregateProxy:          true,
		InheritAggregateClientPolicy:   true,
		InheritAggregateHeaderOverride: true,
	}
	require.NoError(t, db.Create(child).Error)
	require.NoError(t, HydrateChannelAggregateSnapshots([]*Channel{child}))

	assert.Equal(t, "https://shared.example.com/v1", child.GetBaseURL())
	assert.Equal(t, "http://127.0.0.1:8080", child.GetSetting().Proxy)
	assert.Equal(t, []string{"claude_code"}, child.GetEffectiveClientPolicy().Clients)
	headers := child.GetHeaderOverride()
	assert.Equal(t, map[string]any{
		"X-Shared":   "agg",
		"X-Override": "from-child",
		"X-Child":    "only",
	}, headers)

	matchedByName, err := SearchChannels("shared-upstream", "", "", false)
	require.NoError(t, err)
	require.Len(t, matchedByName, 1)
	assert.Equal(t, child.Id, matchedByName[0].Id)

	matchedByRemark, err := SearchChannels("edge-proxy-pool", "", "", false)
	require.NoError(t, err)
	require.Len(t, matchedByRemark, 1)
	assert.Equal(t, child.Id, matchedByRemark[0].Id)

	// Deleting the aggregate materializes inherited settings back to the child.
	require.NoError(t, DeleteChannelAggregate(agg.Id))
	var updated Channel
	require.NoError(t, db.First(&updated, child.Id).Error)
	assert.Nil(t, updated.AggregateId)
	assert.False(t, updated.InheritAggregateBaseURL)
	assert.False(t, updated.InheritAggregateProxy)
	assert.False(t, updated.InheritAggregateClientPolicy)
	assert.False(t, updated.InheritAggregateHeaderOverride)
	assert.Equal(t, "https://shared.example.com/v1", updated.GetBaseURL())
	assert.Equal(t, "http://127.0.0.1:8080", updated.GetSetting().Proxy)
	assert.Equal(t, []string{"claude_code"}, updated.GetEffectiveClientPolicy().Clients)
	updatedHeaders := updated.GetHeaderOverride()
	assert.Equal(t, map[string]any{
		"X-Shared":   "agg",
		"X-Override": "from-child",
		"X-Child":    "only",
	}, updatedHeaders)
}
