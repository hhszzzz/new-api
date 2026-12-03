package controller

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/modellab"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
	"github.com/gin-gonic/gin"
)

type modelLabRunDTO struct {
	RunID            string               `json:"run_id"`
	Mode             string               `json:"mode"`
	Suite            string               `json:"suite"`
	TriggerType      string               `json:"trigger_type"`
	Status           string               `json:"status"`
	BankBuiltAt      string               `json:"bank_built_at,omitempty"`
	TotalTargets     int                  `json:"total_targets"`
	CompletedTargets int                  `json:"completed_targets"`
	Summary          *modellab.RunSummary `json:"summary,omitempty"`
	ErrorMessage     string               `json:"error_message,omitempty"`
	StartedAt        int64                `json:"started_at"`
	FinishedAt       int64                `json:"finished_at"`
}

func toModelLabRunDTO(r model.ModelLabRun, includeAdminFields bool) modelLabRunDTO {
	var summary *modellab.RunSummary
	if r.SummaryJSON != "" {
		var s modellab.RunSummary
		if err := common.Unmarshal([]byte(r.SummaryJSON), &s); err == nil {
			summary = &s
		}
	}
	dto := modelLabRunDTO{
		RunID:            r.RunID,
		Mode:             r.Mode,
		Suite:            r.Suite,
		TriggerType:      r.TriggerType,
		Status:           r.Status,
		BankBuiltAt:      r.BankBuiltAt,
		TotalTargets:     r.TotalTargets,
		CompletedTargets: r.CompletedTargets,
		Summary:          summary,
		StartedAt:        r.StartedAt,
		FinishedAt:       r.FinishedAt,
	}
	if includeAdminFields || r.Mode == model.ModelLabModeSelfTest {
		dto.ErrorMessage = r.ErrorMessage
	}
	if !includeAdminFields && r.Mode == model.ModelLabModeBoard {
		// A suite-specific run can still contain targets hidden by VisibleGroups.
		// Never return totals or summaries computed from those hidden results.
		dto.TotalTargets = 0
		dto.CompletedTargets = 0
		dto.Summary = nil
	}
	return dto
}

func getUserRoleAndGroups(c *gin.Context) (int, []string) {
	role := c.GetInt("role")
	groups := common.GetContextKeyStringSlice(c, constant.ContextKeyUserGroups)
	if len(groups) == 0 {
		if g := common.GetContextKeyString(c, constant.ContextKeyUserGroup); g != "" {
			groups = []string{g}
		}
	}
	return role, groups
}

func authorizeModelLabSuite(c *gin.Context, suite string, requireBoard bool, requireSelfTest bool) (*model_lab_setting.Setting, int, []string, bool) {
	cfg := model_lab_setting.GetSettingSnapshot()
	role, groups := getUserRoleAndGroups(c)
	if cfg == nil {
		respondModelLabError(c, http.StatusServiceUnavailable, "model_lab_unavailable", "Model Lab is unavailable")
		return nil, role, groups, false
	}
	if suite != "" && !cfg.CanAccessSuite(suite, role, groups) {
		respondModelLabError(c, http.StatusForbidden, "model_lab_forbidden", "Model Lab module access is not allowed")
		return nil, role, groups, false
	}
	if requireBoard && role < common.RoleRootUser && !cfg.CanViewBoard(role, groups) {
		respondModelLabError(c, http.StatusForbidden, "model_lab_board_forbidden", "Site inspection board access is not allowed")
		return nil, role, groups, false
	}
	if requireSelfTest && !cfg.CanSelfTest(role, groups) {
		respondModelLabError(c, http.StatusForbidden, "model_lab_self_test_forbidden", "Online self-test access is not allowed")
		return nil, role, groups, false
	}
	return cfg, role, groups, true
}

func respondModelLabError(c *gin.Context, status int, code string, message string) {
	c.AbortWithStatusJSON(status, gin.H{
		"success": false,
		"code":    code,
		"message": message,
	})
}

func filterBoardResultsForUser(
	results []model.ModelLabResult,
	cfg *model_lab_setting.Setting,
	role int,
	userGroups []string,
) []modellab.BoardResultDTO {
	includeAdmin := role >= common.RoleRootUser
	targetVis := make(map[string][]string, len(cfg.InspectionTargets))
	for _, t := range cfg.InspectionTargets {
		targetVis[t.PublicID] = t.VisibleGroups
	}

	var authorizedGroups []string
	if !includeAdmin {
		authGroups := service.GetAuthorizedUserGroups(userGroups)
		authorizedGroups = make([]string, 0, len(authGroups))
		for group := range authGroups {
			authorizedGroups = append(authorizedGroups, group)
		}
	}

	out := make([]modellab.BoardResultDTO, 0, len(results))
	for _, r := range results {
		if !includeAdmin {
			vis, configured := targetVis[r.TargetPublicID]
			if !configured || len(vis) > 0 && !hasGroupIntersection(authorizedGroups, vis) {
				continue
			}
		}
		out = append(out, modellab.ToBoardResultDTO(r, includeAdmin))
	}
	return out
}

func hasGroupIntersection(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

const boardTimelineWindowLimit = 48

func modelLabScheduleEnabled(cfg *model_lab_setting.Setting) bool {
	return cfg != nil && cfg.ScheduleEnabled && cfg.HasScheduledInspectionTarget()
}

func modelLabNextScheduledRunAt(cfg *model_lab_setting.Setting, latestTask *model.SystemTask, now int64) int64 {
	if !modelLabScheduleEnabled(cfg) {
		return 0
	}
	if latestTask == nil {
		// The scheduler creates the first task on its next pass when there is no
		// previous task row, rather than waiting one full interval.
		return now
	}
	if latestTask.Status == model.SystemTaskStatusPending || latestTask.Status == model.SystemTaskStatusRunning {
		return 0
	}

	intervalMinutes := max(cfg.ScheduleIntervalMinutes, 30)
	base := latestTask.UpdatedAt
	if base <= 0 {
		base = latestTask.CreatedAt
	}
	if base <= 0 {
		return now
	}
	nextRunAt := base + int64(intervalMinutes)*60
	if nextRunAt <= now {
		return now
	}
	return nextRunAt
}

type modelLabTimelineRunDTO struct {
	RunID      string `json:"run_id"`
	Status     string `json:"status"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
}

type modelLabTimelinePointDTO struct {
	RunID          string   `json:"run_id"`
	TargetPublicID string   `json:"target_public_id"`
	DisplayName    string   `json:"display_name"`
	ModelName      string   `json:"model_name"`
	GroupName      string   `json:"group_name,omitempty"`
	ProbeKey       string   `json:"probe_key"`
	Status         string   `json:"status"`
	Score          *float64 `json:"score,omitempty"`
	Verdict        string   `json:"verdict,omitempty"`
	DetectedModel  string   `json:"detected_model,omitempty"`
	Confidence     *float64 `json:"confidence,omitempty"`
	LatencyMs      int64    `json:"latency_ms"`
	CreatedAt      int64    `json:"created_at"`
}

// GetModelLabBoard returns the latest completed site inspection run, recent 48-window timeline, and sanitized results.
func GetModelLabBoard(c *gin.Context) {
	suite := strings.TrimSpace(c.Query("suite"))
	if suite == "" {
		suite = model_lab_setting.SuiteDegradation
	}
	if suite != model_lab_setting.SuiteDegradation && suite != model_lab_setting.SuiteFingerprint {
		respondModelLabError(c, http.StatusBadRequest, "invalid_suite", "Invalid suite parameter")
		return
	}
	cfg, role, groups, ok := authorizeModelLabSuite(c, suite, false, false)
	if !ok {
		return
	}
	_ = modellab.EnsureBuiltinCases(c.Request.Context())

	canBoard := role >= common.RoleRootUser || cfg.CanViewBoard(role, groups)
	canSelfTest := cfg.CanSelfTest(role, groups)
	canManage := role >= common.RoleRootUser

	var latestRunDTO *modelLabRunDTO
	resultsDTO := []modellab.BoardResultDTO{}
	timelineRunsDTO := []modelLabTimelineRunDTO{}
	timelinePointsDTO := []modelLabTimelinePointDTO{}
	referencedProbes := make(map[string]struct{})

	if canBoard {
		recentRuns, err := model.ListCompletedBoardRuns(c.Request.Context(), suite, boardTimelineWindowLimit)
		if err != nil {
			respondModelLabError(c, http.StatusInternalServerError, "board_load_failed", "Failed to load inspection board")
			return
		}
		if len(recentRuns) > 0 {
			latestRun := recentRuns[0]
			rDTO := toModelLabRunDTO(latestRun, canManage)
			latestRunDTO = &rDTO

			rawResults, err := model.ListModelLabResultsByRun(c.Request.Context(), latestRun.RunID, suite)
			if err != nil {
				respondModelLabError(c, http.StatusInternalServerError, "board_results_load_failed", "Failed to load inspection results")
				return
			}
			resultsDTO = filterBoardResultsForUser(rawResults, cfg, role, groups)
			attachModelLabProbeLabels(c, resultsDTO)
			for i := range resultsDTO {
				referencedProbes[resultsDTO[i].ProbeKey] = struct{}{}
			}

			// Build oldest -> newest timeline across up to 48 recent inspection windows.
			timelineRunsDTO = make([]modelLabTimelineRunDTO, 0, len(recentRuns))
			runIDs := make([]string, 0, len(recentRuns))
			for i := len(recentRuns) - 1; i >= 0; i-- {
				r := recentRuns[i]
				runIDs = append(runIDs, r.RunID)
				timelineRunsDTO = append(timelineRunsDTO, modelLabTimelineRunDTO{
					RunID:      r.RunID,
					Status:     r.Status,
					StartedAt:  r.StartedAt,
					FinishedAt: r.FinishedAt,
				})
			}
			rawTimeline, err := model.ListModelLabResultsByRunIDs(c.Request.Context(), runIDs, suite, true)
			if err != nil {
				respondModelLabError(c, http.StatusInternalServerError, "board_timeline_load_failed", "Failed to load inspection timeline")
				return
			}
			filteredTimeline := filterBoardResultsForUser(rawTimeline, cfg, role, groups)
			timelinePointsDTO = make([]modelLabTimelinePointDTO, 0, len(filteredTimeline))
			for i := range filteredTimeline {
				item := filteredTimeline[i]
				referencedProbes[item.ProbeKey] = struct{}{}
				timelinePointsDTO = append(timelinePointsDTO, modelLabTimelinePointDTO{
					RunID:          item.RunID,
					TargetPublicID: item.TargetPublicID,
					DisplayName:    item.DisplayName,
					ModelName:      item.ModelName,
					GroupName:      item.GroupName,
					ProbeKey:       item.ProbeKey,
					Status:         item.Status,
					Score:          item.Score,
					Verdict:        item.Verdict,
					DetectedModel:  item.DetectedModel,
					Confidence:     item.Confidence,
					LatencyMs:      item.LatencyMs,
					CreatedAt:      item.CreatedAt,
				})
			}
		}
	}

	var cases []modelLabSelfTestCaseDTO
	if suite == model_lab_setting.SuiteDegradation {
		if err := modellab.EnsureBuiltinCases(c.Request.Context()); err != nil {
			respondModelLabError(c, http.StatusInternalServerError, "cases_load_failed", "Failed to load test cases")
			return
		}
		storedCases, err := model.ListModelLabCases(c.Request.Context(), false)
		if err != nil {
			respondModelLabError(c, http.StatusInternalServerError, "cases_load_failed", "Failed to load test cases")
			return
		}
		for _, item := range storedCases {
			_, referenced := referencedProbes[item.CaseKey]
			if (item.Enabled && (item.IncludeInBoard || (canSelfTest && item.AllowSelfTest))) || referenced {
				cases = append(cases, toModelLabSelfTestCaseDTO(item))
			}
		}
	}

	var nextRunAt int64
	if modelLabScheduleEnabled(cfg) {
		latestTasks, err := model.GetLatestSystemTasks([]string{model.SystemTaskTypeModelLabInspect})
		if err == nil {
			nextRunAt = modelLabNextScheduledRunAt(
				cfg,
				latestTasks[model.SystemTaskTypeModelLabInspect],
				time.Now().Unix(),
			)
		}
	}

	var activeTask *model.SystemTaskResponse
	if canManage {
		if t, err := model.GetActiveSystemTask(model.SystemTaskTypeModelLabInspect); err == nil && t != nil {
			resp := t.ToResponse()
			activeTask = &resp
		}
	}
	bankStatus := modellab.GetFingerprintBankStatus()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"suite":           suite,
			"run":             latestRunDTO,
			"results":         resultsDTO,
			"timeline_runs":   timelineRunsDTO,
			"timeline_points": timelinePointsDTO,
			"schedule": gin.H{
				"enabled":          modelLabScheduleEnabled(cfg),
				"interval_minutes": cfg.ScheduleIntervalMinutes,
				"next_run_at":      nextRunAt,
			},
			"cases": cases,
			"capabilities": gin.H{
				"board":     canBoard,
				"self_test": canSelfTest,
				"manage":    canManage,
			},
			"limits": gin.H{
				"cooldown_seconds":        cfg.SelfTestCooldownSeconds,
				"max_concurrent_per_user": cfg.SelfTestMaxConcurrentPerUsr,
				"daily_limit_per_user":    cfg.SelfTestDailyLimitPerUser,
				"lmfp_samples":            cfg.LmfpdSamples,
				"lmfp_strict":             cfg.LmfpdStrict,
				"tokenizer_probe_default": cfg.TokenizerProbeEnabled,
				"max_self_test_cases":     modellab.MaxSelfTestCasesPerRun,
			},
			"bank_built_at": bankStatus.BuiltAt,
			"active_task":   activeTask,
		},
	})
}

// GetModelLabBoardRuns returns recent historical site inspection runs.
func GetModelLabBoardRuns(c *gin.Context) {
	suite := strings.TrimSpace(c.Query("suite"))
	if suite != model_lab_setting.SuiteDegradation && suite != model_lab_setting.SuiteFingerprint {
		respondModelLabError(c, http.StatusBadRequest, "invalid_suite", "Invalid suite parameter")
		return
	}
	_, role, _, ok := authorizeModelLabSuite(c, suite, true, false)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	runs, err := model.ListBoardRuns(c.Request.Context(), suite, limit)
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "board_runs_failed", "Failed to load inspection history")
		return
	}
	includeAdmin := role >= common.RoleRootUser
	out := make([]modelLabRunDTO, 0, len(runs))
	for _, r := range runs {
		out = append(out, toModelLabRunDTO(r, includeAdmin))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": out})
}

// GetModelLabBoardRunDetail returns the results of a specific board run (sanitized for non-admins).
func GetModelLabBoardRunDetail(c *gin.Context) {
	runID := strings.TrimSpace(c.Param("runId"))
	suite := strings.TrimSpace(c.Query("suite"))
	if suite != model_lab_setting.SuiteDegradation && suite != model_lab_setting.SuiteFingerprint {
		respondModelLabError(c, http.StatusBadRequest, "invalid_suite", "Invalid suite parameter")
		return
	}
	cfg, role, groups, ok := authorizeModelLabSuite(c, suite, true, false)
	if !ok {
		return
	}
	run, err := model.GetModelLabRunByRunID(c.Request.Context(), runID)
	if err != nil {
		if errors.Is(err, model.ErrModelLabRunNotFound) {
			respondModelLabError(c, http.StatusNotFound, "run_not_found", "Inspection run not found")
			return
		}
		respondModelLabError(c, http.StatusInternalServerError, "run_load_failed", "Failed to load inspection run")
		return
	}
	if run.Mode != model.ModelLabModeBoard || (run.Suite != suite && run.Suite != "all") {
		respondModelLabError(c, http.StatusNotFound, "run_not_found", "Inspection run not found")
		return
	}
	rawResults, err := model.ListModelLabResultsByRun(c.Request.Context(), run.RunID, suite)
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "run_results_failed", "Failed to load inspection results")
		return
	}
	includeAdmin := role >= common.RoleRootUser
	filtered := filterBoardResultsForUser(rawResults, cfg, role, groups)
	attachModelLabProbeLabels(c, filtered)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"run":     toModelLabRunDTO(*run, includeAdmin),
			"results": filtered,
		},
	})
}

type modelLabSelfTestCaseDTO struct {
	CaseKey        string  `json:"case_key"`
	Category       string  `json:"category"`
	Title          string  `json:"title"`
	Description    string  `json:"description"`
	Prompt         string  `json:"prompt,omitempty"`
	Renderer       string  `json:"renderer,omitempty"`
	ExpectedAnswer string  `json:"expected_answer,omitempty"`
	Weight         float64 `json:"weight"`
	Enabled        bool    `json:"enabled"`
	IncludeInBoard bool    `json:"include_in_board"`
	AllowSelfTest  bool    `json:"allow_self_test"`
	SortOrder      int     `json:"sort_order"`
}

func toModelLabSelfTestCaseDTO(item model.ModelLabCase) modelLabSelfTestCaseDTO {
	w := item.Weight
	if w <= 0 {
		w = 1.0
	}
	return modelLabSelfTestCaseDTO{
		CaseKey:        item.CaseKey,
		Category:       item.Category,
		Title:          item.Title,
		Description:    item.Description,
		Prompt:         string(item.Prompt),
		Renderer:       item.Renderer,
		ExpectedAnswer: modellab.ExtractCaseExpectedAnswer(item),
		Weight:         w,
		Enabled:        item.Enabled,
		IncludeInBoard: item.IncludeInBoard,
		AllowSelfTest:  item.AllowSelfTest,
		SortOrder:      item.SortOrder,
	}
}

func attachModelLabProbeLabels(ctx *gin.Context, dtos []modellab.BoardResultDTO) {
	if len(dtos) == 0 {
		return
	}
	needsLabels := false
	for i := range dtos {
		if dtos[i].ProbeLabel == "" && dtos[i].Suite == model_lab_setting.SuiteDegradation {
			needsLabels = true
			break
		}
	}
	if !needsLabels {
		return
	}
	cases, err := model.ListModelLabCases(ctx.Request.Context(), false)
	if err != nil || len(cases) == 0 {
		return
	}
	labels := make(map[string]string, len(cases))
	for _, c := range cases {
		labels[c.CaseKey] = c.Title
	}
	for i := range dtos {
		if dtos[i].ProbeLabel == "" {
			dtos[i].ProbeLabel = labels[dtos[i].ProbeKey]
		}
	}
}

// GetModelLabCases returns safe metadata for enabled self-test cases.
func GetModelLabCases(c *gin.Context) {
	if _, _, _, ok := authorizeModelLabSuite(c, model_lab_setting.SuiteDegradation, false, true); !ok {
		return
	}
	if err := modellab.EnsureBuiltinCases(c.Request.Context()); err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "cases_load_failed", "Failed to load test cases")
		return
	}
	cases, err := model.ListModelLabCases(c.Request.Context(), true)
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "cases_load_failed", "Failed to load test cases")
		return
	}
	filtered := make([]modelLabSelfTestCaseDTO, 0, len(cases))
	for _, item := range cases {
		if item.AllowSelfTest {
			filtered = append(filtered, toModelLabSelfTestCaseDTO(item))
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": filtered})
}

type degradationSelfTestBody struct {
	Model           string   `json:"model"`
	Group           string   `json:"group"`
	ReasoningEffort string   `json:"reasoning_effort"`
	EndpointType    string   `json:"endpoint_type"`
	CaseKeys        []string `json:"case_keys"`
}

// RunDegradationSelfTest executes selected degradation test cases for the current browser session
// and streams live progress over SSE.
func RunDegradationSelfTest(c *gin.Context) {
	if c.GetBool("use_access_token") {
		respondModelLabError(c, http.StatusForbidden, "access_token_unsupported", "Self-test requires a browser session")
		return
	}
	cfg, _, _, ok := authorizeModelLabSuite(c, model_lab_setting.SuiteDegradation, false, true)
	if !ok {
		return
	}
	var body degradationSelfTestBody
	if err := c.ShouldBindJSON(&body); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "invalid_request", "Invalid self-test request")
		return
	}
	body.Model = strings.TrimSpace(body.Model)
	body.Group = strings.TrimSpace(body.Group)
	if body.Model == "" {
		respondModelLabError(c, http.StatusBadRequest, "model_required", "Model is required")
		return
	}

	userID := c.GetInt("id")
	if len(body.CaseKeys) == 0 {
		respondModelLabError(c, http.StatusBadRequest, "case_keys_required", "Please select at least one test case")
		return
	}
	if err := modellab.ValidateDegradationSelfTestSelection(c.Request.Context(), body.CaseKeys); err != nil {
		if errors.Is(err, modellab.ErrInvalidSelfTestCaseSelection) {
			respondModelLabError(c, http.StatusBadRequest, "case_keys_invalid", "Invalid self-test request")
			return
		}
		respondModelLabError(c, http.StatusInternalServerError, "cases_load_failed", "Failed to load test cases")
		return
	}
	release, status, code, retryAfter, msg := defaultModelLabSelfTestGuard.Acquire(c.Request.Context(), userID, cfg)
	if status != 0 {
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		respondModelLabError(c, status, code, msg)
		return
	}
	defer release()

	caller := newUserRelayModelCaller(c)
	var judgeCaller modellab.ModelCaller
	if cfg.JudgeModel != "" {
		var err error
		judgeCaller, err = newAdminInspectionModelCaller()
		if err != nil {
			respondModelLabError(c, http.StatusServiceUnavailable, "model_lab_judge_unavailable", "The configured benchmark judge is unavailable")
			return
		}
	}
	streamModelLabSSE(c, func(emit modellab.ProgressEmitter) error {
		_, err := modellab.ExecuteDegradationSelfTest(c.Request.Context(), modellab.DegradationSelfTestRequest{
			UserID:          userID,
			Model:           body.Model,
			Group:           body.Group,
			ReasoningEffort: strings.TrimSpace(body.ReasoningEffort),
			EndpointType:    strings.TrimSpace(body.EndpointType),
			CaseKeys:        body.CaseKeys,
		}, caller, judgeCaller, emit)
		return err
	})
}

type fingerprintSelfTestBody struct {
	Model                 string `json:"model"`
	Group                 string `json:"group"`
	ReasoningEffort       string `json:"reasoning_effort"`
	EndpointType          string `json:"endpoint_type"`
	Samples               int    `json:"samples"`
	Strict                bool   `json:"strict"`
	TokenizerProbeEnabled bool   `json:"tokenizer_probe_enabled"`
}

// RunFingerprintSelfTest executes an LMFP fingerprint detection round for the current browser session
// and streams live progress over SSE.
func RunFingerprintSelfTest(c *gin.Context) {
	if c.GetBool("use_access_token") {
		respondModelLabError(c, http.StatusForbidden, "access_token_unsupported", "Self-test requires a browser session")
		return
	}
	cfg, _, _, ok := authorizeModelLabSuite(c, model_lab_setting.SuiteFingerprint, false, true)
	if !ok {
		return
	}
	var body fingerprintSelfTestBody
	if err := c.ShouldBindJSON(&body); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "invalid_request", "Invalid self-test request")
		return
	}
	body.Model = strings.TrimSpace(body.Model)
	body.Group = strings.TrimSpace(body.Group)
	if body.Model == "" {
		respondModelLabError(c, http.StatusBadRequest, "model_required", "Model is required")
		return
	}

	userID := c.GetInt("id")
	release, status, code, retryAfter, msg := defaultModelLabSelfTestGuard.Acquire(c.Request.Context(), userID, cfg)
	if status != 0 {
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		respondModelLabError(c, status, code, msg)
		return
	}
	defer release()

	caller := newUserRelayModelCaller(c)
	streamModelLabSSE(c, func(emit modellab.ProgressEmitter) error {
		_, err := modellab.ExecuteFingerprintSelfTest(c.Request.Context(), modellab.FingerprintSelfTestRequest{
			UserID:                userID,
			Model:                 body.Model,
			Group:                 body.Group,
			ReasoningEffort:       strings.TrimSpace(body.ReasoningEffort),
			EndpointType:          strings.TrimSpace(body.EndpointType),
			Samples:               body.Samples,
			Strict:                body.Strict,
			TokenizerProbeEnabled: body.TokenizerProbeEnabled,
		}, caller, emit)
		return err
	})
}

func streamModelLabSSE(c *gin.Context, runner func(emit modellab.ProgressEmitter) error) {
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	var writeMu sync.Mutex
	writeEvent := func(ev modellab.ProgressEvent) {
		payload, err := common.Marshal(ev)
		if err != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", ev.Type, string(payload))
		c.Writer.Flush()
	}

	if err := runner(writeEvent); err != nil {
		writeEvent(modellab.ProgressEvent{
			Type:    "error",
			Message: common.MaskSensitiveInfo(err.Error()),
		})
	}
}

// GetModelLabSelfTestHistory returns the authenticated user's own self-test history.
func GetModelLabSelfTestHistory(c *gin.Context) {
	suite := strings.TrimSpace(c.Query("suite"))
	if suite != "" && suite != model_lab_setting.SuiteDegradation && suite != model_lab_setting.SuiteFingerprint {
		respondModelLabError(c, http.StatusBadRequest, "invalid_suite", "Invalid suite parameter")
		return
	}
	if suite != "" {
		if _, _, _, ok := authorizeModelLabSuite(c, suite, false, false); !ok {
			return
		}
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	omitPayloads := strings.TrimSpace(c.Query("light")) == "1"
	userID := c.GetInt("id")
	runs, err := model.ListUserSelfTestRuns(c.Request.Context(), userID, suite, limit)
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "history_load_failed", "Failed to load self-test history")
		return
	}

	runIDs := make([]string, 0, len(runs))
	for _, r := range runs {
		runIDs = append(runIDs, r.RunID)
	}
	allRawResults, err := model.ListModelLabResultsByRunIDs(c.Request.Context(), runIDs, "", omitPayloads)
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "history_load_failed", "Failed to load self-test history")
		return
	}

	var caseLabels map[string]string
	if cases, caseErr := model.ListModelLabCases(c.Request.Context(), false); caseErr == nil && len(cases) > 0 {
		caseLabels = make(map[string]string, len(cases))
		for _, item := range cases {
			caseLabels[item.CaseKey] = item.Title
		}
	}

	resultsByRun := make(map[string][]modellab.BoardResultDTO, len(runs))
	for _, res := range allRawResults {
		dto := modellab.ToBoardResultDTO(res, false)
		if dto.ProbeLabel == "" && caseLabels != nil {
			dto.ProbeLabel = caseLabels[dto.ProbeKey]
		}
		resultsByRun[res.RunID] = append(resultsByRun[res.RunID], dto)
	}

	type historyItem struct {
		Run     modelLabRunDTO            `json:"run"`
		Results []modellab.BoardResultDTO `json:"results"`
	}
	items := make([]historyItem, 0, len(runs))
	for _, r := range runs {
		dtos := resultsByRun[r.RunID]
		if dtos == nil {
			dtos = []modellab.BoardResultDTO{}
		}
		items = append(items, historyItem{
			Run:     toModelLabRunDTO(r, false),
			Results: dtos,
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": items})
}

// GetModelLabSelfTestHistoryDetail returns full details (including SVG/markdown artifacts) for one self-test run.
func GetModelLabSelfTestHistoryDetail(c *gin.Context) {
	runID := strings.TrimSpace(c.Param("runId"))
	userID := c.GetInt("id")
	run, err := model.GetUserSelfTestRunByRunID(c.Request.Context(), userID, runID)
	if err != nil {
		if errors.Is(err, model.ErrModelLabRunNotFound) {
			respondModelLabError(c, http.StatusNotFound, "run_not_found", "Self-test run not found")
			return
		}
		respondModelLabError(c, http.StatusInternalServerError, "history_load_failed", "Failed to load self-test run")
		return
	}
	if _, _, _, ok := authorizeModelLabSuite(c, run.Suite, false, false); !ok {
		return
	}
	rawResults, err := model.ListModelLabResultsByRun(c.Request.Context(), run.RunID, "")
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "history_load_failed", "Failed to load self-test run")
		return
	}
	dtos := make([]modellab.BoardResultDTO, 0, len(rawResults))
	for _, res := range rawResults {
		dtos = append(dtos, modellab.ToBoardResultDTO(res, false))
	}
	attachModelLabProbeLabels(c, dtos)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"run":     toModelLabRunDTO(*run, false),
			"results": dtos,
		},
	})
}

// DeleteModelLabSelfTestHistory deletes one self-test run owned by the authenticated user.
func DeleteModelLabSelfTestHistory(c *gin.Context) {
	runID := strings.TrimSpace(c.Param("runId"))
	userID := c.GetInt("id")
	if err := model.DeleteUserSelfTestRun(c.Request.Context(), userID, runID); err != nil {
		if errors.Is(err, model.ErrModelLabRunNotFound) {
			respondModelLabError(c, http.StatusNotFound, "run_not_found", "Self-test run not found")
			return
		}
		respondModelLabError(c, http.StatusInternalServerError, "history_delete_failed", "Failed to delete self-test run")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"run_id": runID}})
}

// --- Admin Management Endpoints (RootAuth) ---

func GetModelLabAdminSettings(c *gin.Context) {
	cfg := model_lab_setting.GetSettingSnapshot()
	if cfg == nil {
		respondModelLabError(c, http.StatusInternalServerError, "settings_unavailable", "Model Lab settings are unavailable")
		return
	}
	var activeTask *model.SystemTaskResponse
	if t, err := model.GetActiveSystemTask(model.SystemTaskTypeModelLabInspect); err == nil && t != nil {
		resp := t.ToResponse()
		activeTask = &resp
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"settings":    cfg,
			"bank_status": modellab.GetFingerprintBankStatus(),
			"active_task": activeTask,
		},
	})
}

func UpdateModelLabAdminSettings(c *gin.Context) {
	var req model_lab_setting.Setting
	if err := c.ShouldBindJSON(&req); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "settings_invalid", "Invalid Model Lab settings payload")
		return
	}
	prepared, err := model_lab_setting.PrepareSetting(req)
	if err != nil {
		respondModelLabError(c, http.StatusBadRequest, "settings_invalid", err.Error())
		return
	}
	for _, rawURL := range prepared.LmfpdBankURLs {
		if err := modellab.ValidateBankURL(rawURL); err != nil {
			respondModelLabError(c, http.StatusBadRequest, "settings_invalid", fmt.Sprintf("Unsafe LMFP bank URL: %v", err))
			return
		}
	}
	if err := model.UpdateModelLabSetting(prepared); err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "settings_update_failed", "Failed to save Model Lab settings")
		return
	}
	recordManageAudit(c, "option.model_lab.update", map[string]any{
		"degradation_enabled":       prepared.DegradationEnabled,
		"fingerprint_enabled":       prepared.FingerprintEnabled,
		"board_visibility":          prepared.BoardVisibility,
		"self_test_visibility":      prepared.SelfTestVisibility,
		"schedule_enabled":          prepared.ScheduleEnabled,
		"schedule_interval_minutes": prepared.ScheduleIntervalMinutes,
		"target_count":              len(prepared.InspectionTargets),
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"settings":    prepared,
			"bank_status": modellab.GetFingerprintBankStatus(),
		},
	})
}

func ListModelLabAdminCases(c *gin.Context) {
	if err := modellab.EnsureBuiltinCases(c.Request.Context()); err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "cases_load_failed", "Failed to load cases")
		return
	}
	cases, err := model.ListModelLabCases(c.Request.Context(), false)
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "cases_load_failed", "Failed to load cases")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": cases})
}

type adminCasePayload struct {
	CaseKey         string   `json:"case_key"`
	Category        string   `json:"category"`
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	SystemPrompt    string   `json:"system_prompt"`
	Prompt          string   `json:"prompt"`
	Renderer        string   `json:"renderer"`
	EvaluatorType   string   `json:"evaluator_type"`
	EvaluatorConfig string   `json:"evaluator_config"`
	MaxTokens       int      `json:"max_tokens"`
	Temperature     *float64 `json:"temperature"`
	Weight          float64  `json:"weight"`
	Enabled         bool     `json:"enabled"`
	IncludeInBoard  bool     `json:"include_in_board"`
	AllowSelfTest   bool     `json:"allow_self_test"`
	SortOrder       int      `json:"sort_order"`
}

func validateAdminCasePayload(p *adminCasePayload) error {
	p.CaseKey = strings.TrimSpace(p.CaseKey)
	p.Title = strings.TrimSpace(p.Title)
	p.Prompt = strings.TrimSpace(p.Prompt)
	p.Category = strings.TrimSpace(p.Category)
	p.Renderer = strings.TrimSpace(p.Renderer)
	p.EvaluatorType = strings.TrimSpace(p.EvaluatorType)

	if p.Title == "" {
		return errors.New("title is required")
	}
	if utf8.RuneCountInString(p.CaseKey) > 64 {
		return errors.New("Case key cannot exceed 64 characters")
	}
	if utf8.RuneCountInString(p.Title) > 128 {
		return errors.New("Title cannot exceed 128 characters")
	}
	if p.Prompt == "" {
		return errors.New("prompt is required")
	}
	if p.Category == "" {
		p.Category = "custom"
	}
	if utf8.RuneCountInString(p.Category) > 32 {
		return errors.New("Category cannot exceed 32 characters")
	}
	if p.Renderer == "" {
		p.Renderer = model.ModelLabRendererMarkdown
	}
	switch p.Renderer {
	case model.ModelLabRendererSVGSandbox, model.ModelLabRendererMarkdown, model.ModelLabRendererCode:
	default:
		return fmt.Errorf("invalid renderer %q", p.Renderer)
	}
	if p.EvaluatorType == "" {
		p.EvaluatorType = model.ModelLabEvalRuleMatch
	}
	switch p.EvaluatorType {
	case model.ModelLabEvalSVGStructure, model.ModelLabEvalRuleMatch, model.ModelLabEvalLLMJudge:
	default:
		return fmt.Errorf("invalid evaluator_type %q", p.EvaluatorType)
	}
	if p.MaxTokens <= 0 {
		p.MaxTokens = 2048
	}
	if p.MaxTokens > modellab.MaxProbeMaxTokens {
		return fmt.Errorf("max_tokens cannot exceed %d", modellab.MaxProbeMaxTokens)
	}
	if p.Weight <= 0 {
		p.Weight = 1.0
	}
	if strings.TrimSpace(p.EvaluatorConfig) != "" {
		var tmp any
		if err := common.Unmarshal([]byte(p.EvaluatorConfig), &tmp); err != nil {
			return fmt.Errorf("evaluator_config must be valid JSON: %v", err)
		}
	}
	return nil
}

func CreateModelLabAdminCase(c *gin.Context) {
	var body adminCasePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "case_invalid", "Invalid case payload")
		return
	}
	if err := validateAdminCasePayload(&body); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "case_invalid", err.Error())
		return
	}
	if body.CaseKey == "" {
		body.CaseKey = "custom:" + common.GetUUID()[:8]
	}
	if strings.HasPrefix(body.CaseKey, "builtin:") {
		respondModelLabError(c, http.StatusBadRequest, "case_invalid", "Custom case key cannot start with builtin:")
		return
	}
	item := &model.ModelLabCase{
		CaseKey:         body.CaseKey,
		Source:          model.ModelLabCaseSourceCustom,
		Category:        body.Category,
		Title:           body.Title,
		Description:     body.Description,
		SystemPrompt:    model.ModelLabLongText(body.SystemPrompt),
		Prompt:          model.ModelLabLongText(body.Prompt),
		Renderer:        body.Renderer,
		EvaluatorType:   body.EvaluatorType,
		EvaluatorConfig: model.ModelLabLongText(body.EvaluatorConfig),
		MaxTokens:       body.MaxTokens,
		Temperature:     body.Temperature,
		Weight:          body.Weight,
		Enabled:         body.Enabled,
		IncludeInBoard:  body.IncludeInBoard,
		AllowSelfTest:   body.AllowSelfTest,
		SortOrder:       body.SortOrder,
	}
	if err := model.CreateModelLabCase(c.Request.Context(), item); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "case_create_failed", err.Error())
		return
	}
	recordManageAudit(c, "model_lab.case.create", map[string]any{"id": item.ID, "case_key": item.CaseKey})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": item})
}

func UpdateModelLabAdminCase(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		respondModelLabError(c, http.StatusBadRequest, "case_invalid", "Invalid case id")
		return
	}
	existing, err := model.GetModelLabCaseByID(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, model.ErrModelLabCaseNotFound) {
			respondModelLabError(c, http.StatusNotFound, "case_not_found", "Case not found")
			return
		}
		respondModelLabError(c, http.StatusInternalServerError, "case_load_failed", "Failed to load case")
		return
	}
	var body adminCasePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "case_invalid", "Invalid case payload")
		return
	}
	if err := validateAdminCasePayload(&body); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "case_invalid", err.Error())
		return
	}
	existing.Category = body.Category
	existing.Title = body.Title
	existing.Description = body.Description
	existing.SystemPrompt = model.ModelLabLongText(body.SystemPrompt)
	existing.Prompt = model.ModelLabLongText(body.Prompt)
	existing.Renderer = body.Renderer
	existing.EvaluatorType = body.EvaluatorType
	existing.EvaluatorConfig = model.ModelLabLongText(body.EvaluatorConfig)
	existing.MaxTokens = body.MaxTokens
	existing.Temperature = body.Temperature
	existing.Weight = body.Weight
	existing.Enabled = body.Enabled
	existing.IncludeInBoard = body.IncludeInBoard
	existing.AllowSelfTest = body.AllowSelfTest
	existing.SortOrder = body.SortOrder

	if err := model.UpdateModelLabCase(c.Request.Context(), existing); err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "case_update_failed", "Failed to update case")
		return
	}
	recordManageAudit(c, "model_lab.case.update", map[string]any{"id": existing.ID, "case_key": existing.CaseKey})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": existing})
}

func DeleteModelLabAdminCase(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		respondModelLabError(c, http.StatusBadRequest, "case_invalid", "Invalid case id")
		return
	}
	if err := model.DeleteModelLabCase(c.Request.Context(), id); err != nil {
		if errors.Is(err, model.ErrModelLabCaseNotFound) {
			respondModelLabError(c, http.StatusNotFound, "case_not_found", "Custom case not found (built-in cases can be disabled instead of deleted)")
			return
		}
		respondModelLabError(c, http.StatusInternalServerError, "case_delete_failed", "Failed to delete case")
		return
	}
	recordManageAudit(c, "model_lab.case.delete", map[string]any{"id": id})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"id": id}})
}

func PreviewGradeModelLabCase(c *gin.Context) {
	var body struct {
		Case       adminCasePayload `json:"case"`
		SampleText string           `json:"sample_text"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "invalid_request", "Invalid preview payload")
		return
	}
	caseDef := model.ModelLabCase{
		Title:           body.Case.Title,
		Prompt:          model.ModelLabLongText(body.Case.Prompt),
		Renderer:        body.Case.Renderer,
		EvaluatorType:   body.Case.EvaluatorType,
		EvaluatorConfig: model.ModelLabLongText(body.Case.EvaluatorConfig),
	}
	outcome := modellab.EvaluateDegradationCase(c.Request.Context(), caseDef, body.SampleText, nil, "", "")
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": outcome})
}

type triggerInspectBody struct {
	Suite string `json:"suite"` // "" | "all" | "degradation" | "fingerprint"
}

// TriggerModelLabInspect enqueues a SystemTask to run site-wide Model Lab inspection.
func TriggerModelLabInspect(c *gin.Context) {
	var body triggerInspectBody
	if err := c.ShouldBindJSON(&body); err != nil {
		respondModelLabError(c, http.StatusBadRequest, "invalid_request", "Invalid suite parameter")
		return
	}
	suite := strings.TrimSpace(body.Suite)
	if suite == "" {
		suite = "all"
	}
	if suite != "all" && suite != model_lab_setting.SuiteDegradation && suite != model_lab_setting.SuiteFingerprint {
		respondModelLabError(c, http.StatusBadRequest, "invalid_suite", "Invalid suite parameter")
		return
	}
	payload := modelLabInspectTaskPayload{
		Suite:  suite,
		Manual: true,
	}
	task, created, err := service.EnqueueSystemTask(model.SystemTaskTypeModelLabInspect, payload)
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "inspect_enqueue_failed", err.Error())
		return
	}
	if !created {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"code":    "inspect_in_progress",
			"message": "A Model Lab inspection task is already running",
			"data":    gin.H{"task_id": task.TaskID, "status": task.Status, "type": task.Type},
		})
		return
	}
	recordManageAudit(c, "model_lab.inspect.trigger", map[string]any{"task_id": task.TaskID, "suite": suite})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": task.ToResponse()})
}

func ListModelLabAdminRuns(c *gin.Context) {
	suite := strings.TrimSpace(c.Query("suite"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	runs, err := model.ListBoardRuns(c.Request.Context(), suite, limit)
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "runs_load_failed", "Failed to load runs")
		return
	}
	out := make([]modelLabRunDTO, 0, len(runs))
	for _, r := range runs {
		out = append(out, toModelLabRunDTO(r, true))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": out})
}

func GetModelLabAdminRunDetail(c *gin.Context) {
	runID := strings.TrimSpace(c.Param("runId"))
	run, err := model.GetModelLabRunByRunID(c.Request.Context(), runID)
	if err != nil {
		if errors.Is(err, model.ErrModelLabRunNotFound) {
			respondModelLabError(c, http.StatusNotFound, "run_not_found", "Run not found")
			return
		}
		respondModelLabError(c, http.StatusInternalServerError, "run_load_failed", "Failed to load run")
		return
	}
	rawResults, err := model.ListModelLabResultsByRun(c.Request.Context(), run.RunID, "")
	if err != nil {
		respondModelLabError(c, http.StatusInternalServerError, "run_results_failed", "Failed to load run results")
		return
	}
	dtos := make([]modellab.BoardResultDTO, 0, len(rawResults))
	for _, res := range rawResults {
		dtos = append(dtos, modellab.ToBoardResultDTO(res, true))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"run":     toModelLabRunDTO(*run, true),
			"results": dtos,
		},
	})
}

func GetModelLabLMFPStatus(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    modellab.GetFingerprintBankStatus(),
	})
}

func RefreshModelLabLMFPBank(c *gin.Context) {
	status, err := modellab.RefreshFingerprintBank(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "lmfp_refresh_failed",
			"message": common.MaskSensitiveInfo(err.Error()),
			"data":    status,
		})
		return
	}
	recordManageAudit(c, "model_lab.lmfp.refresh", map[string]any{"built_at": status.BuiltAt})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    status,
	})
}
