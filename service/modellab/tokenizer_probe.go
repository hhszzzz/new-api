package modellab

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
)

// TokenizerProbePrompt is a short probe string whose token count varies across major BPE/SentencePiece families.
type TokenizerProbePrompt struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

// TokenizerCandidate represents a matched tokenizer family and its relative distance.
type TokenizerCandidate struct {
	Family   string  `json:"family"`
	Distance float64 `json:"distance"`
	Score    float64 `json:"score"`
}

// TokenizerProbeResult summarizes the optional tokenizer calibration check.
type TokenizerProbeResult struct {
	Enabled          bool                 `json:"enabled"`
	CompletedProbes  int                  `json:"completed_probes"`
	TotalProbes      int                  `json:"total_probes"`
	TopFamily        string               `json:"top_family,omitempty"`
	Candidates       []TokenizerCandidate `json:"candidates,omitempty"`
	ObservedDeltas   []int                `json:"observed_deltas,omitempty"`
	PromptTokens     []int                `json:"prompt_tokens,omitempty"`
	PromptTokensUsed int                  `json:"prompt_tokens_used,omitempty"`
	OutputTokensUsed int                  `json:"completion_tokens_used,omitempty"`
	QuotaUsed        int                  `json:"quota_used,omitempty"`
	LatencyMs        int64                `json:"latency_ms,omitempty"`
	Note             string               `json:"note,omitempty"`
}

// Standard short calibration prompts. We subtract a minimal baseline prompt's token count
// so chat-template framing overhead cancels out before comparing relative token lengths.
var (
	tokenizerBaselinePrompt = "a"
	tokenizerProbePrompts   = []TokenizerProbePrompt{
		{Key: "en_words", Text: "The quick brown fox jumps over 1234567890 lazy dogs."},
		{Key: "cjk_mix", Text: "人工智能模型指纹与分词器特征测试：一二三四五六七八九十。"},
		{Key: "code_indent", Text: "func main() {\n    for i := 0; i < 10; i++ {\n        println(i)\n    }\n}"},
		{Key: "digits_run", Text: "31415926535897932384626433832795028841971693993751"},
		{Key: "emoji_unicode", Text: "🦄🚲✨🌍🚀🔥💡🎯"},
		{Key: "json_punct", Text: `{"alpha":true,"beta":[1,2,3],"gamma":"hello_world_test"}`},
	}
)

// Reference relative token-count deltas (prompt_tokens - baseline_prompt_tokens) for common tokenizer families.
// These are auxiliary indicators only and do not feed into the LMFP numeric fingerprint probability.
type tokenizerSignature struct {
	Family string
	Deltas []int
}

var tokenizerSignatures = []tokenizerSignature{
	{Family: "o200k_base (GPT-4o / GPT-5 / o-series)", Deltas: []int{13, 18, 22, 17, 16, 17}},
	{Family: "cl100k_base (GPT-4 / GPT-3.5)", Deltas: []int{14, 29, 25, 17, 22, 18}},
	{Family: "claude (Anthropic BPE)", Deltas: []int{14, 24, 24, 20, 19, 19}},
	{Family: "gemini (SentencePiece 256k)", Deltas: []int{14, 17, 25, 50, 8, 20}},
	{Family: "qwen (Qwen2.5 / Qwen3 BPE)", Deltas: []int{13, 15, 24, 50, 17, 18}},
	{Family: "deepseek (DeepSeek-V3 / R1 BPE)", Deltas: []int{13, 16, 23, 50, 19, 18}},
	{Family: "llama3 (Tiktoken 128k)", Deltas: []int{13, 27, 23, 17, 20, 18}},
}

// RunTokenizerProbe sends a small set of max_tokens=1 calls to observe prompt_tokens deltas.
func RunTokenizerProbe(ctx context.Context, caller ModelCaller, baseReq CallRequest) TokenizerProbeResult {
	res := TokenizerProbeResult{
		Enabled:     true,
		TotalProbes: len(tokenizerProbePrompts),
		Note:        "Auxiliary prompt_tokens signature only; independent of LMFP numeric fingerprint score.",
	}
	if caller == nil {
		return res
	}

	temp := 0.0
	invokeOne := func(text string) (*CallResponse, error) {
		req := CallRequest{
			Model:           baseReq.Model,
			Group:           baseReq.Group,
			ChannelID:       baseReq.ChannelID,
			ReasoningEffort: baseReq.ReasoningEffort,
			EndpointType:    baseReq.EndpointType,
			MaxTokens:       1,
			Temperature:     &temp,
			Messages:        []CallMessage{{Role: "user", Content: text}},
		}
		return caller.Invoke(ctx, req)
	}

	accumulate := func(resp *CallResponse) {
		if resp == nil {
			return
		}
		res.PromptTokensUsed += resp.PromptTokens
		res.OutputTokensUsed += resp.CompletionTokens
		res.QuotaUsed += resp.QuotaUsed
		if resp.LatencyMs > res.LatencyMs {
			res.LatencyMs = resp.LatencyMs
		}
	}

	baseResp, err := invokeOne(tokenizerBaselinePrompt)
	accumulate(baseResp)
	if err != nil || baseResp == nil || baseResp.PromptTokens <= 0 {
		res.Note = "Upstream did not report usable prompt_tokens for tokenizer probe."
		return res
	}
	baseTokens := baseResp.PromptTokens

	rawTokens := make([]int, len(tokenizerProbePrompts))
	deltas := make([]int, len(tokenizerProbePrompts))
	for i := range deltas {
		deltas[i] = -1
	}

	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, 3)
	)
	for i, probe := range tokenizerProbePrompts {
		wg.Go(func() {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			resp, callErr := invokeOne(probe.Text)
			mu.Lock()
			defer mu.Unlock()
			accumulate(resp)
			if callErr != nil || resp == nil || resp.PromptTokens <= 0 {
				return
			}
			rawTokens[i] = resp.PromptTokens
			deltas[i] = max(0, resp.PromptTokens-baseTokens)
			res.CompletedProbes++
		})
	}
	wg.Wait()

	res.PromptTokens = rawTokens
	res.ObservedDeltas = deltas
	if res.CompletedProbes < 3 {
		res.Note = "Insufficient prompt_tokens observations to estimate tokenizer family."
		return res
	}

	res.Candidates = ScoreTokenizerDeltas(deltas)
	if len(res.Candidates) > 0 {
		res.TopFamily = res.Candidates[0].Family
	}
	return res
}

// ScoreTokenizerDeltas ranks reference tokenizer signatures by normalized L1 distance to observed deltas.
func ScoreTokenizerDeltas(deltas []int) []TokenizerCandidate {
	out := make([]TokenizerCandidate, 0, len(tokenizerSignatures))
	for _, sig := range tokenizerSignatures {
		var sumDiff float64
		valid := 0
		for i := range min(len(deltas), len(sig.Deltas)) {
			if deltas[i] < 0 {
				continue
			}
			expected := float64(max(sig.Deltas[i], 1))
			sumDiff += math.Abs(float64(deltas[i])-expected) / expected
			valid++
		}
		if valid == 0 {
			continue
		}
		dist := sumDiff / float64(valid)
		score := math.Exp(-dist * 2.5)
		out = append(out, TokenizerCandidate{
			Family:   sig.Family,
			Distance: math.Round(dist*1000) / 1000,
			Score:    math.Round(score*1000) / 1000,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Distance == out[j].Distance {
			return strings.Compare(out[i].Family, out[j].Family) < 0
		}
		return out[i].Distance < out[j].Distance
	})
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}
