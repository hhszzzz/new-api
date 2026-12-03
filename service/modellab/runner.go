package modellab

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
)

const (
	// MaxSelfTestCasesPerRun caps the number of cases a user may trigger in one self-test batch.
	MaxSelfTestCasesPerRun = 10
	// MaxProbeMaxTokens caps max_tokens on any single Model Lab probe call.
	MaxProbeMaxTokens = 8192
)

var ErrInvalidSelfTestCaseSelection = errors.New("invalid degradation self-test case selection")

var (
	errModelLabResultPersistence = errors.New("Failed to save Model Lab result")
	errModelLabRunPersistence    = errors.New("Failed to save Model Lab run")
)

// RunSummary is persisted as JSON in ModelLabRun.SummaryJSON.
type RunSummary struct {
	TotalProbes    int      `json:"total_probes"`
	Passed         int      `json:"passed"`
	Failed         int      `json:"failed"`
	Inconclusive   int      `json:"inconclusive"`
	Error          int      `json:"error"`
	Unscored       int      `json:"unscored"`
	AverageScore   *float64 `json:"average_score,omitempty"`
	TotalQuota     int      `json:"total_quota"`
	TotalLatencyMs int64    `json:"total_latency_ms"`
}

// DegradationSelfTestRequest holds validated parameters for a user degradation self-test.
type DegradationSelfTestRequest struct {
	UserID          int
	Model           string
	Group           string
	ReasoningEffort string
	EndpointType    string
	CaseKeys        []string
}

// FingerprintSelfTestRequest holds validated parameters for a user fingerprint self-test.
type FingerprintSelfTestRequest struct {
	UserID                int
	Model                 string
	Group                 string
	ReasoningEffort       string
	EndpointType          string
	Samples               int
	Strict                bool
	TokenizerProbeEnabled bool
}

// SelfTestRunResult bundles the persisted run and its results for callers.
type SelfTestRunResult struct {
	Run     *model.ModelLabRun `json:"run"`
	Summary RunSummary         `json:"summary"`
	Results []BoardResultDTO   `json:"results"`
}

// ExecuteDegradationSelfTest runs selected degradation cases via the user's caller and persists results.
func ExecuteDegradationSelfTest(
	ctx context.Context,
	req DegradationSelfTestRequest,
	caller ModelCaller,
	judgeCaller ModelCaller,
	emit ProgressEmitter,
) (*SelfTestRunResult, error) {
	if caller == nil {
		return nil, errors.New("model caller is required")
	}
	if err := EnsureBuiltinCases(ctx); err != nil {
		return nil, err
	}
	if len(req.CaseKeys) == 0 || len(req.CaseKeys) > MaxSelfTestCasesPerRun {
		return nil, ErrInvalidSelfTestCaseSelection
	}
	allCases, err := model.ListModelLabCases(ctx, true)
	if err != nil {
		return nil, err
	}
	selected := selectSelfTestCases(allCases, req.CaseKeys)
	if len(selected) == 0 {
		return nil, ErrInvalidSelfTestCaseSelection
	}

	run := &model.ModelLabRun{
		RunID:        "ml_" + common.GetUUID(),
		Mode:         model.ModelLabModeSelfTest,
		Suite:        model_lab_setting.SuiteDegradation,
		TriggerType:  model.ModelLabTriggerUser,
		UserID:       req.UserID,
		Status:       model.ModelLabRunRunning,
		TotalTargets: len(selected),
		StartedAt:    common.GetTimestamp(),
	}
	if err := model.CreateModelLabRun(ctx, run); err != nil {
		return nil, err
	}

	emitProgress(emit, ProgressEvent{
		Type:  "run_started",
		RunID: run.RunID,
		Suite: run.Suite,
		Data: map[string]any{
			"run_id":      run.RunID,
			"total_cases": len(selected),
			"model":       req.Model,
			"group":       req.Group,
		},
	})

	cfg := model_lab_setting.GetSettingSnapshot()
	results := make([]model.ModelLabResult, 0, len(selected))
	targetPublicID := fmt.Sprintf("self:%d:%s", req.UserID, req.Model)
	shortCircuited := false

	for idx, caseDef := range selected {
		if ctx.Err() != nil {
			break
		}
		emitProgress(emit, ProgressEvent{
			Type:  "probe_started",
			RunID: run.RunID,
			Suite: run.Suite,
			Key:   caseDef.CaseKey,
			Data: map[string]any{
				"index": idx,
				"total": len(selected),
				"title": caseDef.Title,
			},
		})

		res, fatal := runSingleDegradationCase(ctx, run.RunID, model.ModelLabModeSelfTest, targetPublicID, req.Model, req.Model, req.ReasoningEffort, req.EndpointType, req.Group, 0, caseDef, caller, judgeCaller, cfg)
		if err := persistModelLabResult(ctx, run, &results, res); err != nil {
			return nil, err
		}
		run.CompletedTargets = idx + 1

		dto := ToBoardResultDTO(res, false)
		dto.ProbeLabel = caseDef.Title
		emitProgress(emit, ProgressEvent{
			Type:  "probe_done",
			RunID: run.RunID,
			Suite: run.Suite,
			Key:   caseDef.CaseKey,
			Data:  dto,
		})
		if fatal {
			shortCircuited = true
			break
		}
	}

	summary := summarizeResults(results, buildCaseWeightMap(selected))
	if err := finalizeRun(ctx, run, summary, ctx.Err() != nil, shortCircuited, ""); err != nil {
		return nil, err
	}

	titleMap := make(map[string]string, len(selected))
	for _, c := range selected {
		titleMap[c.CaseKey] = c.Title
	}
	dtos := make([]BoardResultDTO, 0, len(results))
	for _, r := range results {
		dto := ToBoardResultDTO(r, false)
		dto.ProbeLabel = titleMap[r.ProbeKey]
		dtos = append(dtos, dto)
	}
	out := &SelfTestRunResult{Run: run, Summary: summary, Results: dtos}
	emitProgress(emit, ProgressEvent{
		Type:  "run_done",
		RunID: run.RunID,
		Suite: run.Suite,
		Data:  out,
	})
	return out, nil
}

// ValidateDegradationSelfTestSelection rejects stale, disabled, or over-limit
// case selections before the controller reserves a user's self-test allowance.
func ValidateDegradationSelfTestSelection(ctx context.Context, caseKeys []string) error {
	if len(caseKeys) == 0 || len(caseKeys) > MaxSelfTestCasesPerRun {
		return ErrInvalidSelfTestCaseSelection
	}
	if err := EnsureBuiltinCases(ctx); err != nil {
		return err
	}
	cases, err := model.ListModelLabCases(ctx, true)
	if err != nil {
		return err
	}
	if len(selectSelfTestCases(cases, caseKeys)) == 0 {
		return ErrInvalidSelfTestCaseSelection
	}
	return nil
}

// ExecuteFingerprintSelfTest runs an LMFP fingerprint probe via the user's caller and persists results.
func ExecuteFingerprintSelfTest(
	ctx context.Context,
	req FingerprintSelfTestRequest,
	caller ModelCaller,
	emit ProgressEmitter,
) (*SelfTestRunResult, error) {
	if caller == nil {
		return nil, errors.New("model caller is required")
	}

	cfg := model_lab_setting.GetSettingSnapshot()
	samples := req.Samples
	if samples <= 0 {
		samples = cfg.LmfpdSamples
	}
	if samples < 1 || samples > 3 {
		samples = 3
	}
	strict := req.Strict && samples == 3

	run := &model.ModelLabRun{
		RunID:        "ml_" + common.GetUUID(),
		Mode:         model.ModelLabModeSelfTest,
		Suite:        model_lab_setting.SuiteFingerprint,
		TriggerType:  model.ModelLabTriggerUser,
		UserID:       req.UserID,
		Status:       model.ModelLabRunRunning,
		TotalTargets: 1,
		StartedAt:    common.GetTimestamp(),
	}
	if err := model.CreateModelLabRun(ctx, run); err != nil {
		return nil, err
	}

	emitProgress(emit, ProgressEvent{
		Type:  "run_started",
		RunID: run.RunID,
		Suite: run.Suite,
		Data: map[string]any{
			"run_id":  run.RunID,
			"model":   req.Model,
			"group":   req.Group,
			"samples": samples,
		},
	})
	emitProgress(emit, ProgressEvent{
		Type:  "probe_started",
		RunID: run.RunID,
		Suite: run.Suite,
		Key:   FingerprintProbeKey,
	})

	execOut, runErr := RunFingerprintProbe(ctx, caller, CallRequest{
		Model:           req.Model,
		Group:           req.Group,
		ReasoningEffort: req.ReasoningEffort,
		EndpointType:    req.EndpointType,
	}, FingerprintRunOptions{
		Samples:               samples,
		Strict:                strict,
		TokenizerProbeEnabled: req.TokenizerProbeEnabled,
	}, emit)

	targetPublicID := fmt.Sprintf("self:%d:%s", req.UserID, req.Model)
	var results []model.ModelLabResult
	if execOut != nil {
		run.BankBuiltAt = execOut.BankBuiltAt
		res := buildModelLabResult(
			run.RunID,
			model.ModelLabModeSelfTest,
			model_lab_setting.SuiteFingerprint,
			targetPublicID,
			req.Model,
			req.Model,
			req.ReasoningEffort,
			req.EndpointType,
			req.Group,
			0,
			FingerprintProbeKey,
			execOut.Outcome,
			execOut.LatencyMs,
			execOut.FirstByteMs,
			execOut.PromptTokens,
			execOut.CompletionTokens,
			execOut.QuotaUsed,
			execOut.ErrorCode,
			execOut.ErrorMessage,
		)
		if err := persistModelLabResult(ctx, run, &results, res); err != nil {
			return nil, err
		}
		run.CompletedTargets = 1
		emitProgress(emit, ProgressEvent{
			Type:  "probe_done",
			RunID: run.RunID,
			Suite: run.Suite,
			Key:   FingerprintProbeKey,
			Data:  ToBoardResultDTO(res, false),
		})
	} else if runErr != nil {
		errMsg := common.MaskSensitiveInfo(runErr.Error())
		res := model.ModelLabResult{
			RunID:           run.RunID,
			Mode:            model.ModelLabModeSelfTest,
			Suite:           model_lab_setting.SuiteFingerprint,
			TargetPublicID:  targetPublicID,
			DisplayName:     req.Model,
			ModelName:       req.Model,
			ReasoningEffort: req.ReasoningEffort,
			EndpointType:    req.EndpointType,
			GroupName:       req.Group,
			ProbeKey:        FingerprintProbeKey,
			Status:          model.ModelLabResultError,
			Verdict:         FingerprintVerdictInsufficientData,
			Summary:         errMsg,
			ErrorCode:       "fingerprint_error",
			ErrorMessage:    errMsg,
			CreatedAt:       common.GetTimestamp(),
		}
		if err := persistModelLabResult(ctx, run, &results, res); err != nil {
			return nil, err
		}
		run.CompletedTargets = 1
		emitProgress(emit, ProgressEvent{
			Type:  "probe_done",
			RunID: run.RunID,
			Suite: run.Suite,
			Key:   FingerprintProbeKey,
			Data:  ToBoardResultDTO(res, false),
		})
	}

	summary := summarizeResults(results, nil)
	errText := ""
	if runErr != nil {
		errText = common.MaskSensitiveInfo(runErr.Error())
	}
	if err := finalizeRun(ctx, run, summary, ctx.Err() != nil, execOut != nil && runErr != nil, errText); err != nil {
		return nil, err
	}

	dtos := make([]BoardResultDTO, 0, len(results))
	for _, r := range results {
		dtos = append(dtos, ToBoardResultDTO(r, false))
	}
	out := &SelfTestRunResult{Run: run, Summary: summary, Results: dtos}
	emitProgress(emit, ProgressEvent{
		Type:  "run_done",
		RunID: run.RunID,
		Suite: run.Suite,
		Data:  out,
	})
	return out, nil
}

// ExecuteBoardInspection executes scheduled or manual site-wide inspection runs across
// configured InspectionTargets and stores verified results for the public board.
func ExecuteBoardInspection(
	ctx context.Context,
	suiteFilter string,
	triggerType string,
	systemTaskID string,
	caller ModelCaller,
	reportProgress func(done int, total int, message string),
) (*model.ModelLabRun, RunSummary, error) {
	if caller == nil {
		return nil, RunSummary{}, errors.New("inspection caller is required")
	}
	if err := EnsureBuiltinCases(ctx); err != nil {
		return nil, RunSummary{}, err
	}
	cfg := model_lab_setting.GetSettingSnapshot()
	suite := strings.TrimSpace(suiteFilter)
	if suite == "" {
		suite = "all"
	}

	var targets []model_lab_setting.InspectionTarget
	for _, t := range cfg.InspectionTargets {
		if !t.Enabled {
			continue
		}
		if suite == "all" || slices.Contains(t.Suites, suite) {
			targets = append(targets, t)
		}
	}

	run := &model.ModelLabRun{
		RunID:        "ml_" + common.GetUUID(),
		Mode:         model.ModelLabModeBoard,
		Suite:        suite,
		TriggerType:  triggerType,
		SystemTaskID: systemTaskID,
		Status:       model.ModelLabRunRunning,
		TotalTargets: len(targets),
		StartedAt:    common.GetTimestamp(),
	}
	if err := model.CreateModelLabRun(ctx, run); err != nil {
		return nil, RunSummary{}, err
	}

	if len(targets) == 0 {
		summary := RunSummary{}
		if err := finalizeRun(ctx, run, summary, false, false, ""); err != nil {
			return run, summary, err
		}
		return run, summary, nil
	}

	allCases, err := model.ListModelLabCases(ctx, true)
	if err != nil {
		finalizeErr := finalizeRun(ctx, run, RunSummary{}, false, false, err.Error())
		if finalizeErr != nil {
			return run, RunSummary{}, errors.Join(err, finalizeErr)
		}
		return run, RunSummary{}, err
	}
	boardCases := make([]model.ModelLabCase, 0, len(allCases))
	for _, c := range allCases {
		if c.IncludeInBoard {
			boardCases = append(boardCases, c)
		}
	}

	caseWeights := buildCaseWeightMap(boardCases)
	var results []model.ModelLabResult
	anyTargetIncomplete := false
	for idx, target := range targets {
		if ctx.Err() != nil {
			break
		}
		targetComplete := true
		targetShortCircuited := false
		if reportProgress != nil {
			reportProgress(idx, len(targets), fmt.Sprintf("Inspecting %s", target.DisplayName))
		}
		wantDeg := (suite == "all" || suite == model_lab_setting.SuiteDegradation) &&
			cfg.DegradationEnabled &&
			slices.Contains(target.Suites, model_lab_setting.SuiteDegradation)
		wantFP := (suite == "all" || suite == model_lab_setting.SuiteFingerprint) &&
			cfg.FingerprintEnabled &&
			slices.Contains(target.Suites, model_lab_setting.SuiteFingerprint)

		channelID := 0
		groupName := target.Group
		if target.Mode == model_lab_setting.TargetModeChannel {
			channelID = target.ChannelID
		}

		if wantDeg {
			for _, caseDef := range boardCases {
				if ctx.Err() != nil {
					targetComplete = false
					break
				}
				res, fatal := runSingleDegradationCase(
					ctx,
					run.RunID,
					model.ModelLabModeBoard,
					target.PublicID,
					target.DisplayName,
					target.Model,
					target.ReasoningEffort,
					target.EndpointType,
					groupName,
					channelID,
					caseDef,
					caller,
					caller,
					cfg,
				)
				if err := persistModelLabResult(ctx, run, &results, res); err != nil {
					return run, summarizeResults(results, caseWeights), err
				}
				if fatal {
					targetShortCircuited = true
					targetComplete = false
					break
				}
			}
		}

		if wantFP && ctx.Err() == nil && !targetShortCircuited {
			execOut, fpErr := RunFingerprintProbe(ctx, caller, CallRequest{
				Model:           target.Model,
				Group:           groupName,
				ChannelID:       channelID,
				ReasoningEffort: target.ReasoningEffort,
				EndpointType:    target.EndpointType,
			}, FingerprintRunOptions{
				Samples:               cfg.LmfpdSamples,
				Strict:                cfg.LmfpdStrict,
				TokenizerProbeEnabled: cfg.TokenizerProbeEnabled,
			}, nil)
			if execOut != nil {
				if run.BankBuiltAt == "" {
					run.BankBuiltAt = execOut.BankBuiltAt
				}
				res := buildModelLabResult(
					run.RunID,
					model.ModelLabModeBoard,
					model_lab_setting.SuiteFingerprint,
					target.PublicID,
					target.DisplayName,
					target.Model,
					target.ReasoningEffort,
					target.EndpointType,
					groupName,
					channelID,
					FingerprintProbeKey,
					execOut.Outcome,
					execOut.LatencyMs,
					execOut.FirstByteMs,
					execOut.PromptTokens,
					execOut.CompletionTokens,
					execOut.QuotaUsed,
					execOut.ErrorCode,
					execOut.ErrorMessage,
				)
				if err := persistModelLabResult(ctx, run, &results, res); err != nil {
					return run, summarizeResults(results, caseWeights), err
				}
				if fpErr != nil {
					targetComplete = false
				}
			} else if fpErr != nil {
				errMsg := common.MaskSensitiveInfo(fpErr.Error())
				res := model.ModelLabResult{
					RunID:           run.RunID,
					Mode:            model.ModelLabModeBoard,
					Suite:           model_lab_setting.SuiteFingerprint,
					TargetPublicID:  target.PublicID,
					DisplayName:     target.DisplayName,
					ModelName:       target.Model,
					ReasoningEffort: target.ReasoningEffort,
					EndpointType:    target.EndpointType,
					GroupName:       groupName,
					ChannelID:       channelID,
					ProbeKey:        FingerprintProbeKey,
					Status:          model.ModelLabResultError,
					Verdict:         FingerprintVerdictInsufficientData,
					Summary:         errMsg,
					ErrorCode:       "fingerprint_error",
					ErrorMessage:    errMsg,
					CreatedAt:       common.GetTimestamp(),
				}
				if err := persistModelLabResult(ctx, run, &results, res); err != nil {
					return run, summarizeResults(results, caseWeights), err
				}
				targetComplete = false
			}
		}

		if targetComplete {
			run.CompletedTargets++
		} else {
			anyTargetIncomplete = true
		}
	}

	if reportProgress != nil {
		reportProgress(run.CompletedTargets, len(targets), "Finalizing inspection run")
	}

	summary := summarizeResults(results, caseWeights)
	if err := finalizeRun(ctx, run, summary, ctx.Err() != nil, anyTargetIncomplete, ""); err != nil {
		return run, summary, err
	}
	return run, summary, nil
}

func persistModelLabResult(ctx context.Context, run *model.ModelLabRun, results *[]model.ModelLabResult, result model.ModelLabResult) error {
	if err := model.CreateModelLabResult(ctx, &result); err != nil {
		common.SysError(fmt.Sprintf("failed to persist Model Lab result run=%s probe=%s: %v", run.RunID, result.ProbeKey, err))
		if finalizeErr := finalizeRun(ctx, run, summarizeResults(*results, nil), false, true, errModelLabResultPersistence.Error()); finalizeErr != nil {
			common.SysError(fmt.Sprintf("failed to finalize Model Lab run after result persistence failure run=%s: %v", run.RunID, finalizeErr))
		}
		return errModelLabResultPersistence
	}
	*results = append(*results, result)
	return nil
}

func runSingleDegradationCase(
	ctx context.Context,
	runID string,
	mode string,
	targetPublicID string,
	displayName string,
	modelName string,
	reasoningEffort string,
	endpointType string,
	groupName string,
	channelID int,
	caseDef model.ModelLabCase,
	caller ModelCaller,
	judgeCaller ModelCaller,
	cfg *model_lab_setting.Setting,
) (model.ModelLabResult, bool) {
	messages := make([]CallMessage, 0, 2)
	if strings.TrimSpace(string(caseDef.SystemPrompt)) != "" {
		messages = append(messages, CallMessage{Role: "system", Content: string(caseDef.SystemPrompt)})
	}
	messages = append(messages, CallMessage{Role: "user", Content: string(caseDef.Prompt)})

	maxTokens := caseDef.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 2048
	}
	if maxTokens > MaxProbeMaxTokens {
		maxTokens = MaxProbeMaxTokens
	}

	start := time.Now()
	resp, callErr := caller.Invoke(ctx, CallRequest{
		Model:           modelName,
		Group:           groupName,
		ChannelID:       channelID,
		ReasoningEffort: reasoningEffort,
		EndpointType:    endpointType,
		Messages:        messages,
		MaxTokens:       maxTokens,
		Temperature:     caseDef.Temperature,
	})
	if callErr != nil {
		errCode := "invocation_error"
		latency := time.Since(start).Milliseconds()
		if resp != nil {
			if resp.ErrorCode != "" {
				errCode = resp.ErrorCode
			}
			if resp.LatencyMs > 0 {
				latency = resp.LatencyMs
			}
		}
		errMsg := common.MaskSensitiveInfo(callErr.Error())
		return model.ModelLabResult{
			RunID:           runID,
			Mode:            mode,
			Suite:           model_lab_setting.SuiteDegradation,
			TargetPublicID:  targetPublicID,
			DisplayName:     displayName,
			ModelName:       modelName,
			ReasoningEffort: reasoningEffort,
			EndpointType:    endpointType,
			GroupName:       groupName,
			ChannelID:       channelID,
			ProbeKey:        caseDef.CaseKey,
			Status:          model.ModelLabResultError,
			Verdict:         "error",
			Summary:         errMsg,
			LatencyMs:       latency,
			ErrorCode:       errCode,
			ErrorMessage:    errMsg,
			CreatedAt:       common.GetTimestamp(),
		}, isShortCircuitError(resp, callErr)
	}

	judgeModel := ""
	judgeGroup := ""
	if cfg != nil {
		judgeModel = cfg.JudgeModel
		judgeGroup = cfg.JudgeGroup
	}
	outcome := EvaluateDegradationCase(ctx, caseDef, resp.Content, judgeCaller, judgeModel, judgeGroup)
	res := buildModelLabResult(
		runID,
		mode,
		model_lab_setting.SuiteDegradation,
		targetPublicID,
		displayName,
		modelName,
		reasoningEffort,
		endpointType,
		groupName,
		channelID,
		caseDef.CaseKey,
		outcome,
		resp.LatencyMs,
		resp.FirstByteMs,
		resp.PromptTokens,
		resp.CompletionTokens,
		resp.QuotaUsed,
		resp.ErrorCode,
		"",
	)
	return res, false
}

func buildModelLabResult(
	runID, mode, suite, targetPublicID, displayName, modelName, reasoningEffort, endpointType, groupName string,
	channelID int,
	probeKey string,
	outcome EvalOutcome,
	latencyMs, firstByteMs int64,
	promptTokens, completionTokens, quotaUsed int,
	errorCode, errorMessage string,
) model.ModelLabResult {
	var detailsJSON string
	if outcome.Details != nil {
		if raw, err := common.Marshal(outcome.Details); err == nil {
			detailsJSON = string(raw)
		}
	}
	return model.ModelLabResult{
		RunID:            runID,
		Mode:             mode,
		Suite:            suite,
		TargetPublicID:   targetPublicID,
		DisplayName:      displayName,
		ModelName:        modelName,
		ReasoningEffort:  reasoningEffort,
		EndpointType:     endpointType,
		GroupName:        groupName,
		ChannelID:        channelID,
		ProbeKey:         probeKey,
		Status:           outcome.Status,
		Score:            outcome.Score,
		Verdict:          outcome.Verdict,
		DetectedModel:    outcome.DetectedModel,
		Confidence:       outcome.Confidence,
		Summary:          outcome.Summary,
		ArtifactType:     outcome.ArtifactType,
		ArtifactContent:  model.ModelLabLongText(truncateText(outcome.ArtifactContent, model.ModelLabMaxArtifactBytes)),
		DetailsJSON:      model.ModelLabLongText(detailsJSON),
		LatencyMs:        latencyMs,
		FirstByteMs:      firstByteMs,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		QuotaUsed:        quotaUsed,
		ErrorCode:        errorCode,
		ErrorMessage:     errorMessage,
		CreatedAt:        common.GetTimestamp(),
	}
}

func selectSelfTestCases(all []model.ModelLabCase, requestedKeys []string) []model.ModelLabCase {
	allowed := make([]model.ModelLabCase, 0, len(all))
	for _, c := range all {
		if c.Enabled && c.AllowSelfTest {
			allowed = append(allowed, c)
		}
	}
	if len(requestedKeys) == 0 {
		return allowed
	}
	wanted := make(map[string]struct{}, len(requestedKeys))
	for _, k := range requestedKeys {
		trimmed := strings.TrimSpace(k)
		if trimmed != "" {
			wanted[trimmed] = struct{}{}
		}
	}
	out := make([]model.ModelLabCase, 0, len(wanted))
	for _, c := range allowed {
		if _, ok := wanted[c.CaseKey]; ok {
			out = append(out, c)
		}
	}
	return out
}

func buildCaseWeightMap(cases []model.ModelLabCase) map[string]float64 {
	if len(cases) == 0 {
		return nil
	}
	weights := make(map[string]float64, len(cases))
	for _, c := range cases {
		if c.CaseKey == "" {
			continue
		}
		w := c.Weight
		if w <= 0 {
			w = 1.0
		}
		weights[c.CaseKey] = w
	}
	return weights
}

func summarizeResults(results []model.ModelLabResult, caseWeights map[string]float64) RunSummary {
	summary := RunSummary{TotalProbes: len(results)}
	var weightedScoreSum float64
	var weightSum float64
	for _, r := range results {
		summary.TotalQuota += r.QuotaUsed
		summary.TotalLatencyMs += r.LatencyMs
		switch r.Status {
		case model.ModelLabResultPassed:
			summary.Passed++
		case model.ModelLabResultFailed:
			summary.Failed++
		case model.ModelLabResultInconclusive:
			summary.Inconclusive++
		case model.ModelLabResultError:
			summary.Error++
		default:
			summary.Unscored++
		}
		if r.Score != nil {
			w := 1.0
			if caseWeights != nil {
				if cw, ok := caseWeights[r.ProbeKey]; ok && cw > 0 {
					w = cw
				}
			}
			weightedScoreSum += *r.Score * w
			weightSum += w
		}
	}
	if weightSum > 0 {
		avg := float64(int((weightedScoreSum/weightSum)*10+0.5)) / 10.0
		summary.AverageScore = &avg
	}
	return summary
}

func finalizeRun(ctx context.Context, run *model.ModelLabRun, summary RunSummary, canceled bool, shortCircuited bool, errText string) error {
	if raw, err := common.Marshal(summary); err == nil {
		run.SummaryJSON = model.ModelLabLongText(raw)
	}
	run.FinishedAt = common.GetTimestamp()
	run.ErrorMessage = errText

	switch {
	case canceled:
		run.Status = model.ModelLabRunCanceled
	case errText != "":
		if summary.TotalProbes > 0 {
			run.Status = model.ModelLabRunPartial
		} else {
			run.Status = model.ModelLabRunFailed
		}
	case shortCircuited:
		run.Status = model.ModelLabRunPartial
	case summary.TotalProbes > 0 && summary.Error == summary.TotalProbes:
		run.Status = model.ModelLabRunFailed
	case summary.Error > 0:
		run.Status = model.ModelLabRunPartial
	default:
		run.Status = model.ModelLabRunSucceeded
	}
	// Use background context if request ctx was canceled so final DB status still persists.
	saveCtx := ctx
	if saveCtx.Err() != nil {
		var cancel context.CancelFunc
		saveCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	if err := model.UpdateModelLabRun(saveCtx, run); err != nil {
		common.SysError(fmt.Sprintf("failed to persist Model Lab run run=%s: %v", run.RunID, err))
		return errModelLabRunPersistence
	}
	return nil
}
