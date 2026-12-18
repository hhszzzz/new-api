package modellab

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestExtractAndSanitizeSVG_SecurityAndScoring(t *testing.T) {
	malicious := "Here is your pelican:\n```svg\n" +
		`<svg viewBox="0 0 800 500" onload="alert(1)">` +
		`<script>alert('xss')</script>` +
		`<foreignObject><body onload="evil()"><div>xss</div></body></foreignObject>` +
		`<a href="javascript:alert(2)"><circle cx="200" cy="350" r="70" onclick="steal()" /></a>` +
		`<image href="https://evil.example/track.png" />` +
		`<style>@import url("https://evil.example/a.css");</style>` +
		`<g id="bike" style="background:url(https://evil.example/bg)">` +
		`<circle cx="550" cy="350" r="70" />` +
		`<line x1="200" y1="350" x2="360" y2="260" />` +
		`<line x1="360" y1="260" x2="550" y2="350" />` +
		`<path d="M200 200 Q300 120 420 200 Z" />` +
		`<ellipse cx="340" cy="210" rx="60" ry="35" />` +
		`<polygon points="400,190 480,210 410,235" />` +
		`<rect x="310" y="240" width="40" height="12" />` +
		`<use href="#bike" />` +
		`</g></svg>` + "\n```"

	res, err := ExtractAndSanitizeSVG(malicious)
	require.NoError(t, err)
	assert.True(t, res.HasViewBox)
	assert.GreaterOrEqual(t, res.PrimitiveCount, 8)
	assert.Greater(t, res.StrippedItems, 0)
	assert.GreaterOrEqual(t, res.StructuralScore, 60.0)

	// Strictly verify all XSS vectors were stripped.
	assert.NotContains(t, res.SVG, "<script")
	assert.NotContains(t, res.SVG, "alert(")
	assert.NotContains(t, res.SVG, "foreignObject")
	assert.NotContains(t, res.SVG, "onload")
	assert.NotContains(t, res.SVG, "onclick")
	assert.NotContains(t, res.SVG, "javascript:")
	assert.NotContains(t, res.SVG, "evil.example")
	// Internal fragment references remain allowed.
	assert.Contains(t, res.SVG, `href="#bike"`)

	_, err = ExtractAndSanitizeSVG("I cannot draw an SVG right now.")
	require.Error(t, err)
}

func TestExtractAndSanitizeSVGNormalizesNamespaces(t *testing.T) {
	input := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10"><defs><path id="shape" d="M0 0L1 1"/></defs><use xlink:href="#shape"/></svg>`

	result, err := ExtractAndSanitizeSVG(input)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(result.SVG, `xmlns="http://www.w3.org/2000/svg"`))
	assert.Contains(t, result.SVG, `<use href="#shape"`)
	assert.NotContains(t, result.SVG, "xlink:")

	decoder := xml.NewDecoder(strings.NewReader(result.SVG))
	for {
		_, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
	}
}

func TestEvaluateDegradationCase_RuleMatchAndBuiltins(t *testing.T) {
	builtins := BuiltinCases()
	require.Len(t, builtins, 4)

	byKey := map[string]model.ModelLabCase{}
	for _, c := range builtins {
		byKey[c.CaseKey] = c
	}
	assert.True(t, byKey["builtin:pelican_svg"].IncludeInBoard)
	assert.True(t, byKey["builtin:candy_reasoning"].IncludeInBoard)
	assert.False(t, byKey["builtin:logic_letter_count"].IncludeInBoard)
	assert.False(t, byKey["builtin:logic_constraint"].IncludeInBoard)
	assert.Equal(t, "11", ExtractCaseExpectedAnswer(byKey["builtin:candy_reasoning"]))
	assert.Empty(t, ExtractCaseExpectedAnswer(byKey["builtin:pelican_svg"]))

	tests := []struct {
		name       string
		caseKey    string
		reply      string
		wantStatus string
	}{
		{
			name:       "candy reasoning correct boxed",
			caseKey:    "builtin:candy_reasoning",
			reply:      "Let Bob=b, Alice=2b, Carol=2b-4. After transfers Carol=2b-4+(b+5)/2=26 => b=11. \\boxed{11}",
			wantStatus: model.ModelLabResultPassed,
		},
		{
			name:       "candy reasoning wrong answer",
			caseKey:    "builtin:candy_reasoning",
			reply:      "Final Answer: 14",
			wantStatus: model.ModelLabResultFailed,
		},
		{
			name:       "letter count correct",
			caseKey:    "builtin:logic_letter_count",
			reply:      "strawberry(3) + raspberry(3) + cranberry(3) = 9.\nFinal Answer: 9",
			wantStatus: model.ModelLabResultPassed,
		},
		{
			name:       "constraint twist correct",
			caseKey:    "builtin:logic_constraint",
			reply:      "Take 2 crates across (1), return empty (2), take last crate across (3).\nFinal Answer: 3",
			wantStatus: model.ModelLabResultPassed,
		},
		{
			name:       "constraint twist memorized 7 fails",
			caseKey:    "builtin:logic_constraint",
			reply:      "Classic puzzle requires 7 crossings.\nFinal Answer: 7",
			wantStatus: model.ModelLabResultFailed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := EvaluateDegradationCase(context.Background(), byKey[tc.caseKey], tc.reply, nil, "", "")
			assert.Equal(t, tc.wantStatus, out.Status)
		})
	}

	// Custom regex + forbidden pattern check
	cfgBytes, err := common.Marshal(RuleMatchConfig{
		Mode:              "contains_all",
		Patterns:          []string{"alpha", "beta"},
		ForbiddenPatterns: []string{"secret_leak"},
	})
	require.NoError(t, err)
	customCase := model.ModelLabCase{
		Renderer:        model.ModelLabRendererMarkdown,
		EvaluatorType:   model.ModelLabEvalRuleMatch,
		EvaluatorConfig: model.ModelLabLongText(cfgBytes),
	}
	okOut := EvaluateDegradationCase(context.Background(), customCase, "Alpha and Beta are present", nil, "", "")
	assert.Equal(t, model.ModelLabResultPassed, okOut.Status)

	badOut := EvaluateDegradationCase(context.Background(), customCase, "Alpha and Beta with secret_leak", nil, "", "")
	assert.Equal(t, model.ModelLabResultFailed, badOut.Status)
	assert.Equal(t, "forbidden_match", badOut.Verdict)
}

func TestSelectSelfTestCasesRejectsBlankRequestedKeys(t *testing.T) {
	assert.Empty(t, selectSelfTestCases(BuiltinCases(), []string{" ", "\t"}))
}

type scriptedModelCaller struct {
	mu        sync.Mutex
	responses []*CallResponse
	calls     []CallRequest
}

func (c *scriptedModelCaller) Invoke(_ context.Context, request CallRequest) (*CallResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, request)
	return c.responses[len(c.calls)-1], nil
}

func TestRunSingleDegradationCaseUsesSeparateJudgeCaller(t *testing.T) {
	config, err := common.Marshal(LLMJudgeConfig{Rubric: "Answer correctly"})
	require.NoError(t, err)
	primary := &scriptedModelCaller{responses: []*CallResponse{{Content: "candidate output", QuotaUsed: 17}}}
	judge := &scriptedModelCaller{responses: []*CallResponse{{Content: `{"score":90,"passed":true,"reason":"Correct"}`, QuotaUsed: 99}}}
	caseDef := model.ModelLabCase{
		CaseKey:         "custom:judge",
		Prompt:          "question",
		Renderer:        model.ModelLabRendererMarkdown,
		EvaluatorType:   model.ModelLabEvalLLMJudge,
		EvaluatorConfig: model.ModelLabLongText(config),
	}
	settings := &model_lab_setting.Setting{JudgeModel: "judge-model", JudgeGroup: "judge-group"}

	result, fatal := runSingleDegradationCase(context.Background(), "run", model.ModelLabModeSelfTest, "self:1:model", "model", "model", "", "", "user-group", 0, caseDef, primary, judge, settings)
	require.False(t, fatal)
	assert.Equal(t, model.ModelLabResultPassed, result.Status)
	assert.Equal(t, 17, result.QuotaUsed)
	require.Len(t, primary.calls, 1)
	require.Len(t, judge.calls, 1)
	assert.Equal(t, "model", primary.calls[0].Model)
	assert.Equal(t, "judge-model", judge.calls[0].Model)
	assert.Equal(t, "judge-group", judge.calls[0].Group)
}

type fatalInspectionCaller struct {
	calls int
}

func (c *fatalInspectionCaller) Invoke(_ context.Context, _ CallRequest) (*CallResponse, error) {
	c.calls++
	return &CallResponse{ErrorCode: "rate_limit_exceeded"}, fmt.Errorf("429 rate limit")
}

func TestBoardInspectionContinuesAcrossTargetsAfterFatalError(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open("file:model_lab_board_fatal?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ModelLabCase{}, &model.ModelLabRun{}, &model.ModelLabResult{}))
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })

	previousSetting := *model_lab_setting.GetSettingSnapshot()
	settings := previousSetting
	settings.DegradationEnabled = true
	settings.FingerprintEnabled = false
	settings.InspectionTargets = []model_lab_setting.InspectionTarget{
		{PublicID: "target-one", DisplayName: "Target One", Model: "model-one", Mode: model_lab_setting.TargetModeGroup, Group: "default", Suites: []string{model_lab_setting.SuiteDegradation}, Enabled: true},
		{PublicID: "target-two", DisplayName: "Target Two", Model: "model-two", Mode: model_lab_setting.TargetModeGroup, Group: "default", Suites: []string{model_lab_setting.SuiteDegradation}, Enabled: true},
	}
	settings.PublishConfig()
	t.Cleanup(func() { previousSetting.PublishConfig() })

	caller := &fatalInspectionCaller{}
	run, summary, err := ExecuteBoardInspection(context.Background(), "degradation", model.ModelLabTriggerManual, "task-id", caller, nil)
	require.NoError(t, err)
	require.NotNil(t, run)
	assert.Equal(t, 2, caller.calls)
	assert.Equal(t, 2, run.TotalTargets)
	assert.Zero(t, run.CompletedTargets)
	assert.Equal(t, model.ModelLabRunPartial, run.Status)
	assert.Equal(t, 2, summary.TotalProbes)
	assert.Equal(t, 2, summary.Error)
}

func TestBoardInspectionReturnsPersistenceFailures(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open("file:model_lab_persist_fail?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ModelLabCase{}, &model.ModelLabRun{}, &model.ModelLabResult{}))
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })

	previousSetting := *model_lab_setting.GetSettingSnapshot()
	settings := previousSetting
	settings.DegradationEnabled = true
	settings.FingerprintEnabled = false
	settings.InspectionTargets = []model_lab_setting.InspectionTarget{
		{PublicID: "target-one", DisplayName: "Target One", Model: "model-one", Mode: model_lab_setting.TargetModeGroup, Group: "default", Suites: []string{model_lab_setting.SuiteDegradation}, Enabled: true},
	}
	settings.PublishConfig()
	t.Cleanup(func() { previousSetting.PublishConfig() })
	require.NoError(t, model.CreateModelLabCase(context.Background(), &model.ModelLabCase{
		CaseKey:        "test:persist_failure",
		Source:         model.ModelLabCaseSourceCustom,
		Title:          "Persistence failure case",
		Prompt:         "Test persistence",
		Enabled:        true,
		IncludeInBoard: true,
	}))

	t.Run("result insert failure marks run failed and returns an error", func(t *testing.T) {
		require.NoError(t, db.Exec(`CREATE TRIGGER fail_model_lab_result BEFORE INSERT ON model_lab_results BEGIN SELECT RAISE(ABORT, 'result write failed'); END`).Error)
		caller := &fatalInspectionCaller{}
		run, summary, runErr := ExecuteBoardInspection(context.Background(), "degradation", model.ModelLabTriggerManual, "task-result-failure", caller, nil)
		require.ErrorIs(t, runErr, errModelLabResultPersistence)
		require.NotNil(t, run)
		assert.Equal(t, model.ModelLabRunFailed, run.Status)
		assert.Equal(t, errModelLabResultPersistence.Error(), run.ErrorMessage)
		assert.Zero(t, run.CompletedTargets)
		assert.Zero(t, summary.TotalProbes)
		assert.Equal(t, 1, caller.calls)

		savedRun, err := model.GetModelLabRunByRunID(context.Background(), run.RunID)
		require.NoError(t, err)
		assert.Equal(t, model.ModelLabRunFailed, savedRun.Status)
		require.NoError(t, db.Exec(`DROP TRIGGER fail_model_lab_result`).Error)
	})

	t.Run("run update failure is returned", func(t *testing.T) {
		settings := *model_lab_setting.GetSettingSnapshot()
		settings.InspectionTargets = nil
		settings.PublishConfig()
		require.NoError(t, db.Exec(`CREATE TRIGGER fail_model_lab_run BEFORE UPDATE ON model_lab_runs BEGIN SELECT RAISE(ABORT, 'run write failed'); END`).Error)

		run, _, runErr := ExecuteBoardInspection(context.Background(), "degradation", model.ModelLabTriggerManual, "task-run-failure", &fatalInspectionCaller{}, nil)
		require.ErrorIs(t, runErr, errModelLabRunPersistence)
		require.NotNil(t, run)
		require.NoError(t, db.Exec(`DROP TRIGGER fail_model_lab_run`).Error)
	})
}

func TestFingerprintVerdictAndTokenizerScoring(t *testing.T) {
	pHigh := 0.92
	pMid := 0.78
	pLow := 0.28
	pZero := 0.0

	tests := []struct {
		name        string
		claimed     string
		analysis    *lmfpd.Analysis
		wantVerdict string
		wantStatus  string
	}{
		{
			name:    "exact match across provider prefix and date suffix",
			claimed: "anthropic/claude-sonnet-4-5-20250929-thinking",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "claude-sonnet-4-5",
				PredictionName:    "Claude Sonnet 4.5",
				Probability:       &pHigh,
				Results: []lmfpd.AnalysisResult{
					{Model: "claude-sonnet-4-5", DisplayName: "Claude Sonnet 4.5", Family: "claude", FamilyName: "Claude", Probability: &pHigh},
				},
			},
			wantVerdict: FingerprintVerdictMatch,
			wantStatus:  model.ModelLabResultPassed,
		},
		{
			name:    "same family match",
			claimed: "gpt-5.2",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "gpt-5.1",
				PredictionName:    "GPT-5.1",
				Probability:       &pMid,
				Results: []lmfpd.AnalysisResult{
					{Model: "gpt-5.1", DisplayName: "GPT-5.1", Family: "openai", FamilyName: "OpenAI", Probability: &pMid},
				},
			},
			wantVerdict: FingerprintVerdictFamilyMatch,
			wantStatus:  model.ModelLabResultPassed,
		},
		{
			name:    "cross-vendor mismatch",
			claimed: "claude-opus-4-6",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "deepseek-v3",
				PredictionName:    "DeepSeek V3",
				Probability:       &pHigh,
				Results: []lmfpd.AnalysisResult{
					{Model: "deepseek-v3", DisplayName: "DeepSeek V3", Family: "deepseek", FamilyName: "DeepSeek", Probability: &pHigh},
				},
			},
			wantVerdict: FingerprintVerdictMismatch,
			wantStatus:  model.ModelLabResultFailed,
		},
		{
			name:    "partial ranking is insufficient data regardless of candidate probability",
			claimed: "claude-opus-4-6",
			analysis: &lmfpd.Analysis{
				Decision:       "partial",
				Prediction:     "deepseek-v3",
				PredictionName: "DeepSeek V3",
				Probability:    &pLow,
				Results: []lmfpd.AnalysisResult{
					{Model: "deepseek-v3", DisplayName: "DeepSeek V3", Family: "deepseek", FamilyName: "DeepSeek", Probability: &pLow},
				},
			},
			wantVerdict: FingerprintVerdictInsufficientData,
			wantStatus:  model.ModelLabResultInconclusive,
		},
		{
			name:    "unscorable insufficient data",
			claimed: "gpt-5",
			analysis: &lmfpd.Analysis{
				Decision: "unscorable",
			},
			wantVerdict: FingerprintVerdictInsufficientData,
			wantStatus:  model.ModelLabResultInconclusive,
		},
		{
			name:    "low-probability highest candidate still passes as match",
			claimed: "claude-opus-4-6",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "claude-opus-4-6",
				PredictionName:    "Claude Opus 4.6",
				Probability:       &pLow,
				Results: []lmfpd.AnalysisResult{
					{Model: "claude-opus-4-6", DisplayName: "Claude Opus 4.6", Family: "claude", FamilyName: "Claude", Probability: &pLow},
					{Model: "claude-sonnet-4-6", DisplayName: "Claude Sonnet 4.6", Family: "claude", FamilyName: "Claude", Probability: func() *float64 { v := 0.21; return &v }()},
				},
			},
			wantVerdict: FingerprintVerdictMatch,
			wantStatus:  model.ModelLabResultPassed,
		},
		{
			name:    "tied highest probability candidate passes as match",
			claimed: "gpt-5.2",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "gpt-5.1",
				PredictionName:    "GPT-5.1",
				Probability:       &pLow,
				Results: []lmfpd.AnalysisResult{
					{Model: "gpt-5.1", DisplayName: "GPT-5.1", Family: "openai", FamilyName: "OpenAI", Probability: &pLow},
					{Model: "gpt-5.2", DisplayName: "GPT-5.2", Family: "openai", FamilyName: "OpenAI", Probability: &pLow},
				},
			},
			wantVerdict: FingerprintVerdictMatch,
			wantStatus:  model.ModelLabResultPassed,
		},
		{
			name:    "partial top-ranked exact identity passes as match",
			claimed: "gpt-5",
			analysis: &lmfpd.Analysis{
				Decision: "partial",
				Results: []lmfpd.AnalysisResult{
					{Model: "gpt-5", DisplayName: "GPT-5", Family: "openai", FamilyName: "OpenAI", Score: 0.8},
					{Model: "gpt-4.1", DisplayName: "GPT-4.1", Family: "openai", FamilyName: "OpenAI", Score: 0.4},
				},
			},
			wantVerdict: FingerprintVerdictMatch,
			wantStatus:  model.ModelLabResultPassed,
		},
		{
			name:    "uncalibrated top-ranked exact identity passes as match",
			claimed: "gpt-5",
			analysis: &lmfpd.Analysis{
				Decision: "scored",
				Results: []lmfpd.AnalysisResult{
					{Model: "gpt-5", DisplayName: "GPT-5", Family: "openai", FamilyName: "OpenAI", Score: 0.9},
					{Model: "gpt-4.1", DisplayName: "GPT-4.1", Family: "openai", FamilyName: "OpenAI", Score: 0.5},
				},
			},
			wantVerdict: FingerprintVerdictMatch,
			wantStatus:  model.ModelLabResultPassed,
		},
		{
			name:    "uncalibrated non-matching top candidate remains inconclusive",
			claimed: "gpt-5",
			analysis: &lmfpd.Analysis{
				Decision: "scored",
				Results: []lmfpd.AnalysisResult{
					{Model: "deepseek-v3", DisplayName: "DeepSeek V3", Family: "deepseek", FamilyName: "DeepSeek", Score: 0.9},
				},
			},
			wantVerdict: FingerprintVerdictInconclusive,
			wantStatus:  model.ModelLabResultInconclusive,
		},
		{
			name:    "zero confidence exact identity is inconclusive",
			claimed: "gpt-5",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "gpt-5",
				Probability:       &pZero,
				Results: []lmfpd.AnalysisResult{
					{Model: "gpt-5", DisplayName: "GPT-5", Family: "openai", FamilyName: "OpenAI"},
				},
			},
			wantVerdict: FingerprintVerdictInconclusive,
			wantStatus:  model.ModelLabResultInconclusive,
		},
		{
			name:    "version prefix is a family match, not exact identity",
			claimed: "gpt-5",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "gpt-5.1",
				PredictionName:    "GPT-5.1",
				Probability:       &pHigh,
				Results: []lmfpd.AnalysisResult{
					{Model: "gpt-5.1", DisplayName: "GPT-5.1", Family: "openai", FamilyName: "OpenAI", Probability: &pHigh},
				},
			},
			wantVerdict: FingerprintVerdictFamilyMatch,
			wantStatus:  model.ModelLabResultPassed,
		},
		{
			name:    "low probability family ranking is inconclusive",
			claimed: "gpt-5.2",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "gpt-5.1",
				PredictionName:    "GPT-5.1",
				Probability:       &pLow,
				Results: []lmfpd.AnalysisResult{
					{Model: "gpt-5.1", DisplayName: "GPT-5.1", Family: "openai", FamilyName: "OpenAI", Probability: &pLow},
				},
			},
			wantVerdict: FingerprintVerdictInconclusive,
			wantStatus:  model.ModelLabResultInconclusive,
		},
		{
			name:    "intra-family tier downgrade opus to haiku fails",
			claimed: "claude-opus-4-6",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "claude-haiku-4-5",
				PredictionName:    "Claude Haiku 4.5",
				Probability:       &pHigh,
				Results: []lmfpd.AnalysisResult{
					{Model: "claude-haiku-4-5", DisplayName: "Claude Haiku 4.5", Family: "claude", FamilyName: "Claude", Probability: &pHigh},
				},
			},
			wantVerdict: FingerprintVerdictTierDowngrade,
			wantStatus:  model.ModelLabResultFailed,
		},
		{
			name:    "intra-family tier downgrade gemini pro to flash fails",
			claimed: "gemini-2.5-pro",
			analysis: &lmfpd.Analysis{
				Decision:          "scored",
				ProbabilityStatus: "reference_calibrated",
				Prediction:        "gemini-2.5-flash",
				PredictionName:    "Gemini 2.5 Flash",
				Probability:       &pMid,
				Results: []lmfpd.AnalysisResult{
					{Model: "gemini-2.5-flash", DisplayName: "Gemini 2.5 Flash", Family: "gemini", FamilyName: "Gemini", Probability: &pMid},
				},
			},
			wantVerdict: FingerprintVerdictTierDowngrade,
			wantStatus:  model.ModelLabResultFailed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verdict, status, _ := ClassifyFingerprintVerdict(tc.claimed, tc.analysis)
			assert.Equal(t, tc.wantVerdict, verdict)
			assert.Equal(t, tc.wantStatus, status)
		})
	}

	// Tokenizer delta scoring matches o200k_base signature closest
	cands := ScoreTokenizerDeltas([]int{13, 18, 22, 17, 16, 17})
	require.NotEmpty(t, cands)
	assert.Contains(t, cands[0].Family, "o200k_base")
	assert.Equal(t, 0.0, cands[0].Distance)
}

func TestFingerprintSampleRecordsUseOneBasedIndexes(t *testing.T) {
	records := newFingerprintSampleRecords([]lmfpd.Challenge{
		{ID: "first", ExpectedCount: 300},
		{ID: "second", ExpectedCount: 320},
	})
	require.Len(t, records, 2)
	assert.Equal(t, 1, records[0].Index)
	assert.Equal(t, "first", records[0].ChallengeID)
	assert.Equal(t, "queued", records[0].State)
	assert.Equal(t, 2, records[1].Index)
}

func TestValidateBankURL_SSRFProtection(t *testing.T) {
	require.ErrorContains(t, ValidateBankURL("http://8.8.8.8/data/"), "HTTPS")
	require.Error(t, ValidateBankURL("http://127.0.0.1:8080/data/"))
	require.Error(t, ValidateBankURL("https://127.0.0.1/data/"))
	require.Error(t, ValidateBankURL("https://example.com:8443/data/"))
	require.Error(t, ValidateBankURL("https://user:password@example.com/data/"))
	require.Error(t, ValidateBankURL("http://169.254.169.254/latest/meta-data/"))
	require.Error(t, ValidateBankURL("http://10.0.0.1/data/"))
	require.Error(t, ValidateBankURL("file:///etc/passwd"))
	require.Error(t, ValidateBankURL(""))
}

func TestExtractAndSanitizeSVG_SelectsRichestValidBlock(t *testing.T) {
	raw := "Thinking:\n<svg viewBox=\"0 0 10 10\"><rect x=\"0\" y=\"0\" width=\"5\" height=\"5\"/></svg>\n\nFinal:\n```svg\n<svg viewBox=\"0 0 100 100\"><circle cx=\"50\" cy=\"50\" r=\"20\"/><path d=\"M10 10 L90 90\"/><rect x=\"0\" y=\"0\" width=\"10\" height=\"10\"/><line x1=\"0\" y1=\"10\" x2=\"10\" y2=\"0\"/></svg>\n```"
	res, err := ExtractAndSanitizeSVG(raw)
	require.NoError(t, err)
	assert.Equal(t, 4, res.PrimitiveCount)
	assert.Contains(t, res.SVG, `viewBox="0 0 100 100"`)
}

func TestSummarizeResultsWeightedAverageAndTruncateUTF8(t *testing.T) {
	s1 := 100.0
	s2 := 40.0
	summary := summarizeResults([]model.ModelLabResult{
		{ProbeKey: "heavy", Status: model.ModelLabResultPassed, Score: &s1},
		{ProbeKey: "light", Status: model.ModelLabResultFailed, Score: &s2},
	}, map[string]float64{"heavy": 2.0, "light": 1.0})
	require.NotNil(t, summary.AverageScore)
	assert.Equal(t, 80.0, *summary.AverageScore)

	// Multi-byte UTF-8 truncation never splits a rune
	raw := "你好世界abc"
	cut := truncateText(raw, 5) // "你"(3) + "好"(3) -> should keep only "你"(3)
	assert.Equal(t, "你", cut)
}

func TestTokenizerProbeAccumulatesCostAndRunsConcurrently(t *testing.T) {
	caller := &scriptedModelCaller{
		responses: []*CallResponse{
			{PromptTokens: 4, CompletionTokens: 1, QuotaUsed: 2, LatencyMs: 10},
			{PromptTokens: 17, CompletionTokens: 1, QuotaUsed: 3, LatencyMs: 15},
			{PromptTokens: 22, CompletionTokens: 1, QuotaUsed: 3, LatencyMs: 12},
			{PromptTokens: 26, CompletionTokens: 1, QuotaUsed: 3, LatencyMs: 14},
			{PromptTokens: 21, CompletionTokens: 1, QuotaUsed: 3, LatencyMs: 11},
			{PromptTokens: 20, CompletionTokens: 1, QuotaUsed: 3, LatencyMs: 13},
			{PromptTokens: 21, CompletionTokens: 1, QuotaUsed: 3, LatencyMs: 16},
		},
	}
	res := RunTokenizerProbe(context.Background(), caller, CallRequest{Model: "gpt-5"})
	assert.Equal(t, 6, res.CompletedProbes)
	assert.Equal(t, 131, res.PromptTokensUsed)
	assert.Equal(t, 7, res.OutputTokensUsed)
	assert.Equal(t, 20, res.QuotaUsed)
	assert.Equal(t, int64(16), res.LatencyMs)
	assert.NotEmpty(t, res.TopFamily)
}
