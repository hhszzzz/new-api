package model

import (
	"fmt"
	hostdto "github.com/QuantumNous/new-api/dto"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestChannelValidateSettingsRejectsInvalidHTTPTransport(t *testing.T) {
	tests := []struct {
		name    string
		setting hostdto.ChannelSettings
		wantErr string
	}{
		{
			name:    "auto with shards is valid",
			setting: hostdto.ChannelSettings{HTTPProtocol: "auto", HTTP2ConnectionShards: 4},
		},
		{
			name:    "http1 with shards greater than one rejected",
			setting: hostdto.ChannelSettings{HTTPProtocol: "http1", HTTP2ConnectionShards: 2},
			wantErr: "http2_connection_shards",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := &Channel{}
			channel.SetSetting(tt.setting)
			err := channel.ValidateSettings()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestChannelValidateSettingsValidatesSensitivePromptReplacements(t *testing.T) {
	tests := []struct {
		name     string
		settings hostdto.ChannelOtherSettings
		wantErr  string
	}{
		{
			name: "literal and regex replacements are valid",
			settings: hostdto.ChannelOtherSettings{
				SensitiveWordsReplace: map[string]string{"Claude Code": "Claude"},
				SensitivePatternsReplace: []hostdto.SensitivePromptPatternReplacement{
					{Pattern: `(?i)secret-(\d+)`, Replacement: "token-$1"},
				},
			},
		},
		{
			name: "empty literal source is rejected",
			settings: hostdto.ChannelOtherSettings{
				SensitiveWordsReplace: map[string]string{"": "replacement"},
			},
			wantErr: "empty source",
		},
		{
			name: "invalid regex is rejected",
			settings: hostdto.ChannelOtherSettings{
				SensitivePatternsReplace: []hostdto.SensitivePromptPatternReplacement{
					{Pattern: "(", Replacement: ""},
				},
			},
			wantErr: "pattern is invalid",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := &Channel{}
			channel.SetOtherSettings(tt.settings)
			err := channel.ValidateSettings()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestAdvancedCustomChannelRequiresModelListRouteOnlyWhenUpdateChecksEnabled(t *testing.T) {
	inferenceRoute := hostdto.AdvancedCustomRoute{
		IncomingPath: "/v1/chat/completions",
		UpstreamPath: "/v1/chat/completions",
		Converter:    "none",
	}

	tests := []struct {
		name          string
		checksEnabled bool
		routes        []hostdto.AdvancedCustomRoute
		wantErr       string
	}{
		{
			name:   "legacy channel without discovery route remains valid",
			routes: []hostdto.AdvancedCustomRoute{inferenceRoute},
		},
		{
			name:          "enabled checks require discovery route",
			checksEnabled: true,
			routes:        []hostdto.AdvancedCustomRoute{inferenceRoute},
			wantErr:       hostdto.AdvancedCustomModelListPath,
		},
		{
			name:          "enabled checks accept discovery route",
			checksEnabled: true,
			routes: []hostdto.AdvancedCustomRoute{
				inferenceRoute,
				{
					IncomingPath: hostdto.AdvancedCustomModelListPath,
					UpstreamPath: hostdto.AdvancedCustomModelListPath,
					Converter:    "none",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := &Channel{Type: constant.ChannelTypeAdvancedCustom}
			channel.SetOtherSettings(hostdto.ChannelOtherSettings{
				UpstreamModelUpdateCheckEnabled: tt.checksEnabled,
				AdvancedCustom: &hostdto.AdvancedCustomConfig{
					Routes: tt.routes,
				},
			})

			err := channel.ValidateSettings()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestInferencePresetSettingsAndDatabaseRoundTrip(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "presets.db"))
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
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			table := db.Table("inference_preset_channels").Session(&gorm.Session{})
			require.NoError(t, table.AutoMigrate(&Channel{}))
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable("inference_preset_channels")) })
			var version string
			if dialect == "sqlite" {
				require.NoError(t, db.Raw("select sqlite_version()").Scan(&version).Error)
			} else {
				require.NoError(t, db.Raw("select version()").Scan(&version).Error)
			}
			t.Logf("%s version: %s", dialect, version)
			for _, channelType := range []int{constant.ChannelTypeVLLM, constant.ChannelTypeSGLang} {
				t.Run(fmt.Sprint(channelType), func(t *testing.T) {
					channel := &Channel{Type: channelType, Key: "EMPTY", Name: "inference", Status: common.ChannelStatusEnabled}
					require.NoError(t, channel.ValidateSettings())
					require.NotNil(t, channel.GetOtherSettings().AdvancedCustom)
					require.NoError(t, table.Create(channel).Error)
					for range 2 {
						var loaded Channel
						require.NoError(t, table.First(&loaded, channel.Id).Error)
						assert.Equal(t, channelType, loaded.Type)
						assert.Empty(t, loaded.OtherSettings)
						defaults := loaded.GetOtherSettings().AdvancedCustom
						require.NotNil(t, defaults)
						assert.True(t, defaults.SupportsPath("/v1/messages"))
						assert.Empty(t, loaded.OtherSettings, "reading defaults must not rewrite saved settings")
						defaults.Routes[0].UpstreamPath = "/changed-locally"
						assert.Equal(t, "/v1/chat/completions", loaded.GetOtherSettings().AdvancedCustom.Routes[0].UpstreamPath)
					}
					soupAfterMs := 0
					settings := hostdto.ChannelOtherSettings{
						AdmissionControl: &hostdto.ChannelAdmissionControl{
							WaitTimeoutMs:       45_000,
							HeartbeatIntervalMs: 5_000,
							MaxWaitingTotal:     30,
							MaxWaitingPerUser:   6,
							SoupMode:            hostdto.ChannelAdmissionSoupModeRatio,
							SoupAfterMs:         &soupAfterMs,
							SoupIntervalMs:      15_000,
							SoupRatioPercent:    25,
							RetryAfterSeconds:   30,
						},
						AdvancedCustom: &hostdto.AdvancedCustomConfig{Routes: []hostdto.AdvancedCustomRoute{{IncomingPath: "/v1/chat/completions", UpstreamPath: "/custom/chat", Models: []string{"allowed"}, Auth: &hostdto.AdvancedCustomRouteAuth{Type: "none"}}}},
					}
					channel.SetOtherSettings(settings)
					require.NoError(t, channel.ValidateSettings())
					require.NoError(t, table.Save(channel).Error)
					for range 2 {
						var loaded Channel
						require.NoError(t, table.First(&loaded, channel.Id).Error)
						actual := loaded.GetOtherSettings().AdvancedCustom
						admission := loaded.GetOtherSettings().AdmissionControl
						require.NotNil(t, admission)
						require.NotNil(t, admission.SoupAfterMs)
						assert.Equal(t, 45_000, admission.WaitTimeoutMs)
						assert.Equal(t, hostdto.ChannelAdmissionSoupModeRatio, admission.SoupMode)
						assert.Zero(t, *admission.SoupAfterMs)
						require.Equal(t, common.GetAdvancedCustomPreset(channelType), actual, "named channels must ignore editable advanced_custom overrides")
						assert.Equal(t, channel.OtherSettings, loaded.OtherSettings)
						for _, tc := range []struct {
							path, model string
							allowed     bool
						}{
							{"/v1/chat/completions", "allowed", true},
							{"/v1/chat/completions", "other", true},
							{"/v1/messages", "allowed", true},
							{"/v1/images/generations", "allowed", false},
						} {
							ok, _ := ChannelSatisfiesFilters(&loaded, tc.model, []hostdto.ChannelFilter{{Kind: hostdto.FilterRequestPath, RequestPath: tc.path}})
							assert.Equal(t, tc.allowed, ok)
						}
						endpoints := getPricingEndpointTypesForAbility(AbilityWithChannel{ChannelType: channelType, Ability: Ability{Model: "allowed", ChannelId: loaded.Id}}, map[int]*hostdto.AdvancedCustomConfig{loaded.Id: actual})
						expectedEndpoints := []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse, constant.EndpointTypeAnthropic, constant.EndpointTypeEmbeddings}
						if channelType == constant.ChannelTypeSGLang {
							expectedEndpoints = append(expectedEndpoints, constant.EndpointTypeJinaRerank)
						}
						assert.ElementsMatch(t, expectedEndpoints, endpoints)
					}
				})
			}
		})
	}
}

func TestChannelUpstreamModelStateDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "channel-state.db"))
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
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			var version string
			versionQuery := "select version()"
			if dialect == "sqlite" {
				versionQuery = "select sqlite_version()"
			}
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			previousDB := DB
			DB = db
			t.Cleanup(func() {
				DB = previousDB
				require.NoError(t, sqlDB.Close())
			})

			for range 2 {
				require.NoError(t, DB.AutoMigrate(&ChannelUpstreamModelStateRecord{}))
			}
			channelID := int(time.Now().UnixNano()%1_000_000_000) + 1_000_000_000
			t.Cleanup(func() {
				_ = DB.Where("channel_id = ?", channelID).Delete(&ChannelUpstreamModelStateRecord{}).Error
			})
			channel := &Channel{Id: channelID, OtherSettings: `{"upstream_model_update_check_enabled":true,"upstream_model_update_last_check_time":123,"upstream_model_update_last_detected_models":["legacy-model"]}`}
			legacyState := GetChannelUpstreamModelState(channel)
			assert.Equal(t, int64(123), legacyState.LastCheckTime)
			assert.Equal(t, []string{"legacy-model"}, legacyState.LastDetectedModels)
			require.NoError(t, MigrateLegacyChannelUpstreamModelState(channel))
			editedChannel := &Channel{Id: channelID, OtherSettings: `{"allow_speed":true,"future_setting":{"enabled":true},"upstream_model_update_last_check_time":999}`}
			require.NoError(t, StripLegacyChannelUpstreamModelStateFields(editedChannel))
			assert.NotContains(t, editedChannel.OtherSettings, "upstream_model_update_last_check_time")
			assert.Contains(t, editedChannel.OtherSettings, `"future_setting":{"enabled":true}`)
			assert.Equal(t, legacyState, GetChannelUpstreamModelState(editedChannel))

			persistedState := hostdto.ChannelUpstreamModelState{
				LastCheckTime: 456, LastDetectedModels: []string{"new-model"}, LastRemovedModels: []string{"old-model"},
			}
			require.NoError(t, SaveChannelUpstreamModelState(channelID, persistedState))
			assert.Equal(t, persistedState, GetChannelUpstreamModelState(channel))
			require.NoError(t, HydrateChannelUpstreamModelSettingsForResponse([]*Channel{channel}))
			var responseSettings struct {
				hostdto.ChannelOtherSettings
				hostdto.ChannelUpstreamModelState
			}
			require.NoError(t, common.UnmarshalJsonStr(channel.OtherSettings, &responseSettings))
			assert.Equal(t, persistedState, responseSettings.ChannelUpstreamModelState)
		})
	}
}
