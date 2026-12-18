package modellab

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// RuleMatchConfig defines deterministic grading rules stored in ModelLabCase.EvaluatorConfig.
type RuleMatchConfig struct {
	Mode              string   `json:"mode"` // numeric | exact | regex | contains_all
	Expected          string   `json:"expected,omitempty"`
	Tolerance         float64  `json:"tolerance,omitempty"`
	Patterns          []string `json:"patterns,omitempty"`
	ForbiddenPatterns []string `json:"forbidden_patterns,omitempty"`
	CaseSensitive     bool     `json:"case_sensitive,omitempty"`
}

// SVGStructureConfig defines optional thresholds for svg_structure grading.
type SVGStructureConfig struct {
	MinPrimitives int     `json:"min_primitives,omitempty"`
	MinScore      float64 `json:"min_score,omitempty"`
}

// LLMJudgeConfig defines an optional rubric for llm_judge grading.
type LLMJudgeConfig struct {
	Rubric    string  `json:"rubric"`
	PassScore float64 `json:"pass_score,omitempty"`
}

var (
	boxedAnswerRegex = regexp.MustCompile(`\\boxed\{([^{}]+)\}`)
	finalAnswerRegex = regexp.MustCompile(`(?im)(?:final\s*answer|answer|答案|结论)\s*[:：=]\s*\*{0,2}([^\n*]+)`)
	numberTokenRegex = regexp.MustCompile(`-?\d+(?:\.\d+)?`)

	seedBuiltinsOnce sync.Once
)

// BuiltinCases returns the default degradation benchmark suite.
func BuiltinCases() []model.ModelLabCase {
	pelicanCfg, _ := common.Marshal(SVGStructureConfig{MinPrimitives: 8, MinScore: 60})
	candyCfg, _ := common.Marshal(RuleMatchConfig{
		Mode:      "numeric",
		Expected:  "11",
		Tolerance: 0.0001,
	})
	letterCfg, _ := common.Marshal(RuleMatchConfig{
		Mode:      "numeric",
		Expected:  "9",
		Tolerance: 0.0001,
	})
	logicCfg, _ := common.Marshal(RuleMatchConfig{
		Mode:      "numeric",
		Expected:  "3",
		Tolerance: 0.0001,
	})

	return []model.ModelLabCase{
		{
			CaseKey:         "builtin:pelican_svg",
			Source:          model.ModelLabCaseSourceBuiltin,
			Category:        "svg",
			Title:           "Pelican Riding a Bicycle (SVG)",
			Description:     "Classic spatial-reasoning and visual-composition test: draw a recognizable pelican riding a bicycle using standalone SVG.",
			SystemPrompt:    "You are an expert vector illustrator. Output clean, self-contained SVG markup.",
			Prompt:          "Generate a single standalone SVG (`viewBox=\"0 0 800 500\"`) of a pelican riding a bicycle. Include clear recognizable anatomy (pelican beak pouch, wings, body, legs on pedals) and bicycle parts (two spoked wheels, frame, handlebars, seat, chain). Return the complete `<svg>...</svg>` inside a single ```svg code block.",
			Renderer:        model.ModelLabRendererSVGSandbox,
			EvaluatorType:   model.ModelLabEvalSVGStructure,
			EvaluatorConfig: model.ModelLabLongText(pelicanCfg),
			MaxTokens:       4096,
			Weight:          1.5,
			Enabled:         true,
			IncludeInBoard:  true,
			AllowSelfTest:   true,
			SortOrder:       10,
		},
		{
			CaseKey:         "builtin:candy_reasoning",
			Source:          model.ModelLabCaseSourceBuiltin,
			Category:        "math",
			Title:           "Candy Distribution Trap",
			Description:     "Multi-step state-tracking candy word problem that quickly exposes shallow reasoning or silent quantization.",
			SystemPrompt:    "Solve step by step carefully, then state the final integer clearly on the last line as `Final Answer: <number>`.",
			Prompt:          "Alice, Bob, and Carol share a bag of candies. Initially Alice has twice as many candies as Bob, and Carol has 4 fewer candies than Alice. First, Alice gives 5 candies to Bob. Next, Bob gives half of his current candies to Carol. After that, Carol has 26 candies. How many candies did Bob have at the very beginning? Put your final integer on the last line as `Final Answer: <number>`.",
			Renderer:        model.ModelLabRendererMarkdown,
			EvaluatorType:   model.ModelLabEvalRuleMatch,
			EvaluatorConfig: model.ModelLabLongText(candyCfg),
			MaxTokens:       2048,
			Weight:          1.0,
			Enabled:         true,
			IncludeInBoard:  true,
			AllowSelfTest:   true,
			SortOrder:       20,
		},
		{
			CaseKey:         "builtin:logic_letter_count",
			Source:          model.ModelLabCaseSourceBuiltin,
			Category:        "logic",
			Title:           "Letter Counting Precision",
			Description:     "Subword-tokenization trap checking character-level attention across multiple berry words.",
			SystemPrompt:    "Count carefully character by character, then end with `Final Answer: <number>`.",
			Prompt:          "Count the exact total number of lowercase letter 'r' characters in the phrase: \"strawberry raspberry cranberry\". Verify each word separately, sum them up, and end with `Final Answer: <number>`.",
			Renderer:        model.ModelLabRendererMarkdown,
			EvaluatorType:   model.ModelLabEvalRuleMatch,
			EvaluatorConfig: model.ModelLabLongText(letterCfg),
			MaxTokens:       1024,
			Weight:          1.0,
			Enabled:         true,
			IncludeInBoard:  false,
			AllowSelfTest:   true,
			SortOrder:       30,
		},
		{
			CaseKey:         "builtin:logic_constraint",
			Source:          model.ModelLabCaseSourceBuiltin,
			Category:        "logic",
			Title:           "Constraint Deduction Twist",
			Description:     "Counter-intuitive twist on a classic puzzle that catches memorization shortcuts.",
			SystemPrompt:    "Read every word literally without relying on memorized templates. End with `Final Answer: <number>`.",
			Prompt:          "A farmer needs to cross a river with a goat, a wolf, and a cabbage (all safely sealed in separate crates so none can ever harm another), using a boat that can hold the farmer plus up to TWO crates at the same time. What is the minimum total number of one-way river crossings needed to get the farmer and all three crates from the left bank to the right bank? End with `Final Answer: <number>`.",
			Renderer:        model.ModelLabRendererMarkdown,
			EvaluatorType:   model.ModelLabEvalRuleMatch,
			EvaluatorConfig: model.ModelLabLongText(logicCfg),
			MaxTokens:       1024,
			Weight:          1.0,
			Enabled:         true,
			IncludeInBoard:  false,
			AllowSelfTest:   true,
			SortOrder:       40,
		},
	}
}

// ExtractCaseExpectedAnswer returns the deterministic expected answer string for
// rule_match cases when configured, or an empty string otherwise.
func ExtractCaseExpectedAnswer(item model.ModelLabCase) string {
	if item.EvaluatorType != model.ModelLabEvalRuleMatch || strings.TrimSpace(string(item.EvaluatorConfig)) == "" {
		return ""
	}
	var cfg RuleMatchConfig
	if err := common.Unmarshal([]byte(item.EvaluatorConfig), &cfg); err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.Expected)
}

// EnsureBuiltinCases idempotently seeds default degradation cases into the database.
func EnsureBuiltinCases(ctx context.Context) error {
	var seedErr error
	seedBuiltinsOnce.Do(func() {
		seedErr = model.UpsertBuiltinModelLabCases(ctx, BuiltinCases())
	})
	if seedErr != nil {
		// Allow retry on transient DB error.
		seedBuiltinsOnce = sync.Once{}
		return seedErr
	}
	return nil
}

// EvaluateDegradationCase grades a model reply according to the case's evaluator config.
func EvaluateDegradationCase(
	ctx context.Context,
	caseDef model.ModelLabCase,
	rawText string,
	judgeCaller ModelCaller,
	judgeModel string,
	judgeGroup string,
) EvalOutcome {
	switch caseDef.EvaluatorType {
	case model.ModelLabEvalSVGStructure:
		return evaluateSVGStructure(caseDef, rawText)
	case model.ModelLabEvalRuleMatch:
		return evaluateRuleMatch(caseDef, rawText)
	case model.ModelLabEvalLLMJudge:
		return evaluateLLMJudge(ctx, caseDef, rawText, judgeCaller, judgeModel, judgeGroup)
	default:
		return EvalOutcome{
			Status:          model.ModelLabResultUnscored,
			Summary:         "Output captured for manual inspection",
			ArtifactType:    artifactTypeForRenderer(caseDef.Renderer),
			ArtifactContent: truncateText(rawText, model.ModelLabMaxArtifactBytes),
		}
	}
}

func evaluateSVGStructure(caseDef model.ModelLabCase, rawText string) EvalOutcome {
	cfg := SVGStructureConfig{MinPrimitives: 6, MinScore: 55}
	if caseDef.EvaluatorConfig != "" {
		_ = common.Unmarshal([]byte(caseDef.EvaluatorConfig), &cfg)
	}
	if cfg.MinScore <= 0 {
		cfg.MinScore = 55
	}
	sanitized, err := ExtractAndSanitizeSVG(rawText)
	if err != nil {
		zero := 0.0
		return EvalOutcome{
			Status:          model.ModelLabResultFailed,
			Score:           &zero,
			Verdict:         "invalid_svg",
			Summary:         err.Error(),
			ArtifactType:    "text",
			ArtifactContent: truncateText(rawText, 16*1024),
			Details: map[string]any{
				"error": err.Error(),
			},
		}
	}
	score := sanitized.StructuralScore
	passed := sanitized.PrimitiveCount >= cfg.MinPrimitives && score >= cfg.MinScore
	status := model.ModelLabResultPassed
	verdict := "valid_svg"
	if !passed {
		status = model.ModelLabResultFailed
		verdict = "sparse_svg"
	}
	return EvalOutcome{
		Status:          status,
		Score:           &score,
		Verdict:         verdict,
		Summary:         fmt.Sprintf("Valid SVG (%d elements, %d primitives, %d distinct tags)", sanitized.ElementCount, sanitized.PrimitiveCount, sanitized.DistinctTags),
		ArtifactType:    "svg",
		ArtifactContent: sanitized.SVG,
		Details: map[string]any{
			"has_view_box":     sanitized.HasViewBox,
			"element_count":    sanitized.ElementCount,
			"primitive_count":  sanitized.PrimitiveCount,
			"distinct_tags":    sanitized.DistinctTags,
			"stripped_items":   sanitized.StrippedItems,
			"structural_score": sanitized.StructuralScore,
		},
	}
}

func evaluateRuleMatch(caseDef model.ModelLabCase, rawText string) EvalOutcome {
	var cfg RuleMatchConfig
	if caseDef.EvaluatorConfig != "" {
		_ = common.Unmarshal([]byte(caseDef.EvaluatorConfig), &cfg)
	}
	if cfg.Mode == "" {
		cfg.Mode = "exact"
	}

	// Reject if any forbidden pattern matches.
	for _, pat := range cfg.ForbiddenPatterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		re, err := compileRuleRegex(pat, cfg.CaseSensitive)
		if err == nil && re.MatchString(rawText) {
			zero := 0.0
			return EvalOutcome{
				Status:          model.ModelLabResultFailed,
				Score:           &zero,
				Verdict:         "forbidden_match",
				Summary:         fmt.Sprintf("Matched forbidden pattern %q", pat),
				ArtifactType:    artifactTypeForRenderer(caseDef.Renderer),
				ArtifactContent: truncateText(rawText, 32*1024),
				Details:         map[string]any{"mode": cfg.Mode, "forbidden_hit": pat},
			}
		}
	}

	extracted := extractCandidateAnswer(rawText)
	passed := false
	reason := ""

	switch cfg.Mode {
	case "numeric":
		expVal, expErr := strconv.ParseFloat(strings.TrimSpace(cfg.Expected), 64)
		gotVal, gotStr, gotErr := extractNumericValue(extracted, rawText)
		if expErr != nil {
			reason = "invalid expected numeric value in case config"
		} else if gotErr != nil {
			reason = "no numeric answer extracted"
		} else {
			tol := cfg.Tolerance
			if tol < 0 {
				tol = 0
			}
			passed = math.Abs(gotVal-expVal) <= tol
			reason = fmt.Sprintf("Extracted %s (expected %s)", gotStr, strings.TrimSpace(cfg.Expected))
		}
	case "exact":
		got := strings.TrimSpace(extracted)
		exp := strings.TrimSpace(cfg.Expected)
		if cfg.CaseSensitive {
			passed = got == exp
		} else {
			passed = strings.EqualFold(got, exp)
		}
		reason = fmt.Sprintf("Extracted %q (expected %q)", got, exp)
	case "regex":
		patterns := cfg.Patterns
		if len(patterns) == 0 && strings.TrimSpace(cfg.Expected) != "" {
			patterns = []string{cfg.Expected}
		}
		allMatched := len(patterns) > 0
		for _, pat := range patterns {
			re, err := compileRuleRegex(pat, cfg.CaseSensitive)
			if err != nil {
				allMatched = false
				reason = fmt.Sprintf("invalid regex %q: %v", pat, err)
				break
			}
			if !re.MatchString(rawText) {
				allMatched = false
				reason = fmt.Sprintf("pattern %q did not match", pat)
				break
			}
		}
		passed = allMatched
		if passed {
			reason = fmt.Sprintf("Matched %d regex rule(s)", len(patterns))
		}
	case "contains_all":
		haystack := rawText
		if !cfg.CaseSensitive {
			haystack = strings.ToLower(rawText)
		}
		matched := 0
		for _, needle := range cfg.Patterns {
			n := strings.TrimSpace(needle)
			if n == "" {
				continue
			}
			check := n
			if !cfg.CaseSensitive {
				check = strings.ToLower(n)
			}
			if strings.Contains(haystack, check) {
				matched++
			}
		}
		total := len(cfg.Patterns)
		passed = total > 0 && matched == total
		reason = fmt.Sprintf("Matched %d/%d required tokens", matched, total)
	default:
		reason = fmt.Sprintf("unknown rule mode %q", cfg.Mode)
	}

	score := 0.0
	status := model.ModelLabResultFailed
	verdict := "mismatch"
	if passed {
		score = 100.0
		status = model.ModelLabResultPassed
		verdict = "correct"
	}
	return EvalOutcome{
		Status:          status,
		Score:           &score,
		Verdict:         verdict,
		Summary:         reason,
		ArtifactType:    artifactTypeForRenderer(caseDef.Renderer),
		ArtifactContent: truncateText(rawText, 32*1024),
		Details: map[string]any{
			"mode":      cfg.Mode,
			"expected":  cfg.Expected,
			"extracted": extracted,
		},
	}
}

func evaluateLLMJudge(
	ctx context.Context,
	caseDef model.ModelLabCase,
	rawText string,
	judgeCaller ModelCaller,
	judgeModel string,
	judgeGroup string,
) EvalOutcome {
	artifactType := artifactTypeForRenderer(caseDef.Renderer)
	artifact := truncateText(rawText, 32*1024)
	if caseDef.Renderer == model.ModelLabRendererSVGSandbox {
		if sanitized, err := ExtractAndSanitizeSVG(rawText); err == nil {
			artifactType = "svg"
			artifact = sanitized.SVG
		}
	}
	if judgeCaller == nil || strings.TrimSpace(judgeModel) == "" {
		return EvalOutcome{
			Status:          model.ModelLabResultUnscored,
			Verdict:         "judge_unconfigured",
			Summary:         "LLM judge model is not configured; captured raw output",
			ArtifactType:    artifactType,
			ArtifactContent: artifact,
		}
	}

	var cfg LLMJudgeConfig
	if caseDef.EvaluatorConfig != "" {
		_ = common.Unmarshal([]byte(caseDef.EvaluatorConfig), &cfg)
	}
	if cfg.PassScore <= 0 {
		cfg.PassScore = 70
	}
	temp := 0.0
	resp, err := judgeCaller.Invoke(ctx, CallRequest{
		Model:       judgeModel,
		Group:       judgeGroup,
		MaxTokens:   512,
		Temperature: &temp,
		Messages: []CallMessage{
			{
				Role:    "system",
				Content: `You are a strict benchmark grader. Return ONLY valid JSON: {"score": <0-100>, "passed": <true|false>, "reason": "<brief 1-sentence justification>"}.`,
			},
			{
				Role: "user",
				Content: fmt.Sprintf("Task Prompt:\n%s\n\nGrading Rubric:\n%s\n\nCandidate Output:\n%s",
					string(caseDef.Prompt), cfg.Rubric, truncateText(rawText, 12*1024)),
			},
		},
	})
	if err != nil {
		return EvalOutcome{
			Status:          model.ModelLabResultUnscored,
			Verdict:         "judge_error",
			Summary:         "Judge invocation failed",
			ArtifactType:    artifactType,
			ArtifactContent: artifact,
		}
	}
	var verdict struct {
		Score  float64 `json:"score"`
		Passed bool    `json:"passed"`
		Reason string  `json:"reason"`
	}
	trimmed := extractJSONObject(resp.Content)
	if err := common.Unmarshal([]byte(trimmed), &verdict); err != nil {
		return EvalOutcome{
			Status:          model.ModelLabResultUnscored,
			Verdict:         "judge_parse_error",
			Summary:         "Could not parse judge JSON verdict",
			ArtifactType:    artifactType,
			ArtifactContent: artifact,
		}
	}
	score := max(0.0, min(100.0, verdict.Score))
	status := model.ModelLabResultFailed
	if verdict.Passed && score >= cfg.PassScore {
		status = model.ModelLabResultPassed
	}
	return EvalOutcome{
		Status:          status,
		Score:           &score,
		Verdict:         status,
		Summary:         strings.TrimSpace(verdict.Reason),
		ArtifactType:    artifactType,
		ArtifactContent: artifact,
		Details: map[string]any{
			"judge_model": judgeModel,
			"judge_score": score,
			"reason":      verdict.Reason,
		},
	}
}

func compileRuleRegex(pattern string, caseSensitive bool) (*regexp.Regexp, error) {
	if !caseSensitive && !strings.HasPrefix(pattern, "(?i)") {
		pattern = "(?i)" + pattern
	}
	return regexp.Compile(pattern)
}

func extractCandidateAnswer(raw string) string {
	if matches := boxedAnswerRegex.FindAllStringSubmatch(raw, -1); len(matches) > 0 {
		return strings.TrimSpace(matches[len(matches)-1][1])
	}
	if matches := finalAnswerRegex.FindAllStringSubmatch(raw, -1); len(matches) > 0 {
		return strings.TrimSpace(strings.Trim(matches[len(matches)-1][1], " .`*\"'"))
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			return line
		}
	}
	return ""
}

func extractNumericValue(extracted string, full string) (float64, string, error) {
	for _, candidate := range []string{extracted, full} {
		tokens := numberTokenRegex.FindAllString(candidate, -1)
		if len(tokens) > 0 {
			last := tokens[len(tokens)-1]
			v, err := strconv.ParseFloat(last, 64)
			if err == nil {
				return v, last, nil
			}
		}
	}
	return 0, "", fmt.Errorf("no number found")
}

func extractJSONObject(raw string) string {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start >= 0 && end > start {
		return raw[start : end+1]
	}
	return strings.TrimSpace(raw)
}

func artifactTypeForRenderer(renderer string) string {
	switch renderer {
	case model.ModelLabRendererSVGSandbox:
		return "svg"
	case model.ModelLabRendererCode:
		return "code"
	default:
		return "markdown"
	}
}

func truncateText(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
