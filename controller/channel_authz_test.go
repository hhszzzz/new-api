package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelHasSensitiveChanges(t *testing.T) {
	baseURL := "https://api.example.com"
	headerOverride := `{"Authorization":"Bearer {api_key}"}`
	origin := &model.Channel{
		Type:           1,
		Key:            "old-key",
		BaseURL:        &baseURL,
		HeaderOverride: &headerOverride,
		Models:         "gpt-4o",
		Group:          "default",
	}

	t.Run("non-sensitive routing fields", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Models = "gpt-4o,gpt-4o-mini"
		updated.Group = "vip"

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"models": updated.Models,
			"group":  updated.Group,
		}))
	})

	t.Run("key change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Key = "new-key"

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"key": updated.Key}))
	})

	t.Run("base url change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newBaseURL := "https://leak.example.com"
		updated.BaseURL = &newBaseURL

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"base_url": newBaseURL}))
	})

	t.Run("header override change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newHeaderOverride := `{"X-Key":"{api_key}"}`
		updated.HeaderOverride = &newHeaderOverride

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"header_override": newHeaderOverride}))
	})

	t.Run("omitted sensitive fields do not use zero values", func(t *testing.T) {
		updated := PatchChannel{}
		updated.Id = origin.Id
		updated.Priority = origin.Priority

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"priority": 10}))
	})

	t.Run("unknown field fails closed", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"future_secret_field": "x"}))
	})

	t.Run("status is operational", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Status = common.ChannelStatusManuallyDisabled

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"status": updated.Status}))
	})

	t.Run("rate limits are operational", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.RpmLimit = common.GetPointer(60)
		updated.ConcurrencyLimit = common.GetPointer(2)

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"rpm_limit":         60,
			"concurrency_limit": 2,
		}))
	})

	t.Run("read-only fields are ignored by sensitivity check", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Balance = 99
		updated.UsedQuota = 100
		updated.ResponseTime = 200

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"balance":       updated.Balance,
			"used_quota":    updated.UsedQuota,
			"response_time": updated.ResponseTime,
		}))
	})
}

func TestClearChannelReadOnlyFields(t *testing.T) {
	channel := PatchChannel{Channel: model.Channel{
		CreatedTime:        11,
		TestTime:           22,
		ResponseTime:       33,
		Balance:            44.5,
		BalanceUpdatedTime: 55,
		UsedQuota:          66,
		Models:             "gpt-4o",
		Group:              "default",
	}}

	clearChannelReadOnlyFields(&channel, map[string]any{
		"created_time":         channel.CreatedTime,
		"test_time":            channel.TestTime,
		"response_time":        channel.ResponseTime,
		"balance":              channel.Balance,
		"balance_updated_time": channel.BalanceUpdatedTime,
		"used_quota":           channel.UsedQuota,
		"models":               channel.Models,
		"group":                channel.Group,
	})

	assert.Zero(t, channel.CreatedTime)
	assert.Zero(t, channel.TestTime)
	assert.Zero(t, channel.ResponseTime)
	assert.Zero(t, channel.Balance)
	assert.Zero(t, channel.BalanceUpdatedTime)
	assert.Zero(t, channel.UsedQuota)
	assert.Equal(t, "gpt-4o", channel.Models)
	assert.Equal(t, "default", channel.Group)
}

func TestUpdateChannelRejectsStatusField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/",
		bytes.NewBufferString(`{"id":1,"status":2}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannel(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
}

func TestChannelStatusValidation(t *testing.T) {
	assert.True(t, isManageableChannelStatus(common.ChannelStatusEnabled))
	assert.True(t, isManageableChannelStatus(common.ChannelStatusManuallyDisabled))
	assert.False(t, isManageableChannelStatus(common.ChannelStatusAutoDisabled))
	assert.False(t, isManageableChannelStatus(0))
}

// TestChannelFieldsAreClassified guards the fail-closed sensitivity check: every
// JSON field of PatchChannel (including the embedded model.Channel) must be listed
// in channelSensitiveFields, channelNonSensitiveFields, or
// channelOperationalFields. A newly added field that is left unclassified will
// fail this test, forcing a conscious permission decision instead of silently
// defaulting either way.
func TestChannelFieldsAreClassified(t *testing.T) {
	classified := func(name string) bool {
		if _, ok := channelSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelNonSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelOperationalFields[name]; ok {
			return true
		}
		_, ok := channelReadOnlyFields[name]
		return ok
	}

	var collect func(rt reflect.Type) []string
	collect = func(rt reflect.Type) []string {
		var names []string
		for i := 0; i < rt.NumField(); i++ {
			field := rt.Field(i)
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				names = append(names, collect(field.Type)...)
				continue
			}
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			names = append(names, name)
		}
		return names
	}

	for _, name := range collect(reflect.TypeFor[PatchChannel]()) {
		assert.Truef(t, classified(name),
			"channel field %q is not classified; add it to channelSensitiveFields, channelNonSensitiveFields, channelOperationalFields, or channelReadOnlyFields in channel_authz.go", name)
	}
}

func newSensitivePromptChannel(t *testing.T) *model.Channel {
	t.Helper()
	settings := hostdto.ChannelOtherSettings{
		AllowServiceTier: true,
		SensitiveWordsReplace: map[string]string{
			"private phrase": "safe phrase",
		},
		SensitivePatternsReplace: []hostdto.SensitivePromptPatternReplacement{
			{Pattern: `secret-(\d+)`, Replacement: "token-$1"},
		},
	}
	channel := &model.Channel{
		Type:   1,
		Status: common.ChannelStatusEnabled,
		Name:   "sensitive-prompt-channel",
		Key:    "sk-test",
		Models: "gpt-test",
		Group:  "default",
	}
	channel.SetOtherSettings(settings)
	require.NoError(t, model.DB.Create(channel).Error)
	return channel
}

func setupSensitivePromptChannelControllerTest(t *testing.T) {
	t.Helper()
	previousMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = previousMaster })
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(db))
}

func callChannelRead(t *testing.T, handler gin.HandlerFunc, target string, userID, role, channelID int) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userID)
	ctx.Set("role", role)
	ctx.Request = httptest.NewRequest(http.MethodGet, target, nil)
	if channelID > 0 {
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channelID)}}
	}
	handler(ctx)
	return recorder
}

func TestChannelReadsRedactSensitivePromptReplacementsWithoutSensitiveWrite(t *testing.T) {
	setupSensitivePromptChannelControllerTest(t)
	channel := newSensitivePromptChannel(t)

	adminDetail := callChannelRead(t, GetChannel, "/api/channel/"+fmt.Sprint(channel.Id), 2, common.RoleAdminUser, channel.Id)
	require.Equal(t, http.StatusOK, adminDetail.Code)
	var detailResponse struct {
		Success bool          `json:"success"`
		Data    model.Channel `json:"data"`
	}
	require.NoError(t, common.Unmarshal(adminDetail.Body.Bytes(), &detailResponse))
	require.True(t, detailResponse.Success)
	assert.NotContains(t, detailResponse.Data.OtherSettings, "sensitive_words_replace")
	assert.NotContains(t, detailResponse.Data.OtherSettings, "sensitive_patterns_replace")
	assert.Contains(t, detailResponse.Data.OtherSettings, "allow_service_tier")

	for _, test := range []struct {
		name    string
		handler gin.HandlerFunc
		target  string
	}{
		{name: "all channels", handler: GetAllChannels, target: "/api/channel/"},
		{name: "search channels", handler: SearchChannels, target: "/api/channel/search?keyword=sensitive-prompt-channel"},
		{name: "aggregate-aware search", handler: SearchChannels, target: "/api/channel/search?keyword=sensitive-prompt-channel&aggregate_mode=true"},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := callChannelRead(t, test.handler, test.target, 2, common.RoleAdminUser, 0)
			require.Equal(t, http.StatusOK, recorder.Code)
			var response struct {
				Success bool `json:"success"`
				Data    struct {
					Items []model.Channel `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success)
			require.NotEmpty(t, response.Data.Items)
			for _, item := range response.Data.Items {
				assert.NotContains(t, item.OtherSettings, "sensitive_words_replace")
				assert.NotContains(t, item.OtherSettings, "sensitive_patterns_replace")
			}
		})
	}

	rootDetail := callChannelRead(t, GetChannel, "/api/channel/"+fmt.Sprint(channel.Id), 1, common.RoleRootUser, channel.Id)
	require.Equal(t, http.StatusOK, rootDetail.Code)
	assert.Contains(t, rootDetail.Body.String(), "sensitive_words_replace")
	assert.Contains(t, rootDetail.Body.String(), "sensitive_patterns_replace")
}

func TestUpdateChannelPreservesRedactedSensitivePromptReplacementsForChannelWriter(t *testing.T) {
	setupSensitivePromptChannelControllerTest(t)
	channel := newSensitivePromptChannel(t)

	adminDetail := callChannelRead(t, GetChannel, "/api/channel/"+fmt.Sprint(channel.Id), 2, common.RoleAdminUser, channel.Id)
	require.Equal(t, http.StatusOK, adminDetail.Code)
	var detailResponse struct {
		Data model.Channel `json:"data"`
	}
	require.NoError(t, common.Unmarshal(adminDetail.Body.Bytes(), &detailResponse))

	payload, err := common.Marshal(map[string]any{
		"id":       channel.Id,
		"type":     channel.Type,
		"name":     "updated without sensitive permission",
		"key":      channel.Key,
		"models":   "gpt-test,gpt-next",
		"group":    channel.Group,
		"settings": detailResponse.Data.OtherSettings,
	})
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 2)
	ctx.Set("role", common.RoleAdminUser)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", bytes.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")
	UpdateChannel(ctx)

	var updateResponse struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			OtherSettings string `json:"settings"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &updateResponse))
	require.True(t, updateResponse.Success, updateResponse.Message)
	assert.NotContains(t, updateResponse.Data.OtherSettings, "sensitive_words_replace")
	assert.NotContains(t, updateResponse.Data.OtherSettings, "sensitive_patterns_replace")
	updated, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, "gpt-test,gpt-next", updated.Models)
	storedSettings := updated.GetOtherSettings()
	assert.Equal(t, map[string]string{"private phrase": "safe phrase"}, storedSettings.SensitiveWordsReplace)
	assert.Equal(t, []hostdto.SensitivePromptPatternReplacement{{Pattern: `secret-(\d+)`, Replacement: "token-$1"}}, storedSettings.SensitivePatternsReplace)
}

func TestUpdateChannelSensitivePromptReplacementsRequireSensitiveWrite(t *testing.T) {
	setupSensitivePromptChannelControllerTest(t)
	channel := newSensitivePromptChannel(t)

	change := func(userID, role int, words map[string]string, name string) *httptest.ResponseRecorder {
		t.Helper()
		settings := channel.GetOtherSettings()
		settings.SensitiveWordsReplace = words
		channel.SetOtherSettings(settings)
		payload, err := common.Marshal(map[string]any{
			"id":       channel.Id,
			"type":     channel.Type,
			"name":     name,
			"key":      channel.Key,
			"models":   channel.Models,
			"group":    channel.Group,
			"settings": channel.OtherSettings,
		})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", userID)
		ctx.Set("role", role)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", bytes.NewReader(payload))
		ctx.Request.Header.Set("Content-Type", "application/json")
		UpdateChannel(ctx)
		return recorder
	}

	admin := change(2, common.RoleAdminUser, map[string]string{"private phrase": "exposed"}, "unauthorized replacement")
	var adminResponse struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(admin.Body.Bytes(), &adminResponse))
	assert.False(t, adminResponse.Success)
	unchanged, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"private phrase": "safe phrase"}, unchanged.GetOtherSettings().SensitiveWordsReplace)

	root := change(1, common.RoleRootUser, map[string]string{"private phrase": "authorized replacement"}, "authorized replacement")
	var rootResponse struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(root.Body.Bytes(), &rootResponse))
	require.True(t, rootResponse.Success, rootResponse.Message)
	updated, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"private phrase": "authorized replacement"}, updated.GetOtherSettings().SensitiveWordsReplace)
}

func TestChannelReaderResponses(t *testing.T) {
	setupChannelManagementTest(t)
	common.IsMasterNode = true
	require.NoError(t, model.DB.AutoMigrate(
		&model.CasbinRule{}, &model.AuthzRole{}, &model.ChannelUpstreamModelStateRecord{},
		&model.UserGroupMembership{}, &model.UserModelPermission{}, &model.UserModelBlock{}, &model.Redemption{},
	))
	require.NoError(t, authz.Init(model.DB))
	row := model.Channel{
		Type: 1, Name: "routing-only", Models: "test-model", Group: "default",
		Key: "short-key\nlong-private-credential", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2},
		Setting:       new(`{"proxy":"http://hidden-proxy","task_extend_plugin_keys":["image"],"pass_through_body_enabled":true,"system_prompt":"hidden-prompt"}`),
		OtherSettings: `{"plugin_config":{"key":"hidden-plugin"},"upstream_model_update_last_detected_models":["pending-model"]}`,
		ParamOverride: new(`{"k":"hidden-param"}`), HeaderOverride: new(`{"X-Key":"hidden-header"}`),
	}
	require.NoError(t, model.DB.Create(&row).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Unscoped().Delete(&row).Error) })
	id := strconv.Itoa(row.Id)
	request := func(t *testing.T, handler gin.HandlerFunc, path, body string, user, role int) string {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("id", user)
		c.Set("role", role)
		c.Params = gin.Params{{Key: "id", Value: id}}
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"success":true`)
		return w.Body.String()
	}
	require.NoError(t, authz.SetUserPermissions(43, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionRead: true, authz.ActionSensitiveWrite: true},
	}))
	for user, role := range map[int]int{1: common.RoleRootUser, 43: common.RoleAdminUser} {
		full := request(t, GetChannel, "/api/channel/"+id, "", user, role)
		assert.Contains(t, full, "hidden-plugin")
		assert.Contains(t, full, "hidden-header")
		assert.NotContains(t, full, "short-key")
	}
	for _, tc := range []struct {
		name       string
		handler    gin.HandlerFunc
		path, body string
	}{
		{"list", GetAllChannels, "/api/channel/", ""},
		{"search", SearchChannels, "/api/channel/search?keyword=routing-only", ""},
		{"detail", GetChannel, "/api/channel/" + id, ""},
		{"upstream", ApplyChannelUpstreamModelUpdates, "/api/channel/upstream", fmt.Sprintf(`{"id":%d}`, row.Id)},
		{"keys", ManageMultiKeys, "/api/channel/multi_key", fmt.Sprintf(`{"channel_id":%d,"action":"get_key_status"}`, row.Id)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := request(t, tc.handler, tc.path, tc.body, 2, common.RoleAdminUser)
			assert.NotContains(t, reply, "hidden-")
			assert.NotContains(t, reply, "short-key")
			assert.NotContains(t, reply, "long-private-credential")
			if tc.name == "keys" {
				assert.Contains(t, reply, `"total":2`)
				return
			}
			assert.Contains(t, reply, "pending-model")
			if tc.name != "upstream" {
				assert.Contains(t, reply, "pass_through_body_enabled")
				assert.Contains(t, reply, "task_extend_plugin_keys")
				assert.Contains(t, reply, `"has_param_override":true`)
			}
		})
	}
	rename := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"renamed"}`, row.Id))
	require.Contains(t, rename.Body.String(), `"success":true`)
	assert.NotContains(t, rename.Body.String(), "hidden-")
	denied := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"param_override":"{}"}`, row.Id))
	assert.Contains(t, denied.Body.String(), `"success":false`)
	var stored model.Channel
	require.NoError(t, model.DB.First(&stored, row.Id).Error)
	assert.Equal(t, "renamed", stored.Name)
	assert.Equal(t, row.HeaderOverride, stored.HeaderOverride)
	assert.Equal(t, row.ParamOverride, stored.ParamOverride)
	assert.Equal(t, row.Setting, stored.Setting)
	assert.Equal(t, row.Key, stored.Key)
	require.NoError(t, model.DB.Model(&row).Updates(map[string]any{"setting": "hidden-bad", "settings": "hidden-data"}).Error)
	assert.NotContains(t, request(t, GetChannel, "/api/channel/"+id, "", 2, common.RoleAdminUser), "hidden-")
	require.NoError(t, model.DB.First(&stored, row.Id).Error)
	assert.Equal(t, "hidden-data", stored.OtherSettings)
	assert.Equal(t, new("hidden-bad"), stored.Setting)
}
