package model

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestMigrateContentModeration(t *testing.T) {
	t.Run("no-op on empty database or without content-moderation instances", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		require.NoError(t, db.AutoMigrate(&SystemTask{}))

		require.NoError(t, MigrateContentModeration())
		assert.Zero(t, optionsRevision(t))

		otherOnly := `[{"id":"rp_1","name":"Redact","plugin":"request-redact","enabled":true,"global":true,"groups":[],"models":[],"config":{}}]`
		require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: otherOnly}).Error)
		require.NoError(t, MigrateContentModeration())
		assert.Zero(t, optionsRevision(t))
		assert.Equal(t, otherOnly, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
	})

	t.Run("migrates enabled instance and is idempotent on rerun", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		require.NoError(t, db.AutoMigrate(&SystemTask{}))

		instances := `[
			{"id":"rp_keep","name":"Redact","plugin":"request-redact","enabled":true,"global":true,"groups":[],"models":[],"config":{}},
			{"id":"rp_mod1","name":"OpenAI Mod","plugin":"content-moderation","enabled":true,"global":false,"groups":["vip","beta"],"models":[],"config":{
				"url":"https://api.openai.com/v1/moderations",
				"apiKey":"sk-mod-secret",
				"model":"omni-moderation-latest",
				"scope":"all_user",
				"images":false,
				"categories":["violence","sexual/minors","hate"],
				"replies":true
			}}
		]`
		require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: instances}).Error)

		require.NoError(t, MigrateContentModeration())

		// Only the non-moderation instance remains.
		var remaining []request_plugin_setting.Instance
		require.NoError(t, common.UnmarshalJsonStr(requireOptionValue(t, db, request_plugin_setting.InstancesOption), &remaining))
		require.Len(t, remaining, 1)
		assert.Equal(t, "rp_keep", remaining[0].ID)

		// Endpoints migrated with normalized base URL, moderation protocol, and input+output directions.
		var endpoints []prompt_audit_setting.Endpoint
		require.NoError(t, common.UnmarshalJsonStr(requireOptionValue(t, db, "prompt_audit.endpoints_secret"), &endpoints))
		require.Len(t, endpoints, 1)
		assert.Equal(t, prompt_audit_setting.EndpointProtocolModeration, endpoints[0].Protocol)
		assert.Equal(t, "OpenAI Mod", endpoints[0].Name)
		assert.Equal(t, "https://api.openai.com/v1", endpoints[0].BaseURL)
		assert.Equal(t, "sk-mod-secret", endpoints[0].Token)
		assert.Equal(t, "omni-moderation-latest", endpoints[0].Model)
		assert.Equal(t, prompt_audit_setting.EndpointPurposeClassify, endpoints[0].Purpose)
		assert.Equal(t, []string{"input", "output"}, endpoints[0].Directions)
		assert.True(t, endpoints[0].Enabled)

		assert.Equal(t, prompt_audit_setting.ModeBlocking, requireOptionValue(t, db, "prompt_audit.mode"))
		assert.Equal(t, prompt_audit_setting.ModeBlocking, requireOptionValue(t, db, "prompt_audit.output_mode"))
		assert.Equal(t, "false", requireOptionValue(t, db, "prompt_audit.blocking_latest_turn_only"))
		assert.Equal(t, "false", requireOptionValue(t, db, "prompt_audit.inspect_images"))
		assert.Equal(t, "false", requireOptionValue(t, db, "prompt_audit.all_groups"))

		var groups []string
		require.NoError(t, common.UnmarshalJsonStr(requireOptionValue(t, db, "prompt_audit.groups"), &groups))
		assert.Equal(t, []string{"vip", "beta"}, groups)

		var cats []string
		require.NoError(t, common.UnmarshalJsonStr(requireOptionValue(t, db, "prompt_audit.enabled_categories"), &cats))
		assert.Equal(t, []string{"violent", "sexual_content_or_sexual_acts", "unethical_acts"}, cats)

		rev := optionsRevision(t)
		assert.NotZero(t, rev)

		// Second call is an exact no-op.
		require.NoError(t, MigrateContentModeration())
		assert.Equal(t, rev, optionsRevision(t))
	})

	t.Run("disabled instances are retired without enabling prompt_audit", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		require.NoError(t, db.AutoMigrate(&SystemTask{}))

		instances := `[
			{"id":"rp_off","name":"Disabled Mod","plugin":"content-moderation","enabled":false,"global":true,"groups":[],"models":[],"config":{"url":"not-a-url"}}
		]`
		require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: instances}).Error)

		require.NoError(t, MigrateContentModeration())
		assert.Equal(t, "[]", requireOptionValue(t, db, request_plugin_setting.InstancesOption))
		requireOptionMissing(t, db, "prompt_audit.endpoints_secret")
		requireOptionMissing(t, db, "prompt_audit.mode")
	})

	t.Run("invalid enabled URL leaves the legacy instance intact", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		require.NoError(t, db.AutoMigrate(&SystemTask{}))

		instances := `[{"id":"rp_bad","name":"Bad URL","plugin":"content-moderation","enabled":true,"global":true,"groups":[],"models":[],"config":{"url":"not-a-url"}}]`
		require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: instances}).Error)

		err := MigrateContentModeration()
		require.ErrorContains(t, err, "invalid endpoint URL")
		assert.Equal(t, instances, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
		requireOptionMissing(t, db, "prompt_audit.endpoints_secret")
		assert.Zero(t, optionsRevision(t))
	})

	t.Run("existing global prompt-audit scope is not widened to a legacy group scope", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		require.NoError(t, db.AutoMigrate(&SystemTask{}))

		instances := `[{"id":"rp_group","name":"Group Mod","plugin":"content-moderation","enabled":true,"global":false,"groups":["vip"],"models":[],"config":{"url":"https://api.openai.com/v1/moderations"}}]`
		endpoints := `[{"id":"guard-1","protocol":"qwen3guard","name":"Guard","base_url":"https://guard.example.com/v1","model":"sileader/qwen3guard:0.6b","timeout_ms":3000,"input_limit":4000,"concurrency":8,"enabled":true,"purpose":"classify","directions":["input"]}]`
		require.NoError(t, db.Create(&[]Option{
			{Key: request_plugin_setting.InstancesOption, Value: instances},
			{Key: "prompt_audit.mode", Value: prompt_audit_setting.ModeBlocking},
			{Key: "prompt_audit.all_groups", Value: "true"},
			{Key: "prompt_audit.endpoints_secret", Value: endpoints},
		}).Error)

		err := MigrateContentModeration()
		require.ErrorContains(t, err, "scope differs")
		assert.Equal(t, instances, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
		assert.Equal(t, endpoints, requireOptionValue(t, db, "prompt_audit.endpoints_secret"))
		assert.Equal(t, "true", requireOptionValue(t, db, "prompt_audit.all_groups"))
		assert.Zero(t, optionsRevision(t))
	})

	t.Run("model and distinct group scopes are rejected", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			instances string
			want      string
		}{
			{
				name:      "model filter",
				instances: `[{"id":"rp_model","name":"Model Mod","plugin":"content-moderation","enabled":true,"global":true,"groups":[],"models":["gpt-4o"],"config":{"url":"https://api.openai.com/v1/moderations"}}]`,
				want:      "model filter",
			},
			{
				name: "different groups",
				instances: `[
					{"id":"rp_vip","name":"VIP Mod","plugin":"content-moderation","enabled":true,"global":false,"groups":["vip"],"models":[],"config":{"url":"https://one.example.com/v1/moderations"}},
					{"id":"rp_beta","name":"Beta Mod","plugin":"content-moderation","enabled":true,"global":false,"groups":["beta"],"models":[],"config":{"url":"https://two.example.com/v1/moderations"}}
				]`,
				want: "different group scopes",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				db := useFrontendOptionMigrationDB(t)
				require.NoError(t, db.AutoMigrate(&SystemTask{}))
				require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: tc.instances}).Error)

				err := MigrateContentModeration()
				require.ErrorContains(t, err, tc.want)
				assert.Equal(t, tc.instances, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
				requireOptionMissing(t, db, "prompt_audit.endpoints_secret")
				assert.Zero(t, optionsRevision(t))
			})
		}
	})

	t.Run("coexists with existing prompt_audit config and deduplicates matching endpoints", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		require.NoError(t, db.AutoMigrate(&SystemTask{}))

		existingEndpoints := `[{"id":"guard-1","protocol":"qwen3guard","name":"Guard","base_url":"https://guard.example.com/v1","model":"sileader/qwen3guard:0.6b","timeout_ms":3000,"input_limit":4000,"concurrency":8,"enabled":true,"purpose":"classify","directions":["input"]},{"id":"mod-existing","protocol":"moderation","name":"Existing Mod","base_url":"https://api.openai.com/v1","model":"omni-moderation-latest","timeout_ms":3000,"input_limit":4000,"concurrency":8,"enabled":true,"purpose":"classify","directions":["input"]}]`
		require.NoError(t, db.Create(&Option{Key: "prompt_audit.mode", Value: prompt_audit_setting.ModeAsyncAudit}).Error)
		require.NoError(t, db.Create(&Option{Key: "prompt_audit.endpoints_secret", Value: existingEndpoints}).Error)
		require.NoError(t, db.Create(&Option{Key: "prompt_audit.enabled_categories", Value: `["jailbreak"]`}).Error)

		instances := `[
			{"id":"rp_dup","name":"Dup Mod","plugin":"content-moderation","enabled":true,"global":true,"groups":[],"models":[],"config":{"url":"https://api.openai.com/v1/moderations","model":"omni-moderation-latest","categories":["violence"]}},
			{"id":"rp_new","name":"Extra Mod","plugin":"content-moderation","enabled":true,"global":true,"groups":[],"models":[],"config":{"url":"https://mod2.example.com","model":"text-moderation-latest","categories":["illicit"]}}
		]`
		require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: instances}).Error)

		require.NoError(t, MigrateContentModeration())

		// Existing async_audit mode is preserved (not overwritten to blocking).
		assert.Equal(t, prompt_audit_setting.ModeAsyncAudit, requireOptionValue(t, db, "prompt_audit.mode"))

		// Existing endpoints preserved + duplicate skipped + new endpoint appended.
		var endpoints []prompt_audit_setting.Endpoint
		require.NoError(t, common.UnmarshalJsonStr(requireOptionValue(t, db, "prompt_audit.endpoints_secret"), &endpoints))
		require.Len(t, endpoints, 3)
		assert.Equal(t, "guard-1", endpoints[0].ID)
		assert.Equal(t, "mod-existing", endpoints[1].ID)
		assert.Equal(t, "https://mod2.example.com/v1", endpoints[2].BaseURL)
		assert.Equal(t, "text-moderation-latest", endpoints[2].Model)

		// Existing custom categories unioned with migrated categories.
		var cats []string
		require.NoError(t, common.UnmarshalJsonStr(requireOptionValue(t, db, "prompt_audit.enabled_categories"), &cats))
		assert.Equal(t, []string{"jailbreak", "violent", "non_violent_illegal_acts"}, cats)
	})
}

func TestEnsureNoEnabledLegacyContentModeration(t *testing.T) {
	t.Run("enabled legacy instance blocks startup without changing options", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		instances := `[{"id":"rp_mod","name":"Mod","plugin":"content-moderation","enabled":true,"global":true,"groups":[],"models":[],"config":{}}]`
		require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: instances}).Error)

		err := EnsureNoEnabledLegacyContentModeration()
		require.ErrorContains(t, err, "a master node must migrate them")
		assert.Equal(t, instances, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
	})

	t.Run("disabled legacy instance passes", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		instances := `[{"id":"rp_mod","name":"Mod","plugin":"content-moderation","enabled":false,"global":true,"groups":[],"models":[],"config":{"url":"not-a-url"}}]`
		require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: instances}).Error)

		require.NoError(t, EnsureNoEnabledLegacyContentModeration())
		assert.Equal(t, instances, requireOptionValue(t, db, request_plugin_setting.InstancesOption))
	})

	t.Run("no legacy instance passes", func(t *testing.T) {
		db := useFrontendOptionMigrationDB(t)
		require.NoError(t, EnsureNoEnabledLegacyContentModeration())
		requireOptionMissing(t, db, request_plugin_setting.InstancesOption)
	})
}

func TestMigrateContentModerationConfiguredDatabases(t *testing.T) {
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

			prefix := fmt.Sprintf("cm_%x_", time.Now().UnixNano())
			db, err := gorm.Open(test.dialector(dsn), &gorm.Config{
				NamingStrategy: schema.NamingStrategy{TablePrefix: prefix},
			})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)

			previousDB := DB
			previousMainType := common.MainDatabaseType()
			DB = db
			common.SetDatabaseTypes(test.dbType, common.LogDatabaseType())
			initCol()
			t.Cleanup(func() {
				_ = db.Migrator().DropTable(&Option{}, &SystemTask{})
				DB = previousDB
				common.SetDatabaseTypes(previousMainType, common.LogDatabaseType())
				initCol()
				_ = sqlDB.Close()
			})

			var databaseVersion string
			require.NoError(t, db.Raw("SELECT VERSION()").Scan(&databaseVersion).Error)
			t.Logf("%s version: %s", test.name, databaseVersion)

			require.NoError(t, db.AutoMigrate(&Option{}, &SystemTask{}))
			// Fresh DB: double-run idempotency with no rows.
			require.NoError(t, MigrateContentModeration())
			require.NoError(t, MigrateContentModeration())
			assert.Zero(t, optionsRevision(t))

			// Upgrade DB with existing content-moderation + request-redact instances.
			instances := `[
				{"id":"rp_keep","name":"Redact","plugin":"request-redact","enabled":true,"global":true,"groups":[],"models":[],"config":{}},
				{"id":"rp_mod","name":"Mod","plugin":"content-moderation","enabled":true,"global":true,"groups":[],"models":[],"config":{"url":"https://api.openai.com/v1/moderations","apiKey":"sk-db","replies":true}}
			]`
			require.NoError(t, db.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: instances}).Error)

			require.NoError(t, MigrateContentModeration())
			rev := optionsRevision(t)
			assert.NotZero(t, rev)

			var remaining []request_plugin_setting.Instance
			require.NoError(t, common.UnmarshalJsonStr(requireOptionValue(t, db, request_plugin_setting.InstancesOption), &remaining))
			require.Len(t, remaining, 1)
			assert.Equal(t, "rp_keep", remaining[0].ID)

			var endpoints []prompt_audit_setting.Endpoint
			require.NoError(t, common.UnmarshalJsonStr(requireOptionValue(t, db, "prompt_audit.endpoints_secret"), &endpoints))
			require.Len(t, endpoints, 1)
			assert.Equal(t, prompt_audit_setting.EndpointProtocolModeration, endpoints[0].Protocol)
			assert.Equal(t, "https://api.openai.com/v1", endpoints[0].BaseURL)
			assert.Equal(t, []string{"input", "output"}, endpoints[0].Directions)
			assert.Equal(t, prompt_audit_setting.ModeBlocking, requireOptionValue(t, db, "prompt_audit.mode"))
			assert.Equal(t, prompt_audit_setting.ModeBlocking, requireOptionValue(t, db, "prompt_audit.output_mode"))

			// Second run after migration is strictly idempotent.
			require.NoError(t, MigrateContentModeration())
			assert.Equal(t, rev, optionsRevision(t))
		})
	}
}
