package controller

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service/modellab"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
	"github.com/gin-gonic/gin"
)

func modelLabRelayHandler() modellab.RelayHandler {
	return func(ctx *gin.Context, format types.RelayFormat) { Relay(ctx, format) }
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

const boardTimelineWindowLimit = 48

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

	var latestRunDTO *modellab.RunDTO
	resultsDTO := []modellab.BoardResultDTO{}
	timelineRunsDTO := []modellab.TimelineRunDTO{}
	timelinePointsDTO := []modellab.TimelinePointDTO{}
	referencedProbes := make(map[string]struct{})

	if canBoard {
		recentRuns, err := model.ListCompletedBoardRuns(c.Request.Context(), suite, boardTimelineWindowLimit)
		if err != nil {
			respondModelLabError(c, http.StatusInternalServerError, "board_load_failed", "Failed to load inspection board")
			return
		}
		if len(recentRuns) > 0 {
			latestRun := recentRuns[0]
			rDTO := modellab.ToRunDTO(latestRun, canManage)
			latestRunDTO = &rDTO

			rawResults, err := model.ListModelLabResultsByRun(c.Request.Context(), latestRun.RunID, suite)
			if err != nil {
				respondModelLabError(c, http.StatusInternalServerError, "board_results_load_failed", "Failed to load inspection results")
				return
			}
			resultsDTO = modellab.FilterBoardResultsForUser(rawResults, cfg, role, groups)
			modellab.AttachProbeLabels(c.Request.Context(), resultsDTO)
			for i := range resultsDTO {
				referencedProbes[resultsDTO[i].ProbeKey] = struct{}{}
			}

			// Build oldest -> newest timeline across up to 48 recent inspection windows.
			timelineRunsDTO = make([]modellab.TimelineRunDTO, 0, len(recentRuns))
			runIDs := make([]string, 0, len(recentRuns))
			for i := len(recentRuns) - 1; i >= 0; i-- {
				r := recentRuns[i]
				runIDs = append(runIDs, r.RunID)
				timelineRunsDTO = append(timelineRunsDTO, modellab.TimelineRunDTO{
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
			filteredTimeline := modellab.FilterBoardResultsForUser(rawTimeline, cfg, role, groups)
			timelinePointsDTO = make([]modellab.TimelinePointDTO, 0, len(filteredTimeline))
			for i := range filteredTimeline {
				item := filteredTimeline[i]
				referencedProbes[item.ProbeKey] = struct{}{}
				timelinePointsDTO = append(timelinePointsDTO, modellab.TimelinePointDTO{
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

	var cases []modellab.SelfTestCaseDTO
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
				cases = append(cases, modellab.ToSelfTestCaseDTO(item))
			}
		}
	}

	var nextRunAt int64
	if modellab.ScheduleEnabled(cfg) {
		latestTasks, err := model.GetLatestSystemTasks([]string{model.SystemTaskTypeModelLabInspect})
		if err == nil {
			nextRunAt = modellab.NextScheduledRunAt(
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
				"enabled":          modellab.ScheduleEnabled(cfg),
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
	out := make([]modellab.RunDTO, 0, len(runs))
	for _, r := range runs {
		out = append(out, modellab.ToRunDTO(r, includeAdmin))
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
	filtered := modellab.FilterBoardResultsForUser(rawResults, cfg, role, groups)
	modellab.AttachProbeLabels(c.Request.Context(), filtered)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"run":     modellab.ToRunDTO(*run, includeAdmin),
			"results": filtered,
		},
	})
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
	filtered := make([]modellab.SelfTestCaseDTO, 0, len(cases))
	for _, item := range cases {
		if item.AllowSelfTest {
			filtered = append(filtered, modellab.ToSelfTestCaseDTO(item))
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": filtered})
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
