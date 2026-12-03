package modellab

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"

	lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	FingerprintProbeKey = "lmfp:number_distribution"

	FingerprintVerdictMatch            = "match"
	FingerprintVerdictFamilyMatch      = "family_match"
	FingerprintVerdictTierDowngrade    = "tier_downgrade"
	FingerprintVerdictMismatch         = "mismatch"
	FingerprintVerdictInconclusive     = "inconclusive"
	FingerprintVerdictInsufficientData = "insufficient_data"
)

var (
	dateSuffixRegex    = regexp.MustCompile(`-(?:20\d{6}|\d{4}|\d{2}-\d{2}|latest|preview)$`)
	nonAlnumSplitRegex = regexp.MustCompile(`[^a-z0-9]+`)
	reasoningSuffixes  = []string{
		"-thinking", "-reasoning", "-high", "-medium", "-low", "-xhigh", "-minimal", "-none",
	}
)

// FingerprintRunOptions configures a single model fingerprint probe.
type FingerprintRunOptions struct {
	Samples               int
	Strict                bool
	TokenizerProbeEnabled bool
	Detector              *lmfpd.Detector // optional override (e.g. tests)
}

// FingerprintSampleRecord records one challenge sample sent to the model.
type FingerprintSampleRecord struct {
	Index         int    `json:"index"`
	ChallengeID   string `json:"challenge_id"`
	ExpectedCount int    `json:"expected_count"`
	ParsedCount   int    `json:"parsed_count"`
	State         string `json:"state"` // queued | waiting | complete | truncated | failed | canceled
	LatencyMs     int64  `json:"latency_ms"`
	FirstByteMs   int64  `json:"first_byte_ms"`
	PromptTokens  int    `json:"prompt_tokens"`
	OutputTokens  int    `json:"completion_tokens"`
	QuotaUsed     int    `json:"quota_used"`
	UpstreamModel string `json:"upstream_model,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
	ErrorMessage  string `json:"error_message,omitempty"`
}

// FingerprintCandidateDTO is a compact view of an lmfpd candidate model.
type FingerprintCandidateDTO struct {
	Model       string   `json:"model"`
	DisplayName string   `json:"display_name"`
	Family      string   `json:"family"`
	FamilyName  string   `json:"family_name"`
	Score       float64  `json:"score"`
	Probability *float64 `json:"probability,omitempty"`
}

// FingerprintDetails is stored in ModelLabResult.DetailsJSON for fingerprint probes.
type FingerprintDetails struct {
	BankBuiltAt    string                    `json:"bank_built_at"`
	ClaimedModel   string                    `json:"claimed_model"`
	Decision       string                    `json:"decision"`
	Prediction     string                    `json:"prediction,omitempty"`
	PredictionName string                    `json:"prediction_name,omitempty"`
	Family         string                    `json:"family,omitempty"`
	FamilyName     string                    `json:"family_name,omitempty"`
	Probability    *float64                  `json:"probability,omitempty"`
	RankingScore   *float64                  `json:"ranking_score,omitempty"`
	UsedOutputs    int                       `json:"used_outputs"`
	Candidates     []FingerprintCandidateDTO `json:"candidates,omitempty"`
	Sequence       *lmfpd.Sequence           `json:"sequence,omitempty"`
	Evidence       *lmfpd.Evidence           `json:"evidence,omitempty"`
	Samples        []FingerprintSampleRecord `json:"samples"`
	TokenizerProbe *TokenizerProbeResult     `json:"tokenizer_probe,omitempty"`
	Disclaimer     string                    `json:"disclaimer"`
}

// FingerprintExecutionOutput holds both the evaluation outcome and aggregated telemetry.
type FingerprintExecutionOutput struct {
	Outcome          EvalOutcome
	BankBuiltAt      string
	LatencyMs        int64
	FirstByteMs      int64
	PromptTokens     int
	CompletionTokens int
	QuotaUsed        int
	ErrorCode        string
	ErrorMessage     string
}

// RunFingerprintProbe executes 1-3 lmfpd challenges through caller and scores them offline.
func RunFingerprintProbe(
	ctx context.Context,
	caller ModelCaller,
	baseReq CallRequest,
	opts FingerprintRunOptions,
	emit ProgressEmitter,
) (*FingerprintExecutionOutput, error) {
	if caller == nil {
		return nil, errors.New("model caller is required")
	}
	detector := opts.Detector
	if detector == nil {
		var err error
		detector, err = GetFingerprintDetector(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to load LMFP reference bank: %w", err)
		}
	}

	sampleCount := opts.Samples
	if sampleCount <= 0 {
		sampleCount = 3
	}
	if sampleCount > 3 {
		sampleCount = 3
	}
	challenges, err := lmfpd.GenerateChallenges(sampleCount)
	if err != nil {
		return nil, err
	}

	records := newFingerprintSampleRecords(challenges)
	outputs := make([]lmfpd.Output, len(challenges))
	for i := range challenges {
		emitProgress(emit, ProgressEvent{
			Type:  "sample_update",
			Suite: "fingerprint",
			Key:   FingerprintProbeKey,
			Data:  records[i],
		})
	}

	var (
		mu                sync.Mutex
		wg                sync.WaitGroup
		abortErr          error
		sampleCtx, cancel = context.WithCancel(ctx)
	)
	defer cancel()

	// Run up to 3 samples concurrently, short-circuiting on fatal quota/auth/rate errors.
	for i, ch := range challenges {
		wg.Go(func() {
			mu.Lock()
			records[i].State = "waiting"
			snapshot := records[i]
			mu.Unlock()
			emitProgress(emit, ProgressEvent{
				Type:  "sample_update",
				Suite: "fingerprint",
				Key:   FingerprintProbeKey,
				Data:  snapshot,
			})

			callReq := CallRequest{
				Model:           baseReq.Model,
				Group:           baseReq.Group,
				ChannelID:       baseReq.ChannelID,
				ReasoningEffort: baseReq.ReasoningEffort,
				EndpointType:    baseReq.EndpointType,
				MaxTokens:       2048,
				Messages: []CallMessage{
					{Role: "user", Content: ch.Prompt},
				},
			}
			resp, callErr := caller.Invoke(sampleCtx, callReq)

			mu.Lock()
			if callErr != nil {
				rec := &records[i]
				if sampleCtx.Err() != nil && ctx.Err() == nil {
					rec.State = "canceled"
				} else {
					rec.State = "failed"
				}
				if resp != nil {
					rec.ErrorCode = resp.ErrorCode
					rec.LatencyMs = resp.LatencyMs
				}
				rec.ErrorMessage = common.MaskSensitiveInfo(callErr.Error())
				if isShortCircuitError(resp, callErr) && abortErr == nil {
					abortErr = callErr
					cancel()
				}
				snapshot = *rec
				mu.Unlock()
				emitProgress(emit, ProgressEvent{
					Type:  "sample_update",
					Suite: "fingerprint",
					Key:   FingerprintProbeKey,
					Data:  snapshot,
				})
				return
			}

			nums := lmfpd.ParseNumbers(resp.Content)
			usedNums := nums
			if len(usedNums) > ch.ExpectedCount {
				usedNums = usedNums[:ch.ExpectedCount]
			}
			rec := &records[i]
			rec.ParsedCount = len(nums)
			rec.LatencyMs = resp.LatencyMs
			rec.FirstByteMs = resp.FirstByteMs
			rec.PromptTokens = resp.PromptTokens
			rec.OutputTokens = resp.CompletionTokens
			rec.QuotaUsed = resp.QuotaUsed
			rec.UpstreamModel = resp.UpstreamModel
			if len(nums) >= 80 {
				if len(nums) >= ch.ExpectedCount {
					rec.State = "complete"
				} else {
					rec.State = "truncated"
				}
			} else {
				rec.State = "truncated"
			}
			outputs[i] = lmfpd.Output{
				Text:          formatNumbersList(usedNums),
				ExpectedCount: ch.ExpectedCount,
			}
			snapshot = *rec
			mu.Unlock()

			emitProgress(emit, ProgressEvent{
				Type:  "sample_update",
				Suite: "fingerprint",
				Key:   FingerprintProbeKey,
				Data:  snapshot,
			})
		})
	}
	wg.Wait()

	var (
		totalLatency     int64
		firstByteSum     int64
		firstByteCount   int64
		totalPrompt      int
		totalCompletion  int
		totalQuota       int
		firstErrCode     string
		firstErrMessage  string
		succeededSamples int
	)
	for _, r := range records {
		if r.LatencyMs > totalLatency {
			totalLatency = r.LatencyMs
		}
		if r.FirstByteMs > 0 {
			firstByteSum += r.FirstByteMs
			firstByteCount++
		}
		totalPrompt += r.PromptTokens
		totalCompletion += r.OutputTokens
		totalQuota += r.QuotaUsed
		if r.State == "complete" || r.State == "truncated" {
			succeededSamples++
		}
		if r.ErrorMessage != "" && firstErrMessage == "" {
			firstErrCode = r.ErrorCode
			firstErrMessage = r.ErrorMessage
		}
	}
	var avgFirstByte int64
	if firstByteCount > 0 {
		avgFirstByte = firstByteSum / firstByteCount
	}

	var tokResult *TokenizerProbeResult
	if opts.TokenizerProbeEnabled && abortErr == nil && ctx.Err() == nil && succeededSamples > 0 {
		tr := RunTokenizerProbe(ctx, caller, baseReq)
		tokResult = &tr
		totalPrompt += tr.PromptTokensUsed
		totalCompletion += tr.OutputTokensUsed
		totalQuota += tr.QuotaUsed
		if tr.LatencyMs > 0 {
			totalLatency += tr.LatencyMs
		}
	}

	outcome := BuildFingerprintOutcome(detector, baseReq.Model, outputs, records, opts.Strict, tokResult)
	if succeededSamples == 0 && firstErrMessage != "" {
		outcome.Status = model.ModelLabResultError
		outcome.Verdict = FingerprintVerdictInsufficientData
		outcome.Summary = firstErrMessage
	}

	return &FingerprintExecutionOutput{
		Outcome:          outcome,
		BankBuiltAt:      detector.BuiltAt(),
		LatencyMs:        totalLatency,
		FirstByteMs:      avgFirstByte,
		PromptTokens:     totalPrompt,
		CompletionTokens: totalCompletion,
		QuotaUsed:        totalQuota,
		ErrorCode:        firstErrCode,
		ErrorMessage:     firstErrMessage,
	}, abortErr
}

func newFingerprintSampleRecords(challenges []lmfpd.Challenge) []FingerprintSampleRecord {
	records := make([]FingerprintSampleRecord, len(challenges))
	for i, challenge := range challenges {
		records[i] = FingerprintSampleRecord{
			Index:         i + 1,
			ChallengeID:   challenge.ID,
			ExpectedCount: challenge.ExpectedCount,
			State:         "queued",
		}
	}
	return records
}

// BuildFingerprintOutcome scores collected outputs using detector.Analyze and classifies the verdict.
func BuildFingerprintOutcome(
	detector *lmfpd.Detector,
	claimedModel string,
	outputs []lmfpd.Output,
	samples []FingerprintSampleRecord,
	strict bool,
	tokenizerProbe *TokenizerProbeResult,
) EvalOutcome {
	details := FingerprintDetails{
		ClaimedModel:   claimedModel,
		Samples:        samples,
		TokenizerProbe: tokenizerProbe,
		Disclaimer:     "Closed-set reference ranking via lm-detector (MIT). Models outside the reference bank are ranked against the closest known signature.",
	}
	if detector != nil {
		details.BankBuiltAt = detector.BuiltAt()
	}

	nonEmpty := make([]lmfpd.Output, 0, len(outputs))
	for _, out := range outputs {
		if strings.TrimSpace(out.Text) != "" {
			nonEmpty = append(nonEmpty, out)
		}
	}
	if detector == nil || len(nonEmpty) == 0 {
		details.Decision = "unscorable"
		return EvalOutcome{
			Status:  model.ModelLabResultInconclusive,
			Verdict: FingerprintVerdictInsufficientData,
			Summary: "Not enough valid numeric samples were collected to compute a fingerprint.",
			Details: details,
		}
	}

	analysis, err := detector.Analyze(nonEmpty, strict)
	if err != nil || analysis == nil {
		details.Decision = "unscorable"
		msg := "Fingerprint analysis could not score the returned samples."
		if err != nil {
			msg = err.Error()
		}
		return EvalOutcome{
			Status:  model.ModelLabResultInconclusive,
			Verdict: FingerprintVerdictInsufficientData,
			Summary: msg,
			Details: details,
		}
	}

	details.Decision = analysis.Decision
	details.Prediction = analysis.Prediction
	details.PredictionName = analysis.PredictionName
	details.Family = analysis.FamilyPrediction
	details.FamilyName = analysis.FamilyPredictionName
	details.Probability = analysis.Probability
	details.RankingScore = analysis.RankingScore
	details.UsedOutputs = analysis.UsedOutputs
	details.Sequence = analysis.Sequence
	ev := analysis.Evidence
	details.Evidence = &ev

	topN := min(len(analysis.Results), 5)
	candidates := make([]FingerprintCandidateDTO, 0, topN)
	for i := range topN {
		r := analysis.Results[i]
		candidates = append(candidates, FingerprintCandidateDTO{
			Model:       r.Model,
			DisplayName: r.DisplayName,
			Family:      r.Family,
			FamilyName:  r.FamilyName,
			Score:       r.Score,
			Probability: r.Probability,
		})
	}
	details.Candidates = candidates

	verdict, status, summary := ClassifyFingerprintVerdict(claimedModel, analysis)
	detected := analysis.PredictionName
	if detected == "" {
		detected = analysis.Prediction
	}
	confidence := analysis.Probability
	if verdict == FingerprintVerdictMatch {
		if matched, matchedProb, ok := matchTopCandidate(NormalizeModelIdentity(claimedModel), analysis); ok {
			if matched.DisplayName != "" {
				detected = matched.DisplayName
				details.PredictionName = matched.DisplayName
			} else if matched.Model != "" {
				detected = matched.Model
			}
			if matched.Model != "" {
				details.Prediction = matched.Model
			}
			if matchedProb != nil {
				confidence = matchedProb
				details.Probability = matchedProb
			}
		}
	}
	var score *float64
	if confidence != nil {
		pct := float64(int((*confidence)*1000+0.5)) / 10.0
		score = &pct
	}
	return EvalOutcome{
		Status:        status,
		Score:         score,
		Verdict:       verdict,
		DetectedModel: detected,
		Confidence:    confidence,
		Summary:       summary,
		ArtifactType:  "json",
		Details:       details,
	}
}

func matchesClaimedIdentity(claimedNorm string, result lmfpd.AnalysisResult) bool {
	if claimedNorm == "" {
		return false
	}
	predNorm := NormalizeModelIdentity(result.Model)
	predNameNorm := NormalizeModelIdentity(result.DisplayName)
	return claimedNorm == predNorm || claimedNorm == predNameNorm
}

// matchTopCandidate reports whether the claimed model uniquely holds or ties for the
// highest probability (or highest ranking score when probabilities are absent).
func matchTopCandidate(claimedNorm string, analysis *lmfpd.Analysis) (lmfpd.AnalysisResult, *float64, bool) {
	if claimedNorm == "" || analysis == nil || len(analysis.Results) == 0 {
		return lmfpd.AnalysisResult{}, nil, false
	}

	hasCandidateProb := false
	maxProb := -1.0
	for _, r := range analysis.Results {
		if r.Probability != nil {
			hasCandidateProb = true
			if *r.Probability > maxProb {
				maxProb = *r.Probability
			}
		}
	}
	if hasCandidateProb {
		if maxProb <= 0 {
			return lmfpd.AnalysisResult{}, nil, false
		}
		for _, r := range analysis.Results {
			if r.Probability != nil && math.Abs(*r.Probability-maxProb) <= 1e-9 && matchesClaimedIdentity(claimedNorm, r) {
				return r, r.Probability, true
			}
		}
		return lmfpd.AnalysisResult{}, nil, false
	}

	if analysis.Probability != nil {
		if *analysis.Probability <= 0 {
			return lmfpd.AnalysisResult{}, nil, false
		}
		top := analysis.Results[0]
		if matchesClaimedIdentity(claimedNorm, top) {
			return top, analysis.Probability, true
		}
		return lmfpd.AnalysisResult{}, nil, false
	}

	// No calibrated probabilities attached (e.g. partial sample count or uncalibrated bank):
	// accept the top-ranked candidate (or tied top-ranked candidates) by ranking score.
	topScore := analysis.Results[0].Score
	for _, r := range analysis.Results {
		if math.Abs(r.Score-topScore) <= 1e-9 && matchesClaimedIdentity(claimedNorm, r) {
			return r, nil, true
		}
	}
	return lmfpd.AnalysisResult{}, nil, false
}

// ClassifyFingerprintVerdict compares the claimed model name against an lmfpd Analysis.
// Whenever the claimed model holds (or ties for) the highest candidate probability / ranking,
// it passes as a match without requiring a high absolute probability threshold.
func ClassifyFingerprintVerdict(claimedModel string, analysis *lmfpd.Analysis) (verdict string, status string, summary string) {
	if analysis == nil || len(analysis.Results) == 0 || (analysis.Decision != "scored" && analysis.Decision != "partial") {
		return FingerprintVerdictInsufficientData, model.ModelLabResultInconclusive,
			fmt.Sprintf("Insufficient valid number sequences (%s)", safeDecision(analysis))
	}

	claimedNorm := NormalizeModelIdentity(claimedModel)
	if matched, matchedProb, ok := matchTopCandidate(claimedNorm, analysis); ok {
		topLabel := matched.DisplayName
		if topLabel == "" {
			topLabel = matched.Model
		}
		if matchedProb != nil {
			return FingerprintVerdictMatch, model.ModelLabResultPassed,
				fmt.Sprintf("Consistent with %s (%.1f%%)", topLabel, (*matchedProb)*100)
		}
		return FingerprintVerdictMatch, model.ModelLabResultPassed,
			fmt.Sprintf("Top-ranked fingerprint match: %s", topLabel)
	}

	if analysis.Decision != "scored" {
		return FingerprintVerdictInsufficientData, model.ModelLabResultInconclusive,
			fmt.Sprintf("Insufficient valid number sequences (%s)", safeDecision(analysis))
	}
	if analysis.Probability == nil || analysis.ProbabilityStatus != "reference_calibrated" {
		return FingerprintVerdictInconclusive, model.ModelLabResultInconclusive,
			"Fingerprint confidence is unavailable for this reference ranking."
	}

	prob := *analysis.Probability
	top := analysis.Results[0]
	topLabel := top.DisplayName
	if topLabel == "" {
		topLabel = top.Model
	}

	if prob < 0.40 {
		return FingerprintVerdictInconclusive, model.ModelLabResultInconclusive,
			fmt.Sprintf("Low-confidence fingerprint match: %s (%.1f%%)", topLabel, prob*100)
	}

	claimedFamily := InferModelFamily(claimedModel)
	predFamily := InferModelFamily(top.Family)
	if predFamily == "" {
		predFamily = InferModelFamily(top.Model)
	}
	if claimedFamily != "" && predFamily != "" && claimedFamily == predFamily {
		claimedTier := InferModelTierRank(claimedFamily, claimedModel)
		predTier := InferModelTierRank(predFamily, top.Model)
		if predTier == 0 && top.DisplayName != "" {
			predTier = InferModelTierRank(predFamily, top.DisplayName)
		}
		if claimedTier > 0 && predTier > 0 && predTier < claimedTier {
			if prob < 0.55 {
				return FingerprintVerdictInconclusive, model.ModelLabResultInconclusive,
					fmt.Sprintf("Uncertain lower-tier signature within %s: %s (%.1f%%)", top.FamilyName, topLabel, prob*100)
			}
			return FingerprintVerdictTierDowngrade, model.ModelLabResultFailed,
				fmt.Sprintf("Claimed %s, but signature matches lower-tier %s (%.1f%%)", claimedModel, topLabel, prob*100)
		}
		return FingerprintVerdictFamilyMatch, model.ModelLabResultPassed,
			fmt.Sprintf("Same model family (%s); closest signature is %s (%.1f%%)", top.FamilyName, topLabel, prob*100)
	}

	if prob < 0.55 {
		return FingerprintVerdictInconclusive, model.ModelLabResultInconclusive,
			fmt.Sprintf("Uncertain signature: closest match %s (%.1f%%)", topLabel, prob*100)
	}
	return FingerprintVerdictMismatch, model.ModelLabResultFailed,
		fmt.Sprintf("Claimed %s, but signature matches %s (%.1f%%)", claimedModel, topLabel, prob*100)
}

// NormalizeModelIdentity strips provider prefixes, date tags, and reasoning effort suffixes.
func NormalizeModelIdentity(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		s = s[idx+1:]
	}
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		s = s[idx+1:]
	}
	for _, suffix := range reasoningSuffixes {
		s = strings.TrimSuffix(s, suffix)
	}
	s = dateSuffixRegex.ReplaceAllString(s, "")
	tokens := nonAlnumSplitRegex.Split(s, -1)
	cleaned := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if tok != "" {
			cleaned = append(cleaned, tok)
		}
	}
	return strings.Join(cleaned, "-")
}

// InferModelFamily maps model names/ids to broad canonical family identifiers.
func InferModelFamily(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(s, "claude") || strings.Contains(s, "anthropic"):
		return "claude"
	case strings.Contains(s, "gpt") || strings.Contains(s, "openai") || strings.HasPrefix(s, "o1") || strings.HasPrefix(s, "o3") || strings.HasPrefix(s, "o4") || strings.Contains(s, "codex"):
		return "openai"
	case strings.Contains(s, "gemini") || strings.Contains(s, "google"):
		return "gemini"
	case strings.Contains(s, "deepseek"):
		return "deepseek"
	case strings.Contains(s, "qwen"):
		return "qwen"
	case strings.Contains(s, "grok") || strings.Contains(s, "xai"):
		return "grok"
	case strings.Contains(s, "llama") || strings.Contains(s, "meta"):
		return "llama"
	case strings.Contains(s, "mistral") || strings.Contains(s, "mixtral"):
		return "mistral"
	case strings.Contains(s, "glm") || strings.Contains(s, "zhipu"):
		return "glm"
	case strings.Contains(s, "kimi") || strings.Contains(s, "moonshot"):
		return "kimi"
	case strings.Contains(s, "minimax"):
		return "minimax"
	case strings.Contains(s, "doubao") || strings.Contains(s, "seed"):
		return "doubao"
	default:
		return ""
	}
}

// InferModelTierRank maps intra-family model capability tiers to an ordered rank
// (higher = stronger flagship tier, 0 = unknown/unspecified tier) so obvious
// intra-family substitutions (e.g. Opus -> Haiku, Pro -> Flash, GPT-5 -> Nano)
// are flagged as tier downgrades rather than passed as family matches.
func InferModelTierRank(family string, raw string) int {
	norm := "-" + NormalizeModelIdentity(raw) + "-"
	switch family {
	case "claude":
		switch {
		case strings.Contains(norm, "-opus-"):
			return 3
		case strings.Contains(norm, "-sonnet-"):
			return 2
		case strings.Contains(norm, "-haiku-"):
			return 1
		}
	case "gemini":
		switch {
		case strings.Contains(norm, "-ultra-"):
			return 4
		case strings.Contains(norm, "-pro-"):
			return 3
		case strings.Contains(norm, "-flash-lite-") || strings.Contains(norm, "-lite-"):
			return 1
		case strings.Contains(norm, "-flash-"):
			return 2
		}
	case "openai":
		switch {
		case strings.Contains(norm, "-nano-"):
			return 1
		case strings.Contains(norm, "-mini-") || strings.Contains(norm, "-gpt-3-5-"):
			return 2
		case strings.Contains(norm, "-pro-"):
			return 4
		case strings.Contains(norm, "-gpt-5-") || strings.Contains(norm, "-gpt-4-1-") || strings.Contains(norm, "-gpt-4o-") || strings.Contains(norm, "-o3-") || strings.Contains(norm, "-o1-"):
			return 3
		}
	case "qwen":
		switch {
		case strings.Contains(norm, "-max-"):
			return 3
		case strings.Contains(norm, "-plus-"):
			return 2
		case strings.Contains(norm, "-turbo-") || strings.Contains(norm, "-flash-"):
			return 1
		}
	case "grok":
		if strings.Contains(norm, "-mini-") {
			return 1
		}
		if strings.Contains(norm, "-grok-3-") || strings.Contains(norm, "-grok-4-") {
			return 3
		}
	case "glm":
		switch {
		case strings.Contains(norm, "-plus-"):
			return 3
		case strings.Contains(norm, "-air-"):
			return 2
		case strings.Contains(norm, "-flash-"):
			return 1
		}
	case "mistral":
		switch {
		case strings.Contains(norm, "-large-"):
			return 3
		case strings.Contains(norm, "-medium-"):
			return 2
		case strings.Contains(norm, "-small-") || strings.Contains(norm, "-ministral-"):
			return 1
		}
	}
	return 0
}

func formatNumbersList(nums []int) string {
	if len(nums) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, n := range nums {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(strconv.Itoa(n))
	}
	return sb.String()
}

func safeDecision(a *lmfpd.Analysis) string {
	if a == nil || a.Decision == "" {
		return "unscorable"
	}
	return a.Decision
}

func isShortCircuitError(resp *CallResponse, err error) bool {
	if resp != nil {
		switch resp.ErrorCode {
		case "insufficient_user_quota", "rate_limit_exceeded", "access_denied", "forbidden", "token_quota_exhausted":
			return true
		}
	}
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "quota") ||
		strings.Contains(msg, "rate limit") ||
		strings.Contains(msg, "429") ||
		strings.Contains(msg, "403") ||
		strings.Contains(msg, "insufficient")
}

func emitProgress(emit ProgressEmitter, ev ProgressEvent) {
	if emit != nil {
		emit(ev)
	}
}
