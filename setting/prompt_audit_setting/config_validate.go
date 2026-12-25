package prompt_audit_setting

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

func (setting *PromptAuditSetting) ValidateConfig() error {
	if setting == nil {
		return fmt.Errorf("prompt audit setting is required")
	}
	if strings.TrimSpace(setting.Mode) == "" {
		setting.Mode = ModeOff
	}
	if strings.TrimSpace(setting.OutputMode) == "" {
		setting.OutputMode = ModeOff
	}
	if strings.TrimSpace(setting.ResumeMode) == "" {
		setting.ResumeMode = setting.Mode
	}
	if strings.TrimSpace(setting.ResumeOutputMode) == "" {
		setting.ResumeOutputMode = setting.OutputMode
	}
	if setting.OutputMaxBytes == 0 {
		setting.OutputMaxBytes = DefaultOutputMaxBytes
	}
	if setting.OutputMemoryBytes == 0 {
		setting.OutputMemoryBytes = DefaultOutputMemoryBytes
	}
	if setting.ControversialBlocks == nil {
		setting.ControversialBlocks = []string{"jailbreak", "pii", "suicide_and_self_harm"}
	}
	if setting.ProbePhrases == nil {
		setting.ProbePhrases = defaultProbePhrases()
	}
	if err := validateScopePolicies(setting.ScopePolicies); err != nil {
		return err
	}
	if len(setting.ProbePhrases) > 256 {
		return fmt.Errorf("probe phrases must not exceed 256 entries")
	}
	for _, phrase := range setting.ProbePhrases {
		if strings.TrimSpace(phrase) == "" || utf8.RuneCountInString(phrase) > 128 {
			return fmt.Errorf("probe phrases must contain between 1 and 128 characters")
		}
	}
	mode := strings.ToLower(strings.TrimSpace(setting.Mode))
	outputMode := strings.ToLower(strings.TrimSpace(setting.OutputMode))
	resumeMode := strings.ToLower(strings.TrimSpace(setting.ResumeMode))
	resumeOutputMode := strings.ToLower(strings.TrimSpace(setting.ResumeOutputMode))
	for label, value := range map[string]string{
		"input":         mode,
		"output":        outputMode,
		"resume input":  resumeMode,
		"resume output": resumeOutputMode,
	} {
		if value != ModeOff && value != ModeAsyncAudit && value != ModeBlocking {
			return fmt.Errorf("prompt audit %s mode must be %q, %q, or %q", label, ModeOff, ModeAsyncAudit, ModeBlocking)
		}
	}
	setting.ResumeMode = resumeMode
	setting.ResumeOutputMode = resumeOutputMode
	if action := normalizedWordlistAction(setting.ManualWordlistAction); action != WordlistActionBlock && action != WordlistActionReview {
		return fmt.Errorf("manual wordlist action must be %q or %q", WordlistActionBlock, WordlistActionReview)
	}
	if setting.TotalTimeoutMS < 100 || setting.TotalTimeoutMS > 120000 {
		return fmt.Errorf("prompt audit total timeout must be between 100 and 120000 milliseconds")
	}
	if setting.ChunkOverlap < 0 || setting.ChunkOverlap > 512 {
		return fmt.Errorf("prompt audit chunk overlap must be between 0 and 512 characters")
	}
	if setting.CacheTTLSeconds < 0 || setting.CacheTTLSeconds > 86400 {
		return fmt.Errorf("prompt audit cache TTL must be between 0 and 86400 seconds")
	}
	if setting.WorkerCount < 1 || setting.WorkerCount > 64 {
		return fmt.Errorf("prompt audit worker count must be between 1 and 64")
	}
	if setting.MaxAttempts < 1 || setting.MaxAttempts > MaxAttemptsLimit {
		return fmt.Errorf("prompt audit max attempts must be between 1 and %d", MaxAttemptsLimit)
	}
	if setting.RetentionDays < 0 || setting.RetentionDays > 3650 {
		return fmt.Errorf("prompt audit retention days must be between 0 and 3650")
	}
	if setting.SharedContentEnabled {
		if setting.RetentionDays < 1 || setting.RetentionDays > 7 {
			return fmt.Errorf("shared prompt audit retention days must be between 1 and 7")
		}
		value := 0
		setting.FullPromptMaxRunes = &value
	}
	if setting.GlobalConcurrency < 1 || setting.GlobalConcurrency > 1024 {
		return fmt.Errorf("prompt audit global concurrency must be between 1 and 1024")
	}
	if setting.EndpointConcurrency < 1 || setting.EndpointConcurrency > 256 {
		return fmt.Errorf("prompt audit endpoint concurrency must be between 1 and 256")
	}
	if setting.ChunkConcurrency < 1 || setting.ChunkConcurrency > 16 {
		return fmt.Errorf("prompt audit chunk concurrency must be between 1 and 16")
	}
	// ChunkConcurrency above EndpointConcurrency is accepted on purpose: the
	// clamp in promptAuditBatchSize reduces the batch to the smaller budget, so
	// the configuration still works. Rejecting it instead would block every
	// settings save after an operator lowers endpoint concurrency, which is a
	// far worse failure than a batch that runs smaller than requested.
	if setting.OutputMaxBytes < 1024 || setting.OutputMaxBytes > 64*1024*1024 {
		return fmt.Errorf("prompt audit output limit must be between 1024 and 67108864 bytes")
	}
	if setting.OutputMemoryBytes < 1024 || setting.OutputMemoryBytes > setting.OutputMaxBytes {
		return fmt.Errorf("prompt audit output memory limit must be between 1024 and output_max_bytes")
	}
	// 0 is a valid choice and means the whole request is kept, so it is accepted
	// on its own. Values between 1 and the floor are rejected because a limit
	// that short drops nearly all of the text and is almost always a typo.
	if limit := setting.FullPromptRetentionLimit(); limit < 0 || limit > MaxFullPromptMaxRunes {
		return fmt.Errorf("prompt audit full prompt retention limit must be 0 or between %d and %d characters", MinFullPromptMaxRunes, MaxFullPromptMaxRunes)
	} else if limit != 0 && limit < MinFullPromptMaxRunes {
		return fmt.Errorf("prompt audit full prompt retention limit must be 0 or at least %d characters", MinFullPromptMaxRunes)
	}
	if utf8.RuneCountInString(setting.ReviewPrompt) > 20000 {
		return fmt.Errorf("prompt audit review prompt must not exceed 20000 characters")
	}
	// 0 means "not configured", so a setting persisted before this field existed
	// keeps the default instead of failing every save. Anything else out of range
	// is a real value the operator typed and is refused.
	if setting.ProbeSemanticThreshold == 0 {
		setting.ProbeSemanticThreshold = DefaultProbeSemanticThreshold
	}
	if setting.ProbeSemanticThreshold < 0 || setting.ProbeSemanticThreshold > 1 {
		return fmt.Errorf("prompt audit semantic probe threshold must be greater than 0 and at most 1")
	}

	seenCategories := make(map[string]struct{}, len(setting.EnabledCategories))
	for _, category := range setting.EnabledCategories {
		category = strings.ToLower(strings.TrimSpace(category))
		if _, ok := categorySet[category]; !ok {
			return fmt.Errorf("unknown prompt audit category %q", category)
		}
		if _, duplicate := seenCategories[category]; duplicate {
			return fmt.Errorf("duplicate prompt audit category %q", category)
		}
		seenCategories[category] = struct{}{}
	}
	seenControversial := make(map[string]struct{}, len(setting.ControversialBlocks))
	for _, category := range setting.ControversialBlocks {
		category = strings.ToLower(strings.TrimSpace(category))
		if _, ok := categorySet[category]; !ok {
			return fmt.Errorf("unknown controversial block category %q", category)
		}
		if _, duplicate := seenControversial[category]; duplicate {
			return fmt.Errorf("duplicate controversial block category %q", category)
		}
		seenControversial[category] = struct{}{}
	}

	seenGroups := make(map[string]struct{}, len(setting.Groups))
	for _, group := range setting.Groups {
		group = strings.TrimSpace(group)
		if group == "" {
			return fmt.Errorf("prompt audit group names must not be empty")
		}
		if _, duplicate := seenGroups[group]; duplicate {
			return fmt.Errorf("duplicate prompt audit group %q", group)
		}
		seenGroups[group] = struct{}{}
	}
	if !setting.AllGroups && len(setting.Groups) == 0 && mode != ModeOff {
		return fmt.Errorf("prompt audit requires at least one group when all_groups is false")
	}

	seenIDs := make(map[string]struct{}, len(setting.Endpoints))
	inputClassifyCount, outputClassifyCount, reviewCount := 0, 0, 0
	minimumInputLimit := 0
	// The endpoints as they will be published. PublishConfig normalizes every
	// node, so a check that reads the raw fields would refuse a node the runtime
	// then accepts — an endpoint saved before purposes existed carries none.
	normalizedEndpoints := make([]Endpoint, 0, len(setting.Endpoints))
	for index, endpoint := range setting.Endpoints {
		// An unrecognised protocol is refused before normalization maps it to the
		// default. Coercing it would call the node the wrong way, which fails the
		// whole audit at request time instead of at save time.
		if raw := strings.ToLower(strings.TrimSpace(setting.Endpoints[index].Protocol)); raw != "" && raw != EndpointProtocolQwen3Guard && raw != EndpointProtocolTypeSafe && raw != EndpointProtocolModeration {
			return fmt.Errorf("prompt audit endpoint %q protocol must be %q, %q, or %q", setting.Endpoints[index].ID, EndpointProtocolQwen3Guard, EndpointProtocolTypeSafe, EndpointProtocolModeration)
		}
		endpoint = normalizeEndpoint(endpoint, index)
		if _, duplicate := seenIDs[endpoint.ID]; duplicate {
			return fmt.Errorf("duplicate prompt audit endpoint id %q", endpoint.ID)
		}
		seenIDs[endpoint.ID] = struct{}{}
		if endpoint.Purpose != EndpointPurposeClassify && endpoint.Purpose != EndpointPurposeReview {
			return fmt.Errorf("prompt audit endpoint %q purpose must be %q or %q", endpoint.ID, EndpointPurposeClassify, EndpointPurposeReview)
		}
		// TypeSafe and Moderation nodes only classify content and never answer a
		// structured review prompt, so neither may be configured as a review node.
		if endpoint.Protocol == EndpointProtocolTypeSafe && endpoint.Purpose != EndpointPurposeClassify {
			return fmt.Errorf("prompt audit endpoint %q uses the typesafe protocol and must have purpose %q", endpoint.ID, EndpointPurposeClassify)
		}
		if endpoint.Protocol == EndpointProtocolModeration && endpoint.Purpose != EndpointPurposeClassify {
			return fmt.Errorf("prompt audit endpoint %q uses the moderation protocol and must have purpose %q", endpoint.ID, EndpointPurposeClassify)
		}
		if endpoint.Protocol == EndpointProtocolTypeSafe {
			if endpoint.ReviewThreshold <= 0 || endpoint.BlockThreshold < endpoint.ReviewThreshold || endpoint.BlockThreshold > 1 {
				return fmt.Errorf("prompt audit endpoint %q typesafe thresholds must satisfy 0 < review <= block <= 1", endpoint.ID)
			}
			if endpoint.InputLimit > TypeSafeMaxInputLimit {
				return fmt.Errorf("prompt audit endpoint %q typesafe input limit must not exceed %d characters", endpoint.ID, TypeSafeMaxInputLimit)
			}
		}
		if endpoint.Protocol == EndpointProtocolModeration {
			if endpoint.ReviewThreshold != 0 || endpoint.BlockThreshold != 0 {
				if endpoint.ReviewThreshold <= 0 || endpoint.BlockThreshold < endpoint.ReviewThreshold || endpoint.BlockThreshold > 1 {
					return fmt.Errorf("prompt audit endpoint %q moderation thresholds must both be 0 or satisfy 0 < review <= block <= 1", endpoint.ID)
				}
			}
		}
		normalizedEndpoints = append(normalizedEndpoints, endpoint)
		if endpoint.Purpose == EndpointPurposeClassify {
			if len(endpoint.Directions) == 0 {
				return fmt.Errorf("prompt audit endpoint %q requires at least one direction", endpoint.ID)
			}
			seenDirections := map[string]bool{}
			for _, direction := range endpoint.Directions {
				if direction != "input" && direction != "output" {
					return fmt.Errorf("prompt audit endpoint %q has invalid direction %q", endpoint.ID, direction)
				}
				if seenDirections[direction] {
					return fmt.Errorf("prompt audit endpoint %q has duplicate direction %q", endpoint.ID, direction)
				}
				seenDirections[direction] = true
			}
		}
		if endpoint.TimeoutMS < 100 || endpoint.TimeoutMS > 120000 {
			return fmt.Errorf("prompt audit endpoint %q timeout must be between 100 and 120000 milliseconds", endpoint.ID)
		}
		if endpoint.InputLimit < 256 || endpoint.InputLimit > 1048576 {
			return fmt.Errorf("prompt audit endpoint %q input limit must be between 256 and 1048576 characters", endpoint.ID)
		}
		if endpoint.Concurrency < 1 || endpoint.Concurrency > 256 {
			return fmt.Errorf("prompt audit endpoint %q concurrency must be between 1 and 256", endpoint.ID)
		}
		if err := validateBaseURL(endpoint.BaseURL); err != nil {
			return fmt.Errorf("prompt audit endpoint %q: %w", endpoint.ID, err)
		}
		if endpoint.Model == "" {
			return fmt.Errorf("prompt audit endpoint %q model is required", endpoint.ID)
		}
		if endpoint.Enabled {
			if endpoint.Purpose == EndpointPurposeReview {
				reviewCount++
			} else {
				for _, direction := range endpoint.Directions {
					if direction == "input" {
						inputClassifyCount++
					} else if direction == "output" {
						outputClassifyCount++
					}
				}
			}
			if endpoint.Purpose == EndpointPurposeClassify && (minimumInputLimit == 0 || endpoint.InputLimit < minimumInputLimit) {
				minimumInputLimit = endpoint.InputLimit
			}
		}
	}
	if mode != ModeOff && inputClassifyCount == 0 {
		return fmt.Errorf("prompt audit requires at least one enabled endpoint for input classification")
	}
	if outputMode != ModeOff && outputClassifyCount == 0 {
		return fmt.Errorf("prompt audit requires at least one enabled endpoint for output classification")
	}
	if setting.ReviewEnabled && reviewCount == 0 {
		return fmt.Errorf("prompt audit review requires at least one enabled review endpoint")
	}
	if setting.ProbeSemanticEnabled {
		// Detection draws a probe verdict from a model probability, which only a
		// TypeSafe node provides. Refusing the save is better than accepting a
		// switch that silently never fires.
		hasTypeSafeClassifier := false
		for _, endpoint := range normalizedEndpoints {
			if endpoint.Enabled && endpoint.Protocol == EndpointProtocolTypeSafe && endpoint.Purpose == EndpointPurposeClassify {
				hasTypeSafeClassifier = true
				break
			}
		}
		if !hasTypeSafeClassifier {
			return fmt.Errorf("prompt audit semantic probe detection requires at least one enabled typesafe classification endpoint")
		}
	}
	if minimumInputLimit > 0 && setting.ChunkOverlap >= minimumInputLimit {
		return fmt.Errorf("prompt audit chunk overlap must be smaller than the minimum enabled endpoint input limit")
	}
	return nil
}

// Invalid persisted prompt-audit configuration must never leave a previously
// enabled runtime policy active. The config manager starts from the safe default
// (off) and publishes persisted values only after this full validation passes.
func (setting *PromptAuditSetting) ValidateLoadedConfig() error {
	return setting.ValidateConfig()
}

func validateBaseURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("base URL must be an absolute HTTP(S) URL")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("base URL must not contain credentials, query parameters, or fragments")
	}
	return nil
}
