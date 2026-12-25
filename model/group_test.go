package model

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/account_pool_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/group_rate_limit_setting"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupGroupRegistryTestDB(t *testing.T) *gorm.DB {
	return setupGroupRegistryDB(
		t,
		sqlite.Open(filepath.Join(t.TempDir(), "groups.db")),
		common.DatabaseTypeSQLite,
		true,
	)
}

func setupGroupRegistryDB(
	t *testing.T,
	dialector gorm.Dialector,
	databaseType common.DatabaseType,
	migrateRegistry bool,
) *gorm.DB {
	t.Helper()
	previousDB, previousLogDB := DB, LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedisEnabled, previousMemoryCacheEnabled := common.RedisEnabled, common.MemoryCacheEnabled
	common.OptionMapRWMutex.Lock()
	previousOptions := maps.Clone(common.OptionMap)
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()
	previousRatios := ratio_setting.GroupRatio2JSONString()
	previousGroupRatios := ratio_setting.GroupGroupRatio2JSONString()
	previousDescriptions := setting.UserUsableGroups2JSONString()

	common.SetDatabaseTypes(databaseType, databaseType)
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	DB, LOG_DB = db, db
	initCol()
	models := []any{
		&Option{},
		&Task{},
		&User{},
		&UserGroupMembership{},
		&Token{},
		&Channel{},
		&Ability{},
		&UserModelRoute{},
		&UserModelRouteGroup{},
		&UserModelRouteExecutionGroup{},
		&SubscriptionPlan{},
		&UserSubscription{},
		&SystemTask{},
		&Redemption{},
		&RedemptionBatch{},
	}
	if migrateRegistry {
		models = append(models, &Group{}, &GroupNameHistory{})
	}
	require.NoError(t, db.AutoMigrate(models...))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":2,"team":3}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"vip":{"vip":0.7}}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","team":"Team"}`))

	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled, common.MemoryCacheEnabled = previousRedisEnabled, previousMemoryCacheEnabled
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(previousGroupRatios))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousDescriptions))
		sqlDB, sqlErr := db.DB()
		if sqlErr == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func seedGroupRegistryTestOptions(t *testing.T, db *gorm.DB) {
	t.Helper()
	options := []Option{
		{Key: "GroupRatio", Value: `{"default":1,"vip":2,"team":3}`},
		{Key: "UserUsableGroups", Value: `{"default":"Default","vip":"VIP","team":"Team"}`},
		{Key: "TopupGroupRatio", Value: `{"vip":1.5,"team":2}`},
		{Key: "GroupGroupRatio", Value: `{"vip":{"vip":0.7}}`},
	}
	require.NoError(t, db.Create(&options).Error)
}

func TestRewriteGroupOptionCoverageForRenameAndDelete(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		value      string
		renameWant string
		deleteWant string
		jsonValue  bool
	}{
		{name: "group ratio", key: "GroupRatio", value: `{"vip":2,"default":1}`, renameWant: `{"pro":2,"default":1}`, deleteWant: `{"default":1}`, jsonValue: true},
		{name: "user usable groups", key: "UserUsableGroups", value: `{"vip":"VIP","default":"Default"}`, renameWant: `{"pro":"VIP","default":"Default"}`, deleteWant: `{"default":"Default"}`, jsonValue: true},
		{name: "topup group ratio", key: "TopupGroupRatio", value: `{"vip":2}`, renameWant: `{"pro":2}`, deleteWant: `{}`, jsonValue: true},
		{name: "legacy group ratio alias", key: "group_ratio_setting.group_ratio", value: `{"vip":2}`, renameWant: `{"pro":2}`, deleteWant: `{}`, jsonValue: true},
		{name: "group ratio matrix", key: "GroupGroupRatio", value: `{"vip":{"vip":2,"default":1},"default":{"vip":3}}`, renameWant: `{"pro":{"pro":2,"default":1},"default":{"pro":3}}`, deleteWant: `{"default":{}}`, jsonValue: true},
		{name: "legacy group ratio matrix alias", key: "group_ratio_setting.group_group_ratio", value: `{"vip":{"vip":2}}`, renameWant: `{"pro":{"pro":2}}`, deleteWant: `{}`, jsonValue: true},
		{name: "auto groups", key: "AutoGroups", value: `["vip","default"]`, renameWant: `["pro","default"]`, deleteWant: `["default"]`, jsonValue: true},
		{name: "request rate limit groups", key: "ModelRequestRateLimitGroup", value: `{"vip":[1,2],"default":[3,4]}`, renameWant: `{"pro":[1,2],"default":[3,4]}`, deleteWant: `{"default":[3,4]}`, jsonValue: true},
		{name: "prompt audit groups", key: "prompt_audit.groups", value: `["vip","default"]`, renameWant: `["pro","default"]`, deleteWant: `["default"]`, jsonValue: true},
		{name: "model lab board groups", key: model_lab_setting.BoardAllowedGroupsOptionKey, value: `["vip"]`, renameWant: `["pro"]`, deleteWant: `[]`, jsonValue: true},
		{name: "model lab self test groups", key: model_lab_setting.SelfTestAllowedGroupsOptionKey, value: `["vip","default"]`, renameWant: `["pro","default"]`, deleteWant: `["default"]`, jsonValue: true},
		{name: "model lab judge group", key: model_lab_setting.JudgeGroupOptionKey, value: "vip", renameWant: "pro", deleteWant: ""},
		{name: "model lab inspection target", key: model_lab_setting.InspectionTargetsOptionKey, value: `[{"public_id":"vip-target","model":"m","mode":"group","group":"vip","visible_groups":["vip"],"enabled":true}]`, renameWant: `[{"public_id":"vip-target","display_name":"","model":"m","reasoning_effort":"","endpoint_type":"","mode":"group","group":"pro","channel_id":0,"suites":null,"visible_groups":["pro"],"enabled":true}]`, deleteWant: `[]`, jsonValue: true},
		{name: "model lab last visible group", key: model_lab_setting.InspectionTargetsOptionKey, value: `[{"public_id":"default-target","model":"m","mode":"group","group":"default","visible_groups":["vip"],"enabled":true}]`, renameWant: `[{"public_id":"default-target","display_name":"","model":"m","reasoning_effort":"","endpoint_type":"","mode":"group","group":"default","channel_id":0,"suites":null,"visible_groups":["pro"],"enabled":true}]`, deleteWant: `[]`, jsonValue: true},
		{name: "request plugin instance scope", key: request_plugin_setting.InstancesOption, value: `[{"id":"plugin","groups":["vip","default"]}]`, renameWant: `[{"id":"plugin","name":"","plugin":"","enabled":false,"global":false,"groups":["pro","default"],"models":[],"config":null}]`, deleteWant: `[{"id":"plugin","name":"","plugin":"","enabled":false,"global":false,"groups":["default"],"models":[],"config":null}]`, jsonValue: true},
		{name: "chat preset scope", key: "Chats", value: `[{"Private":{"url":"https://example.test","groups":["vip","default"]}}]`, renameWant: `[{"Private":{"url":"https://example.test","groups":["pro","default"]}}]`, deleteWant: `[{"Private":{"url":"https://example.test","groups":["default"]}}]`, jsonValue: true},
		{name: "special usable groups", key: "group_ratio_setting.group_special_usable_group", value: `{"vip":{"+:vip":"visible","-:vip":"hidden"},"default":{"+:vip":"visible"}}`, renameWant: `{"pro":{"+:pro":"visible","-:pro":"hidden"},"default":{"+:pro":"visible"}}`, deleteWant: `{"default":{}}`, jsonValue: true},
		{name: "group rate limit policies", key: group_rate_limit_setting.PoliciesOptionKey, value: `{"vip":{"member_limits":{"rpm_limit":5}}}`, renameWant: `{"pro":{"member_limits":{"rpm_limit":5}}}`, deleteWant: `{}`, jsonValue: true},
		{name: "client policies", key: operation_setting.ClientPolicyGroupsOptionKey, value: `{"vip":{"mode":"allow","clients":["client"]}}`, renameWant: `{"pro":{"mode":"allow","clients":["client"]}}`, deleteWant: `{}`, jsonValue: true},
		{name: "legacy account pool groups", key: account_pool_setting.LegacyAllowedGroupsOptionKey, value: `["vip","default"]`, renameWant: `["pro","default"]`, deleteWant: `["default"]`, jsonValue: true},
		{name: "provider account pool groups", key: account_pool_setting.ProviderGroupsOptionKey, value: `{"codex":["vip","default"],"claude":["vip"]}`, renameWant: `{"codex":["pro","default"],"claude":["pro"]}`, deleteWant: `{"codex":["default"],"claude":[]}`, jsonValue: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, changed, err := rewriteGroupOption(test.key, test.value, "vip", "pro", false)
			require.NoError(t, err)
			require.True(t, changed)
			if test.jsonValue {
				assert.JSONEq(t, test.renameWant, got)
			} else {
				assert.Equal(t, test.renameWant, got)
			}

			got, changed, err = rewriteGroupOption(test.key, test.value, "vip", "", true)
			require.NoError(t, err)
			require.True(t, changed)
			if test.jsonValue {
				assert.JSONEq(t, test.deleteWant, got)
			} else {
				assert.Equal(t, test.deleteWant, got)
			}
		})
	}
}

func TestGroupOptionRewriteRefreshesRuntimeSnapshots(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestOptions(t, db)
	seedGroupRegistryTestGroups(t)

	previousClient := *operation_setting.GetClientPolicySettingSnapshot()
	previousRate := *group_rate_limit_setting.GetSettingSnapshot()
	previousAccountPool := *account_pool_setting.GetSettingSnapshot()
	previousPlugin := request_plugin_setting.GetSnapshot()
	previousPromptAudit := prompt_audit_setting.GetSetting()
	previousModelLab := *model_lab_setting.GetSettingSnapshot()
	t.Cleanup(func() {
		clientJSON, err := common.Marshal(previousClient.GroupPolicies)
		require.NoError(t, err)
		_, err = config.GlobalConfig.Update("client_policy_setting", map[string]string{"group_policies": string(clientJSON)})
		require.NoError(t, err)
		rateJSON, err := common.Marshal(previousRate.Policies)
		require.NoError(t, err)
		_, err = config.GlobalConfig.Update(group_rate_limit_setting.ConfigName, map[string]string{"policies": string(rateJSON)})
		require.NoError(t, err)
		accountJSON, err := common.Marshal(previousAccountPool.ProviderGroups)
		require.NoError(t, err)
		_, err = config.GlobalConfig.Update(account_pool_setting.ConfigName, map[string]string{"provider_groups": string(accountJSON)})
		require.NoError(t, err)
		pluginJSON, err := common.Marshal(previousPlugin.Instances)
		require.NoError(t, err)
		_, err = config.GlobalConfig.Update("request_plugin_setting", map[string]string{"instances": string(pluginJSON)})
		require.NoError(t, err)
		promptJSON, err := common.Marshal(previousPromptAudit.Groups)
		require.NoError(t, err)
		_, err = config.GlobalConfig.Update("prompt_audit", map[string]string{
			"all_groups": strconv.FormatBool(previousPromptAudit.AllGroups), "groups": string(promptJSON),
		})
		require.NoError(t, err)
		boardJSON, err := common.Marshal(previousModelLab.BoardAllowedGroups)
		require.NoError(t, err)
		selfTestJSON, err := common.Marshal(previousModelLab.SelfTestAllowedGroups)
		require.NoError(t, err)
		targetsJSON, err := common.Marshal(previousModelLab.InspectionTargets)
		require.NoError(t, err)
		_, err = config.GlobalConfig.Update(model_lab_setting.ConfigName, map[string]string{
			"board_allowed_groups": string(boardJSON), "self_test_allowed_groups": string(selfTestJSON),
			"inspection_targets": string(targetsJSON), "judge_group": previousModelLab.JudgeGroup,
		})
		require.NoError(t, err)
	})

	options := []Option{
		{Key: operation_setting.ClientPolicyGroupsOptionKey, Value: `{"vip":{"mode":"allow","clients":["client"]}}`},
		{Key: group_rate_limit_setting.PoliciesOptionKey, Value: `{"vip":{"member_limits":{"rpm_limit":5}}}`},
		{Key: account_pool_setting.ProviderGroupsOptionKey, Value: `{"codex":["vip"]}`},
		{Key: request_plugin_setting.InstancesOption, Value: `[{"id":"group-snapshot","groups":["vip"],"models":[],"config":{}}]`},
		{Key: "prompt_audit.all_groups", Value: "false"},
		{Key: "prompt_audit.groups", Value: `["vip"]`},
		{Key: model_lab_setting.BoardAllowedGroupsOptionKey, Value: `["vip"]`},
		{Key: model_lab_setting.SelfTestAllowedGroupsOptionKey, Value: `["vip"]`},
		{Key: model_lab_setting.InspectionTargetsOptionKey, Value: `[{"public_id":"snapshot-target","model":"m","mode":"group","group":"vip","visible_groups":["vip"],"enabled":true}]`},
		{Key: model_lab_setting.JudgeGroupOptionKey, Value: "vip"},
	}
	require.NoError(t, db.Create(&options).Error)

	require.NoError(t, RenameGroup("vip", Group{Name: "pro", Ratio: 2, SortOrder: 1}))
	assert.Contains(t, operation_setting.GetClientPolicySettingSnapshot().GroupPolicies, "pro")
	assert.NotContains(t, operation_setting.GetClientPolicySettingSnapshot().GroupPolicies, "vip")
	assert.Contains(t, group_rate_limit_setting.GetSettingSnapshot().Policies, "pro")
	assert.Equal(t, []string{"pro"}, account_pool_setting.GetSettingSnapshot().ProviderGroups[account_pool_setting.ProviderCodex])
	assert.Equal(t, []string{"pro"}, request_plugin_setting.GetInstances()[0].Groups)
	assert.Equal(t, []string{"pro"}, prompt_audit_setting.GetSetting().Groups)
	assert.Equal(t, []string{"pro"}, model_lab_setting.GetSettingSnapshot().BoardAllowedGroups)
	assert.Equal(t, "pro", model_lab_setting.GetSettingSnapshot().JudgeGroup)
	assert.Equal(t, "pro", model_lab_setting.GetSettingSnapshot().InspectionTargets[0].Group)

	require.NoError(t, DeleteGroup("pro"))
	assert.Empty(t, operation_setting.GetClientPolicySettingSnapshot().GroupPolicies)
	assert.Empty(t, group_rate_limit_setting.GetSettingSnapshot().Policies)
	assert.Empty(t, account_pool_setting.GetSettingSnapshot().ProviderGroups[account_pool_setting.ProviderCodex])
	assert.Empty(t, request_plugin_setting.GetInstances()[0].Groups)
	assert.Empty(t, prompt_audit_setting.GetSetting().Groups)
	assert.Empty(t, model_lab_setting.GetSettingSnapshot().BoardAllowedGroups)
	assert.Empty(t, model_lab_setting.GetSettingSnapshot().InspectionTargets)
	assert.Empty(t, model_lab_setting.GetSettingSnapshot().JudgeGroup)
}

func seedGroupRegistryTestGroups(t *testing.T) {
	t.Helper()
	require.NoError(t, SyncGroupRegistryFromSettings())
}

func TestGroupRegistrySyncIsIdempotent(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestGroups(t)
	require.NoError(t, SyncGroupRegistryFromSettings())

	groups, err := ListGroups()
	require.NoError(t, err)
	require.Len(t, groups, 3)
	assert.Equal(t, []string{"default", "team", "vip"}, []string{groups[0].Name, groups[1].Name, groups[2].Name})
	assert.Equal(t, 2.0, groups[2].Ratio)
	require.NoError(t, db.Model(&Group{}).Where("name = ?", "vip").Updates(map[string]any{
		"description": "Curated description",
		"sort_order":  20,
	}).Error)
	require.NoError(t, db.Model(&Option{}).Where(commonKeyCol+" = ?", "GroupRatio").
		Update("value", `{"default":1,"vip":2.5,"team":3}`).Error)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"Legacy description","team":"Team"}`))

	require.NoError(t, db.AutoMigrate(&Group{}, &GroupNameHistory{}))
	require.NoError(t, db.AutoMigrate(&Group{}, &GroupNameHistory{}))
	require.NoError(t, SyncGroupRegistryFromSettings())
	groups, err = ListGroups()
	require.NoError(t, err)
	assert.Len(t, groups, 3)
	assert.Equal(t, "vip", groups[2].Name)
	assert.Equal(t, "Curated description", groups[2].Description)
	assert.Equal(t, 20, groups[2].SortOrder)
	assert.Equal(t, 2.5, groups[2].Ratio)
}

func TestGroupRegistryLengthLimitsCountUnicodeCharacters(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestGroups(t)

	group := Group{
		Name:        strings.Repeat("组", 64),
		Description: strings.Repeat("描述", 127) + "组",
		Ratio:       1,
	}
	require.NoError(t, CreateGroup(group))

	var stored Group
	require.NoError(t, db.Where("name = ?", group.Name).First(&stored).Error)
	assert.Equal(t, 64, utf8.RuneCountInString(stored.Name))
	assert.Equal(t, 255, utf8.RuneCountInString(stored.Description))
}

func TestRequestPluginInstanceOptionsRejectUnregisteredGroups(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestGroups(t)

	err := UpdateOptionsBulk(map[string]string{
		request_plugin_setting.InstancesOption: `[{"id":"rp_test","name":"Scoped","plugin":"rp-test","groups":["removed"]}]`,
	})
	require.ErrorIs(t, err, ErrGroupNotFound)

	var option Option
	err = db.Where(commonKeyCol+" = ?", request_plugin_setting.InstancesOption).First(&option).Error
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestLockRegisteredGroupsWithTxRejectsMissingOrCaseMismatchedNames(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestGroups(t)

	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return LockRegisteredGroupsWithTx(tx, "vip", "default")
	}))
	require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
		return LockRegisteredGroupsWithTx(tx, "vip", "missing")
	}), ErrGroupNotFound)
	require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
		return LockRegisteredGroupsWithTx(tx, "VIP")
	}), ErrGroupNotFound)
}

func TestTokenGroupWritesRequireRegisteredGroups(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestGroups(t)

	missing := Token{
		UserId: 7,
		Key:    "token-missing-registered-group",
		Name:   "missing group",
		Group:  "removed",
		Status: common.TokenStatusEnabled,
	}
	require.ErrorIs(t, missing.Insert(), ErrGroupNotFound)

	missingAutoGroup := Token{
		UserId:     7,
		Key:        "token-missing-registered-auto-group",
		Name:       "missing auto group",
		Group:      "auto",
		AutoGroups: `["removed"]`,
		Status:     common.TokenStatusEnabled,
	}
	require.ErrorIs(t, missingAutoGroup.Insert(), ErrGroupNotFound)

	whitespaceGroup := Token{
		UserId:     7,
		Key:        "token-whitespace-registered-group",
		Name:       "whitespace group",
		Group:      " vip ",
		AutoGroups: `[" vip ","vip"]`,
		Status:     common.TokenStatusEnabled,
	}
	require.NoError(t, whitespaceGroup.Insert())
	var storedWhitespaceGroup Token
	require.NoError(t, db.First(&storedWhitespaceGroup, whitespaceGroup.Id).Error)
	assert.Equal(t, "vip", storedWhitespaceGroup.Group)
	assert.JSONEq(t, `["vip"]`, storedWhitespaceGroup.AutoGroups)

	token := Token{
		UserId: 7,
		Key:    "token-registered-group-update",
		Name:   "registered group",
		Group:  "default",
		Status: common.TokenStatusEnabled,
	}
	require.NoError(t, token.Insert())

	token.Group = "removed"
	token.Name = "rejected group update"
	require.ErrorIs(t, token.UpdateGroupPolicy(), ErrGroupNotFound)

	token.Status = common.TokenStatusExpired
	require.NoError(t, token.UpdateStatus())
	var stored Token
	require.NoError(t, db.First(&stored, token.Id).Error)
	assert.Equal(t, "default", stored.Group, "status-only updates must not restore a stale group reference")
	assert.Equal(t, "registered group", stored.Name, "rejected group updates must not mutate token fields")
	assert.Equal(t, common.TokenStatusExpired, stored.Status)
}

func TestChannelGroupWritesRequireRegisteredGroups(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestGroups(t)

	invalidInsert := []Channel{{Name: "invalid group", Group: "removed", Models: "gpt-4"}}
	require.ErrorIs(t, BatchInsertChannels(invalidInsert), ErrGroupNotFound)
	var channelCount int64
	require.NoError(t, db.Model(&Channel{}).Count(&channelCount).Error)
	assert.Zero(t, channelCount)

	channelTag := "group-registry-test"
	channels := []Channel{{Name: "canonical group", Group: " vip ,vip ", Models: "gpt-4", Status: common.ChannelStatusEnabled, Tag: &channelTag}}
	require.NoError(t, BatchInsertChannels(channels))
	require.Len(t, channels, 1)
	assert.Equal(t, "vip", channels[0].Group)
	var ability Ability
	require.NoError(t, db.Where("channel_id = ?", channels[0].Id).First(&ability).Error)
	assert.Equal(t, "vip", ability.Group)

	channels[0].Group = "removed"
	require.ErrorIs(t, channels[0].UpdateWithAggregateLinkAndNullableLimits(false, false), ErrGroupNotFound)
	var stored Channel
	require.NoError(t, db.First(&stored, channels[0].Id).Error)
	assert.Equal(t, "vip", stored.Group)

	_, err := BatchUpdateChannels([]int{channels[0].Id}, ChannelBatchUpdate{
		Group: &ChannelBatchListUpdate{Mode: ChannelBatchListReplace, Values: []string{"removed"}},
	})
	require.ErrorIs(t, err, ErrGroupNotFound)
	require.NoError(t, db.First(&stored, channels[0].Id).Error)
	assert.Equal(t, "vip", stored.Group)

	invalidGroup := "removed"
	require.ErrorIs(t, EditChannelByTag(channelTag, nil, nil, nil, &invalidGroup, nil, nil, nil, nil), ErrGroupNotFound)
	require.NoError(t, db.First(&stored, channels[0].Id).Error)
	assert.Equal(t, "vip", stored.Group)
}

func TestGroupRegistryImportsGroupsAfterPersistedOptionsLoad(t *testing.T) {
	db := setupGroupRegistryDB(t, sqlite.Open(filepath.Join(t.TempDir(), "group-options-upgrade.db")), common.DatabaseTypeSQLite, false)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"svip":1}`))
	require.NoError(t, db.Create(&[]Option{
		{Key: "GroupRatio", Value: `{"default":1,"team":3}`},
		{Key: "UserUsableGroups", Value: `{"default":"Default","team":"Team"}`},
	}).Error)

	// Database migration runs before InitOptionMap publishes the saved settings.
	require.NoError(t, db.AutoMigrate(&Group{}, &GroupNameHistory{}))
	loadOptionsFromDatabase()

	groups, err := ListGroups()
	require.NoError(t, err)
	assert.Equal(t, []string{"default", "team"}, []string{groups[0].Name, groups[1].Name})
}

func TestGroupRegistryMigratesLegacySchemaAndMutatesGroupsOnSQLDialects(t *testing.T) {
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
			dialector:  func(_ string) gorm.Dialector { return sqlite.Open(filepath.Join(t.TempDir(), "upgrade.db")) },
			versionSQL: "SELECT sqlite_version()",
		},
		{
			name:       "mysql",
			env:        "TEST_MYSQL_DSN",
			database:   common.DatabaseTypeMySQL,
			dialector:  mysql.Open,
			versionSQL: "SELECT VERSION()",
		},
		{
			name:       "postgres",
			env:        "TEST_POSTGRES_DSN",
			database:   common.DatabaseTypePostgreSQL,
			dialector:  postgres.Open,
			versionSQL: "SELECT version()",
		},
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
			db := setupGroupRegistryDB(t, test.dialector(dsn), test.database, false)
			assert.False(t, db.Migrator().HasTable(&Group{}))
			seedGroupRegistryTestOptions(t, db)

			var version string
			require.NoError(t, db.Raw(test.versionSQL).Scan(&version).Error)
			t.Logf("database version: %s", version)

			require.NoError(t, db.AutoMigrate(&Group{}, &GroupNameHistory{}))
			require.NoError(t, db.AutoMigrate(&Group{}, &GroupNameHistory{}))
			loadOptionsFromDatabase()
			newGroup := Group{Name: "priority", Description: "Priority group", Ratio: 4, SortOrder: -1}
			require.ErrorIs(t, UpdateGroup(newGroup), ErrGroupNotFound)
			require.NoError(t, CreateGroup(newGroup))
			require.ErrorIs(t, UpdateGroup(Group{Name: "VIP", Description: "Wrong target", Ratio: 3}), ErrGroupNotFound)
			require.ErrorIs(t, RenameGroup("VIP", Group{Name: "renamed-vip", Ratio: 2}), ErrGroupNotFound)
			require.ErrorIs(t, DeleteGroup("VIP"), ErrGroupNotFound)
			exists, err := groupExistsWithTx(db, "VIP")
			require.NoError(t, err)
			assert.False(t, exists)
			require.Error(t, lockRedemptionGroupWithTx(db, "VIP"))
			var preservedGroup Group
			require.NoError(t, db.Where("name = ?", "vip").First(&preservedGroup).Error)
			assert.Equal(t, "vip", preservedGroup.Name)
			groupNames, err := GetGroupNames()
			require.NoError(t, err)
			assert.Equal(t, []string{"priority", "default", "team", "vip"}, groupNames)
			require.ErrorIs(t, CreateGroup(Group{Name: "negative", Ratio: -1}), ErrGroupRatioInvalid)
			require.ErrorIs(t, CreateGroup(Group{Name: "nan", Ratio: math.NaN()}), ErrGroupRatioInvalid)
			require.ErrorIs(t, CreateGroup(Group{Name: "infinity", Ratio: math.Inf(1)}), ErrGroupRatioInvalid)
			require.ErrorIs(t, CreateGroup(Group{Name: "long-description", Ratio: 1, Description: strings.Repeat("x", 256)}), ErrGroupDescriptionTooLong)
			require.ErrorIs(t, CreateGroup(Group{Name: "priority", Ratio: 0}), ErrGroupNameExists)
			assert.Equal(t, 4.0, ratio_setting.GetGroupRatio("priority"))
			if test.database == common.DatabaseTypeMySQL {
				require.ErrorIs(t, CreateGroup(Group{Name: "VIP", Ratio: 1}), ErrGroupNameExists)
			}
			newGroup.Ratio = 5
			require.NoError(t, UpdateGroup(newGroup))
			assert.Equal(t, 5.0, ratio_setting.GetGroupRatio("priority"))
			// A second gateway can still have a snapshot taken before priority
			// was created. It must not recreate deleted names or erase priority.
			staleRatios := `{"default":1,"vip":2,"team":3}`
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(staleRatios))
			require.ErrorIs(t, UpdateOptionsBulk(map[string]string{"GroupRatio": staleRatios}), ErrGroupRemovalRequiresRegistry)
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(staleRatios))
			require.NoError(t, CreateGroup(Group{Name: "other-node", Ratio: 1, SortOrder: 30}))
			assert.Equal(t, 5.0, ratio_setting.GetGroupRatio("priority"))
			require.NoError(t, DeleteGroup("other-node"))
			require.ErrorIs(t, UpdateOptionsBulk(map[string]string{
				"group_ratio_setting.group_ratio": `{"default":1,"vip":2,"team":3,"priority":5,"other-node":1}`,
			}), ErrGroupNameInvalid)
			require.NoError(t, SyncGroupRegistryFromSettings())
			groupNames, err = GetGroupNames()
			require.NoError(t, err)
			assert.Equal(t, []string{"priority", "default", "team", "vip"}, groupNames)
			user := User{
				Username:   "group-dialect-user",
				Password:   "unused-password-hash",
				Role:       common.RoleCommonUser,
				Status:     common.UserStatusEnabled,
				Group:      "team",
				TopupGroup: "team",
				AffCode:    "dialect1",
			}
			require.NoError(t, db.Create(&user).Error)
			expiredActiveSubscription := UserSubscription{
				UserId: user.Id, Status: SubscriptionStatusActive,
				EndTime: GetDBTimestamp() - 1, UpgradeGroup: "team", PrevUserGroup: "default",
			}
			require.NoError(t, db.Create(&expiredActiveSubscription).Error)
			require.ErrorIs(t, DeleteGroup("team"), ErrGroupHasSubscriptions, "expired rows still marked active must be reconciled before deleting their group")
			require.NoError(t, db.Model(&UserSubscription{}).Where("id = ?", expiredActiveSubscription.Id).
				Update("status", SubscriptionStatusExpired).Error)
			routeExecutionTasks := make([]Task, 251)
			for i := range routeExecutionTasks {
				routeExecutionTasks[i] = Task{
					TaskID: fmt.Sprintf("group-dialect-route-execution-%03d", i), UserId: user.Id, Group: "vip", Status: TaskStatusQueued,
					PrivateData: TaskPrivateData{RouteExecutionGroup: "vip"},
				}
			}
			require.NoError(t, db.Create(&routeExecutionTasks).Error)
			routeExecutionTask := routeExecutionTasks[len(routeExecutionTasks)-1]
			manual := true
			require.NoError(t, db.Create(&UserGroupMembership{
				UserId:    user.Id,
				GroupName: "team",
				SortOrder: 0,
				Manual:    &manual,
			}).Error)
			token := Token{UserId: user.Id, Key: "group-dialect-token", Group: "team"}
			require.NoError(t, db.Create(&token).Error)
			autoToken := Token{UserId: user.Id, Key: "group-dialect-auto-token", Group: "auto"}
			require.NoError(t, autoToken.SetAutoGroups([]string{"team"}))
			require.NoError(t, db.Create(&autoToken).Error)
			renameOnlyUser := User{
				Username: "group-dialect-rename-only-user",
				Password: "unused-password-hash",
				Role:     common.RoleCommonUser,
				Status:   common.UserStatusEnabled,
				Group:    "default",
				AffCode:  "dialect2",
			}
			require.NoError(t, db.Create(&renameOnlyUser).Error)
			renameOnlyToken := Token{UserId: renameOnlyUser.Id, Key: "group-dialect-rename-only-token", Group: "auto"}
			require.NoError(t, renameOnlyToken.SetAutoGroups([]string{"vip"}))
			require.NoError(t, db.Create(&renameOnlyToken).Error)
			renameOnlyPolicyVersion := renameOnlyUser.PolicyVersion
			deleteOnlyUser := User{
				Username: "group-dialect-delete-only-user",
				Password: "unused-password-hash",
				Role:     common.RoleCommonUser,
				Status:   common.UserStatusEnabled,
				Group:    "default",
				AffCode:  "dialect3",
			}
			require.NoError(t, db.Create(&deleteOnlyUser).Error)
			deleteOnlyToken := Token{UserId: deleteOnlyUser.Id, Key: "group-dialect-delete-only-token", Group: "auto"}
			require.NoError(t, deleteOnlyToken.SetAutoGroups([]string{"team"}))
			require.NoError(t, db.Create(&deleteOnlyToken).Error)
			deleteOnlyPolicyVersion := deleteOnlyUser.PolicyVersion
			renameRegistrationCode := Redemption{
				Name: "group-dialect-rename-registration", Key: "00000000000000000000000000000075",
				Type: RedemptionTypeRegistration, TargetGroup: "vip", Status: common.RedemptionCodeStatusEnabled,
			}
			require.NoError(t, db.Create(&renameRegistrationCode).Error)
			disabledRegistrationCode := Redemption{
				Name: "group-dialect-disabled-registration", Key: "00000000000000000000000000000076",
				Type: RedemptionTypeRegistration, TargetGroup: "team", Status: common.RedemptionCodeStatusDisabled,
				ExpiredTime: common.GetTimestamp() - 1,
			}
			require.NoError(t, db.Create(&disabledRegistrationCode).Error)
			issuedPlan := SubscriptionPlan{
				Id: 44, Title: "Dialect snapshot", UpgradeGroup: "vip", DowngradeGroup: "team",
			}
			issuedPlanSnapshot, err := common.Marshal(issuedPlan)
			require.NoError(t, err)
			subscriptionCode := Redemption{
				Name: "group-dialect-subscription", Key: "00000000000000000000000000000079",
				Type: RedemptionTypeSubscription, PlanSnapshot: string(issuedPlanSnapshot),
				Status: common.RedemptionCodeStatusEnabled,
			}
			require.NoError(t, db.Create(&subscriptionCode).Error)
			subscriptionBatch := RedemptionBatch{
				Name: "group-dialect-subscription", Type: RedemptionTypeSubscription,
				PlanSnapshot: string(issuedPlanSnapshot), Count: 1, CreatedAt: common.GetTimestamp(),
			}
			require.NoError(t, db.Create(&subscriptionBatch).Error)
			require.NoError(t, db.Create(&[]Option{
				{Key: "Chats", Value: `[{"Public":"https://public.example"},{"Team only":{"url":"https://team.example","groups":[" team "]}},{"Shared":{"url":"https://shared.example","groups":["vip","team"]}}]`},
				{Key: "prompt_audit.groups", Value: `["team"]`},
				{Key: "prompt_audit.all_groups", Value: "false"},
				{Key: "prompt_audit.mode", Value: "blocking"},
				{Key: "prompt_audit.output_mode", Value: "async_audit"},
			}).Error)
			requestPluginInstances, err := common.Marshal(request_plugin_setting.Instances{{
				ID: "rp_group_dialect", Name: "Dialect policy", Plugin: "request-filter", Enabled: true,
				Groups: []string{"vip", "team"}, Models: []string{}, Config: []byte(`{}`),
			}})
			require.NoError(t, err)
			var requestPluginOption Option
			requestPluginErr := db.Where(commonKeyCol+" = ?", request_plugin_setting.InstancesOption).First(&requestPluginOption).Error
			if errors.Is(requestPluginErr, gorm.ErrRecordNotFound) {
				require.NoError(t, db.Create(&Option{
					Key: request_plugin_setting.InstancesOption, Value: string(requestPluginInstances),
				}).Error)
			} else {
				require.NoError(t, requestPluginErr)
				var instances request_plugin_setting.Instances
				require.NoError(t, common.UnmarshalJsonStr(requestPluginOption.Value, &instances))
				instances = append(instances, request_plugin_setting.Instance{
					ID: "rp_group_dialect", Name: "Dialect policy", Plugin: "request-filter", Enabled: true,
					Groups: []string{"vip", "team"}, Models: []string{}, Config: []byte(`{}`),
				})
				encoded, encodeErr := common.Marshal(instances)
				require.NoError(t, encodeErr)
				require.NoError(t, db.Model(&Option{}).Where(commonKeyCol+" = ?", request_plugin_setting.InstancesOption).Update("value", string(encoded)).Error)
			}

			require.NoError(t, RenameGroup("vip", Group{
				Name:        "premium",
				Description: "Premium users",
				Ratio:       2.5,
				SortOrder:   1,
			}))
			var renamedRouteExecutionTask Task
			require.NoError(t, db.First(&renamedRouteExecutionTask, routeExecutionTask.ID).Error)
			assert.Equal(t, "premium", renamedRouteExecutionTask.PrivateData.RouteExecutionGroup)
			var renamedRegistrationCode Redemption
			require.NoError(t, db.First(&renamedRegistrationCode, renameRegistrationCode.Id).Error)
			assert.Equal(t, "premium", renamedRegistrationCode.TargetGroup)
			var renamedSubscriptionCode Redemption
			require.NoError(t, db.First(&renamedSubscriptionCode, subscriptionCode.Id).Error)
			var renamedPlan SubscriptionPlan
			require.NoError(t, common.UnmarshalJsonStr(renamedSubscriptionCode.PlanSnapshot, &renamedPlan))
			assert.Equal(t, "premium", renamedPlan.UpgradeGroup)
			require.NoError(t, db.First(&subscriptionBatch, subscriptionBatch.Id).Error)
			require.NoError(t, common.UnmarshalJsonStr(subscriptionBatch.PlanSnapshot, &renamedPlan))
			assert.Equal(t, "premium", renamedPlan.UpgradeGroup)
			require.Equal(t, "team", renamedPlan.DowngradeGroup)
			var chats Option
			require.NoError(t, db.First(&chats, commonKeyCol+" = ?", "Chats").Error)
			assert.JSONEq(t, `[{"Public":"https://public.example"},{"Team only":{"url":"https://team.example","groups":[" team "]}},{"Shared":{"url":"https://shared.example","groups":["premium","team"]}}]`, chats.Value)
			require.NoError(t, db.First(&requestPluginOption, commonKeyCol+" = ?", request_plugin_setting.InstancesOption).Error)
			var renamedRequestPluginInstances request_plugin_setting.Instances
			require.NoError(t, common.UnmarshalJsonStr(requestPluginOption.Value, &renamedRequestPluginInstances))
			var renamedDialectInstance *request_plugin_setting.Instance
			for index := range renamedRequestPluginInstances {
				if renamedRequestPluginInstances[index].ID == "rp_group_dialect" {
					renamedDialectInstance = &renamedRequestPluginInstances[index]
					break
				}
			}
			require.NotNil(t, renamedDialectInstance)
			assert.Equal(t, []string{"premium", "team"}, renamedDialectInstance.Groups)
			require.ErrorIs(t, DeleteGroup("team"), ErrGroupHasSubscriptions)
			require.NoError(t, db.Unscoped().Delete(&subscriptionCode).Error)
			require.NoError(t, DeleteGroup("team"))
			require.ErrorIs(t, UpdateGroup(Group{Name: "team", Ratio: 3}), ErrGroupNotFound)
			// Older releases allowed deletion after an active subscription's end
			// time even if the expiration worker had not reconciled its status yet.
			// Such a row must still expire cleanly after its historic group is gone.
			require.NoError(t, db.Model(&UserSubscription{}).Where("id = ?", expiredActiveSubscription.Id).
				Update("status", SubscriptionStatusActive).Error)
			expiredCount, err := ExpireDueSubscriptions(10)
			require.NoError(t, err)
			assert.Equal(t, 1, expiredCount)
			var reconciledSubscription UserSubscription
			require.NoError(t, db.First(&reconciledSubscription, expiredActiveSubscription.Id).Error)
			assert.Equal(t, SubscriptionStatusExpired, reconciledSubscription.Status)
			_, err = AdminDeleteUserSubscription(expiredActiveSubscription.Id)
			require.NoError(t, err, "historical subscription references must not prevent cleanup after its group is deleted")
			limitedSubscriptions := []UserSubscription{
				{UserId: user.Id, Status: SubscriptionStatusActive, EndTime: GetDBTimestamp() - 2},
				{UserId: user.Id, Status: SubscriptionStatusActive, EndTime: GetDBTimestamp() - 1},
			}
			require.NoError(t, db.Create(&limitedSubscriptions).Error)
			expiredCount, err = ExpireDueSubscriptions(1)
			require.NoError(t, err)
			assert.Equal(t, 1, expiredCount, "the expiration batch limit applies even when one user has multiple due subscriptions")
			var limitedExpiredCount int64
			require.NoError(t, db.Model(&UserSubscription{}).
				Where("id IN ? AND status = ?", []int{limitedSubscriptions[0].Id, limitedSubscriptions[1].Id}, SubscriptionStatusExpired).
				Count(&limitedExpiredCount).Error)
			assert.EqualValues(t, 1, limitedExpiredCount)
			var limitedActiveCount int64
			require.NoError(t, db.Model(&UserSubscription{}).
				Where("id IN ? AND status = ?", []int{limitedSubscriptions[0].Id, limitedSubscriptions[1].Id}, SubscriptionStatusActive).
				Count(&limitedActiveCount).Error)
			assert.EqualValues(t, 1, limitedActiveCount)
			require.NoError(t, db.First(&chats, commonKeyCol+" = ?", "Chats").Error)
			assert.JSONEq(t, `[{"Public":"https://public.example"},{"Shared":{"url":"https://shared.example","groups":["premium"]}}]`, chats.Value)
			assert.Equal(t, []map[string]string{{"Public": "https://public.example"}}, setting.GetChats())
			for _, mode := range []string{"prompt_audit.mode", "prompt_audit.output_mode"} {
				var option Option
				require.NoError(t, db.First(&option, commonKeyCol+" = ?", mode).Error)
				assert.Equal(t, "off", option.Value)
			}
			require.NoError(t, db.First(&requestPluginOption, commonKeyCol+" = ?", request_plugin_setting.InstancesOption).Error)
			require.NoError(t, common.UnmarshalJsonStr(requestPluginOption.Value, &renamedRequestPluginInstances))
			var dialectGroups []string
			for _, instance := range renamedRequestPluginInstances {
				if instance.ID == "rp_group_dialect" {
					dialectGroups = instance.Groups
					break
				}
			}
			assert.Equal(t, []string{"premium"}, dialectGroups)
			groups, err := ListGroups()
			require.NoError(t, err)
			require.Len(t, groups, 3)
			assert.Equal(t, []string{"priority", "default", "premium"}, []string{groups[0].Name, groups[1].Name, groups[2].Name})
			history, err := GroupHistoryNames()
			require.NoError(t, err)
			assert.Len(t, history, 3)
			var updatedUser User
			require.NoError(t, db.First(&updatedUser, user.Id).Error)
			assert.Empty(t, updatedUser.Group)
			assert.Empty(t, updatedUser.TopupGroup)
			var updatedToken Token
			require.NoError(t, db.First(&updatedToken, token.Id).Error)
			assert.Equal(t, "team", updatedToken.Group)
			var updatedAutoToken Token
			require.NoError(t, db.First(&updatedAutoToken, autoToken.Id).Error)
			autoGroups, err := updatedAutoToken.GetAutoGroups()
			require.NoError(t, err)
			assert.Empty(t, autoGroups)
			var updatedRenameOnlyUser User
			require.NoError(t, db.First(&updatedRenameOnlyUser, renameOnlyUser.Id).Error)
			assert.Greater(t, updatedRenameOnlyUser.PolicyVersion, renameOnlyPolicyVersion)
			var updatedRenameOnlyToken Token
			require.NoError(t, db.First(&updatedRenameOnlyToken, renameOnlyToken.Id).Error)
			autoGroups, err = updatedRenameOnlyToken.GetAutoGroups()
			require.NoError(t, err)
			assert.Equal(t, []string{"premium"}, autoGroups)
			var updatedDeleteOnlyUser User
			require.NoError(t, db.First(&updatedDeleteOnlyUser, deleteOnlyUser.Id).Error)
			assert.Greater(t, updatedDeleteOnlyUser.PolicyVersion, deleteOnlyPolicyVersion)
			var updatedDeleteOnlyToken Token
			require.NoError(t, db.First(&updatedDeleteOnlyToken, deleteOnlyToken.Id).Error)
			autoGroups, err = updatedDeleteOnlyToken.GetAutoGroups()
			require.NoError(t, err)
			assert.Empty(t, autoGroups)
		})
	}
}

func TestGroupRegistryUpgradeFromLatestReleaseDatabase(t *testing.T) {
	tests := []struct {
		name      string
		env       string
		database  common.DatabaseType
		dialector func(string) gorm.Dialector
	}{
		{name: "sqlite", env: "GROUP_RELEASE_SCHEMA_PATH", database: common.DatabaseTypeSQLite, dialector: sqlite.Open},
		{name: "mysql", env: "GROUP_RELEASE_MYSQL_DSN", database: common.DatabaseTypeMySQL, dialector: mysql.Open},
		{name: "postgres", env: "GROUP_RELEASE_POSTGRES_DSN", database: common.DatabaseTypePostgreSQL, dialector: postgres.Open},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dsn := os.Getenv(test.env)
			if dsn == "" {
				t.Skipf("set %s to run the latest-release upgrade test", test.env)
			}
			previousDB, previousLogDB := DB, LOG_DB
			previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			previousRatios := ratio_setting.GroupRatio2JSONString()
			previousGroupRatios := ratio_setting.GroupGroupRatio2JSONString()
			previousDescriptions := setting.UserUsableGroups2JSONString()
			common.OptionMapRWMutex.Lock()
			previousOptions := maps.Clone(common.OptionMap)
			common.OptionMapRWMutex.Unlock()
			db, err := gorm.Open(test.dialector(dsn), &gorm.Config{})
			require.NoError(t, err)
			t.Cleanup(func() {
				DB, LOG_DB = previousDB, previousLogDB
				common.SetDatabaseTypes(previousMainType, previousLogType)
				initCol()
				require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
				require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(previousGroupRatios))
				require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousDescriptions))
				common.OptionMapRWMutex.Lock()
				common.OptionMap = previousOptions
				common.OptionMapRWMutex.Unlock()
				sqlDB, sqlErr := db.DB()
				if sqlErr == nil {
					_ = sqlDB.Close()
				}
			})
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(test.database, test.database)
			initCol()
			require.NoError(t, migrateDB())
			InitOptionMap()

			groups, err := ListGroups()
			require.NoError(t, err)
			require.Equal(t, []string{"default", "release-team"}, []string{groups[0].Name, groups[1].Name})
			assert.Equal(t, 2.25, groups[1].Ratio)
			assert.Equal(t, "Release Team", groups[1].Description)
			var user User
			require.NoError(t, db.First(&user, 777).Error)
			assert.Equal(t, "release-team", user.Group)
			assert.Equal(t, "release-team", user.TopupGroup)
			memberships, err := GetUserGroups(user.Id)
			require.NoError(t, err)
			assert.Equal(t, []string{"release-team"}, memberships)
			require.NoError(t, migrateDB())
			groups, err = ListGroups()
			require.NoError(t, err)
			assert.Equal(t, []string{"default", "release-team"}, []string{groups[0].Name, groups[1].Name})
		})
	}
}

func TestUpdateOptionsBulkRequiresRegistryForGroupRemoval(t *testing.T) {
	setupGroupRegistryTestDB(t)
	seedGroupRegistryTestGroups(t)

	err := UpdateOptionsBulk(map[string]string{
		"GroupRatio": `{"default":1,"team":3}`,
	})
	require.ErrorIs(t, err, ErrGroupRemovalRequiresRegistry)
	assert.Equal(t, 2.0, ratio_setting.GetGroupRatio("vip"))
	groups, err := ListGroups()
	require.NoError(t, err)
	assert.Len(t, groups, 3)
}

func TestRenameGroupUpdatesLiveReferencesAndSnapshotsTaskRatio(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	previousModelLabSetting := model_lab_setting.GetSettingSnapshot()
	t.Cleanup(func() { require.NoError(t, UpdateModelLabSetting(*previousModelLabSetting)) })
	seedGroupRegistryTestOptions(t, db)
	seedGroupRegistryTestGroups(t)

	user := User{
		Username:   "group-rename-user",
		Password:   "unused-password-hash",
		Role:       common.RoleCommonUser,
		Status:     common.UserStatusEnabled,
		Group:      "vip",
		TopupGroup: "vip",
	}
	require.NoError(t, db.Create(&user).Error)
	manual := true
	other := false
	require.NoError(t, db.Create(&[]UserGroupMembership{
		{UserId: user.Id, GroupName: "vip", SortOrder: 0, Manual: &manual},
		{UserId: user.Id, GroupName: "default", SortOrder: 1, Manual: &other},
	}).Error)

	token := Token{UserId: user.Id, Key: "group-rename-token", Group: "vip", Name: "rename token"}
	require.NoError(t, token.SetAutoGroups([]string{"vip", "default"}))
	require.NoError(t, db.Create(&token).Error)
	channel := Channel{Key: "group-rename-channel", Name: "rename channel", Group: "vip,default", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&Ability{ChannelId: channel.Id, Model: "model", Group: "vip", Enabled: true}).Error)
	route := UserModelRoute{
		UserId:         user.Id,
		SourceModel:    "source",
		TargetModel:    "target",
		PoolName:       "pool",
		ExecutionGroup: "vip",
		Enabled:        true,
	}
	require.NoError(t, db.Create(&route).Error)
	require.NoError(t, db.Create(&[]UserModelRouteGroup{{RouteId: route.Id, GroupName: "vip"}, {RouteId: route.Id, GroupName: "default"}}).Error)
	require.NoError(t, db.Create(&UserModelRouteExecutionGroup{RouteId: route.Id, GroupName: "vip", Position: 0}).Error)
	task := Task{
		TaskID: "group-rename-task", UserId: user.Id, Group: "vip", Status: TaskStatusQueued,
		PrivateData: TaskPrivateData{RouteExecutionGroup: "vip"},
	}
	require.NoError(t, db.Create(&task).Error)
	registrationCode := Redemption{
		Name: "group-rename-registration", Key: "00000000000000000000000000000071",
		Type: RedemptionTypeRegistration, TargetGroup: "vip", Status: common.RedemptionCodeStatusEnabled,
	}
	require.NoError(t, db.Create(&registrationCode).Error)
	registrationBatch := RedemptionBatch{
		Name: "group-rename-registration", Type: RedemptionTypeRegistration,
		TargetGroup: "vip", Count: 1, CreatedAt: common.GetTimestamp(),
	}
	require.NoError(t, db.Create(&registrationBatch).Error)
	issuedPlan := SubscriptionPlan{
		Id: 42, Title: "Issued snapshot", UpgradeGroup: "vip", DowngradeGroup: "default",
	}
	issuedPlanSnapshot, err := common.Marshal(issuedPlan)
	require.NoError(t, err)
	subscriptionCode := Redemption{
		Name: "group-rename-subscription", Key: "00000000000000000000000000000077",
		Type: RedemptionTypeSubscription, PlanSnapshot: string(issuedPlanSnapshot),
		Status: common.RedemptionCodeStatusEnabled,
	}
	require.NoError(t, db.Create(&subscriptionCode).Error)
	subscriptionBatch := RedemptionBatch{
		Name: "group-rename-subscription", Type: RedemptionTypeSubscription,
		PlanSnapshot: string(issuedPlanSnapshot), Count: 1, CreatedAt: common.GetTimestamp(),
	}
	require.NoError(t, db.Create(&subscriptionBatch).Error)
	requestPluginInstances, err := common.Marshal(request_plugin_setting.Instances{{
		ID: "rp_group_rename", Name: "VIP policy", Plugin: "request-filter", Enabled: true,
		Groups: []string{"vip", "default"}, Models: []string{}, Config: []byte(`{}`),
	}})
	require.NoError(t, err)
	modelLabBoardGroups, err := common.Marshal([]string{"vip"})
	require.NoError(t, err)
	modelLabSelfTestGroups, err := common.Marshal([]string{"vip", "default"})
	require.NoError(t, err)
	modelLabTargets, err := common.Marshal([]model_lab_setting.InspectionTarget{{
		PublicID: "group-target", Model: "model", Mode: model_lab_setting.TargetModeGroup,
		Group: "vip", VisibleGroups: []string{"vip", "default"}, Enabled: true,
	}})
	require.NoError(t, err)
	require.NoError(t, db.Create(&[]Option{
		{Key: request_plugin_setting.InstancesOption, Value: string(requestPluginInstances)},
		{Key: model_lab_setting.BoardAllowedGroupsOptionKey, Value: string(modelLabBoardGroups)},
		{Key: model_lab_setting.SelfTestAllowedGroupsOptionKey, Value: string(modelLabSelfTestGroups)},
		{Key: model_lab_setting.InspectionTargetsOptionKey, Value: string(modelLabTargets)},
		{Key: model_lab_setting.JudgeGroupOptionKey, Value: "vip"},
	}).Error)

	require.NoError(t, RenameGroup("vip", Group{Name: " pro ", Description: "Professional", Ratio: 2, SortOrder: 2}))
	assert.Equal(t, 2.0, ratio_setting.GetGroupRatio("pro"))
	assert.False(t, ratio_setting.ContainsGroupRatio(" pro "))

	var updatedUser User
	require.NoError(t, db.First(&updatedUser, user.Id).Error)
	assert.Equal(t, "pro", updatedUser.Group)
	assert.Equal(t, "pro", updatedUser.TopupGroup)
	var memberships []UserGroupMembership
	require.NoError(t, db.Where("user_id = ?", user.Id).Order("sort_order asc").Find(&memberships).Error)
	require.Len(t, memberships, 2)
	assert.Equal(t, []string{"pro", "default"}, []string{memberships[0].GroupName, memberships[1].GroupName})
	require.NotNil(t, memberships[0].Manual)
	assert.True(t, *memberships[0].Manual)

	var updatedToken Token
	require.NoError(t, db.First(&updatedToken, token.Id).Error)
	assert.Equal(t, "pro", updatedToken.Group)
	autoGroups, err := updatedToken.GetAutoGroups()
	require.NoError(t, err)
	assert.Equal(t, []string{"pro", "default"}, autoGroups)
	var updatedChannel Channel
	require.NoError(t, db.First(&updatedChannel, channel.Id).Error)
	assert.Equal(t, []string{"pro", "default"}, updatedChannel.GetGroups())
	var ability Ability
	require.NoError(t, db.Where("channel_id = ? AND model = ?", channel.Id, "model").First(&ability).Error)
	assert.Equal(t, "pro", ability.Group)
	var updatedRoute UserModelRoute
	require.NoError(t, db.First(&updatedRoute, route.Id).Error)
	assert.Equal(t, "pro", updatedRoute.ExecutionGroup)
	var routeGroups []UserModelRouteGroup
	require.NoError(t, db.Where("route_id = ?", route.Id).Order("group_name").Find(&routeGroups).Error)
	assert.Equal(t, []string{"default", "pro"}, []string{routeGroups[0].GroupName, routeGroups[1].GroupName})
	var executionGroups []UserModelRouteExecutionGroup
	require.NoError(t, db.Where("route_id = ?", route.Id).Find(&executionGroups).Error)
	require.Len(t, executionGroups, 1)
	assert.Equal(t, "pro", executionGroups[0].GroupName)

	var updatedTask Task
	require.NoError(t, db.First(&updatedTask, task.ID).Error)
	assert.Equal(t, "pro", updatedTask.Group)
	assert.Equal(t, "pro", updatedTask.PrivateData.RouteExecutionGroup)
	require.NotNil(t, updatedTask.PrivateData.BillingContext)
	assert.True(t, updatedTask.PrivateData.BillingContext.GroupRatioSnapshot)
	assert.Equal(t, 0.7, updatedTask.PrivateData.BillingContext.GroupRatio)
	var updatedRegistrationCode Redemption
	require.NoError(t, db.First(&updatedRegistrationCode, registrationCode.Id).Error)
	assert.Equal(t, "pro", updatedRegistrationCode.TargetGroup)
	var updatedRegistrationBatch RedemptionBatch
	require.NoError(t, db.First(&updatedRegistrationBatch, registrationBatch.Id).Error)
	assert.Equal(t, "pro", updatedRegistrationBatch.TargetGroup)
	var updatedSubscriptionCode Redemption
	require.NoError(t, db.First(&updatedSubscriptionCode, subscriptionCode.Id).Error)
	var updatedIssuedPlan SubscriptionPlan
	require.NoError(t, common.UnmarshalJsonStr(updatedSubscriptionCode.PlanSnapshot, &updatedIssuedPlan))
	assert.Equal(t, "pro", updatedIssuedPlan.UpgradeGroup)
	var updatedSubscriptionBatch RedemptionBatch
	require.NoError(t, db.First(&updatedSubscriptionBatch, subscriptionBatch.Id).Error)
	require.NoError(t, common.UnmarshalJsonStr(updatedSubscriptionBatch.PlanSnapshot, &updatedIssuedPlan))
	assert.Equal(t, "pro", updatedIssuedPlan.UpgradeGroup)

	var ratioOption, topupOption, overrideOption Option
	require.NoError(t, db.First(&ratioOption, commonKeyCol+" = ?", "GroupRatio").Error)
	require.NoError(t, db.First(&topupOption, commonKeyCol+" = ?", "TopupGroupRatio").Error)
	require.NoError(t, db.First(&overrideOption, commonKeyCol+" = ?", "GroupGroupRatio").Error)
	var ratios map[string]float64
	var topupRatios map[string]float64
	var overrides map[string]map[string]float64
	require.NoError(t, common.UnmarshalJsonStr(ratioOption.Value, &ratios))
	require.NoError(t, common.UnmarshalJsonStr(topupOption.Value, &topupRatios))
	require.NoError(t, common.UnmarshalJsonStr(overrideOption.Value, &overrides))
	assert.Equal(t, 2.0, ratios["pro"])
	assert.Equal(t, 1.5, topupRatios["pro"])
	assert.Equal(t, 0.7, overrides["pro"]["pro"])
	assert.NotContains(t, ratios, "vip")
	assert.NotContains(t, overrides, "vip")
	var updatedRequestPluginOption Option
	require.NoError(t, db.First(&updatedRequestPluginOption, commonKeyCol+" = ?", request_plugin_setting.InstancesOption).Error)
	var updatedRequestPluginInstances request_plugin_setting.Instances
	require.NoError(t, common.UnmarshalJsonStr(updatedRequestPluginOption.Value, &updatedRequestPluginInstances))
	require.Len(t, updatedRequestPluginInstances, 1)
	assert.Equal(t, []string{"pro", "default"}, updatedRequestPluginInstances[0].Groups)
	updatedModelLab := model_lab_setting.GetSettingSnapshot()
	assert.Equal(t, []string{"pro"}, updatedModelLab.BoardAllowedGroups)
	assert.Equal(t, []string{"default", "pro"}, updatedModelLab.SelfTestAllowedGroups)
	require.Len(t, updatedModelLab.InspectionTargets, 1)
	assert.Equal(t, "pro", updatedModelLab.InspectionTargets[0].Group)
	assert.Equal(t, []string{"default", "pro"}, updatedModelLab.InspectionTargets[0].VisibleGroups)
	assert.Equal(t, "pro", updatedModelLab.JudgeGroup)
	var history GroupNameHistory
	require.NoError(t, db.First(&history, "old_name = ?", "vip").Error)
	assert.Equal(t, "pro", history.NewName)
}

func TestDeleteGroupBlocksSubscriptionsAndCleansAssignments(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	previousModelLabSetting := model_lab_setting.GetSettingSnapshot()
	t.Cleanup(func() { require.NoError(t, UpdateModelLabSetting(*previousModelLabSetting)) })
	seedGroupRegistryTestOptions(t, db)
	seedGroupRegistryTestGroups(t)
	user := User{Username: "group-delete-user", Password: "unused-password-hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "team", TopupGroup: "team", AffCode: "team1"}
	require.NoError(t, db.Create(&user).Error)
	manual := true
	require.NoError(t, db.Create(&[]UserGroupMembership{
		{UserId: user.Id, GroupName: "team", SortOrder: 0, Manual: &manual},
		{UserId: user.Id, GroupName: "default", SortOrder: 1, Manual: &manual},
	}).Error)
	token := Token{UserId: user.Id, Key: "group-delete-token", Group: "team"}
	require.NoError(t, token.SetAutoGroups([]string{"team"}))
	require.NoError(t, db.Create(&token).Error)
	legacyUser := User{Username: "group-delete-legacy-user", Password: "unused-password-hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "team", AffCode: "team2"}
	require.NoError(t, db.Create(&legacyUser).Error)
	legacyToken := Token{UserId: legacyUser.Id, Key: "group-delete-legacy-token", Group: "team"}
	require.NoError(t, db.Create(&legacyToken).Error)
	autoToken := Token{UserId: user.Id, Key: "group-delete-auto-token", Group: "auto"}
	require.NoError(t, autoToken.SetAutoGroups([]string{"team"}))
	require.NoError(t, db.Create(&autoToken).Error)
	autoOnlyUser := User{Username: "group-delete-auto-only-user", Password: "unused-password-hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "team3"}
	require.NoError(t, db.Create(&autoOnlyUser).Error)
	autoOnlyToken := Token{UserId: autoOnlyUser.Id, Key: "group-delete-auto-only-token", Group: "auto"}
	require.NoError(t, autoOnlyToken.SetAutoGroups([]string{"team"}))
	require.NoError(t, db.Create(&autoOnlyToken).Error)
	initialPolicyVersion := autoOnlyUser.PolicyVersion
	channel := Channel{Key: "group-delete-channel", Name: "delete channel", Group: "team", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	route := UserModelRoute{UserId: user.Id, SourceModel: "source", TargetModel: "target", PoolName: "pool", ExecutionGroup: "team", Enabled: true}
	require.NoError(t, db.Create(&route).Error)
	require.NoError(t, db.Create(&UserModelRouteGroup{RouteId: route.Id, GroupName: "team"}).Error)
	plan := SubscriptionPlan{Title: "Team plan", DurationUnit: SubscriptionDurationMonth, DurationValue: 1, TotalAmount: 100, UpgradeGroup: "team"}
	require.NoError(t, db.Create(&plan).Error)
	registrationCode := Redemption{
		Name: "team-registration", Key: "00000000000000000000000000000072",
		Type: RedemptionTypeRegistration, TargetGroup: "team", Status: common.RedemptionCodeStatusEnabled,
	}
	require.NoError(t, db.Create(&registrationCode).Error)
	issuedPlan := SubscriptionPlan{
		Id: 43, Title: "Team redemption snapshot", UpgradeGroup: "team",
	}
	issuedPlanSnapshot, err := common.Marshal(issuedPlan)
	require.NoError(t, err)
	subscriptionCode := Redemption{
		Name: "team-subscription-redemption", Key: "00000000000000000000000000000078",
		Type: RedemptionTypeSubscription, PlanSnapshot: string(issuedPlanSnapshot),
		Status: common.RedemptionCodeStatusEnabled,
	}
	require.NoError(t, db.Create(&subscriptionCode).Error)
	requestPluginInstances, err := common.Marshal(request_plugin_setting.Instances{{
		ID: "rp_group_delete", Name: "Team policy", Plugin: "request-filter", Enabled: true,
		Groups: []string{"team", "default"}, Models: []string{}, Config: []byte(`{}`),
	}})
	require.NoError(t, err)
	modelLabBoardGroups, err := common.Marshal([]string{"team"})
	require.NoError(t, err)
	modelLabSelfTestGroups, err := common.Marshal([]string{"team"})
	require.NoError(t, err)
	modelLabTargets, err := common.Marshal([]model_lab_setting.InspectionTarget{{
		PublicID: "team-target", Model: "model", Mode: model_lab_setting.TargetModeGroup,
		Group: "team", VisibleGroups: []string{"team"}, Enabled: true,
	}})
	require.NoError(t, err)
	require.NoError(t, db.Create(&[]Option{
		{Key: request_plugin_setting.InstancesOption, Value: string(requestPluginInstances)},
		{Key: model_lab_setting.BoardAllowedGroupsOptionKey, Value: string(modelLabBoardGroups)},
		{Key: model_lab_setting.SelfTestAllowedGroupsOptionKey, Value: string(modelLabSelfTestGroups)},
		{Key: model_lab_setting.InspectionTargetsOptionKey, Value: string(modelLabTargets)},
		{Key: model_lab_setting.JudgeGroupOptionKey, Value: "team"},
	}).Error)

	require.ErrorIs(t, DeleteGroup("team"), ErrGroupHasSubscriptions)
	require.NoError(t, db.Delete(&plan).Error)
	require.ErrorIs(t, DeleteGroup("team"), ErrGroupHasSubscriptions, "unused subscription codes retain snapshot group permissions")
	require.NoError(t, db.Delete(&subscriptionCode).Error)
	registrationCodes := []Redemption{
		registrationCode,
		{
			Name: "team-disabled-registration", Key: "00000000000000000000000000000073",
			Type: RedemptionTypeRegistration, TargetGroup: "team", Status: common.RedemptionCodeStatusDisabled,
		},
		{
			Name: "team-expired-registration", Key: "00000000000000000000000000000074",
			Type: RedemptionTypeRegistration, TargetGroup: "team", Status: common.RedemptionCodeStatusEnabled,
			ExpiredTime: common.GetTimestamp() - 1,
		},
	}
	for index := range registrationCodes {
		if registrationCodes[index].Id == 0 {
			require.NoError(t, db.Create(&registrationCodes[index]).Error)
		}
	}
	plan.UpgradeGroup = ""
	plan.Id = 0
	plan.Title = "Team plan without group reference"
	require.NoError(t, db.Create(&plan).Error)
	subscription := UserSubscription{
		UserId:       user.Id,
		PlanId:       plan.Id,
		Status:       SubscriptionStatusActive,
		EndTime:      GetDBTimestamp() + int64(time.Hour.Seconds()),
		UpgradeGroup: "team",
	}
	require.NoError(t, db.Create(&subscription).Error)
	require.ErrorIs(t, DeleteGroup("team"), ErrGroupHasSubscriptions)
	require.NoError(t, db.Delete(&subscription).Error)
	pausedSubscription := UserSubscription{
		UserId: user.Id, PlanId: plan.Id, Status: SubscriptionStatusPaused,
		EndTime: GetDBTimestamp() - int64(time.Hour.Seconds()), UpgradeGroup: "team",
	}
	require.NoError(t, db.Create(&pausedSubscription).Error)
	require.ErrorIs(t, DeleteGroup("team"), ErrGroupHasSubscriptions, "paused subscriptions must retain their groups so they can resume")
	require.NoError(t, db.Delete(&pausedSubscription).Error)
	registrationBatch := RedemptionBatch{
		Name: "team-registration-batch", Type: RedemptionTypeRegistration, CreatedBy: user.Id,
		CreatedAt: common.GetTimestamp(), Count: 1, TargetGroup: "team",
	}
	require.NoError(t, db.Create(&registrationBatch).Error)

	require.NoError(t, DeleteGroup("team"))
	for _, code := range registrationCodes {
		var updatedCode Redemption
		require.NoError(t, db.First(&updatedCode, code.Id).Error)
		assert.Empty(t, updatedCode.TargetGroup)
	}
	var updatedRegistrationBatch RedemptionBatch
	require.NoError(t, db.First(&updatedRegistrationBatch, registrationBatch.Id).Error)
	assert.Empty(t, updatedRegistrationBatch.TargetGroup)
	var updatedUser User
	require.NoError(t, db.First(&updatedUser, user.Id).Error)
	assert.Equal(t, "default", updatedUser.Group)
	assert.Equal(t, "default", updatedUser.TopupGroup)
	var unchangedToken Token
	require.NoError(t, db.First(&unchangedToken, token.Id).Error)
	assert.Equal(t, "team", unchangedToken.Group)
	autoGroups, err := unchangedToken.GetAutoGroups()
	require.NoError(t, err)
	assert.Empty(t, autoGroups)
	var updatedLegacyToken Token
	require.NoError(t, db.First(&updatedLegacyToken, legacyToken.Id).Error)
	assert.Equal(t, "team", updatedLegacyToken.Group)
	var updatedAutoToken Token
	require.NoError(t, db.First(&updatedAutoToken, autoToken.Id).Error)
	assert.Equal(t, "auto", updatedAutoToken.Group)
	autoGroups, err = updatedAutoToken.GetAutoGroups()
	require.NoError(t, err)
	assert.Empty(t, autoGroups)
	var updatedAutoOnlyUser User
	require.NoError(t, db.First(&updatedAutoOnlyUser, autoOnlyUser.Id).Error)
	assert.Greater(t, updatedAutoOnlyUser.PolicyVersion, initialPolicyVersion)
	var updatedAutoOnlyToken Token
	require.NoError(t, db.First(&updatedAutoOnlyToken, autoOnlyToken.Id).Error)
	autoGroups, err = updatedAutoOnlyToken.GetAutoGroups()
	require.NoError(t, err)
	assert.Empty(t, autoGroups)
	var updatedChannel Channel
	require.NoError(t, db.First(&updatedChannel, channel.Id).Error)
	assert.Empty(t, updatedChannel.GetGroups())
	assert.Equal(t, common.ChannelStatusManuallyDisabled, updatedChannel.Status)
	var updatedRoute UserModelRoute
	require.NoError(t, db.First(&updatedRoute, route.Id).Error)
	assert.False(t, updatedRoute.Enabled)
	assert.Empty(t, updatedRoute.ExecutionGroup)
	var history GroupNameHistory
	require.NoError(t, db.First(&history, "old_name = ?", "team").Error)
	assert.Empty(t, history.NewName)
	var updatedRequestPluginOption Option
	require.NoError(t, db.First(&updatedRequestPluginOption, commonKeyCol+" = ?", request_plugin_setting.InstancesOption).Error)
	var updatedRequestPluginInstances request_plugin_setting.Instances
	require.NoError(t, common.UnmarshalJsonStr(updatedRequestPluginOption.Value, &updatedRequestPluginInstances))
	require.Len(t, updatedRequestPluginInstances, 1)
	assert.Equal(t, []string{"default"}, updatedRequestPluginInstances[0].Groups)
	updatedModelLab := model_lab_setting.GetSettingSnapshot()
	assert.Empty(t, updatedModelLab.BoardAllowedGroups)
	assert.Empty(t, updatedModelLab.SelfTestAllowedGroups)
	assert.Empty(t, updatedModelLab.InspectionTargets)
	assert.Empty(t, updatedModelLab.JudgeGroup)
}

func TestDefaultGroupCanBeRenamedAndDeleted(t *testing.T) {
	setupGroupRegistryTestDB(t)
	seedGroupRegistryTestGroups(t)

	require.NoError(t, RenameGroup("default", Group{Name: "base", Description: "Base", Ratio: 1}))
	require.NoError(t, DeleteGroup("base"))
	groups, err := ListGroups()
	require.NoError(t, err)
	assert.Equal(t, []string{"team", "vip"}, []string{groups[0].Name, groups[1].Name})
	var renamed GroupNameHistory
	require.NoError(t, DB.First(&renamed, "old_name = ?", "default").Error)
	assert.Equal(t, "base", renamed.NewName)
	var deleted GroupNameHistory
	require.NoError(t, DB.First(&deleted, "old_name = ?", "base").Error)
	assert.Empty(t, deleted.NewName)
}

func TestNewUsersUseFirstRegisteredGroupWhenDefaultWasRemoved(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestOptions(t, db)
	seedGroupRegistryTestGroups(t)
	require.NoError(t, DeleteGroup("default"))

	user := User{
		Username: "new-user-without-default", Password: "unused-password-hash",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "newgrp",
	}
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return user.InsertWithTx(tx, 0)
	}))
	assert.Equal(t, "team", user.Group)
	assert.Equal(t, "team", user.TopupGroup)
	assert.Equal(t, []string{"team"}, user.Groups)
}

func TestDeletingLastUserGroupDoesNotRebindTokensOrAutoGroups(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	seedGroupRegistryTestOptions(t, db)
	seedGroupRegistryTestGroups(t)
	user := User{Username: "last-group-user", Password: "unused-password-hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "vip", TopupGroup: "vip", AffCode: "last1"}
	require.NoError(t, db.Create(&user).Error)
	manual := true
	require.NoError(t, db.Create(&UserGroupMembership{UserId: user.Id, GroupName: "vip", Manual: &manual}).Error)
	explicitToken := Token{UserId: user.Id, Key: "last-group-explicit-token", Group: "vip"}
	require.NoError(t, db.Create(&explicitToken).Error)
	autoToken := Token{UserId: user.Id, Key: "last-group-auto-token", Group: "auto"}
	require.NoError(t, autoToken.SetAutoGroups([]string{"vip"}))
	require.NoError(t, db.Create(&autoToken).Error)

	require.NoError(t, DeleteGroup("vip"))
	require.NoError(t, InitializeUserPolicies())
	require.NoError(t, InitializeUserPolicies())
	var unassigned User
	require.NoError(t, db.First(&unassigned, user.Id).Error)
	assert.Empty(t, unassigned.Group)
	assert.Empty(t, unassigned.TopupGroup)
	groups, err := GetUserGroups(user.Id)
	require.NoError(t, err)
	assert.Empty(t, groups)
	var unchangedExplicitToken Token
	require.NoError(t, db.First(&unchangedExplicitToken, explicitToken.Id).Error)
	assert.Equal(t, "vip", unchangedExplicitToken.Group)
	var unchangedAutoToken Token
	require.NoError(t, db.First(&unchangedAutoToken, autoToken.Id).Error)
	assert.Equal(t, "auto", unchangedAutoToken.Group)
	assert.JSONEq(t, `[]`, unchangedAutoToken.AutoGroups, "deleting the last candidate must preserve an explicit fail-closed snapshot")
	autoGroups, err := unchangedAutoToken.GetAutoGroups()
	require.NoError(t, err)
	assert.Empty(t, autoGroups)
}

func TestSnapshotUnfinishedTaskGroupRatioPreservesZero(t *testing.T) {
	db := setupGroupRegistryTestDB(t)
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{}`))
	user := User{Username: "zero-ratio-user", Password: "unused-password-hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "vip"}
	require.NoError(t, db.Create(&user).Error)
	const unfinishedCount = 251
	tasks := make([]Task, unfinishedCount+1)
	for i := range unfinishedCount {
		tasks[i] = Task{TaskID: fmt.Sprintf("zero-ratio-task-%d", i), UserId: user.Id, Group: "vip", Status: TaskStatusQueued}
	}
	tasks[unfinishedCount] = Task{TaskID: "zero-ratio-complete-task", UserId: user.Id, Group: "vip", Status: TaskStatusSuccess}
	require.NoError(t, db.Create(&tasks).Error)

	require.NoError(t, SnapshotUnfinishedTaskGroupRatiosWithTx(db, "vip", 0))
	var updatedTasks []Task
	require.NoError(t, db.Where("status = ?", TaskStatusQueued).Find(&updatedTasks).Error)
	assert.Len(t, updatedTasks, unfinishedCount)
	for i := range updatedTasks {
		require.NotNil(t, updatedTasks[i].PrivateData.BillingContext)
		assert.True(t, updatedTasks[i].PrivateData.BillingContext.GroupRatioSnapshot)
		assert.Zero(t, updatedTasks[i].PrivateData.BillingContext.GroupRatio)
	}
	var completedTask Task
	require.NoError(t, db.Where("task_id = ?", "zero-ratio-complete-task").First(&completedTask).Error)
	assert.Nil(t, completedTask.PrivateData.BillingContext)
}

func TestSnapshotUnfinishedTaskGroupRatioReturnsUserLookupErrors(t *testing.T) {
	tests := []struct {
		name      string
		env       string
		database  common.DatabaseType
		dialector func(string) gorm.Dialector
	}{
		{name: "sqlite", database: common.DatabaseTypeSQLite, dialector: func(_ string) gorm.Dialector {
			return sqlite.Open(filepath.Join(t.TempDir(), "snapshot-user-error.db"))
		}},
		{name: "mysql", env: "TEST_MYSQL_DSN", database: common.DatabaseTypeMySQL, dialector: mysql.Open},
		{name: "postgres", env: "TEST_POSTGRES_DSN", database: common.DatabaseTypePostgreSQL, dialector: postgres.Open},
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
			db := setupGroupRegistryDB(t, test.dialector(dsn), test.database, true)
			user := User{Username: "snapshot-read-error-user", Password: "unused-password-hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "vip"}
			require.NoError(t, db.Create(&user).Error)
			task := Task{TaskID: "snapshot-read-error-task", UserId: user.Id, Group: "vip", Status: TaskStatusQueued}
			require.NoError(t, db.Create(&task).Error)
			require.NoError(t, db.Migrator().DropTable(&User{}))

			err := SnapshotUnfinishedTaskGroupRatiosWithTx(db, "vip", 2)
			require.Error(t, err)
		})
	}
}
