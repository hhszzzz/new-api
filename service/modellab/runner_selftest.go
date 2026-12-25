package modellab

import (
	"context"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
)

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
