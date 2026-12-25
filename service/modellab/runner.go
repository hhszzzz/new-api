package modellab

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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
