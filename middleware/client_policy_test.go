package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	_ "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/clientpolicy"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBuildChannelCandidateFilterCombinesProtocolAndClientPolicy(t *testing.T) {
	settings := hostdto.ChannelOtherSettings{
		ClientPolicy: operation_setting.ClientAccessPolicy{
			Mode:    operation_setting.ClientPolicyModeAllow,
			Clients: []string{clientpolicy.ClientCodex},
		},
	}
	encoded, err := common.Marshal(settings)
	require.NoError(t, err)

	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	context.Request.Header.Set("User-Agent", "codex_cli_rs/1.0")
	filter := BuildChannelCandidateFilter(context, "gpt-5.5")
	require.NotNil(t, filter)

	allowed := &model.Channel{Type: 1, OtherSettings: string(encoded)}
	assert.True(t, filter(allowed))

	context, _ = gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	context.Request.Header.Set("User-Agent", "curl/8.0")
	filter = BuildChannelCandidateFilter(context, "gpt-5.5")
	assert.False(t, filter(allowed))
}

func TestBuildChannelCandidateFilterAllowsAntigravityGeminiRequests(t *testing.T) {
	clientPolicySetting := operation_setting.GetClientPolicySetting()
	previousClientPolicySetting := *operation_setting.GetClientPolicySettingSnapshot()
	clientPolicySetting.GroupPolicies = map[string]operation_setting.ClientAccessPolicy{
		"agy-only": {
			Mode:    operation_setting.ClientPolicyModeAllow,
			Clients: []string{clientpolicy.ClientAntigravity},
		},
	}
	operation_setting.NormalizeClientPolicySetting()
	t.Cleanup(func() {
		*clientPolicySetting = previousClientPolicySetting
		operation_setting.NormalizeClientPolicySetting()
	})

	settings := hostdto.ChannelOtherSettings{
		ClientPolicy: operation_setting.ClientAccessPolicy{
			Mode:    operation_setting.ClientPolicyModeAllow,
			Clients: []string{clientpolicy.ClientAntigravity},
		},
	}
	encoded, err := common.Marshal(settings)
	require.NoError(t, err)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(
		http.MethodPost,
		"/v1beta/models/gemini-4-neon:streamGenerateContent",
		nil,
	)
	context.Request.Header.Set(
		"User-Agent",
		"google-genai-sdk/1.79.1 gl-go/go1.28-20261102-RC01 "+
			"cl/1012564305 +298f53e483 X:fieldtrack,boringcrypto,nogolistexportnewformat",
	)
	filter := BuildChannelCandidateFilter(context, "gemini-4-neon")
	require.NotNil(t, filter)
	channel := &model.Channel{Type: constant.ChannelTypeGemini, OtherSettings: string(encoded)}

	assert.True(t, filter(channel))
	assert.Equal(
		t,
		clientpolicy.ClientAntigravity,
		common.GetContextKeyString(context, constant.ContextKeyClientName),
	)
	assert.Equal(
		t,
		"builtin:antigravity_sdk",
		common.GetContextKeyString(context, constant.ContextKeyClientDetectionRule),
	)
	assert.True(t, groupAllowsRequestClient(context, "agy-only"))
}

func TestGroupAllowsRequestClientEnforcesAllowAndDenyModes(t *testing.T) {
	setting := operation_setting.GetClientPolicySetting()
	original := *operation_setting.GetClientPolicySettingSnapshot()
	setting.GroupPolicies = map[string]operation_setting.ClientAccessPolicy{
		"codex-only": {
			Mode:    operation_setting.ClientPolicyModeAllow,
			Clients: []string{clientpolicy.ClientCodex},
		},
		"no-claude": {
			Mode:    operation_setting.ClientPolicyModeDeny,
			Clients: []string{clientpolicy.ClientClaudeCode},
		},
	}
	operation_setting.NormalizeClientPolicySetting()
	t.Cleanup(func() {
		*setting = original
		operation_setting.NormalizeClientPolicySetting()
	})

	codexContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	codexContext.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	codexContext.Request.Header.Set("User-Agent", "codex_cli_rs/1.0")
	assert.True(t, groupAllowsRequestClient(codexContext, "codex-only"))

	unknownContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	unknownContext.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	unknownContext.Request.Header.Set("User-Agent", "curl/8.0")
	assert.False(t, groupAllowsRequestClient(unknownContext, "codex-only"))
	assert.True(t, groupAllowsRequestClient(unknownContext, "no-claude"))

	claudeContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	claudeContext.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	claudeContext.Request.Header.Set("User-Agent", "claude-cli/2.0.0")
	assert.False(t, groupAllowsRequestClient(claudeContext, "no-claude"))
}

func TestNativeClientPolicyPluginControlsLegacyPolicyByInstanceScope(t *testing.T) {
	policySetting := operation_setting.GetClientPolicySetting()
	previousPolicySetting := *operation_setting.GetClientPolicySettingSnapshot()
	policySetting.GroupPolicies = map[string]operation_setting.ClientAccessPolicy{
		"team": {Mode: operation_setting.ClientPolicyModeAllow, Clients: []string{clientpolicy.ClientCodex}},
	}
	operation_setting.NormalizeClientPolicySetting()
	t.Cleanup(func() {
		*policySetting = previousPolicySetting
		operation_setting.NormalizeClientPolicySetting()
	})
	previousInstances, err := common.Marshal(request_plugin_setting.GetInstances())
	require.NoError(t, err)
	previousMigrated, err := common.Marshal(request_plugin_setting.GetMigratedPluginKeys())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			request_plugin_setting.InstancesOption:       string(previousInstances),
			request_plugin_setting.LegacyMigrationOption: string(previousMigrated),
		}))
	})

	loadInstances := func(instances request_plugin_setting.Instances) {
		t.Helper()
		encoded, marshalErr := common.Marshal(instances)
		require.NoError(t, marshalErr)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			request_plugin_setting.InstancesOption: string(encoded),
		}))
	}
	channelSettings := hostdto.ChannelOtherSettings{ClientPolicy: operation_setting.ClientAccessPolicy{
		Mode: operation_setting.ClientPolicyModeAllow, Clients: []string{clientpolicy.ClientCodex},
	}}
	encodedSettings, err := common.Marshal(channelSettings)
	require.NoError(t, err)
	channel := &model.Channel{Type: 1, OtherSettings: string(encodedSettings)}
	newContext := func(group string) *gin.Context {
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		context.Request.Header.Set("User-Agent", "curl/8.0")
		common.SetContextKey(context, constant.ContextKeyUsingGroup, group)
		return context
	}

	loadInstances(request_plugin_setting.Instances{{
		ID: "client-policy-team", Name: "Team client policy", Plugin: "client-policy", Enabled: true,
		Groups: []string{"team"}, Models: []string{}, Config: []byte(`{}`),
	}})
	team := newContext("team")
	assert.False(t, BuildChannelCandidateFilter(team, "gpt-5.5", "team")(channel))
	assert.True(t, common.GetContextKeyBool(team, constant.ContextKeyChannelClientBlocked))
	assert.Equal(t, clientpolicy.AllowedClients(channelSettings.ClientPolicy), common.GetContextKeyStringSlice(team, constant.ContextKeyChannelClientAllowed))
	assert.False(t, groupAllowsRequestClient(team, "team"))
	assert.False(t, RequestPluginGroupAllowsClient(team, "team", "gpt-5.5", ""))
	assert.False(t, RequestPluginChannelAllowsClient(team, channel, "team", "gpt-5.5", ""))
	assert.True(t, RequestPluginChannelAllowsClient(team, channel, "team", "gpt-5.5", clientpolicy.ClientCodex), "model-list filtering can evaluate an explicitly selected client")
	otherGroup := newContext("other")
	assert.True(t, BuildChannelCandidateFilter(otherGroup, "gpt-5.5", "other")(channel), "a group-scoped plugin leaves other groups to their own plugins")
	assert.True(t, groupAllowsRequestClient(otherGroup, "other"))
	assert.True(t, RequestPluginGroupAllowsClient(otherGroup, "other", "gpt-5.5", ""))
	assert.True(t, RequestPluginChannelAllowsClient(otherGroup, channel, "other", "gpt-5.5", ""))

	channelBound := &model.Channel{Type: channel.Type, OtherSettings: channel.OtherSettings}
	channelBound.SetSetting(hostdto.ChannelSettings{RequestPlugins: []string{"client-policy-channel"}})
	loadInstances(request_plugin_setting.Instances{{
		ID: "client-policy-channel", Name: "Channel client policy", Plugin: "client-policy", Enabled: true,
		Groups: []string{}, Models: []string{"gpt-5.5"}, Config: []byte(`{}`),
	}})
	channelOnly := newContext("other")
	assert.False(t, RequestPluginChannelAllowsClient(channelOnly, channelBound, "other", "gpt-5.5", ""), "a channel-bound instance applies its channel policy")
	assert.True(t, RequestPluginChannelAllowsClient(channelOnly, channelBound, "other", "claude-sonnet-4-5", ""), "the selected model scope limits a channel-bound policy")
	assert.True(t, RequestPluginChannelAllowsClient(channelOnly, channel, "other", "gpt-5.5", ""), "another channel that does not bind the instance remains outside scope")

	loadInstances(request_plugin_setting.Instances{{
		ID: "client-policy-off", Name: "Disabled client policy", Plugin: "client-policy", Enabled: false, Global: true,
		Groups: []string{}, Models: []string{}, Config: []byte(`{}`),
	}})
	disabled := newContext("team")
	assert.True(t, BuildChannelCandidateFilter(disabled, "gpt-5.5", "team")(channel), "a disabled managed plugin does not leave its old enforcement path active")
	assert.True(t, RequestPluginGroupAllowsClient(disabled, "team", "gpt-5.5", ""))
	assert.True(t, RequestPluginChannelAllowsClient(disabled, channel, "team", "gpt-5.5", ""))

	websocketChannel := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "gpt-5.5", OtherSettings: string(encodedSettings)}
	websocketChannel.SetSetting(hostdto.ChannelSettings{ResponsesWebSocketEnabled: true})
	websocketContext := newContext("team")
	websocketContext.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	websocketRetry := NewResponsesWebSocketRetryParam(websocketContext, "gpt-5.5")
	assert.True(t, websocketRetry.AllowsChannelInGroup("team", websocketChannel), "native WebSocket selection honors disabled client-policy instances")
	bridgeRetry := NewResponsesBridgeRetryParam(websocketContext, "gpt-5.5")
	assert.True(t, bridgeRetry.AllowsChannelInGroup("team", websocketChannel), "bridged WebSocket selection honors disabled client-policy instances")

	loadInstances(request_plugin_setting.Instances{{
		ID: "client-policy-channel-off", Name: "Disabled channel policy", Plugin: "client-policy", Enabled: false,
		Groups: []string{}, Models: []string{"gpt-5.5"}, Config: []byte(`{}`),
	}})
	websocketChannel.SetSetting(hostdto.ChannelSettings{ResponsesWebSocketEnabled: true, RequestPlugins: []string{"client-policy-channel-off"}})
	channelContext := newContext("other")
	channelContext.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	websocketRetry = NewResponsesWebSocketRetryParam(channelContext, "gpt-5.5")
	assert.True(t, websocketRetry.AllowsChannelInGroup("other", websocketChannel), "native WebSocket selection honors disabled channel-bound client-policy instances")
	bridgeRetry = NewResponsesBridgeRetryParam(channelContext, "gpt-5.5")
	assert.True(t, bridgeRetry.AllowsChannelInGroup("other", websocketChannel), "bridged WebSocket selection honors disabled channel-bound client-policy instances")
}

func TestPromptPolicyPluginUsesInstanceGroupModelAndStageScopes(t *testing.T) {
	previousInstances, err := common.Marshal(request_plugin_setting.GetInstances())
	require.NoError(t, err)
	previousMigrated, err := common.Marshal(request_plugin_setting.GetMigratedPluginKeys())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			request_plugin_setting.InstancesOption:       string(previousInstances),
			request_plugin_setting.LegacyMigrationOption: string(previousMigrated),
		}))
	})
	instances := request_plugin_setting.Instances{
		{
			ID: "prompt-audit-team", Name: "Team prompt audit", Plugin: "prompt-audit", Enabled: true,
			Groups: []string{"team"}, Models: []string{"gpt-4o"}, Config: []byte(`{}`),
		},
		{
			ID: "prompt-wordlists-team", Name: "Team wordlists", Plugin: "prompt-wordlists", Enabled: true,
			Groups: []string{"team"}, Models: []string{"gpt-4o"}, Config: []byte(`{}`),
		},
	}
	encoded, err := common.Marshal(instances)
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption:       string(encoded),
		request_plugin_setting.LegacyMigrationOption: `[]`,
	}))
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(context, constant.ContextKeyUsingGroup, "team")
	auditSetting := prompt_audit_setting.GetSetting()
	auditSetting.Mode = prompt_audit_setting.ModeBlocking
	auditSetting.AllGroups = true
	assert.True(t, service.PromptAuditAppliesToRequestForModel(context, auditSetting, auditSetting.Mode, "gpt-4o"), "the host audit uses the native prompt_input hook")
	for _, hook := range []string{service.PromptPluginInputHook, service.PromptPluginOutputHook, service.PromptPluginRecordHook} {
		assert.True(t, service.PromptRequestPluginEnabled(context, "prompt-audit", hook, "gpt-4o"))
	}
	assert.True(t, service.PromptRequestPluginEnabled(context, "prompt-wordlists", service.PromptPluginInputHook, "gpt-4o"))
	assert.False(t, service.PromptRequestPluginEnabled(context, "prompt-wordlists", service.PromptPluginOutputHook, "gpt-4o"))
	assert.True(t, service.PromptRequestPluginApplies(context, "prompt-audit", "gpt-4o"))
	assert.False(t, service.PromptRequestPluginApplies(context, "prompt-audit", "claude-sonnet"))

	common.SetContextKey(context, constant.ContextKeyUsingGroup, "other")
	assert.False(t, service.PromptAuditAppliesToRequestForModel(context, auditSetting, auditSetting.Mode, "gpt-4o"), "a group-scoped instance stays disabled outside its group")
	for _, hook := range []string{service.PromptPluginInputHook, service.PromptPluginOutputHook, service.PromptPluginRecordHook} {
		assert.False(t, service.PromptRequestPluginEnabled(context, "prompt-audit", hook, "gpt-4o"))
	}
	assert.False(t, service.PromptRequestPluginEnabled(context, "prompt-wordlists", service.PromptPluginInputHook, "gpt-4o"))
	disabled, err := common.Marshal(request_plugin_setting.Instances{{
		ID: "prompt-audit-disabled", Name: "Disabled prompt audit", Plugin: "prompt-audit", Enabled: false,
		Global: true, Groups: []string{}, Models: []string{}, Config: []byte(`{}`),
	}})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption:       string(disabled),
		request_plugin_setting.LegacyMigrationOption: `["prompt-audit"]`,
	}))
	disabledContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	disabledContext.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(disabledContext, constant.ContextKeyUsingGroup, "team")
	assert.False(t, service.PromptAuditAppliesToRequestForModel(disabledContext, auditSetting, auditSetting.Mode, "gpt-4o"), "a disabled migrated instance does not fall back to legacy enforcement")
}

func TestDistributeRejectsRealRequestForDisallowedGroupClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setting := operation_setting.GetClientPolicySetting()
	original := *operation_setting.GetClientPolicySettingSnapshot()
	setting.GroupPolicies = map[string]operation_setting.ClientAccessPolicy{
		"codex-only": {
			Mode:    operation_setting.ClientPolicyModeAllow,
			Clients: []string{clientpolicy.ClientCodex},
		},
	}
	operation_setting.NormalizeClientPolicySetting()
	t.Cleanup(func() {
		*setting = original
		operation_setting.NormalizeClientPolicySetting()
	})

	called := false
	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "codex-only")
		common.SetContextKey(c, constant.ContextKeyUserGroups, []string{"codex-only"})
	}, Distribute(), func(c *gin.Context) {
		called = true
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "curl/8.0")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	assert.False(t, called)
	assert.Equal(t, http.StatusForbidden, recorder.Code)
}

func TestSetupContextForSelectedChannelEnforcesClientPolicyForAutoGroupPin(t *testing.T) {
	previousDB := model.DB
	previousMemoryCacheEnabled := common.MemoryCacheEnabled
	previousAutoGroups := setting.AutoGroups2JsonString()
	previousUsableGroups := setting.UserUsableGroups2JSONString()
	previousGroupRatios := ratio_setting.GroupRatio2JSONString()
	clientPolicySetting := operation_setting.GetClientPolicySetting()
	previousClientPolicySetting := *operation_setting.GetClientPolicySettingSnapshot()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))
	model.DB = db
	common.MemoryCacheEnabled = true
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default","vip"]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":2}`))
	t.Cleanup(func() {
		model.DB = previousDB
		common.MemoryCacheEnabled = previousMemoryCacheEnabled
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(previousAutoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousUsableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatios))
		*clientPolicySetting = previousClientPolicySetting
		operation_setting.NormalizeClientPolicySetting()
		if previousMemoryCacheEnabled && previousDB != nil {
			model.InitChannelCache()
		}
		sqlDB, err := db.DB()
		if err == nil {
			require.NoError(t, sqlDB.Close())
		}
	})

	const modelName = "client-policy-auto-group-model"
	channel := &model.Channel{
		Id:     8801,
		Key:    "client-policy-test-key",
		Name:   "client-policy-test-channel",
		Type:   constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled,
		Models: modelName,
	}
	require.NoError(t, db.Create(channel).Error)
	for _, group := range []string{"default", "vip"} {
		require.NoError(t, db.Create(&model.Ability{
			Group:     group,
			Model:     modelName,
			ChannelId: channel.Id,
			Enabled:   true,
			Weight:    1,
		}).Error)
	}
	model.InitChannelCache()

	clientPolicySetting.GroupPolicies = map[string]operation_setting.ClientAccessPolicy{
		"default": {Mode: operation_setting.ClientPolicyModeDeny, Clients: []string{clientpolicy.ClientCodex}},
	}
	operation_setting.NormalizeClientPolicySetting()
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("User-Agent", "codex_cli_rs/1.0")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "auto")
	common.SetContextKey(ctx, constant.ContextKeyUserGroups, []string{"default", "vip"})
	common.SetContextKey(ctx, constant.ContextKeyTokenAutoGroups, []string{"default", "vip"})

	require.Nil(t, SetupContextForSelectedChannel(ctx, channel, modelName, false))
	assert.Equal(t, "vip", common.GetContextKeyString(ctx, constant.ContextKeyAutoGroup))

	clientPolicySetting.GroupPolicies["vip"] = operation_setting.ClientAccessPolicy{
		Mode:    operation_setting.ClientPolicyModeDeny,
		Clients: []string{clientpolicy.ClientCodex},
	}
	operation_setting.NormalizeClientPolicySetting()
	blocked, _ := gin.CreateTestContext(httptest.NewRecorder())
	blocked.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	blocked.Request.Header.Set("User-Agent", "codex_cli_rs/1.0")
	common.SetContextKey(blocked, constant.ContextKeyUsingGroup, "auto")
	common.SetContextKey(blocked, constant.ContextKeyUserGroups, []string{"default", "vip"})
	common.SetContextKey(blocked, constant.ContextKeyTokenAutoGroups, []string{"default", "vip"})

	apiErr := SetupContextForSelectedChannel(blocked, channel, modelName, false)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
}
