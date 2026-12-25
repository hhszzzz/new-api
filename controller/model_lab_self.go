package controller

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/modellab"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
	"github.com/gin-gonic/gin"
)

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

	caller := modellab.NewUserRelayModelCallerFromContext(c, modelLabRelayHandler())
	var judgeCaller modellab.ModelCaller
	if cfg.JudgeModel != "" {
		rootUserID, err := resolveChannelTestUserID(nil)
		if err != nil {
			respondModelLabError(c, http.StatusServiceUnavailable, "model_lab_judge_unavailable", "The configured benchmark judge is unavailable")
			return
		}
		judgeCaller = modellab.NewAdminInspectionModelCaller(rootUserID, modelLabRelayHandler())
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

	caller := modellab.NewUserRelayModelCallerFromContext(c, modelLabRelayHandler())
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
		logger.LogError(c, "model lab self-test failed: "+err.Error())
		writeEvent(modellab.ProgressEvent{
			Type:    "error",
			Message: "Self-test failed",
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
		Run     modellab.RunDTO           `json:"run"`
		Results []modellab.BoardResultDTO `json:"results"`
	}
	items := make([]historyItem, 0, len(runs))
	for _, r := range runs {
		dtos := resultsByRun[r.RunID]
		if dtos == nil {
			dtos = []modellab.BoardResultDTO{}
		}
		items = append(items, historyItem{
			Run:     modellab.ToRunDTO(r, false),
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
	modellab.AttachProbeLabels(c.Request.Context(), dtos)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"run":     modellab.ToRunDTO(*run, false),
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
