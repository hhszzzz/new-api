package model

import (
	"fmt"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func useFrontendOptionMigrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB := DB
	previousType := common.MainDatabaseType()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Option{}))
	DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		DB = previousDB
		common.SetMainDatabaseType(previousType)
	})
	return db
}

func requireOptionValue(t *testing.T, db *gorm.DB, key string) string {
	t.Helper()
	var option Option
	require.NoError(t, db.Where(&Option{Key: key}).First(&option).Error)
	return option.Value
}

func requireOptionMissing(t *testing.T, db *gorm.DB, key string) {
	t.Helper()
	var option Option
	assert.ErrorIs(t, db.Where(&Option{Key: key}).First(&option).Error, gorm.ErrRecordNotFound)
}

func TestMigrateRetiredFrontendOptionsMigratesValidValuesIdempotently(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	legacy := []Option{
		{Key: retiredThemeOptionKey, Value: "classic"},
		{Key: "ApiInfo", Value: `[{"url":"https://api.example.com","route":"primary","description":"API","color":"blue"}]`},
		{Key: "Announcements", Value: `[{"content":"maintenance","publishDate":"2026-07-20T00:00:00Z","type":"warning"}]`},
		{Key: "FAQ", Value: `[{"title":"Question","content":"Answer"}]`},
		{Key: "UptimeKumaUrl", Value: "https://status.example.com"},
		{Key: "UptimeKumaSlug", Value: "status"},
	}
	require.NoError(t, db.Create(&legacy).Error)

	require.NoError(t, MigrateRetiredFrontendOptions())
	assert.Equal(t, "default", requireOptionValue(t, db, retiredThemeOptionKey))
	assert.JSONEq(t, legacy[1].Value, requireOptionValue(t, db, "console_setting.api_info"))
	assert.Equal(t, legacy[2].Value, requireOptionValue(t, db, "console_setting.announcements"))
	assert.JSONEq(t, `[{"question":"Question","answer":"Answer"}]`, requireOptionValue(t, db, "console_setting.faq"))
	assert.JSONEq(t, `[{
		"id":1,"categoryName":"old","url":"https://status.example.com","slug":"status","description":""
	}]`, requireOptionValue(t, db, "console_setting.uptime_kuma_groups"))
	for _, key := range []string{"ApiInfo", "Announcements", "FAQ", "UptimeKumaUrl", "UptimeKumaSlug"} {
		requireOptionMissing(t, db, key)
	}

	before, err := AllOption()
	require.NoError(t, err)
	require.NoError(t, MigrateRetiredFrontendOptions())
	after, err := AllOption()
	require.NoError(t, err)
	assert.ElementsMatch(t, before, after)
}

func TestLoadOptionsMigratesNativeRequestPluginInstancesIdempotently(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	previousInstances, err := common.Marshal(request_plugin_setting.GetInstances())
	require.NoError(t, err)
	previousMigrated, err := common.Marshal(request_plugin_setting.GetMigratedPluginKeys())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			request_plugin_setting.InstancesOption:        string(previousInstances),
			request_plugin_setting.LegacyMigrationOption:  string(previousMigrated),
			request_plugin_setting.DefaultMigrationOption: `[]`,
		}))
	})
	require.NoError(t, db.Create(&Option{Key: "client_policy_setting.enabled", Value: "true"}).Error)
	common.OptionMapRWMutex.Lock()
	previous := common.OptionMap
	common.OptionMap = map[string]string{"initialized": "true"}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previous
		common.OptionMapRWMutex.Unlock()
	})

	require.NoError(t, LoadOptionsFromDatabase())
	var count int64
	require.NoError(t, db.Model(&Option{}).Where("key = ?", request_plugin_setting.InstancesOption).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	instances := request_plugin_setting.GetInstances()
	require.Len(t, instances, 8)
	pluginKeys := make([]string, 0, len(instances))
	for _, instance := range instances {
		pluginKeys = append(pluginKeys, instance.Plugin)
	}
	assert.ElementsMatch(t, []string{"protocol-policy", "client-policy", "prompt-audit", "prompt-wordlists", "distribution-risk", "auto-reasoning", "content-moderation", "param-override"}, pluginKeys)
	var marker Option
	require.NoError(t, db.Where(&Option{Key: request_plugin_setting.LegacyMigrationOption}).First(&marker).Error)
	assert.JSONEq(t, `["client-policy","distribution-risk","prompt-audit","prompt-wordlists","protocol-policy"]`, marker.Value)
	var defaultMarker Option
	require.NoError(t, db.Where(&Option{Key: request_plugin_setting.DefaultMigrationOption}).First(&defaultMarker).Error)
	assert.JSONEq(t, `["auto-reasoning","content-moderation","param-override"]`, defaultMarker.Value)
	assert.Equal(t, int64(1), count)
	require.NoError(t, LoadOptionsFromDatabase())
	assert.ElementsMatch(t, []string{"protocol-policy", "client-policy", "prompt-audit", "prompt-wordlists", "distribution-risk"}, request_plugin_setting.GetMigratedPluginKeys())
	require.NoError(t, db.Model(&Option{}).Where("key = ?", request_plugin_setting.InstancesOption).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	require.NoError(t, db.Model(&Option{}).Where("key = ?", request_plugin_setting.InstancesOption).Update("value", "[]").Error)
	require.NoError(t, LoadOptionsFromDatabase())
	assert.Empty(t, request_plugin_setting.GetInstances(), "a deliberately removed migrated instance must stay removed")
}

func TestNativeRequestPluginInstanceMigrationAcrossSQLDialects(t *testing.T) {
	tests := []struct {
		name      string
		env       string
		database  common.DatabaseType
		dialector func(string) gorm.Dialector
	}{
		{name: "sqlite", database: common.DatabaseTypeSQLite, dialector: func(_ string) gorm.Dialector { return sqlite.Open(":memory:") }},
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
			previousDB, previousLogDB := DB, LOG_DB
			previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
			common.OptionMapRWMutex.Lock()
			previousOptions := common.OptionMap
			common.OptionMap = map[string]string{"migration-test": "initialized"}
			common.OptionMapRWMutex.Unlock()
			db, err := gorm.Open(test.dialector(dsn), &gorm.Config{})
			require.NoError(t, err)
			require.NoError(t, db.AutoMigrate(&Option{}))
			require.NoError(t, db.Exec("DELETE FROM options").Error)
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(test.database, test.database)
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = previousDB, previousLogDB
				common.SetDatabaseTypes(previousMain, previousLog)
				common.OptionMapRWMutex.Lock()
				common.OptionMap = previousOptions
				common.OptionMapRWMutex.Unlock()
				if sqlDB, sqlErr := db.DB(); sqlErr == nil {
					_ = sqlDB.Close()
				}
			})
			seedLegacyPolicy := func() {
				require.NoError(t, db.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{
					Key: request_plugin_setting.InstancesOption, Value: "[]",
				}).Error)
				require.NoError(t, db.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{
					Key: request_plugin_setting.LegacyMigrationOption, Value: "[]",
				}).Error)
				require.NoError(t, db.Create(&Option{Key: "client_policy_setting.enabled", Value: "true"}).Error)
			}
			seedLegacyPolicy()
			options, err := AllOption()
			require.NoError(t, err)
			migrated, err := migrateLegacyRequestPluginInstances(options)
			require.NoError(t, err)
			var saved Option
			require.NoError(t, db.Where(&Option{Key: request_plugin_setting.InstancesOption}).First(&saved).Error)
			var instances request_plugin_setting.Instances
			require.NoError(t, common.UnmarshalJsonStr(saved.Value, &instances))
			require.Len(t, instances, 8)
			pluginKeys := make([]string, 0, len(instances))
			for _, instance := range instances {
				pluginKeys = append(pluginKeys, instance.Plugin)
			}
			assert.ElementsMatch(t, []string{"protocol-policy", "client-policy", "prompt-audit", "prompt-wordlists", "distribution-risk", "auto-reasoning", "content-moderation", "param-override"}, pluginKeys)
			for _, instance := range instances[5:] {
				assert.False(t, instance.Enabled)
				assert.True(t, instance.Global)
			}
			require.Len(t, migrated, 4)
			var marker Option
			require.NoError(t, db.Where(&Option{Key: request_plugin_setting.LegacyMigrationOption}).First(&marker).Error)
			var migratedKeys []string
			require.NoError(t, common.UnmarshalJsonStr(marker.Value, &migratedKeys))
			assert.Len(t, migratedKeys, 5)
			var defaultMarker Option
			require.NoError(t, db.Where(&Option{Key: request_plugin_setting.DefaultMigrationOption}).First(&defaultMarker).Error)
			var defaultMigratedKeys []string
			require.NoError(t, common.UnmarshalJsonStr(defaultMarker.Value, &defaultMigratedKeys))
			assert.ElementsMatch(t, []string{"auto-reasoning", "content-moderation", "param-override"}, defaultMigratedKeys)

			// A database with no saved settings still installs the default request
			// plugin instances on first initialization.
			require.NoError(t, db.Exec("DELETE FROM options").Error)
			_, err = migrateLegacyRequestPluginInstances(nil)
			require.NoError(t, err)
			require.NoError(t, db.Where(&Option{Key: request_plugin_setting.InstancesOption}).First(&saved).Error)
			require.NoError(t, common.UnmarshalJsonStr(saved.Value, &instances))
			assert.Len(t, instances, 8)

			// A deleted built-in stays deleted once the migration marker exists.
			require.NoError(t, db.Model(&Option{}).Where(&Option{Key: request_plugin_setting.InstancesOption}).Update("value", "[]").Error)
			options, err = AllOption()
			require.NoError(t, err)
			_, err = migrateLegacyRequestPluginInstances(options)
			require.NoError(t, err)
			require.NoError(t, db.Where(&Option{Key: request_plugin_setting.InstancesOption}).First(&saved).Error)
			assert.JSONEq(t, "[]", saved.Value, "a prior migration must not recreate an instance removed by an administrator")
		})
	}
}

func TestLegacyConsoleListMigrationCapsAPIInfoAndFAQ(t *testing.T) {
	apiInfo := make([]map[string]any, 51)
	faq := make([]map[string]any, 51)
	for i := range apiInfo {
		apiInfo[i] = map[string]any{
			"url":         fmt.Sprintf("https://api-%d.example.com", i),
			"route":       fmt.Sprintf("route-%d", i),
			"description": "API",
			"color":       "blue",
		}
		faq[i] = map[string]any{"title": fmt.Sprintf("Question %d", i), "content": "Answer"}
	}
	apiBytes, err := common.Marshal(apiInfo)
	require.NoError(t, err)
	faqBytes, err := common.Marshal(faq)
	require.NoError(t, err)

	migratedAPI, err := transformLegacyAPIInfo(string(apiBytes))
	require.NoError(t, err)
	migratedFAQ, err := transformLegacyFAQ(string(faqBytes))
	require.NoError(t, err)
	var apiResult []map[string]any
	require.NoError(t, common.UnmarshalJsonStr(migratedAPI, &apiResult))
	var faqResult []map[string]any
	require.NoError(t, common.UnmarshalJsonStr(migratedFAQ, &faqResult))
	assert.Len(t, apiResult, 50)
	assert.Len(t, faqResult, 50)
}

func TestMigrateRetiredFrontendOptionsPreservesMalformedValuesAndContinues(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	legacy := []Option{
		{Key: "ApiInfo", Value: `{invalid`},
		{Key: "FAQ", Value: `[{"question":"Question","answer":"Answer"}]`},
		{Key: "UptimeKumaUrl", Value: "https://status.example.com"},
	}
	require.NoError(t, db.Create(&legacy).Error)

	require.NoError(t, MigrateRetiredFrontendOptions())
	assert.Equal(t, `{invalid`, requireOptionValue(t, db, "ApiInfo"))
	requireOptionMissing(t, db, "console_setting.api_info")
	requireOptionMissing(t, db, "FAQ")
	assert.JSONEq(t, legacy[1].Value, requireOptionValue(t, db, "console_setting.faq"))
	assert.Equal(t, "https://status.example.com", requireOptionValue(t, db, "UptimeKumaUrl"))
	requireOptionMissing(t, db, "console_setting.uptime_kuma_groups")
}

func TestMigrateRetiredFrontendOptionsPreservesMixedInvalidFAQ(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	legacyFAQ := `[{"question":"Valid question","answer":"Valid answer"},{"question":"Missing answer"}]`
	require.NoError(t, db.Create(&Option{Key: "FAQ", Value: legacyFAQ}).Error)

	require.NoError(t, MigrateRetiredFrontendOptions())
	assert.Equal(t, legacyFAQ, requireOptionValue(t, db, "FAQ"))
	requireOptionMissing(t, db, "console_setting.faq")
}

func TestMigrateRetiredFrontendOptionsKeepsAuthoritativeTargets(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	options := []Option{
		{Key: "ApiInfo", Value: `{invalid`},
		{Key: "console_setting.api_info", Value: `[{"url":"https://new.example.com"}]`},
		{Key: "UptimeKumaUrl", Value: "https://old.example.com"},
		{Key: "UptimeKumaSlug", Value: "old"},
		{Key: "console_setting.uptime_kuma_groups", Value: `[{"url":"https://new.example.com"}]`},
	}
	require.NoError(t, db.Create(&options).Error)

	require.NoError(t, MigrateRetiredFrontendOptions())
	assert.Equal(t, options[1].Value, requireOptionValue(t, db, "console_setting.api_info"))
	assert.Equal(t, options[4].Value, requireOptionValue(t, db, "console_setting.uptime_kuma_groups"))
	for _, key := range []string{"ApiInfo", "UptimeKumaUrl", "UptimeKumaSlug"} {
		requireOptionMissing(t, db, key)
	}
}

func TestMigrateRetiredFrontendOptionsKeepsEmptyAuthoritativeTargets(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	options := []Option{
		{Key: "ApiInfo", Value: `[{"url":"https://old.example.com"}]`},
		{Key: "console_setting.api_info", Value: ""},
		{Key: "UptimeKumaUrl", Value: "https://old.example.com"},
		{Key: "UptimeKumaSlug", Value: "old"},
		{Key: "console_setting.uptime_kuma_groups", Value: ""},
	}
	require.NoError(t, db.Create(&options).Error)

	require.NoError(t, MigrateRetiredFrontendOptions())
	assert.Empty(t, requireOptionValue(t, db, "console_setting.api_info"))
	assert.Empty(t, requireOptionValue(t, db, "console_setting.uptime_kuma_groups"))
	for _, key := range []string{"ApiInfo", "UptimeKumaUrl", "UptimeKumaSlug"} {
		requireOptionMissing(t, db, key)
	}
}

func TestRetiredThemeOptionIsPersistedButNotPublished(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	previousMap := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previousMap })
	common.OptionMap = map[string]string{}

	require.NoError(t, UpdateOption(retiredThemeOptionKey, "default"))
	assert.Equal(t, "default", requireOptionValue(t, db, retiredThemeOptionKey))
	_, published := common.OptionMap[retiredThemeOptionKey]
	assert.False(t, published)
}
