package controller

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service/modellab"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupModelLabTestDB(t *testing.T) {
	t.Helper()
	prevDB := model.DB
	db, err := gorm.Open(sqlite.Open("file:model_lab_"+common.GetUUID()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ModelLabCase{}, &model.ModelLabRun{}, &model.ModelLabResult{}, &model.SystemTask{}))
	model.DB = db
	t.Cleanup(func() {
		model.DB = prevDB
	})
}

func TestModelLabPermissionsAndSidebarDefaults(t *testing.T) {
	cfg := model_lab_setting.Setting{
		DegradationEnabled: true,
		FingerprintEnabled: false,
		BoardVisibility:    model_lab_setting.VisibilityAllowedGroups,
		BoardAllowedGroups: []string{"vip"},
		SelfTestVisibility: model_lab_setting.VisibilityAdminOnly,
	}
	cfg.PublishConfig()
	t.Cleanup(func() {
		def := model_lab_setting.Setting{
			DegradationEnabled: true,
			FingerprintEnabled: true,
			BoardVisibility:    model_lab_setting.VisibilityAllAuthenticated,
			SelfTestVisibility: model_lab_setting.VisibilityAllAuthenticated,
		}
		def.PublishConfig()
	})

	vipPerms := calculateUserPermissions(common.RoleCommonUser, []string{"vip"})
	resMap, ok := vipPerms["resources"].(map[string]any)
	if !ok {
		// Direct typed map from resource_modules.EvaluateAll
		typed := vipPerms["resources"]
		raw, err := common.Marshal(typed)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(raw, &resMap))
	}
	degEntry, ok := resMap["degradation_test"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, degEntry["enabled"])

	fpEntry, ok := resMap["fingerprint_test"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, false, fpEntry["enabled"])

	// Legacy account_pool top-level key must remain present for backwards compatibility.
	_, hasLegacyAccountPool := vipPerms["account_pool"]
	assert.True(t, hasLegacyAccountPool)

	// Default sidebar config must expose resources section with registered modules.
	rawSidebar := generateDefaultSidebarConfig(common.RoleCommonUser)
	var sidebarCfg map[string]map[string]bool
	require.NoError(t, common.Unmarshal([]byte(rawSidebar), &sidebarCfg))
	assert.True(t, sidebarCfg["resources"]["enabled"])
	assert.True(t, sidebarCfg["resources"]["accountPool"])
	assert.True(t, sidebarCfg["resources"]["degradationTest"])
	assert.True(t, sidebarCfg["resources"]["fingerprintTest"])
}

func TestModelLabSettingsRejectInsecureReferenceBankURLs(t *testing.T) {
	cfg := *model_lab_setting.GetSettingSnapshot()
	cfg.LmfpdBankURLs = []string{"http://8.8.8.8/data/"}
	_, err := model_lab_setting.PrepareSetting(cfg)
	require.ErrorContains(t, err, "invalid URL")
}

func TestModelLabBoardFilteringRequiresConfiguredTargetAndUsableGroup(t *testing.T) {
	cfg := &model_lab_setting.Setting{InspectionTargets: []model_lab_setting.InspectionTarget{
		{PublicID: "public", VisibleGroups: []string{}},
		{PublicID: "restricted", VisibleGroups: []string{"retired-model-lab-group"}},
	}}
	results := []model.ModelLabResult{
		{TargetPublicID: "public"},
		{TargetPublicID: "restricted"},
		{TargetPublicID: "removed-target"},
	}
	filtered := modellab.FilterBoardResultsForUser(results, cfg, common.RoleCommonUser, []string{"default"})
	require.Len(t, filtered, 1)
	assert.Equal(t, "public", filtered[0].TargetPublicID)
}

func TestModelLabBoardHistoryRequiresSuite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, handler := range []gin.HandlerFunc{GetModelLabBoardRuns, GetModelLabBoardRunDetail} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/model-lab/board/runs", nil)
		handler(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	}
}

func TestModelLabInspectRejectsMalformedRequestBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/model-lab/admin/inspect", bytes.NewBufferString("["))
	c.Request.Header.Set("Content-Type", "application/json")
	TriggerModelLabInspect(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "invalid_request")
}

func TestModelLabBoardRunDetailIsScopedToRequestedSuite(t *testing.T) {
	setupModelLabTestDB(t)
	gin.SetMode(gin.TestMode)

	previous := *model_lab_setting.GetSettingSnapshot()
	defer previous.PublishConfig()
	settings := previous
	settings.DegradationEnabled = true
	settings.FingerprintEnabled = true
	settings.BoardVisibility = model_lab_setting.VisibilityAllAuthenticated
	settings.PublishConfig()

	for _, run := range []*model.ModelLabRun{
		{
			RunID:     "ml_degradation_only",
			Mode:      model.ModelLabModeBoard,
			Suite:     model_lab_setting.SuiteDegradation,
			Status:    model.ModelLabRunSucceeded,
			StartedAt: 100,
		},
		{
			RunID:            "ml_all_suites",
			Mode:             model.ModelLabModeBoard,
			Suite:            "all",
			Status:           model.ModelLabRunSucceeded,
			TotalTargets:     9,
			CompletedTargets: 9,
			SummaryJSON:      model.ModelLabLongText(`{"total_probes":99}`),
			StartedAt:        101,
		},
		{
			RunID:            "ml_fingerprint_only",
			Mode:             model.ModelLabModeBoard,
			Suite:            model_lab_setting.SuiteFingerprint,
			Status:           model.ModelLabRunSucceeded,
			TotalTargets:     4,
			CompletedTargets: 4,
			SummaryJSON:      model.ModelLabLongText(`{"total_probes":44,"passed":40,"failed":4}`),
			StartedAt:        102,
		},
	} {
		require.NoError(t, model.CreateModelLabRun(context.Background(), run))
	}

	callDetail := func(runID string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/model-lab/board/runs/"+runID+"?suite=fingerprint", nil)
		c.Params = gin.Params{{Key: "runId", Value: runID}}
		c.Set("role", common.RoleCommonUser)
		GetModelLabBoardRunDetail(c)
		return w
	}

	wrongSuiteResponse := callDetail("ml_degradation_only")
	assert.Equal(t, http.StatusNotFound, wrongSuiteResponse.Code)

	allSuitesResponse := callDetail("ml_all_suites")
	require.Equal(t, http.StatusOK, allSuitesResponse.Code)
	var payload struct {
		Data struct {
			Run modellab.RunDTO `json:"run"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(allSuitesResponse.Body.Bytes(), &payload))
	assert.Zero(t, payload.Data.Run.TotalTargets)
	assert.Zero(t, payload.Data.Run.CompletedTargets)
	assert.Nil(t, payload.Data.Run.Summary)

	specificSuiteResponse := callDetail("ml_fingerprint_only")
	require.Equal(t, http.StatusOK, specificSuiteResponse.Code)
	require.NoError(t, common.Unmarshal(specificSuiteResponse.Body.Bytes(), &payload))
	assert.Zero(t, payload.Data.Run.TotalTargets)
	assert.Zero(t, payload.Data.Run.CompletedTargets)
	assert.Nil(t, payload.Data.Run.Summary)

}

func TestModelLabDegradationSelfTestRejectsEmptyCaseSelection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := *model_lab_setting.GetSettingSnapshot()
	settings := previous
	settings.DegradationEnabled = true
	settings.SelfTestVisibility = model_lab_setting.VisibilityAllAuthenticated
	settings.PublishConfig()
	t.Cleanup(func() { previous.PublishConfig() })

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/model-lab/self-test/degradation", bytes.NewBufferString(`{"model":"gpt-test","case_keys":[]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", 17)
	c.Set("role", common.RoleCommonUser)
	RunDegradationSelfTest(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "case_keys_required")
}

func TestModelLabDegradationSelfTestRejectsUnavailableCasesBeforeGuard(t *testing.T) {
	setupModelLabTestDB(t)
	gin.SetMode(gin.TestMode)
	previousConfig := *model_lab_setting.GetSettingSnapshot()
	settings := previousConfig
	settings.DegradationEnabled = true
	settings.SelfTestVisibility = model_lab_setting.VisibilityAllAuthenticated
	settings.PublishConfig()
	t.Cleanup(func() { previousConfig.PublishConfig() })
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedisEnabled })
	previousGuard := defaultModelLabSelfTestGuard
	defaultModelLabSelfTestGuard = &modelLabSelfTestGuard{}
	t.Cleanup(func() { defaultModelLabSelfTestGuard = previousGuard })

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/model-lab/self-test/degradation", bytes.NewBufferString(`{"model":"gpt-test","case_keys":["missing-case"]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", 17)
	c.Set("role", common.RoleCommonUser)
	RunDegradationSelfTest(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "case_keys_invalid")
	assert.Empty(t, defaultModelLabSelfTestGuard.activeByUser)
	assert.Empty(t, defaultModelLabSelfTestGuard.lastRunAt)
	assert.Empty(t, defaultModelLabSelfTestGuard.dailyCountByUser)
}

func TestModelLabCasePayloadRespectsDatabaseStringWidths(t *testing.T) {
	tests := []struct {
		name    string
		payload adminCasePayload
		wantErr string
	}{
		{
			name: "case key",
			payload: adminCasePayload{
				CaseKey: strings.Repeat("k", 65),
				Title:   "title",
				Prompt:  "prompt",
			},
			wantErr: "Case key cannot exceed 64 characters",
		},
		{
			name: "title",
			payload: adminCasePayload{
				Title:  strings.Repeat("t", 129),
				Prompt: "prompt",
			},
			wantErr: "Title cannot exceed 128 characters",
		},
		{
			name: "category",
			payload: adminCasePayload{
				Category: strings.Repeat("c", 33),
				Title:    "title",
				Prompt:   "prompt",
			},
			wantErr: "Category cannot exceed 32 characters",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateAdminCasePayload(&test.payload)
			require.Error(t, err)
			assert.EqualError(t, err, test.wantErr)
		})
	}

	unicodeTitle := adminCasePayload{Title: strings.Repeat("界", 128), Prompt: "prompt"}
	assert.NoError(t, validateAdminCasePayload(&unicodeTitle))
}

func TestModelLabSelfTestLimitStoreFailureFailsClosed(t *testing.T) {
	setupModelLabTestDB(t)
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedisEnabled })
	db, err := model.DB.DB()
	require.NoError(t, err)
	require.NoError(t, db.Close())

	guard := &modelLabSelfTestGuard{
		activeByUser: make(map[int]int),
		lastRunAt:    make(map[int]time.Time),
	}
	_, status, code, _, _ := guard.Acquire(context.Background(), 7, &model_lab_setting.Setting{
		SelfTestDailyLimitPerUser: 1,
	})
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "model_lab_limit_unavailable", code)
	assert.Empty(t, guard.activeByUser)
	assert.Empty(t, guard.lastRunAt)
}

func TestModelLabSelfTestGuardSharesLimitsAcrossInstances(t *testing.T) {
	setupModelLabTestDB(t)
	server := miniredis.RunT(t)
	previousRedisEnabled, previousRedis := common.RedisEnabled, common.RDB
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousRedisEnabled, previousRedis
		_ = client.Close()
	})

	firstNode := &modelLabSelfTestGuard{}
	secondNode := &modelLabSelfTestGuard{}
	baseConfig := &model_lab_setting.Setting{SelfTestMaxConcurrentPerUsr: 1}
	release, status, _, _, _ := firstNode.Acquire(context.Background(), 101, baseConfig)
	require.Zero(t, status)
	_, status, code, _, _ := secondNode.Acquire(context.Background(), 101, baseConfig)
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "model_lab_concurrent_limit", code)
	release()

	cooldownConfig := &model_lab_setting.Setting{SelfTestMaxConcurrentPerUsr: 2, SelfTestCooldownSeconds: 60}
	release, status, _, _, _ = firstNode.Acquire(context.Background(), 102, cooldownConfig)
	require.Zero(t, status)
	release()
	_, status, code, retryAfter, _ := secondNode.Acquire(context.Background(), 102, cooldownConfig)
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "model_lab_cooldown", code)
	assert.Greater(t, retryAfter, 0)

	dailyConfig := &model_lab_setting.Setting{SelfTestMaxConcurrentPerUsr: 1, SelfTestDailyLimitPerUser: 1}
	release, status, _, _, _ = firstNode.Acquire(context.Background(), 103, dailyConfig)
	require.Zero(t, status)
	release()
	_, status, code, _, _ = secondNode.Acquire(context.Background(), 103, dailyConfig)
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "model_lab_daily_limit", code)
}

func TestModelLabSelfTestGuardReservesLocalCooldownAndDailyQuota(t *testing.T) {
	setupModelLabTestDB(t)
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedisEnabled })
	guard := &modelLabSelfTestGuard{}

	release, status, _, _, _ := guard.Acquire(context.Background(), 201, &model_lab_setting.Setting{
		SelfTestMaxConcurrentPerUsr: 2,
		SelfTestCooldownSeconds:     30,
	})
	require.Zero(t, status)
	_, status, code, retryAfter, _ := guard.Acquire(context.Background(), 201, &model_lab_setting.Setting{
		SelfTestMaxConcurrentPerUsr: 2,
		SelfTestCooldownSeconds:     30,
	})
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "model_lab_cooldown", code)
	assert.Greater(t, retryAfter, 0)
	release()

	dailyConfig := &model_lab_setting.Setting{
		SelfTestMaxConcurrentPerUsr: 2,
		SelfTestDailyLimitPerUser:   1,
	}
	release, status, _, _, _ = guard.Acquire(context.Background(), 202, dailyConfig)
	require.Zero(t, status)
	_, status, code, _, _ = guard.Acquire(context.Background(), 202, dailyConfig)
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "model_lab_daily_limit", code)
	release()
}

func TestModelLabGeminiChannelRequestPreservesSystemInstruction(t *testing.T) {
	request := modellab.BuildModelLabChannelDTO(modellab.CallRequest{Messages: []modellab.CallMessage{
		{Role: "system", Content: "follow these rules"},
		{Role: "user", Content: "answer"},
	}}, "gemini-test", string(constant.EndpointTypeGemini), false)

	gemini, ok := request.(*dto.GeminiChatRequest)
	require.True(t, ok)
	require.NotNil(t, gemini.SystemInstructions)
	assert.Equal(t, []dto.GeminiPart{{Text: "follow these rules"}}, gemini.SystemInstructions.Parts)
	require.Len(t, gemini.Contents, 1)
	assert.Equal(t, "user", gemini.Contents[0].Role)
	assert.Equal(t, "answer", gemini.Contents[0].Parts[0].Text)
}

func TestExtractResponseTextAndUsageSupportsGeminiSSE(t *testing.T) {
	response := []byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"The answer is \"}]}}]}\n" +
		"data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"42\"}]}}],\"usageMetadata\":{\"promptTokenCount\":12,\"candidatesTokenCount\":4}}\n")

	content, _, _, promptTokens, completionTokens := modellab.ExtractResponseTextAndUsage(response, true)
	assert.Equal(t, "The answer is 42", content)
	assert.Equal(t, 12, promptTokens)
	assert.Equal(t, 4, completionTokens)
}

func TestModelLabBoardRedactionAndVisibleGroups(t *testing.T) {
	setupModelLabTestDB(t)
	gin.SetMode(gin.TestMode)

	cfg := model_lab_setting.Setting{
		DegradationEnabled: true,
		FingerprintEnabled: true,
		BoardVisibility:    model_lab_setting.VisibilityAllAuthenticated,
		SelfTestVisibility: model_lab_setting.VisibilityAllAuthenticated,
		InspectionTargets: []model_lab_setting.InspectionTarget{
			{
				PublicID:      "tgt_public",
				DisplayName:   "GPT-5 Public",
				Model:         "gpt-5",
				Mode:          model_lab_setting.TargetModeChannel,
				ChannelID:     42,
				Suites:        []string{model_lab_setting.SuiteDegradation},
				VisibleGroups: []string{},
				Enabled:       true,
			},
			{
				PublicID:      "tgt_vip_only",
				DisplayName:   "Claude VIP",
				Model:         "claude-opus-4-6",
				Mode:          model_lab_setting.TargetModeChannel,
				ChannelID:     99,
				Suites:        []string{model_lab_setting.SuiteDegradation},
				VisibleGroups: []string{"vip"},
				Enabled:       true,
			},
		},
	}
	cfg.PublishConfig()

	ctx := context.Background()
	run := &model.ModelLabRun{
		RunID:        "ml_test_board_1",
		Mode:         model.ModelLabModeBoard,
		Suite:        model_lab_setting.SuiteDegradation,
		TriggerType:  model.ModelLabTriggerManual,
		Status:       model.ModelLabRunSucceeded,
		TotalTargets: 2,
		StartedAt:    common.GetTimestamp(),
		FinishedAt:   common.GetTimestamp(),
	}
	require.NoError(t, model.CreateModelLabRun(ctx, run))

	score := 95.0
	require.NoError(t, model.CreateModelLabResult(ctx, &model.ModelLabResult{
		RunID:          run.RunID,
		Mode:           model.ModelLabModeBoard,
		Suite:          model_lab_setting.SuiteDegradation,
		TargetPublicID: "tgt_public",
		DisplayName:    "GPT-5 Public",
		ModelName:      "gpt-5",
		ChannelID:      42,
		ProbeKey:       "builtin:candy_reasoning",
		Status:         model.ModelLabResultPassed,
		Score:          &score,
		QuotaUsed:      1234,
		ErrorMessage:   "internal channel 42 upstream timeout",
	}))
	require.NoError(t, model.CreateModelLabResult(ctx, &model.ModelLabResult{
		RunID:          run.RunID,
		Mode:           model.ModelLabModeBoard,
		Suite:          model_lab_setting.SuiteDegradation,
		TargetPublicID: "tgt_vip_only",
		DisplayName:    "Claude VIP",
		ModelName:      "claude-opus-4-6",
		ChannelID:      99,
		ProbeKey:       "builtin:candy_reasoning",
		Status:         model.ModelLabResultPassed,
		Score:          &score,
	}))

	// 1. Non-admin standard user: sees only tgt_public, with channel_id/quota_used/error_message stripped.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/model-lab/board?suite=degradation", nil)
	c.Set("id", 7)
	c.Set("role", common.RoleCommonUser)
	common.SetContextKey(c, constant.ContextKeyUserGroups, []string{"default"})
	GetModelLabBoard(c)
	require.Equal(t, http.StatusOK, w.Code)

	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Results []modellab.BoardResultDTO `json:"results"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.Len(t, body.Data.Results, 1)
	assert.Equal(t, "tgt_public", body.Data.Results[0].TargetPublicID)
	assert.Equal(t, 0, body.Data.Results[0].ChannelID)
	assert.Equal(t, 0, body.Data.Results[0].QuotaUsed)
	assert.Empty(t, body.Data.Results[0].ErrorMessage)

	// 2. Root user: sees both targets and admin fields.
	wAdmin := httptest.NewRecorder()
	cAdmin, _ := gin.CreateTestContext(wAdmin)
	cAdmin.Request = httptest.NewRequest(http.MethodGet, "/api/model-lab/board?suite=degradation", nil)
	cAdmin.Set("id", 1)
	cAdmin.Set("role", common.RoleRootUser)
	GetModelLabBoard(cAdmin)
	require.Equal(t, http.StatusOK, wAdmin.Code)

	var adminBody struct {
		Data struct {
			Results []modellab.BoardResultDTO `json:"results"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(wAdmin.Body.Bytes(), &adminBody))
	require.Len(t, adminBody.Data.Results, 2)
	assert.Equal(t, 42, adminBody.Data.Results[0].ChannelID)
	assert.Equal(t, 1234, adminBody.Data.Results[0].QuotaUsed)
}

func TestModelLabBuiltinSeedAndExpiredCleanup(t *testing.T) {
	setupModelLabTestDB(t)
	ctx := context.Background()

	builtin := model.ModelLabCase{CaseKey: "builtin:stable", Title: "Seeded title", Prompt: "first"}
	require.NoError(t, model.UpsertBuiltinModelLabCases(ctx, []model.ModelLabCase{builtin}))
	require.NoError(t, model.DB.Model(&model.ModelLabCase{}).Where("case_key = ?", builtin.CaseKey).Update("title", "operator edit").Error)
	require.NoError(t, model.UpsertBuiltinModelLabCases(ctx, []model.ModelLabCase{builtin}))
	storedCase, err := model.GetModelLabCaseByKey(ctx, builtin.CaseKey)
	require.NoError(t, err)
	assert.Equal(t, "operator edit", storedCase.Title)

	const expiredCount = 1100
	runs := make([]model.ModelLabRun, expiredCount)
	results := make([]model.ModelLabResult, expiredCount)
	for index := range expiredCount {
		runID := fmt.Sprintf("expired-%04d", index)
		runs[index] = model.ModelLabRun{RunID: runID, Mode: model.ModelLabModeBoard, Status: model.ModelLabRunSucceeded, StartedAt: 1}
		results[index] = model.ModelLabResult{RunID: runID, Mode: model.ModelLabModeBoard, Suite: "degradation", ProbeKey: "probe", Status: model.ModelLabResultPassed}
	}
	for start := 0; start < expiredCount; start += 50 {
		end := min(start+50, expiredCount)
		require.NoError(t, model.DB.CreateInBatches(runs[start:end], 50).Error)
		require.NoError(t, model.DB.CreateInBatches(results[start:end], 50).Error)
	}
	require.NoError(t, model.DB.Create(&model.ModelLabRun{
		RunID: "current-run", Mode: model.ModelLabModeBoard, Status: model.ModelLabRunSucceeded, StartedAt: 100,
	}).Error)
	require.NoError(t, model.DB.Create(&model.ModelLabResult{
		RunID: "current-run", Mode: model.ModelLabModeBoard, Suite: "degradation", ProbeKey: "probe", Status: model.ModelLabResultPassed,
	}).Error)

	deleted, err := model.DeleteExpiredModelLabData(ctx, 50)
	require.NoError(t, err)
	assert.EqualValues(t, expiredCount, deleted)
	var remainingRuns, remainingResults int64
	require.NoError(t, model.DB.Model(&model.ModelLabRun{}).Count(&remainingRuns).Error)
	require.NoError(t, model.DB.Model(&model.ModelLabResult{}).Count(&remainingResults).Error)
	assert.EqualValues(t, 1, remainingRuns)
	assert.EqualValues(t, 1, remainingResults)
}

func TestModelLabUserEndpointsOmitSystemPromptsAndRubrics(t *testing.T) {
	setupModelLabTestDB(t)
	gin.SetMode(gin.TestMode)
	cfg := model_lab_setting.Setting{
		DegradationEnabled: true,
		FingerprintEnabled: true,
		BoardVisibility:    model_lab_setting.VisibilityAllAuthenticated,
		SelfTestVisibility: model_lab_setting.VisibilityAllAuthenticated,
	}
	cfg.PublishConfig()
	t.Cleanup(func() {
		cfg.PublishConfig()
	})
	require.NoError(t, model.CreateModelLabCase(context.Background(), &model.ModelLabCase{
		CaseKey: "custom:public", Source: model.ModelLabCaseSourceCustom, Category: "math", Title: "Public case",
		Description: "Visible case summary", SystemPrompt: "secret system prompt", Prompt: "visible board prompt",
		EvaluatorType:   model.ModelLabEvalRuleMatch,
		EvaluatorConfig: `{"mode":"numeric","expected":"42","rubric":"secret rubric"}`, Enabled: true, IncludeInBoard: true, AllowSelfTest: true,
	}))
	require.NoError(t, model.CreateModelLabCase(context.Background(), &model.ModelLabCase{
		CaseKey: "custom:hidden", Source: model.ModelLabCaseSourceCustom, Title: "Private case",
		Prompt: "hidden prompt", EvaluatorConfig: `{"expected":"secret"}`, Enabled: true,
	}))

	for _, handler := range []gin.HandlerFunc{GetModelLabBoard, GetModelLabCases} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/model-lab/board?suite=degradation", nil)
		c.Set("id", 12)
		c.Set("role", common.RoleCommonUser)
		handler(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "Public case")
		assert.Contains(t, w.Body.String(), "visible board prompt")
		assert.Contains(t, w.Body.String(), `"expected_answer":"42"`)
		assert.NotContains(t, w.Body.String(), "secret system prompt")
		assert.NotContains(t, w.Body.String(), "secret rubric")
		assert.NotContains(t, w.Body.String(), `"evaluator_config"`)
		assert.NotContains(t, w.Body.String(), "Private case")
	}
}

func TestModelLabBoardTimelineAndScheduleContract(t *testing.T) {
	setupModelLabTestDB(t)
	gin.SetMode(gin.TestMode)

	previous := *model_lab_setting.GetSettingSnapshot()
	defer previous.PublishConfig()

	// Verify admin-only default when self_test_visibility is empty.
	normalized, err := model_lab_setting.PrepareSetting(model_lab_setting.Setting{
		DegradationEnabled:      true,
		FingerprintEnabled:      true,
		BoardVisibility:         model_lab_setting.VisibilityAllAuthenticated,
		ScheduleEnabled:         true,
		ScheduleIntervalMinutes: 30,
		InspectionTargets: []model_lab_setting.InspectionTarget{
			{PublicID: "t_public", Model: "claude-opus-4-6", Mode: "group", Group: "default", Suites: []string{"degradation"}, Enabled: true},
			{PublicID: "t_vip", Model: "gpt-5.2", Mode: "group", Group: "vip", VisibleGroups: []string{"vip-only-group"}, Suites: []string{"degradation"}, Enabled: true},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, model_lab_setting.VisibilityAdminOnly, normalized.SelfTestVisibility)
	normalized.PublishConfig()

	ctx := context.Background()
	now := time.Now().Unix()
	baseStart := now - 2*1800 - 300
	for i := range 3 {
		runID := fmt.Sprintf("ml_tl_%d", i+1)
		startedAt := baseStart + int64(i)*1800
		runStatus := model.ModelLabRunSucceeded
		resultStatus := model.ModelLabResultPassed
		vipResultStatus := model.ModelLabResultPassed
		if i == 1 {
			runStatus = model.ModelLabRunFailed
			resultStatus = model.ModelLabResultFailed
			vipResultStatus = model.ModelLabResultFailed
		}
		require.NoError(t, model.CreateModelLabRun(ctx, &model.ModelLabRun{
			RunID: runID, Mode: model.ModelLabModeBoard, Suite: model_lab_setting.SuiteDegradation,
			Status: runStatus, StartedAt: startedAt, FinishedAt: startedAt + 12,
		}))
		require.NoError(t, model.CreateModelLabResult(ctx, &model.ModelLabResult{
			RunID: runID, Mode: model.ModelLabModeBoard, Suite: model_lab_setting.SuiteDegradation,
			TargetPublicID: "t_public", DisplayName: "Claude Opus 4.6", ModelName: "claude-opus-4-6", GroupName: "default",
			ProbeKey: "builtin:candy_reasoning", Status: resultStatus, LatencyMs: 1200, CreatedAt: startedAt + 5,
		}))
		require.NoError(t, model.CreateModelLabResult(ctx, &model.ModelLabResult{
			RunID: runID, Mode: model.ModelLabModeBoard, Suite: model_lab_setting.SuiteDegradation,
			TargetPublicID: "t_vip", DisplayName: "VIP GPT", ModelName: "gpt-5.2", GroupName: "vip",
			ProbeKey: "builtin:candy_reasoning", Status: vipResultStatus, LatencyMs: 1500, CreatedAt: startedAt + 6,
		}))
	}
	require.NoError(t, model.DB.Create(&model.SystemTask{
		TaskID: "ml_timeline_scheduled_task", Type: model.SystemTaskTypeModelLabInspect,
		Status: model.SystemTaskStatusSucceeded, CreatedAt: baseStart + 3500, UpdatedAt: baseStart + 3600,
	}).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/model-lab/board?suite=degradation", nil)
	c.Set("id", 99)
	c.Set("role", common.RoleCommonUser)
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	GetModelLabBoard(c)
	require.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Data struct {
			TimelineRuns   []modellab.TimelineRunDTO   `json:"timeline_runs"`
			TimelinePoints []modellab.TimelinePointDTO `json:"timeline_points"`
			Schedule       struct {
				Enabled         bool  `json:"enabled"`
				IntervalMinutes int   `json:"interval_minutes"`
				NextRunAt       int64 `json:"next_run_at"`
			} `json:"schedule"`
			Capabilities struct {
				SelfTest bool `json:"self_test"`
			} `json:"capabilities"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Data.Capabilities.SelfTest)
	require.Len(t, resp.Data.TimelineRuns, 3)
	assert.Equal(t, "ml_tl_1", resp.Data.TimelineRuns[0].RunID)
	assert.Equal(t, "ml_tl_3", resp.Data.TimelineRuns[2].RunID)
	assert.Equal(t, model.ModelLabRunFailed, resp.Data.TimelineRuns[1].Status)
	require.Len(t, resp.Data.TimelinePoints, 3)
	for _, pt := range resp.Data.TimelinePoints {
		assert.Equal(t, "t_public", pt.TargetPublicID)
		assert.Equal(t, "default", pt.GroupName)
	}
	assert.True(t, resp.Data.Schedule.Enabled)
	assert.Equal(t, 30, resp.Data.Schedule.IntervalMinutes)
	assert.Equal(t, baseStart+3*1800, resp.Data.Schedule.NextRunAt)
	assert.Greater(t, resp.Data.Schedule.NextRunAt, now)
}

func TestModelLabNextScheduledRunAtFollowsSystemTaskScheduler(t *testing.T) {
	cfg := &model_lab_setting.Setting{
		DegradationEnabled:      true,
		ScheduleEnabled:         true,
		ScheduleIntervalMinutes: 30,
		InspectionTargets: []model_lab_setting.InspectionTarget{{
			Enabled: true, Suites: []string{model_lab_setting.SuiteDegradation},
		}},
	}

	tests := []struct {
		name string
		task *model.SystemTask
		now  int64
		want int64
	}{
		{name: "first run is due now", now: 1000, want: 1000},
		{
			name: "pending run suppresses another scheduled time",
			task: &model.SystemTask{Status: model.SystemTaskStatusPending, UpdatedAt: 900},
			now:  1000,
		},
		{
			name: "running run suppresses another scheduled time",
			task: &model.SystemTask{Status: model.SystemTaskStatusRunning, UpdatedAt: 900},
			now:  1000,
		},
		{
			name: "finished task schedules from its update time",
			task: &model.SystemTask{Status: model.SystemTaskStatusSucceeded, CreatedAt: 800, UpdatedAt: 900},
			now:  1000, want: 2700,
		},
		{
			name: "overdue failed task is due immediately",
			task: &model.SystemTask{Status: model.SystemTaskStatusFailed, UpdatedAt: 100},
			now:  5000, want: 5000,
		},
		{
			name: "missing update time falls back to creation time",
			task: &model.SystemTask{Status: model.SystemTaskStatusSucceeded, CreatedAt: 1000},
			now:  1100, want: 2800,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, modellab.NextScheduledRunAt(cfg, test.task, test.now))
		})
	}

	withoutTargets := *cfg
	withoutTargets.InspectionTargets = []model_lab_setting.InspectionTarget{{Enabled: false, Suites: []string{model_lab_setting.SuiteDegradation}}}
	assert.False(t, modellab.ScheduleEnabled(&withoutTargets))
	assert.Zero(t, modellab.NextScheduledRunAt(&withoutTargets, nil, 1000))
}

func TestModelLabSelfTestRejectsAccessTokenAndAdminPreviewGrade(t *testing.T) {
	setupModelLabTestDB(t)
	gin.SetMode(gin.TestMode)

	// Self-test endpoints must reject PAT / access tokens with 403.
	for _, fn := range []gin.HandlerFunc{RunDegradationSelfTest, RunFingerprintSelfTest} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/model-lab/self-test", bytes.NewBufferString(`{"model":"gpt-5"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", 2)
		c.Set("role", common.RoleCommonUser)
		c.Set("use_access_token", true)
		fn(c)
		assert.Equal(t, http.StatusForbidden, w.Code)
	}

	// Admin preview-grade works deterministically without touching external models.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/model-lab/admin/cases/preview-grade", bytes.NewBufferString(`{
		"case": {
			"title": "Math check",
			"prompt": "2+2=?",
			"renderer": "markdown",
			"evaluator_type": "rule_match",
			"evaluator_config": "{\"mode\":\"numeric\",\"expected\":\"4\"}"
		},
		"sample_text": "Thinking... Final Answer: 4"
	}`))
	c.Request.Header.Set("Content-Type", "application/json")
	PreviewGradeModelLabCase(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"status":"passed"`)
}
