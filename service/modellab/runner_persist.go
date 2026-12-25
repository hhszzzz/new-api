package modellab

import (
	"context"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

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
