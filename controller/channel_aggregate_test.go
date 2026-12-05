package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeChannelsIntoAggregateCreatesAndLinksInOneRequest(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.ChannelAggregate{}, &model.Log{}))
	require.NoError(t, db.Create(&[]model.Channel{
		{Id: 71, Name: "first merge target", Key: "first-key"},
		{Id: 72, Name: "second merge target", Key: "second-key"},
	}).Error)

	body, err := common.Marshal(mergeChannelsIntoAggregateRequest{
		IDs: []int{72, 71},
		NewAggregate: &model.ChannelAggregate{
			Name:    "controller aggregate",
			BaseURL: "https://shared.example.com/v1/",
		},
		InheritAggregateBaseURL: true,
	})
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/channel/aggregates/merge",
		bytes.NewReader(body),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	MergeChannelsIntoAggregate(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	response := struct {
		Success bool `json:"success"`
		Data    struct {
			Aggregate model.ChannelAggregate `json:"aggregate"`
			Updated   int                    `json:"updated"`
		} `json:"data"`
	}{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.Equal(t, 2, response.Data.Updated)
	assert.Equal(t, "controller aggregate", response.Data.Aggregate.Name)
	assert.Equal(t, "https://shared.example.com/v1", response.Data.Aggregate.BaseURL)
	assert.Equal(t, int64(2), response.Data.Aggregate.ChildCount)

	var channels []model.Channel
	require.NoError(t, db.Order("id ASC").Find(&channels).Error)
	require.Len(t, channels, 2)
	for _, channel := range channels {
		require.NotNil(t, channel.AggregateId)
		assert.Equal(t, response.Data.Aggregate.Id, *channel.AggregateId)
		assert.True(t, channel.InheritAggregateBaseURL)
	}
}

func TestDetachChannelsFromAggregatesRemovesOnlyExistingLinks(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.ChannelAggregate{}, &model.Log{}))
	aggregate := &model.ChannelAggregate{Name: "controller detach aggregate"}
	require.NoError(t, model.SaveChannelAggregate(aggregate))
	require.NoError(t, db.Create(&[]model.Channel{
		{Id: 81, Name: "linked", Key: "linked-key", AggregateId: &aggregate.Id, InheritAggregateBaseURL: true},
		{Id: 82, Name: "standalone", Key: "standalone-key"},
	}).Error)

	body, err := common.Marshal(detachChannelsFromAggregatesRequest{IDs: []int{82, 81}})
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/channel/aggregates/detach",
		bytes.NewReader(body),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	DetachChannelsFromAggregates(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	response := struct {
		Success bool `json:"success"`
		Data    struct {
			Updated int `json:"updated"`
		} `json:"data"`
	}{}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.Equal(t, 1, response.Data.Updated)

	var linked model.Channel
	require.NoError(t, db.First(&linked, 81).Error)
	assert.Nil(t, linked.AggregateId)
	assert.False(t, linked.InheritAggregateBaseURL)
}

func TestChannelAggregateReadRedactsSensitiveConfiguration(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.ChannelAggregate{}, &model.Channel{}, &model.Log{}))
	aggregate := &model.ChannelAggregate{
		Name:             "private aggregate",
		BaseURL:          "https://base-user:base-pass@upstream.example/v1",
		RPMLimit:         common.GetPointer(12),
		ConcurrencyLimit: common.GetPointer(3),
		Proxy:            "http://proxy-user:proxy-pass@proxy.example:8080",
		ClientPolicy:     `{"mode":"allow","clients":["agy_cli"]}`,
		HeaderOverride:   `{"Authorization":"Bearer aggregate-secret"}`,
	}
	require.NoError(t, model.SaveChannelAggregate(aggregate))
	settingBytes, err := common.Marshal(map[string]any{"proxy": "http://child-user:child-pass@proxy.example:8080"})
	require.NoError(t, err)
	setting := string(settingBytes)
	baseURL := "https://child-user:child-pass@child.example/v1"
	headerOverride := `{"X-Child":"child-secret"}`
	require.NoError(t, db.Create(&model.Channel{
		Id:                             981,
		Name:                           "private child",
		Key:                            "channel-secret",
		BaseURL:                        &baseURL,
		Setting:                        &setting,
		HeaderOverride:                 &headerOverride,
		OtherSettings:                  `{"client_policy":{"mode":"deny","clients":["unknown"]}}`,
		AggregateId:                    &aggregate.Id,
		InheritAggregateBaseURL:        true,
		InheritAggregateProxy:          true,
		InheritAggregateClientPolicy:   true,
		InheritAggregateHeaderOverride: true,
	}).Error)

	readOnlyRecorder := httptest.NewRecorder()
	readOnlyContext, _ := gin.CreateTestContext(readOnlyRecorder)
	readOnlyContext.Set("id", 42)
	readOnlyContext.Set("role", common.RoleAdminUser)
	GetChannelAggregates(readOnlyContext)
	var aggregateResponse struct {
		Data []model.ChannelAggregate `json:"data"`
	}
	require.NoError(t, common.Unmarshal(readOnlyRecorder.Body.Bytes(), &aggregateResponse))
	require.Len(t, aggregateResponse.Data, 1)
	assert.Empty(t, aggregateResponse.Data[0].BaseURL)
	assert.Empty(t, aggregateResponse.Data[0].Proxy)
	assert.Empty(t, aggregateResponse.Data[0].ClientPolicy)
	assert.Empty(t, aggregateResponse.Data[0].HeaderOverride)
	require.NotNil(t, aggregateResponse.Data[0].RPMLimit)
	require.NotNil(t, aggregateResponse.Data[0].ConcurrencyLimit)
	assert.Equal(t, 12, *aggregateResponse.Data[0].RPMLimit)
	assert.Equal(t, 3, *aggregateResponse.Data[0].ConcurrencyLimit)

	readOnlyRecorder = httptest.NewRecorder()
	readOnlyContext, _ = gin.CreateTestContext(readOnlyRecorder)
	readOnlyContext.Set("id", 42)
	readOnlyContext.Set("role", common.RoleAdminUser)
	readOnlyContext.Params = gin.Params{{Key: "id", Value: strconv.Itoa(aggregate.Id)}}
	GetChannelAggregateChannels(readOnlyContext)
	var childResponse struct {
		Data []model.Channel `json:"data"`
	}
	require.NoError(t, common.Unmarshal(readOnlyRecorder.Body.Bytes(), &childResponse))
	require.Len(t, childResponse.Data, 1)
	child := childResponse.Data[0]
	assert.Empty(t, child.Key)
	assert.Nil(t, child.BaseURL)
	assert.Nil(t, child.Setting)
	assert.Nil(t, child.HeaderOverride)
	assert.Empty(t, child.Other)
	assert.Empty(t, child.OtherSettings)
	assert.Empty(t, child.AggregateBaseURL)
	assert.Empty(t, child.AggregateProxy)
	assert.Empty(t, child.AggregateClientPolicy)
	assert.Empty(t, child.AggregateHeaderOverride)

	rootRecorder := httptest.NewRecorder()
	rootContext, _ := gin.CreateTestContext(rootRecorder)
	rootContext.Set("id", 1)
	rootContext.Set("role", common.RoleRootUser)
	GetChannelAggregates(rootContext)
	aggregateResponse = struct {
		Data []model.ChannelAggregate `json:"data"`
	}{}
	require.NoError(t, common.Unmarshal(rootRecorder.Body.Bytes(), &aggregateResponse))
	require.Len(t, aggregateResponse.Data, 1)
	assert.Equal(t, "http://proxy-user:proxy-pass@proxy.example:8080", aggregateResponse.Data[0].Proxy)
}

func TestUpdateChannelAggregatePreservesOmittedLimitsAndClearsExplicitNull(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.ChannelAggregate{}, &model.Log{}, &model.SystemTask{}))
	aggregate := &model.ChannelAggregate{
		Name:             "aggregate with limits",
		RPMLimit:         common.GetPointer(40),
		ConcurrencyLimit: common.GetPointer(6),
	}
	require.NoError(t, model.SaveChannelAggregate(aggregate))

	legacyBody, err := common.Marshal(map[string]any{
		"name":            "updated by older client",
		"base_url":        "",
		"remark":          "",
		"balance_mode":    "sum",
		"proxy":           "",
		"client_policy":   "",
		"header_override": "",
	})
	require.NoError(t, err)
	legacyRecorder := httptest.NewRecorder()
	legacyContext, _ := gin.CreateTestContext(legacyRecorder)
	legacyContext.Set("id", 42)
	legacyContext.Set("role", common.RoleRootUser)
	legacyContext.Params = gin.Params{{Key: "id", Value: strconv.Itoa(aggregate.Id)}}
	legacyContext.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/aggregates/"+strconv.Itoa(aggregate.Id),
		bytes.NewReader(legacyBody),
	)
	UpdateChannelAggregate(legacyContext)

	var updated model.ChannelAggregate
	require.NoError(t, db.First(&updated, "id = ?", aggregate.Id).Error)
	assert.Equal(t, "updated by older client", updated.Name)
	require.NotNil(t, updated.RPMLimit)
	require.NotNil(t, updated.ConcurrencyLimit)
	assert.Equal(t, 40, *updated.RPMLimit)
	assert.Equal(t, 6, *updated.ConcurrencyLimit)

	clearBody, err := common.Marshal(map[string]any{
		"name":              "updated by current client",
		"base_url":          "",
		"remark":            "",
		"balance_mode":      "sum",
		"rpm_limit":         nil,
		"concurrency_limit": 9,
		"proxy":             "",
		"client_policy":     "",
		"header_override":   "",
	})
	require.NoError(t, err)
	clearRecorder := httptest.NewRecorder()
	clearContext, _ := gin.CreateTestContext(clearRecorder)
	clearContext.Set("id", 42)
	clearContext.Set("role", common.RoleRootUser)
	clearContext.Params = gin.Params{{Key: "id", Value: strconv.Itoa(aggregate.Id)}}
	clearContext.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/aggregates/"+strconv.Itoa(aggregate.Id),
		bytes.NewReader(clearBody),
	)
	UpdateChannelAggregate(clearContext)

	require.NoError(t, db.First(&updated, "id = ?", aggregate.Id).Error)
	assert.Equal(t, "updated by current client", updated.Name)
	assert.Nil(t, updated.RPMLimit)
	require.NotNil(t, updated.ConcurrencyLimit)
	assert.Equal(t, 9, *updated.ConcurrencyLimit)
}

func TestMaterializeAggregateSettingsOnChannelEditDetach(t *testing.T) {
	aggregateID := 77
	childURL := "https://child.example/v1"
	childSetting := `{"proxy":"http://child-proxy.example:8080","http_protocol":"http1"}`
	childSettings := `{"client_policy":{"mode":"deny","clients":["child-only"]},"allow_speed":true}`
	childHeaders := `{"X-Override":"child","X-Child":"only"}`
	origin := &model.Channel{
		AggregateId:                    &aggregateID,
		InheritAggregateBaseURL:        true,
		InheritAggregateProxy:          true,
		InheritAggregateClientPolicy:   true,
		InheritAggregateHeaderOverride: true,
		BaseURL:                        &childURL,
		Setting:                        &childSetting,
		OtherSettings:                  childSettings,
		HeaderOverride:                 &childHeaders,
		AggregateBaseURL:               "https://shared.example/v1",
		AggregateProxy:                 "http://shared-proxy.example:8080",
		AggregateClientPolicy:          `{"mode":"allow","clients":["agy_cli"]}`,
		AggregateHeaderOverride:        `{"X-Shared":"parent","X-Override":"parent"}`,
	}
	updated := *origin
	updated.AggregateId = nil
	updated.InheritAggregateBaseURL = false
	updated.InheritAggregateProxy = false
	updated.InheritAggregateClientPolicy = false
	updated.InheritAggregateHeaderOverride = false
	formattedHeaders := "{\n  \"X-Override\": \"child\",\n  \"X-Child\": \"only\"\n}"
	updated.HeaderOverride = &formattedHeaders
	requestData := map[string]any{
		"aggregate_id":    nil,
		"base_url":        childURL,
		"setting":         childSetting,
		"settings":        childSettings,
		"header_override": formattedHeaders,
	}

	require.NoError(t, materializeAggregateSettingsForChannelUpdate(&updated, origin, requestData))
	require.NotNil(t, updated.BaseURL)
	assert.Equal(t, origin.AggregateBaseURL, *updated.BaseURL)
	var setting map[string]string
	require.NoError(t, common.Unmarshal([]byte(*updated.Setting), &setting))
	assert.Equal(t, origin.AggregateProxy, setting["proxy"])
	var otherSettings hostdto.ChannelOtherSettings
	require.NoError(t, common.Unmarshal([]byte(updated.OtherSettings), &otherSettings))
	assert.True(t, otherSettings.AllowSpeed)
	assert.Equal(t, "allow", otherSettings.ClientPolicy.Mode)
	assert.Equal(t, []string{"agy_cli"}, otherSettings.ClientPolicy.Clients)
	var headers map[string]string
	require.NoError(t, common.Unmarshal([]byte(*updated.HeaderOverride), &headers))
	assert.Equal(t, map[string]string{"X-Shared": "parent", "X-Override": "child", "X-Child": "only"}, headers)

	custom := *origin
	custom.AggregateId = nil
	custom.InheritAggregateBaseURL = false
	custom.InheritAggregateProxy = false
	custom.InheritAggregateClientPolicy = false
	custom.InheritAggregateHeaderOverride = false
	customURL := "https://custom.example/v1"
	customSetting := `{"proxy":"http://custom-proxy.example:8080"}`
	customSettings := `{"client_policy":{"mode":"deny","clients":["custom"]}}`
	customHeader := `{"X-Custom":"yes"}`
	custom.BaseURL = &customURL
	custom.Setting = &customSetting
	custom.OtherSettings = customSettings
	custom.HeaderOverride = &customHeader
	require.NoError(t, materializeAggregateSettingsForChannelUpdate(&custom, origin, map[string]any{
		"aggregate_id":    nil,
		"base_url":        customURL,
		"setting":         customSetting,
		"settings":        customSettings,
		"header_override": customHeader,
	}))
	assert.Equal(t, customURL, *custom.BaseURL)
	assert.Equal(t, customSetting, *custom.Setting)
	assert.Equal(t, customSettings, custom.OtherSettings)
	assert.Equal(t, customHeader, *custom.HeaderOverride)
}

func TestCopyChannelDetachedMaterializesInheritedSettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.ChannelAggregate{}, &model.Channel{}, &model.Log{}))
	aggregate := &model.ChannelAggregate{
		Name:           "copy source aggregate",
		BaseURL:        "https://shared.example.com/v1",
		Proxy:          "http://shared-proxy.example:8080",
		ClientPolicy:   `{"mode":"allow","clients":["agy_cli"]}`,
		HeaderOverride: `{"X-Shared":"parent"}`,
	}
	require.NoError(t, model.SaveChannelAggregate(aggregate))
	childURL := "https://child.example/v1"
	childSetting := `{"proxy":"http://child-proxy.example:8080"}`
	childSettings := `{"allow_speed":true}`
	childHeaders := `{"X-Child":"only"}`
	child := &model.Channel{
		Id:                             982,
		Name:                           "copy source",
		Type:                           1,
		Key:                            "channel-key",
		Models:                         "test-model",
		Group:                          "default",
		BaseURL:                        &childURL,
		Setting:                        &childSetting,
		OtherSettings:                  childSettings,
		HeaderOverride:                 &childHeaders,
		AggregateId:                    &aggregate.Id,
		InheritAggregateBaseURL:        true,
		InheritAggregateProxy:          true,
		InheritAggregateClientPolicy:   true,
		InheritAggregateHeaderOverride: true,
	}
	require.NoError(t, db.Create(child).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(child.Id)}}
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/copy?aggregate_mode=detach", nil)
	CopyChannel(ctx)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			ID int `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, recorder.Body.String())
	copied, err := model.GetChannelById(response.Data.ID, true)
	require.NoError(t, err)
	assert.Nil(t, copied.AggregateId)
	assert.False(t, copied.InheritAggregateBaseURL)
	assert.Equal(t, aggregate.BaseURL, *copied.BaseURL)
	assert.Equal(t, aggregate.Proxy, copied.GetSetting().Proxy)
	assert.True(t, copied.GetOtherSettings().AllowSpeed)
	assert.Equal(t, "allow", copied.GetOtherSettings().ClientPolicy.Mode)
	var copiedHeaders map[string]string
	require.NoError(t, common.Unmarshal([]byte(*copied.HeaderOverride), &copiedHeaders))
	assert.Equal(t, map[string]string{"X-Shared": "parent", "X-Child": "only"}, copiedHeaders)
}
