package modellab

import (
	"context"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
)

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
