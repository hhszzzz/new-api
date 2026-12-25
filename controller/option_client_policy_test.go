package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/clientpolicy"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupClientPolicyOptionControllerTest(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupModelPricingOptionControllerTest(t)
	previous := *operation_setting.GetClientPolicySettingSnapshot()
	require.NoError(t, operation_setting.PublishClientPolicySetting(operation_setting.ClientPolicySetting{}))
	t.Cleanup(func() {
		require.NoError(t, operation_setting.PublishClientPolicySetting(previous))
	})
	return db
}

func performClientPolicyOptionUpdate(t *testing.T, body any) map[string]any {
	t.Helper()
	payload, err := common.Marshal(body)
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/option/client-policy",
		bytes.NewReader(payload),
	)

	UpdateClientPolicyOptions(context)

	var response map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func requireClientPolicyOptionValue(t *testing.T, db *gorm.DB, key string) string {
	t.Helper()
	var option model.Option
	require.NoError(t, db.First(&option, "key = ?", key).Error)
	return option.Value
}

func TestUpdateOptionValidatesClientGroupPolicies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body, err := common.Marshal(map[string]interface{}{
		"key":   "client_policy_setting.group_policies",
		"value": `{"default":{"mode":"sometimes","clients":["codex"]}}`,
	})
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/option", bytes.NewReader(body))

	UpdateOption(context)

	var response map[string]interface{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, false, response["success"])
	assert.Contains(t, response["message"], "invalid client policy mode")
}

func TestRequestPluginMigrationMarkerIsHiddenAndReadOnly(t *testing.T) {
	previousOptions := common.OptionMap
	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{
		request_plugin_setting.InstancesOption:       `[]`,
		request_plugin_setting.LegacyMigrationOption: `[]`,
		"SystemName": "Gateway",
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/option", nil)
	GetOptions(context)
	assert.NotContains(t, recorder.Body.String(), request_plugin_setting.InstancesOption)
	assert.NotContains(t, recorder.Body.String(), request_plugin_setting.LegacyMigrationOption)
	assert.NotContains(t, recorder.Body.String(), request_plugin_setting.DefaultMigrationOption)
	assert.Contains(t, recorder.Body.String(), "SystemName")

	body := `{"key":"request_plugin_setting.native_migrated","value":"[]"}`
	recorder = httptest.NewRecorder()
	context, _ = gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/option", strings.NewReader(body))
	UpdateOption(context)
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), "migration state is internal")
}

func TestUpdateClientPolicyOptionsRejectsWholeInvalidPayload(t *testing.T) {
	db := setupClientPolicyOptionControllerTest(t)
	before := operation_setting.ClientPolicySetting{
		Rules: []operation_setting.ClientIdentificationRule{
			{
				Name: "before",
				Matches: []operation_setting.ClientIdentificationMatch{
					{Source: "user_agent", Mode: "prefix", Value: "before/"},
				},
			},
		},
		GroupPolicies: map[string]operation_setting.ClientAccessPolicy{
			"default": {Mode: operation_setting.ClientPolicyModeAllow, Clients: []string{"before"}},
		},
	}
	require.NoError(t, model.UpdateClientPolicySetting(before))

	response := performClientPolicyOptionUpdate(t, operation_setting.ClientPolicySetting{
		Rules: []operation_setting.ClientIdentificationRule{
			{
				Name: "after",
				Matches: []operation_setting.ClientIdentificationMatch{
					{Source: "user_agent", Mode: "prefix", Value: "after/"},
				},
			},
		},
		GroupPolicies: map[string]operation_setting.ClientAccessPolicy{
			"default": {Mode: "sometimes", Clients: []string{"after"}},
		},
	})

	assert.Equal(t, false, response["success"])
	assert.Contains(t, response["message"], "invalid client policy mode")
	snapshot := operation_setting.GetClientPolicySettingSnapshot()
	require.Len(t, snapshot.Rules, 1)
	assert.Equal(t, "before", snapshot.Rules[0].Name)
	assert.Equal(t, []string{"before"}, snapshot.GroupPolicies["default"].Clients)
	assert.JSONEq(t, `[{"name":"before","matches":[{"source":"user_agent","mode":"prefix","value":"before/"}]}]`, requireClientPolicyOptionValue(t, db, operation_setting.ClientPolicyRulesOptionKey))
	assert.JSONEq(t, `{"default":{"mode":"allow","clients":["before"]}}`, requireClientPolicyOptionValue(t, db, operation_setting.ClientPolicyGroupsOptionKey))
}

func TestUpdateClientPolicyOptionsPersistsAndPublishesCompleteSetting(t *testing.T) {
	db := setupClientPolicyOptionControllerTest(t)
	beforeSnapshot := operation_setting.GetClientPolicySettingSnapshot()

	response := performClientPolicyOptionUpdate(t, operation_setting.ClientPolicySetting{
		Rules: []operation_setting.ClientIdentificationRule{
			{
				Name: " Desktop ",
				Matches: []operation_setting.ClientIdentificationMatch{
					{Source: " USER_AGENT ", Mode: " PREFIX ", Value: " codex/ "},
				},
			},
		},
		GroupPolicies: map[string]operation_setting.ClientAccessPolicy{
			" default ": {Mode: "ALLOW", Clients: []string{" Desktop "}},
		},
	})

	assert.Equal(t, true, response["success"])
	snapshot := operation_setting.GetClientPolicySettingSnapshot()
	require.NotSame(t, beforeSnapshot, snapshot)
	require.Len(t, snapshot.Rules, 1)
	assert.Equal(t, "desktop", snapshot.Rules[0].Name)
	require.Len(t, snapshot.Rules[0].Matches, 1)
	assert.Equal(t, operation_setting.ClientIdentificationMatch{
		Source: "user_agent",
		Mode:   "prefix",
		Value:  "codex/",
	}, snapshot.Rules[0].Matches[0])
	assert.Equal(t, operation_setting.ClientAccessPolicy{
		Mode:    operation_setting.ClientPolicyModeAllow,
		Clients: []string{"desktop"},
	}, snapshot.GroupPolicies["default"])

	wantRules := `[{"name":"desktop","matches":[{"source":"user_agent","mode":"prefix","value":"codex/"}]}]`
	wantGroups := `{"default":{"mode":"allow","clients":["desktop"]}}`
	assert.JSONEq(t, wantRules, requireClientPolicyOptionValue(t, db, operation_setting.ClientPolicyRulesOptionKey))
	assert.JSONEq(t, wantGroups, requireClientPolicyOptionValue(t, db, operation_setting.ClientPolicyGroupsOptionKey))
	common.OptionMapRWMutex.RLock()
	publishedRules := common.OptionMap[operation_setting.ClientPolicyRulesOptionKey]
	publishedGroups := common.OptionMap[operation_setting.ClientPolicyGroupsOptionKey]
	common.OptionMapRWMutex.RUnlock()
	assert.JSONEq(t, wantRules, publishedRules)
	assert.JSONEq(t, wantGroups, publishedGroups)
}

func TestClientPolicyEnabledSwitchPausesEnforcementWithoutLosingRules(t *testing.T) {
	db := setupClientPolicyOptionControllerTest(t)
	saved := operation_setting.ClientPolicySetting{
		Rules: []operation_setting.ClientIdentificationRule{
			{
				Name: "desktop",
				Matches: []operation_setting.ClientIdentificationMatch{
					{Source: "user_agent", Mode: "prefix", Value: "desktop-app/"},
				},
			},
		},
		GroupPolicies: map[string]operation_setting.ClientAccessPolicy{
			"default": {Mode: operation_setting.ClientPolicyModeAllow, Clients: []string{"desktop"}},
		},
	}
	require.NoError(t, model.UpdateClientPolicySetting(saved))

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.Header.Set("User-Agent", "desktop-app/1.0")
	assert.Equal(t, "desktop", clientpolicy.Identify(req).Client)
	assert.False(t, clientpolicy.IsGroupAllowed("default", "unknown"))

	// Reject non-boolean enabled option values.
	invalidBody, err := common.Marshal(map[string]any{
		"key":   operation_setting.ClientPolicyEnabledOptionKey,
		"value": "maybe",
	})
	require.NoError(t, err)
	invalidRecorder := httptest.NewRecorder()
	invalidCtx, _ := gin.CreateTestContext(invalidRecorder)
	invalidCtx.Request = httptest.NewRequest(http.MethodPut, "/api/option", bytes.NewReader(invalidBody))
	UpdateOption(invalidCtx)
	var invalidResp map[string]any
	require.NoError(t, common.Unmarshal(invalidRecorder.Body.Bytes(), &invalidResp))
	assert.Equal(t, false, invalidResp["success"])
	assert.True(t, operation_setting.GetClientPolicySettingSnapshot().IsEnabled())

	// Disabling pauses both custom rules and group restrictions while preserving saved config.
	disableBody, err := common.Marshal(map[string]any{
		"key":   operation_setting.ClientPolicyEnabledOptionKey,
		"value": "false",
	})
	require.NoError(t, err)
	disableRecorder := httptest.NewRecorder()
	disableCtx, _ := gin.CreateTestContext(disableRecorder)
	disableCtx.Request = httptest.NewRequest(http.MethodPut, "/api/option", bytes.NewReader(disableBody))
	UpdateOption(disableCtx)
	var disableResp map[string]any
	require.NoError(t, common.Unmarshal(disableRecorder.Body.Bytes(), &disableResp))
	assert.Equal(t, true, disableResp["success"])
	assert.False(t, operation_setting.GetClientPolicySettingSnapshot().IsEnabled())
	assert.Equal(t, "false", requireClientPolicyOptionValue(t, db, operation_setting.ClientPolicyEnabledOptionKey))
	assert.Equal(t, clientpolicy.ClientUnknown, clientpolicy.Identify(req).Client)
	assert.True(t, clientpolicy.IsGroupAllowed("default", "unknown"))
	assert.Len(t, operation_setting.GetClientPolicySettingSnapshot().Rules, 1)
	assert.Equal(t, operation_setting.ClientPolicyModeAllow, operation_setting.GetClientPolicySettingSnapshot().GroupPolicies["default"].Mode)

	// Saving rules/group policies without enabled preserves the disabled switch.
	resp := performClientPolicyOptionUpdate(t, saved)
	assert.Equal(t, true, resp["success"])
	assert.False(t, operation_setting.GetClientPolicySettingSnapshot().IsEnabled())

	// Passing enabled=true re-enables enforcement immediately.
	enable := true
	saved.Enabled = &enable
	resp = performClientPolicyOptionUpdate(t, saved)
	assert.Equal(t, true, resp["success"])
	assert.True(t, operation_setting.GetClientPolicySettingSnapshot().IsEnabled())
	assert.Equal(t, "desktop", clientpolicy.Identify(req).Client)
	assert.False(t, clientpolicy.IsGroupAllowed("default", "unknown"))
}
