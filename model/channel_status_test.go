package model

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	hostdto "github.com/QuantumNous/new-api/dto"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestConcurrentChannelStateUpdatesPreserveBothValuesOnSQLDialects(t *testing.T) {
	tests := []struct {
		name       string
		env        string
		database   common.DatabaseType
		dialector  func(string) gorm.Dialector
		versionSQL string
	}{
		{
			name:       "sqlite",
			database:   common.DatabaseTypeSQLite,
			dialector:  func(_ string) gorm.Dialector { return sqlite.Open(filepath.Join(t.TempDir(), "channel-status.db")) },
			versionSQL: "SELECT sqlite_version()",
		},
		{name: "mysql", env: "TEST_MYSQL_DSN", database: common.DatabaseTypeMySQL, dialector: mysql.Open, versionSQL: "SELECT VERSION()"},
		{name: "postgres", env: "TEST_POSTGRES_DSN", database: common.DatabaseTypePostgreSQL, dialector: postgres.Open, versionSQL: "SELECT version()"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dsn := ""
			if test.env != "" {
				dsn = os.Getenv(test.env)
				if dsn == "" {
					t.Skipf("set %s to run the real %s database test", test.env, test.name)
				}
			}
			previousDB, previousLogDB := DB, LOG_DB
			previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			prefix := fmt.Sprintf("channel_status_%d_", time.Now().UnixNano())
			db, err := gorm.Open(test.dialector(dsn), &gorm.Config{
				NamingStrategy: schema.NamingStrategy{TablePrefix: prefix},
			})
			require.NoError(t, err)
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(test.database, test.database)
			t.Cleanup(func() {
				_ = db.Migrator().DropTable(&SystemTask{}, &Ability{}, &Channel{})
				DB, LOG_DB = previousDB, previousLogDB
				common.SetDatabaseTypes(previousMainType, previousLogType)
				sqlDB, sqlErr := db.DB()
				if sqlErr == nil {
					_ = sqlDB.Close()
				}
			})
			require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &SystemTask{}))

			var version string
			require.NoError(t, db.Raw(test.versionSQL).Scan(&version).Error)
			t.Logf("database version: %s", version)
			channel := Channel{
				Key: "first-key\nsecond-key", Status: common.ChannelStatusEnabled, Group: "default",
				ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeySize: 2},
			}
			require.NoError(t, db.Create(&channel).Error)

			start := make(chan struct{})
			results := make(chan error, 2)
			var workers sync.WaitGroup
			for _, key := range []string{"first-key", "second-key"} {
				key := key
				workers.Add(1)
				go func() {
					defer workers.Done()
					<-start
					_, err := UpdateChannelOtherInfo(channel.Id, func(_ *gorm.DB, stored *Channel) (map[string]any, error) {
						handlerMultiKeyUpdate(stored, key, common.ChannelStatusAutoDisabled, "upstream failure")
						return map[string]any{"status": stored.Status, "channel_info": stored.ChannelInfo}, nil
					})
					results <- err
				}()
			}
			close(start)
			workers.Wait()
			close(results)
			for err := range results {
				require.NoError(t, err)
			}

			var stored Channel
			require.NoError(t, db.First(&stored, channel.Id).Error)
			assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
			assert.Equal(t, common.ChannelStatusAutoDisabled, stored.ChannelInfo.MultiKeyStatusList[0])
			assert.Equal(t, common.ChannelStatusAutoDisabled, stored.ChannelInfo.MultiKeyStatusList[1])

			balanceChannel := Channel{Key: "balance-key", Status: common.ChannelStatusEnabled}
			require.NoError(t, db.Create(&balanceChannel).Error)
			start = make(chan struct{})
			results = make(chan error, 2)
			workers = sync.WaitGroup{}
			workers.Add(2)
			go func() {
				defer workers.Done()
				<-start
				_, err := UpdateChannelOtherInfo(balanceChannel.Id, func(_ *gorm.DB, stored *Channel) (map[string]any, error) {
					info := stored.GetOtherInfo()
					info["status_reason"] = "manual operation"
					stored.SetOtherInfo(info)
					stored.Status = common.ChannelStatusManuallyDisabled
					return map[string]any{"status": stored.Status}, nil
				})
				results <- err
			}()
			go func() {
				defer workers.Done()
				<-start
				amount := 3.5
				_, err := UpdateChannelBalanceDetail(balanceChannel.Id, func(*ChannelBalanceDetail) (*ChannelBalanceDetail, *float64) {
					return &ChannelBalanceDetail{BalanceResult: jsplugin.BalanceResult{Amount: &amount, Currency: "USD"}}, &amount
				})
				results <- err
			}()
			close(start)
			workers.Wait()
			close(results)
			for err := range results {
				require.NoError(t, err)
			}

			stored = Channel{}
			require.NoError(t, db.First(&stored, balanceChannel.Id).Error)
			assert.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)
			assert.Equal(t, "manual operation", stored.GetOtherInfo()["status_reason"])
			assert.Equal(t, 3.5, stored.Balance)
			assert.NotZero(t, stored.BalanceUpdatedTime)
			require.NotNil(t, stored.GetBalanceDetail())
			require.NotNil(t, stored.GetBalanceDetail().Amount)
			assert.Equal(t, 3.5, *stored.GetBalanceDetail().Amount)
			for range 2 {
				_, err := UpdateChannelBalanceDetail(balanceChannel.Id, func(detail *ChannelBalanceDetail) (*ChannelBalanceDetail, *float64) {
					detail.Error = "upstream failed"
					return detail, nil
				})
				require.NoError(t, err)
			}

			quotaChannel := Channel{Key: "quota-key", Status: common.ChannelStatusEnabled, Group: "default", Models: "m1"}
			require.NoError(t, db.Create(&quotaChannel).Error)
			until := time.Now().Add(time.Hour).Unix()
			for _, state := range []hostdto.ChannelQuotaCooldownState{
				{Scope: hostdto.ChannelQuotaCooldownScopeChannel, Until: until, Reason: "Upstream quota exhausted"},
				{Scope: hostdto.ChannelQuotaCooldownScopeModel, Group: "default", Model: "m1", Until: until, Reason: "Upstream quota exhausted"},
			} {
				changed, err := AddChannelQuotaCooldown(quotaChannel.Id, state)
				require.NoError(t, err)
				assert.True(t, changed)
			}
			shorterCooldown, err := AddChannelQuotaCooldown(quotaChannel.Id, hostdto.ChannelQuotaCooldownState{
				Scope: hostdto.ChannelQuotaCooldownScopeModel, Group: "default", Model: "m1",
				Until: time.Now().Add(30 * time.Minute).Unix(), Reason: "shorter retry window",
			})
			require.NoError(t, err)
			assert.False(t, shorterCooldown, "an identical cooldown must not be rewritten or shortened")
			var quotaStored Channel
			require.NoError(t, db.First(&quotaStored, quotaChannel.Id).Error)
			assert.True(t, quotaStored.IsQuotaCoolingAt(time.Now()))
			assert.True(t, quotaStored.IsQuotaCoolingForModel("default", "m1", time.Now()))
			require.Len(t, quotaStored.QuotaCooldowns(), 2)
			pruned, err := PruneExpiredChannelQuotaCooldowns(quotaChannel.Id, time.Unix(until+1, 0))
			require.NoError(t, err)
			assert.True(t, pruned)
			quotaStored = Channel{}
			require.NoError(t, db.First(&quotaStored, quotaChannel.Id).Error)
			assert.Empty(t, quotaStored.QuotaCooldowns(), "expiry pruning removes only the cooldown records")
			assert.Equal(t, common.ChannelStatusEnabled, quotaStored.Status, "expiry pruning leaves channel status enabled")
			for _, state := range []hostdto.ChannelQuotaCooldownState{
				{Scope: hostdto.ChannelQuotaCooldownScopeChannel, Until: time.Now().Add(time.Hour).Unix(), Reason: "Upstream quota exhausted"},
				{Scope: hostdto.ChannelQuotaCooldownScopeModel, Group: "default", Model: "m1", Until: time.Now().Add(time.Hour).Unix(), Reason: "Upstream quota exhausted"},
			} {
				_, err := AddChannelQuotaCooldown(quotaChannel.Id, state)
				require.NoError(t, err)
			}
			cleared, err := ClearChannelQuotaCooldowns(quotaChannel.Id)
			require.NoError(t, err)
			assert.True(t, cleared)
			quotaStored = Channel{}
			require.NoError(t, db.First(&quotaStored, quotaChannel.Id).Error)
			assert.Empty(t, quotaStored.QuotaCooldowns())

			deleting := Channel{Key: "credential-line", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled}
			require.NoError(t, db.Create(&deleting).Error)
			deleted, count, err := BatchDeleteChannelsWithSnapshots([]int{deleting.Id})
			require.NoError(t, err)
			assert.EqualValues(t, 1, count)
			require.Len(t, deleted, 1)
			assert.Equal(t, deleting.Id, deleted[0].Id)
			assert.Equal(t, deleting.Key, deleted[0].Key)
			assert.Equal(t, deleting.Type, deleted[0].Type)
			var removed Channel
			assert.ErrorIs(t, db.First(&removed, deleting.Id).Error, gorm.ErrRecordNotFound)
		})
	}
}

// channelsRevision is the id of the newest channels sync task, 0 without one.
func channelsRevision(t *testing.T) int64 {
	t.Helper()
	revisions, err := GetLatestSyncRevisions()
	require.NoError(t, err)
	return revisions[SyncTopicChannels]
}

func setupChannelStatusTest(t *testing.T) {
	t.Helper()
	truncateTables(t)
	for index, name := range []string{"g1", "g2"} {
		require.NoError(t, DB.FirstOrCreate(&Group{}, Group{
			Name: name, Description: name, Ratio: 1, SortOrder: index + 10,
		}).Error)
	}
	require.NoError(t, DB.Exec("DELETE FROM abilities").Error)
	require.NoError(t, DB.Exec("DELETE FROM channels").Error)

	memoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() {
		common.MemoryCacheEnabled = memoryCacheEnabled
	})
}

func TestUpdateChannelStatusPersistsMultiKeyState(t *testing.T) {
	setupChannelStatusTest(t)

	channel := Channel{
		Name:   "multi-key-status",
		Key:    "key-a\nkey-b",
		Status: common.ChannelStatusEnabled,
		ChannelInfo: ChannelInfo{
			IsMultiKey:           true,
			MultiKeySize:         2,
			MultiKeyMode:         constant.MultiKeyModePolling,
			MultiKeyPollingIndex: 1,
		},
	}
	require.NoError(t, DB.Create(&channel).Error)

	changed := UpdateChannelStatus(channel.Id, "key-a", common.ChannelStatusAutoDisabled, "provider rejected key")
	require.True(t, changed)

	var stored Channel
	require.NoError(t, DB.First(&stored, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.ChannelInfo.MultiKeyStatusList[0])
	assert.Equal(t, "provider rejected key", stored.ChannelInfo.MultiKeyDisabledReason[0])
	assert.NotZero(t, stored.ChannelInfo.MultiKeyDisabledTime[0])
	assert.Equal(t, 1, stored.ChannelInfo.MultiKeyPollingIndex)

	// A request can hold this snapshot while a status update writes newer
	// multi-key state. Saving the request's polling cursor must preserve it.
	require.NoError(t, channel.SaveChannelInfo())
	require.NoError(t, DB.First(&stored, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.ChannelInfo.MultiKeyStatusList[0])
	assert.Equal(t, "provider rejected key", stored.ChannelInfo.MultiKeyDisabledReason[0])
}

func TestResetChannelDisableStateClearsCurrentReasonsAndTemporarilyOverridesSchedule(t *testing.T) {
	setupChannelStatusTest(t)
	now := time.Now()
	startsAt := now.Add(time.Hour).Unix()
	channel := Channel{
		Name: "reset-disable-state", Key: "key-a\nkey-b", Status: common.ChannelStatusManuallyDisabled,
		Group: "g1", Models: "m1", Schedule: ChannelSchedule{StartsAt: &startsAt},
		ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling,
			MultiKeyStatusList: map[int]int{0: common.ChannelStatusAutoDisabled}},
	}
	channel.SetOtherInfo(map[string]any{"status_reason": "manual operation"})
	require.NoError(t, DB.Create(&channel).Error)
	require.NoError(t, DB.Create(&Ability{Group: "g1", Model: "m1", ChannelId: channel.Id, Enabled: true}).Error)
	require.NoError(t, SetChannelModelDisabled(channel.Id, hostdto.DisabledModelEntry{
		Group: "g1", Model: "m1", Source: hostdto.DisabledModelSourceManual,
	}, true))
	require.NoError(t, func() error {
		_, err := AddChannelQuotaCooldown(channel.Id, hostdto.ChannelQuotaCooldownState{
			Scope: hostdto.ChannelQuotaCooldownScopeModel, Group: "g1", Model: "m1", Until: now.Add(time.Hour).Unix(),
		})
		return err
	}())

	changed, err := ResetChannelDisableState(channel.Id, now)
	require.NoError(t, err)
	assert.True(t, changed)
	stored, err := GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	assert.Nil(t, stored.ChannelInfo.MultiKeyStatusList)
	assert.Empty(t, stored.GetDisabledModels())
	assert.Empty(t, stored.QuotaCooldowns())
	assert.Equal(t, startsAt, *stored.Schedule.StartsAt, "manual enable preserves the configured schedule")
	assert.True(t, stored.IsSchedulableAt(now), "manual enable clears the current scheduled disable")
	assert.False(t, stored.Schedule.IsAvailableAt(now), "the configured start time remains in effect after its transition")
	var enabledAbility Ability
	require.NoError(t, DB.Where("channel_id = ? AND model = ?", channel.Id, "m1").First(&enabledAbility).Error)
	assert.True(t, enabledAbility.Enabled)
}

func TestGetNextEnabledKeyForModelSkipsCredentialQuotaCooldowns(t *testing.T) {
	setupChannelStatusTest(t)
	channel := Channel{
		Name: "credential-quota-cooldown", Key: "key-cooling\nkey-ready", Status: common.ChannelStatusEnabled,
		Group: "g1", Models: "m1", ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling},
	}
	require.NoError(t, DB.Create(&channel).Error)
	now := time.Now()
	_, err := AddChannelQuotaCooldown(channel.Id, hostdto.ChannelQuotaCooldownState{
		Scope: hostdto.ChannelQuotaCooldownScopeCredential, Group: "g1",
		CredentialFingerprint: ChannelCredentialFingerprint("key-cooling"), Until: now.Add(time.Hour).Unix(),
	})
	require.NoError(t, err)
	storedChannel, err := GetChannelById(channel.Id, true)
	require.NoError(t, err)
	channel = *storedChannel
	assert.Len(t, channel.QuotaCooldowns(), 1)
	assert.True(t, channel.IsCredentialQuotaCooling("g1", "m1", "key-cooling", now))

	key, index, apiErr := channel.GetNextEnabledKeyForModel("g1", "m1", now)
	require.Nil(t, apiErr)
	assert.Equal(t, "key-ready", key)
	assert.Equal(t, 1, index)

	_, err = AddChannelQuotaCooldown(channel.Id, hostdto.ChannelQuotaCooldownState{
		Scope: hostdto.ChannelQuotaCooldownScopeCredential, Group: "g1",
		CredentialFingerprint: ChannelCredentialFingerprint("key-ready"), Until: now.Add(time.Hour).Unix(),
	})
	require.NoError(t, err)
	storedChannel, err = GetChannelById(channel.Id, true)
	require.NoError(t, err)
	channel = *storedChannel
	_, _, apiErr = channel.GetNextEnabledKeyForModel("g1", "m1", now)
	require.Error(t, apiErr)
	assert.Equal(t, hosttypes.ErrorCodeRateLimitExceeded, apiErr.GetErrorCode())

	stored, err := GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.NotContains(t, stored.OtherInfo, "key-cooling")
	assert.NotContains(t, stored.OtherInfo, "key-ready")
}

func TestHasQuotaCredentialForModelTreatsMissingMultiKeyStatusAsEnabled(t *testing.T) {
	channel := Channel{
		Key:    "needs-login\nready",
		Status: common.ChannelStatusEnabled,
		ChannelInfo: ChannelInfo{
			IsMultiKey:         true,
			MultiKeySize:       2,
			MultiKeyStatusList: map[int]int{0: common.ChannelStatusAutoDisabled},
		},
	}

	assert.True(t, channel.HasQuotaCredentialForModel("default", "gpt-4o-mini", time.Now()))
}

func TestModelQuotaCooldownCoversAliasesOfTheSameUpstreamModel(t *testing.T) {
	setupChannelStatusTest(t)
	mapping := `{"public-alias-a":"provider-model","public-alias-b":"provider-model"}`
	channel := Channel{
		Name: "model-alias-quota-cooldown", Key: "quota-key", Status: common.ChannelStatusEnabled,
		Group: "g1", Models: "public-alias-a,public-alias-b", ModelMapping: &mapping,
	}
	require.NoError(t, DB.Create(&channel).Error)
	now := time.Now()
	_, err := AddChannelQuotaCooldown(channel.Id, hostdto.ChannelQuotaCooldownState{
		Scope: hostdto.ChannelQuotaCooldownScopeModel, Group: "g1", Model: "public-alias-a",
		UpstreamModel: "provider-model", Until: now.Add(time.Hour).Unix(),
	})
	require.NoError(t, err)

	stored, err := GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.True(t, stored.IsQuotaCoolingForModel("g1", "public-alias-b", now))
	_, _, apiErr := stored.GetNextEnabledKeyForModel("g1", "public-alias-b", now)
	require.Error(t, apiErr)
	assert.Equal(t, hosttypes.ErrorCodeRateLimitExceeded, apiErr.GetErrorCode())
}

func TestSetChannelModelDisabledScopesToOneGroup(t *testing.T) {
	setupChannelStatusTest(t)

	channel := Channel{
		Name:   "model-scope",
		Key:    "test-key",
		Status: common.ChannelStatusEnabled,
		Models: "m1,m2",
		Group:  "g1,g2",
	}
	channel.SetOtherInfo(map[string]any{"status_reason": "unrelated channel state"})
	require.NoError(t, DB.Create(&channel).Error)
	require.NoError(t, channel.UpdateAbilities(nil))

	abilityEnabled := func(group string, model string) bool {
		var row Ability
		require.NoError(t, DB.Where(
			"channel_id = ? AND model = ? AND "+commonGroupCol+" = ?",
			channel.Id, model, group,
		).First(&row).Error)
		return row.Enabled
	}

	require.NoError(t, SetChannelModelDisabled(channel.Id, hostdto.DisabledModelEntry{
		Group:  "g1",
		Model:  "m1",
		Source: hostdto.DisabledModelSourceManual,
		Reason: "manual operation",
	}, true))

	assert.False(t, abilityEnabled("g1", "m1"))
	assert.True(t, abilityEnabled("g1", "m2"))
	assert.True(t, abilityEnabled("g2", "m1"))
	assert.True(t, abilityEnabled("g2", "m2"))

	reloaded, err := GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Len(t, reloaded.GetDisabledModels(), 1)
	assert.Equal(t, "g1", reloaded.GetDisabledModels()[0].Group)
	assert.Equal(t, "unrelated channel state", reloaded.GetOtherInfo()["status_reason"])

	require.NoError(t, SetChannelModelDisabled(channel.Id, hostdto.DisabledModelEntry{
		Group: "g1",
		Model: "m1",
	}, false))

	assert.True(t, abilityEnabled("g1", "m1"))
	assert.True(t, abilityEnabled("g1", "m2"))
	assert.True(t, abilityEnabled("g2", "m1"))
	assert.True(t, abilityEnabled("g2", "m2"))

	reloaded, err = GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Empty(t, reloaded.GetDisabledModels())
}

func TestUpdateAbilityStatusKeepsManuallyDisabledModel(t *testing.T) {
	setupChannelStatusTest(t)

	channel := Channel{
		Name:   "model-reapply",
		Key:    "test-key",
		Status: common.ChannelStatusEnabled,
		Models: "m1,m2",
		Group:  "g1",
	}
	require.NoError(t, DB.Create(&channel).Error)
	require.NoError(t, channel.UpdateAbilities(nil))
	require.NoError(t, SetChannelModelDisabled(channel.Id, hostdto.DisabledModelEntry{
		Group:  "g1",
		Model:  "m1",
		Source: hostdto.DisabledModelSourceManual,
	}, true))

	abilityEnabled := func(model string) bool {
		var row Ability
		require.NoError(t, DB.Where(
			"channel_id = ? AND model = ? AND "+commonGroupCol+" = ?",
			channel.Id, model, "g1",
		).First(&row).Error)
		return row.Enabled
	}

	require.NoError(t, UpdateAbilityStatus(channel.Id, false))
	assert.False(t, abilityEnabled("m1"))
	assert.False(t, abilityEnabled("m2"))

	require.NoError(t, UpdateAbilityStatus(channel.Id, true))
	assert.False(t, abilityEnabled("m1"))
	assert.True(t, abilityEnabled("m2"))
}

func TestDisabledModelWithoutGroupSurvivesAbilityRebuild(t *testing.T) {
	setupChannelStatusTest(t)

	channel := Channel{
		Name:   "model-wildcard",
		Key:    "test-key",
		Status: common.ChannelStatusEnabled,
		Models: "m1",
		Group:  "g1,g2",
	}
	require.NoError(t, DB.Create(&channel).Error)
	require.NoError(t, channel.UpdateAbilities(nil))
	require.NoError(t, SetChannelModelDisabled(channel.Id, hostdto.DisabledModelEntry{
		Model:  "m1",
		Source: hostdto.DisabledModelSourceAuto,
	}, true))

	abilityEnabled := func(group string) bool {
		var row Ability
		require.NoError(t, DB.Where(
			"channel_id = ? AND model = ? AND "+commonGroupCol+" = ?",
			channel.Id, "m1", group,
		).First(&row).Error)
		return row.Enabled
	}

	assert.False(t, abilityEnabled("g1"))
	assert.False(t, abilityEnabled("g2"))

	reloaded, err := GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.NoError(t, reloaded.UpdateAbilities(nil))

	assert.False(t, abilityEnabled("g1"))
	assert.False(t, abilityEnabled("g2"))
}

func TestAutoDisableKeepsManualDisable(t *testing.T) {
	for _, cacheEnabled := range []bool{false, true} {
		for _, tc := range []struct {
			name          string
			multiKey      bool
			initialStatus int
			wantChanged   bool
			wantStatus    int
		}{
			{name: "single key manual disable is kept", initialStatus: common.ChannelStatusManuallyDisabled, wantStatus: common.ChannelStatusManuallyDisabled},
			{name: "multi key manual disable is kept", multiKey: true, initialStatus: common.ChannelStatusManuallyDisabled, wantStatus: common.ChannelStatusManuallyDisabled},
			{name: "single key enabled is auto disabled", initialStatus: common.ChannelStatusEnabled, wantChanged: true, wantStatus: common.ChannelStatusAutoDisabled},
			{name: "multi key enabled is auto disabled", multiKey: true, initialStatus: common.ChannelStatusEnabled, wantChanged: true, wantStatus: common.ChannelStatusAutoDisabled},
		} {
			t.Run(fmt.Sprintf("cache=%t/%s", cacheEnabled, tc.name), func(t *testing.T) {
				setupChannelStatusTest(t)
				common.MemoryCacheEnabled = cacheEnabled

				channel := Channel{Name: t.Name(), Key: "key-a", Status: tc.initialStatus, Models: "test-model", Group: "default"}
				usingKey := "key-a"
				if tc.multiKey {
					// key-b already failed, so a failure on key-a disables every key.
					channel.Key = "key-a\nkey-b"
					channel.ChannelInfo = ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyStatusList: map[int]int{1: common.ChannelStatusAutoDisabled}}
				}
				channel.SetOtherInfo(map[string]any{"status_reason": "manual operation", "status_time": int64(1234)})
				require.NoError(t, channel.Insert())
				InitChannelCache()

				changed := UpdateChannelStatus(channel.Id, usingKey, common.ChannelStatusAutoDisabled, "provider rejected key")
				assert.Equal(t, tc.wantChanged, changed)

				stored, err := GetChannelById(channel.Id, true)
				require.NoError(t, err)
				assert.Equal(t, tc.wantStatus, stored.Status)
				if !tc.wantChanged {
					assert.Equal(t, "manual operation", stored.GetOtherInfo()["status_reason"])
					assert.Equal(t, float64(1234), stored.GetOtherInfo()["status_time"])
					assert.Equal(t, channel.ChannelInfo.MultiKeyStatusList, stored.ChannelInfo.MultiKeyStatusList)
				}
				var abilities []Ability
				require.NoError(t, DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
				require.NotEmpty(t, abilities)
				for _, ability := range abilities {
					assert.False(t, ability.Enabled)
				}
				if cacheEnabled {
					cached, err := CacheGetChannel(channel.Id)
					require.NoError(t, err)
					assert.Equal(t, tc.wantStatus, cached.Status)
					assert.Equal(t, stored.ChannelInfo.MultiKeyStatusList, cached.ChannelInfo.MultiKeyStatusList)
				}
			})
		}
	}
}

// A status set by hand reaches every node at once through the channels topic.
// An automatic change, made for the key a request or a channel test used, is
// left to the periodic channel sync and bumps nothing.
func TestUpdateChannelStatusBumpsChannelsOnlyForChangesByHand(t *testing.T) {
	for _, cacheEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cache=%t", cacheEnabled), func(t *testing.T) {
			setupChannelStatusTest(t)
			common.MemoryCacheEnabled = cacheEnabled
			revision := func() int64 { return channelsRevision(t) }
			single := Channel{Name: "status-single", Key: "key-a", Status: common.ChannelStatusEnabled, Models: "status-model", Group: "default"}
			multi := Channel{Name: "status-multi", Key: "key-a\nkey-b", Status: common.ChannelStatusEnabled, Models: "status-model", Group: "default",
				ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling}}
			require.NoError(t, single.Insert())
			require.NoError(t, multi.Insert())
			InitChannelCache()

			for _, step := range []struct {
				name     string
				id       int
				usingKey string
				status   int
				bump     bool
			}{
				{name: "a request disables a key", id: multi.Id, usingKey: "key-a", status: common.ChannelStatusAutoDisabled},
				{name: "a request disables a single-key channel", id: single.Id, usingKey: "key-a", status: common.ChannelStatusAutoDisabled},
				{name: "a test re-enables the channel", id: single.Id, usingKey: "key-a", status: common.ChannelStatusEnabled},
				{name: "an admin disables a channel", id: single.Id, status: common.ChannelStatusManuallyDisabled, bump: true},
				{name: "an admin disables it again", id: single.Id, status: common.ChannelStatusManuallyDisabled},
				{name: "an admin enables a channel", id: single.Id, status: common.ChannelStatusEnabled, bump: true},
				{name: "an admin disables a multi-key channel", id: multi.Id, status: common.ChannelStatusManuallyDisabled, bump: true},
			} {
				before := revision()
				changed := UpdateChannelStatus(step.id, step.usingKey, step.status, step.name)
				assert.Equal(t, step.bump || step.usingKey != "", changed, step.name)
				assert.Equal(t, step.bump, before != revision(), step.name)
			}
		})
	}
}

// The master runs a plugin's scheduled hook when a key is disabled
// automatically, so a follower's automatic disable of such a key bumps the
// channels topic; the master's own, or one for a plugin without the hook,
// does not.
func TestAutoDisableOfAScheduledPluginKeyBumpsChannelsOnFollowers(t *testing.T) {
	setupChannelStatusTest(t)
	master := common.IsMasterNode
	t.Cleanup(func() { common.IsMasterNode = master })
	for key, hooks := range map[string]string{
		"status-scheduled": `export function scheduled() { return {next: 3600}; }`,
		"status-plain":     "",
	} {
		_, err := jsplugin.DefaultRegistry.Register(`export const meta = {apiVersion: 1, key: "`+key+`", name: "Status", version: "1.0.0", author: {name: "Test"}, relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/chat"}]};`+hooks, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, jsplugin.DefaultRegistry.Unregister(key)) })
	}
	revision := func() int64 { return channelsRevision(t) }

	for _, tc := range []struct {
		plugin string
		master bool
		bump   bool
	}{
		{plugin: "status-scheduled", bump: true},
		{plugin: "status-scheduled", master: true},
		{plugin: "status-plain"},
	} {
		t.Run(fmt.Sprintf("%s/master=%t", tc.plugin, tc.master), func(t *testing.T) {
			common.IsMasterNode = tc.master
			channel := Channel{Type: constant.ChannelTypeTaskPlugin, Name: t.Name(), Key: "key-a", Status: common.ChannelStatusEnabled, Models: "status-model", Group: "default"}
			channel.SetSetting(hostdto.ChannelSettings{TaskPluginKey: tc.plugin})
			require.NoError(t, channel.Insert())

			before := revision()
			require.True(t, UpdateChannelStatus(channel.Id, "key-a", common.ChannelStatusAutoDisabled, "quota"))
			assert.Equal(t, tc.bump, before != revision())
		})
	}
}

func TestBatchSetChannelTagDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "channel-tags.db"))
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "channel_tag_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(2)
			previousDB, previousType := DB, common.MainDatabaseType()
			DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB = previousDB
				common.SetMainDatabaseType(previousType)
				initCol()
				assert.NoError(t, db.Migrator().DropTable(&Ability{}, &Channel{}, &SystemTask{}))
				assert.NoError(t, sqlDB.Close())
			})
			require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &SystemTask{}))
			var version string
			versionQuery := "SELECT version()"
			if dialect == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)

			oldTag, newTag := "old-tag", "new-tag"
			priority, weight := int64(7), uint(23)
			channels := []Channel{
				{Name: "enabled", Status: common.ChannelStatusEnabled},
				{Name: "disabled", Status: common.ChannelStatusAutoDisabled},
				{Name: "unselected", Status: common.ChannelStatusEnabled},
			}
			for i := range channels {
				channel := &channels[i]
				channel.Models, channel.Group = "model-a,model-b", "default,second"
				channel.Tag, channel.Priority, channel.Weight = &oldTag, &priority, &weight
				require.NoError(t, db.Create(channel).Error)
				require.NoError(t, channel.AddAbilities(db))
			}
			ids := []int{channels[0].Id, channels[1].Id}
			for _, tc := range []struct {
				name string
				tag  *string
			}{
				{name: "set", tag: &newTag},
				{name: "clear", tag: nil},
			} {
				t.Run(tc.name, func(t *testing.T) {
					require.NoError(t, BatchSetChannelTag(ids, tc.tag))
					for i, channel := range channels {
						wantTag := tc.tag
						if i == 2 {
							wantTag = &oldTag
						}
						var stored Channel
						require.NoError(t, db.First(&stored, channel.Id).Error)
						assert.Equal(t, wantTag, stored.Tag, channel.Name)
						assert.Equal(t, channel.Status, stored.Status, channel.Name)
						var abilities []Ability
						require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
						require.Len(t, abilities, 4)
						for _, ability := range abilities {
							assert.Equal(t, wantTag, ability.Tag, channel.Name)
							assert.Equal(t, channel.Status == common.ChannelStatusEnabled, ability.Enabled, channel.Name)
							assert.Equal(t, channel.Priority, ability.Priority, channel.Name)
							assert.Equal(t, weight, ability.Weight, channel.Name)
						}
					}
				})
			}
		})
	}
}

func TestRecoverAutoDisabledChannelKeepsConcurrentManualDisable(t *testing.T) {
	setupChannelStatusTest(t)
	common.MemoryCacheEnabled = true
	channel := Channel{Name: "recovery", Key: "fixture-key", Status: common.ChannelStatusAutoDisabled, Models: "test-model", Group: "default"}
	require.NoError(t, channel.Insert())
	InitChannelCache()
	// Another node changes just the status between the probe's read and write.
	_, err := UpdateChannelOtherInfo(channel.Id, func(_ *gorm.DB, stored *Channel) (map[string]any, error) {
		stored.Status = common.ChannelStatusManuallyDisabled
		return map[string]any{"status": common.ChannelStatusManuallyDisabled}, nil
	})
	require.NoError(t, err)
	assert.False(t, RecoverAutoDisabledChannel(channel.Id, "fixture-key"))
	stored, err := GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)
	cached, err := CacheGetChannel(channel.Id)
	require.NoError(t, err)
	assert.NotEqual(t, common.ChannelStatusEnabled, cached.Status)
}
