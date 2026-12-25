package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPromptAuditEndpointTokensAreWriteOnlyAndSurviveIDRename(t *testing.T) {
	current := []prompt_audit_setting.Endpoint{{
		ID: "old-id", BaseURL: "https://guard.example.com", Token: "top-secret-token",
	}}
	updates := []promptAuditEndpointUpdate{{
		ID: "new-id", OriginalID: "old-id", Name: "renamed", BaseURL: "https://guard.example.com",
		Model: "guard", TimeoutMS: 1000, InputLimit: 4000, Concurrency: 2, Enabled: true,
	}}
	merged := mergePromptAuditEndpointUpdates(current, updates)
	require.Len(t, merged, 1)
	assert.Equal(t, "new-id", merged[0].ID)
	assert.Equal(t, "top-secret-token", merged[0].Token)

	response := promptAuditConfigResponse(prompt_audit_setting.PromptAuditSetting{
		Endpoints: merged, ResumeMode: prompt_audit_setting.ModeBlocking,
		ResumeOutputMode: prompt_audit_setting.ModeAsyncAudit,
	})
	encoded, err := common.Marshal(response)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "top-secret-token")
	assert.Contains(t, string(encoded), `"has_token":true`)
	assert.Contains(t, string(encoded), `"enabled_categories":[]`)
	assert.Contains(t, string(encoded), `"groups":[]`)
	assert.Contains(t, string(encoded), `"resume_mode":"blocking"`)
	assert.Contains(t, string(encoded), `"resume_output_mode":"async_audit"`)

	clear := ""
	updates[0].Token = &clear
	cleared := mergePromptAuditEndpointUpdates(current, updates)
	require.Len(t, cleared, 1)
	assert.Empty(t, cleared[0].Token)
}

func TestPromptAuditResumeModesSurviveDisableAndReload(t *testing.T) {
	current := prompt_audit_setting.PromptAuditSetting{
		Mode:             prompt_audit_setting.ModeBlocking,
		OutputMode:       prompt_audit_setting.ModeAsyncAudit,
		ResumeMode:       prompt_audit_setting.ModeOff,
		ResumeOutputMode: prompt_audit_setting.ModeOff,
	}
	proposed := current
	proposed.Mode = prompt_audit_setting.ModeOff
	proposed.OutputMode = prompt_audit_setting.ModeOff
	off := prompt_audit_setting.ModeOff
	update := promptAuditConfigUpdate{Mode: &off, OutputMode: &off}

	resumeMode, resumeOutputMode, err := resolvePromptAuditResumeModes(current, proposed, update)
	require.NoError(t, err)
	assert.Equal(t, prompt_audit_setting.ModeBlocking, resumeMode)
	assert.Equal(t, prompt_audit_setting.ModeAsyncAudit, resumeOutputMode)

	// A fresh handler sees the persisted off state and must retain the saved
	// modes instead of depending on component memory from before the reload.
	reloaded := prompt_audit_setting.PromptAuditSetting{
		Mode: prompt_audit_setting.ModeOff, OutputMode: prompt_audit_setting.ModeOff,
		ResumeMode: resumeMode, ResumeOutputMode: resumeOutputMode,
	}
	resumeMode, resumeOutputMode, err = resolvePromptAuditResumeModes(reloaded, reloaded, promptAuditConfigUpdate{})
	require.NoError(t, err)
	assert.Equal(t, prompt_audit_setting.ModeBlocking, resumeMode)
	assert.Equal(t, prompt_audit_setting.ModeAsyncAudit, resumeOutputMode)
}

func TestUpdatePromptAuditConfigRejectsOversizedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/prompt-audit/config",
		strings.NewReader("{\"review_prompt\":\""+strings.Repeat("x", 2*1024*1024)+"\"}"),
	)

	UpdatePromptAuditConfig(context)

	assert.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestPromptAuditStorageCannotBypassMigrationThroughGenericOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, value := range []string{"true", "false"} {
		t.Run(value, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodPut, "/api/option", strings.NewReader(`{"key":"prompt_audit.shared_content_enabled","value":`+value+`}`))
			UpdateOption(context)
			assert.Equal(t, http.StatusOK, recorder.Code)
			var response struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			assert.False(t, response.Success)
			assert.Contains(t, response.Message, "after migration")
		})
	}
}

func TestPromptAuditEndpointURLChangeCannotForwardStoredToken(t *testing.T) {
	current := []prompt_audit_setting.Endpoint{{
		ID: "primary", BaseURL: "https://guard.example.com/v1", Token: "top-secret-token",
	}}
	updates := []promptAuditEndpointUpdate{{
		ID: "primary", Name: "redirected", BaseURL: "https://attacker.example.com/v1",
		Model: "guard", TimeoutMS: 1000, InputLimit: 4000, Concurrency: 2, Enabled: true,
	}}

	merged := mergePromptAuditEndpointUpdates(current, updates)
	require.Len(t, merged, 1)
	assert.Empty(t, merged[0].Token)

	replacement := "new-explicit-token"
	updates[0].Token = &replacement
	merged = mergePromptAuditEndpointUpdates(current, updates)
	require.Len(t, merged, 1)
	assert.Equal(t, replacement, merged[0].Token)
}

func TestPromptAuditRejectsEnabledSelfReferencingEndpoints(t *testing.T) {
	previousAddress := system_setting.ServerAddress
	system_setting.ServerAddress = "https://gateway.example.com"
	t.Cleanup(func() { system_setting.ServerAddress = previousAddress })

	for _, endpoint := range []prompt_audit_setting.Endpoint{
		{ID: "guard", Protocol: prompt_audit_setting.EndpointProtocolQwen3Guard, BaseURL: "https://GATEWAY.example.com.:9443/v1", Enabled: true},
		{ID: "typesafe", Protocol: prompt_audit_setting.EndpointProtocolTypeSafe, BaseURL: "http://gateway.example.com/v1", Enabled: true},
		{ID: "moderation", Protocol: prompt_audit_setting.EndpointProtocolModeration, BaseURL: "https://gateway.example.com/v1/moderations", Enabled: true},
	} {
		err := rejectPromptAuditSelfReference([]prompt_audit_setting.Endpoint{endpoint})
		require.Error(t, err, "enabled %s endpoint must not recurse through the gateway", endpoint.Protocol)
	}

	disabled := prompt_audit_setting.Endpoint{
		ID: "disabled", Protocol: prompt_audit_setting.EndpointProtocolQwen3Guard,
		BaseURL: "https://gateway.example.com/v1", Enabled: false,
	}
	assert.NoError(t, rejectPromptAuditSelfReference([]prompt_audit_setting.Endpoint{disabled}))
}

func TestPromptAuditModerationThresholdsCanResetToZero(t *testing.T) {
	current := []prompt_audit_setting.Endpoint{{
		ID:              "mod-1",
		Protocol:        prompt_audit_setting.EndpointProtocolModeration,
		BaseURL:         "https://api.openai.com/v1",
		Model:           prompt_audit_setting.DefaultModerationModel,
		Purpose:         prompt_audit_setting.EndpointPurposeClassify,
		BlockThreshold:  0.80,
		ReviewThreshold: 0.40,
		Enabled:         true,
	}}

	// Omitting thresholds preserves stored values.
	omitted := mergePromptAuditEndpointUpdates(current, []promptAuditEndpointUpdate{{
		ID: "mod-1", Protocol: prompt_audit_setting.EndpointProtocolModeration,
		BaseURL: "https://api.openai.com/v1", Model: prompt_audit_setting.DefaultModerationModel,
		Purpose: prompt_audit_setting.EndpointPurposeClassify, Enabled: true,
	}})
	require.Len(t, omitted, 1)
	assert.Equal(t, 0.80, omitted[0].BlockThreshold)
	assert.Equal(t, 0.40, omitted[0].ReviewThreshold)

	// Explicitly sending 0 resets moderation thresholds back to upstream boolean flag mode.
	zero := 0.0
	reset := mergePromptAuditEndpointUpdates(current, []promptAuditEndpointUpdate{{
		ID: "mod-1", Protocol: prompt_audit_setting.EndpointProtocolModeration,
		BaseURL: "https://api.openai.com/v1", Model: prompt_audit_setting.DefaultModerationModel,
		Purpose: prompt_audit_setting.EndpointPurposeClassify, Enabled: true,
		BlockThreshold: &zero, ReviewThreshold: &zero,
	}})
	require.Len(t, reset, 1)
	assert.Zero(t, reset[0].BlockThreshold)
	assert.Zero(t, reset[0].ReviewThreshold)
}

// TestPromptAuditRetiredFiltersAreRefused covers the filters the records screen
// no longer offers. A client that still sends one — a page loaded before the
// upgrade, a script — must be refused: run with the filter dropped, a preview
// and the deletion that trusts it would cover every user's records.
func TestPromptAuditRetiredFiltersAreRefused(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, testCase := range []struct {
		name    string
		handler gin.HandlerFunc
		method  string
		target  string
		body    string
	}{
		{name: "listing", handler: ListPromptAudits, method: http.MethodGet, target: "/api/prompt-audit/events?user_id=42"},
		{name: "statistics", handler: GetPromptAuditStats, method: http.MethodGet, target: "/api/prompt-audit/stats?prompt_hash=abc"},
		{name: "deletion preview", handler: PreviewDeletePromptAudits, method: http.MethodPost, target: "/api/prompt-audit/events/delete-preview", body: `{"filter":{"user_id":42}}`},
		{name: "deletion", handler: DeletePromptAudits, method: http.MethodDelete, target: "/api/prompt-audit/events", body: `{"filter":{"endpoint_id":"guard"},"expected_count":1,"max_id":9}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(testCase.method, testCase.target, strings.NewReader(testCase.body))
			testCase.handler(context)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Contains(t, recorder.Body.String(), "no longer supported")
		})
	}

	// Ordinary filters continue to parse from the query and request body.
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodGet, "/api/prompt-audit/events?model=guarded-model&detector=wordlist", nil)
	filter, retired, err := promptAuditFilterFromQuery(context)
	assert.Empty(t, retired)
	assert.NoError(t, err)
	assert.Equal(t, model.PromptAuditFilter{Model: "guarded-model", Detector: "wordlist"}, filter)
	assert.Equal(t, model.PromptAuditFilter{Detector: "model", Username: "alice"},
		promptAuditFilterRequest{Detector: " model ", Username: "alice"}.toModel())
}

func TestPromptAuditListingRejectsInvalidPaginationAndTimeFilters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, testCase := range []struct {
		name    string
		handler gin.HandlerFunc
		target  string
	}{
		{name: "invalid page", handler: ListPromptAudits, target: "/api/prompt-audit/events?page=invalid"},
		{name: "duplicate page", handler: ListPromptAudits, target: "/api/prompt-audit/events?page=1&page=2"},
		{name: "oversized page", handler: ListPromptAudits, target: "/api/prompt-audit/events?page_size=201"},
		{name: "overflowing offset", handler: ListPromptAudits, target: "/api/prompt-audit/events?page=9223372036854775807&page_size=200"},
		{name: "invalid start time", handler: ListPromptAudits, target: "/api/prompt-audit/events?start_time=invalid"},
		{name: "duplicate end time", handler: GetPromptAuditStats, target: "/api/prompt-audit/stats?end_time=100&end_time=200"},
		{name: "negative start time", handler: GetPromptAuditStats, target: "/api/prompt-audit/stats?start_time=-1"},
		{name: "reversed time range", handler: GetPromptAuditStats, target: "/api/prompt-audit/stats?start_time=200&end_time=100"},
		{name: "group id no longer supported", handler: ListPromptAudits, target: "/api/prompt-audit/events?group_id=1"},
		{name: "collapse mode no longer supported", handler: ListPromptAudits, target: "/api/prompt-audit/events?collapse_repeats=true"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, testCase.target, nil)
			testCase.handler(context)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
		})
	}
}

func TestPromptAuditDeleteEndpointsRejectInvalidFilterRanges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, testCase := range []struct {
		name    string
		handler gin.HandlerFunc
		method  string
		body    string
	}{
		{name: "preview negative start", handler: PreviewDeletePromptAudits, method: http.MethodPost, body: `{"filter":{"start_time":-1}}`},
		{name: "preview reversed range", handler: PreviewDeletePromptAudits, method: http.MethodPost, body: `{"filter":{"start_time":200,"end_time":100}}`},
		{name: "preview nonpositive id", handler: PreviewDeletePromptAudits, method: http.MethodPost, body: `{"filter":{"ids":[0]}}`},
		{name: "delete negative end", handler: DeletePromptAudits, method: http.MethodDelete, body: `{"filter":{"end_time":-1},"expected_count":0,"max_id":1}`},
		{name: "delete negative boundary", handler: DeletePromptAudits, method: http.MethodDelete, body: `{"filter":{},"expected_count":0,"max_id":-1}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(testCase.method, "/api/prompt-audit/events", strings.NewReader(testCase.body))
			testCase.handler(context)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
		})
	}
}

func TestPromptAuditDetailRejectsInvalidContentStage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, target := range []string{
		"/api/prompt-audit/events/1?stage=unknown",
		"/api/prompt-audit/events/1?stage=user&stage=body",
		"/api/prompt-audit/events/1?stage=",
	} {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodGet, target, nil)
		GetPromptAudit(context)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, target)
	}
}

func TestGetPromptAuditRedactsDatabaseErrorsAndPreservesNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB := model.DB
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = database
	t.Cleanup(func() {
		model.DB = previousDB
		_ = sqlDB.Close()
	})

	request := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodGet, "/api/prompt-audit/events/42", nil)
		context.Params = gin.Params{{Key: "id", Value: "42"}}
		GetPromptAudit(context)
		return recorder
	}

	internalFailure := request()
	assert.Equal(t, http.StatusOK, internalFailure.Code, "the existing ApiError status is preserved")
	assert.Contains(t, internalFailure.Body.String(), promptAuditInternalError)
	assert.NotContains(t, internalFailure.Body.String(), "no such table")
	assert.NotContains(t, internalFailure.Body.String(), "prompt_audits")

	require.NoError(t, model.MigratePromptAuditStorage(database))
	notFound := request()
	assert.Equal(t, http.StatusNotFound, notFound.Code)
	assert.Contains(t, notFound.Body.String(), model.ErrPromptAuditNotFound.Error())
}

func TestPromptAuditStorageErrorResponseRedactsInternalCause(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	respondPromptAuditStorageError(context, errors.New(`SQLSTATE 42P01: relation "private_audit_table" does not exist`))

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "An unexpected error occurred")
	assert.NotContains(t, recorder.Body.String(), "SQLSTATE")
	assert.NotContains(t, recorder.Body.String(), "private_audit_table")
}

func TestListPromptAuditsReturnsEachRequestIndependently(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB := model.DB
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, model.MigratePromptAuditStorage(database))
	require.NoError(t, database.AutoMigrate(&model.User{}))
	model.DB = database
	t.Cleanup(func() {
		model.DB = previousDB
		_ = sqlDB.Close()
	})
	for _, audit := range []model.PromptAudit{
		{UserID: 7, SessionKey: "trace-session", GroupKey: "trace-question", RequestKind: "prompt", PromptHash: "same-text", Status: model.PromptAuditStatusDone, Decision: "pass", CreatedAt: 100},
		{UserID: 7, SessionKey: "trace-session", GroupKey: "trace-question", RequestKind: "step", PromptHash: "same-text", Status: model.PromptAuditStatusFailed, Decision: "unavailable", CreatedAt: 110},
	} {
		audit.FullPrompt = []byte("private full request")
		audit.ScanPayload = []byte(`{"segments":[{"text":"private inspected request"}]}`)
		require.NoError(t, model.CreatePromptAudit(&audit))
	}
	router := gin.New()
	router.GET("/events", ListPromptAudits)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/events?page=1&page_size=20", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "private full request")
	assert.NotContains(t, recorder.Body.String(), "private inspected request")
	var response struct {
		Data struct {
			Items []model.PromptAuditResponse `json:"items"`
			Total int64                       `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.EqualValues(t, 2, response.Data.Total)
	require.Len(t, response.Data.Items, 2, "same-session requests are listed as independent records")
	for _, event := range response.Data.Items {
		assert.Empty(t, event.FullPrompt)
		assert.Nil(t, event.ScanPayload)
		assert.NotEmpty(t, event.SessionKey, "trace metadata remains on each event")
	}
}

// TestListPromptAuditArchivesKeepsEmptyVolumesIterable covers the storage
// screen: an archive that is exported but not yet verified has an empty
// volumes column, and the list must report it as [] rather than null so
// clients can iterate it without a nil check.
func TestListPromptAuditArchivesKeepsEmptyVolumesIterable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB := model.DB
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, database.AutoMigrate(&model.PromptAuditArchive{}))
	model.DB = database
	t.Cleanup(func() {
		model.DB = previousDB
		_ = sqlDB.Close()
	})

	require.NoError(t, database.Create(&model.PromptAuditArchive{
		ID: strings.Repeat("a", 32), SourceID: strings.Repeat("b", 32), Day: "2026-11-23",
		Sequence: 1, Status: "ready", CreatedAt: 1796647340,
	}).Error)
	require.NoError(t, database.Create(&model.PromptAuditArchive{
		ID: strings.Repeat("c", 32), SourceID: strings.Repeat("b", 32), Day: "2026-11-24",
		Sequence: 2, Status: "ready", Volumes: "null", CreatedAt: 1796733740,
	}).Error)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/prompt-audit/archives", nil)
	ListPromptAuditArchives(context)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
		Data    []struct {
			Volumes []model.PromptAuditArchiveVolume `json:"volumes"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.Len(t, response.Data, 2)
	for _, item := range response.Data {
		require.NotNil(t, item.Volumes)
		require.Empty(t, item.Volumes)
	}
	require.NotContains(t, recorder.Body.String(), `"volumes":null`)
	require.Contains(t, recorder.Body.String(), `"volumes":[]`)
}
