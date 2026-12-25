package controller

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/modellab"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
	"github.com/gin-gonic/gin"
)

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
		logger.LogError(c, "model lab case creation failed: "+err.Error())
		respondModelLabError(c, http.StatusBadRequest, "case_create_failed", "Failed to create case")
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
		logger.LogError(c, "model lab inspection enqueue failed: "+err.Error())
		respondModelLabError(c, http.StatusInternalServerError, "inspect_enqueue_failed", "Failed to start Model Lab inspection")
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
	out := make([]modellab.RunDTO, 0, len(runs))
	for _, r := range runs {
		out = append(out, modellab.ToRunDTO(r, true))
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
			"run":     modellab.ToRunDTO(*run, true),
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
		logger.LogError(c, "model lab fingerprint bank refresh failed: "+err.Error())
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"code":    "lmfp_refresh_failed",
			"message": "Failed to refresh fingerprint bank",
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
