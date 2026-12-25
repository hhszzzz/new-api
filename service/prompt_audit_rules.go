package service

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/boundedmap"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
)

func ParseQwen3Guard(content string, enabledCategories []string) (PromptAuditResult, error) {
	return ParseQwen3GuardWithPolicy(content, enabledCategories, []string{"jailbreak", "pii", "suicide_and_self_harm"})
}

// normalizePromptAuditRefusal maps a Guard refusal token to the stored evidence
// vocabulary. An unrecognized value yields "" (no evidence recorded) rather than
// an error: Refusal never influences the audit decision, so a model build that
// spells it differently must not turn into a user-visible outage.
func normalizePromptAuditRefusal(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "yes", "refused":
		return "true"
	case "false", "no", "not_refused":
		return "false"
	default:
		return ""
	}
}

// ParseQwen3GuardWithPolicy locates the Guard fields by prefix instead of by line
// position, and ignores auxiliary lines. Guard deployments differ in what they
// emit around the decision — a newer build may add a field, an inference server
// wrapper may prepend a banner — and none of that changes the verdict. Only a
// missing or duplicated Safety/Categories field, or an unrecognized Safety
// value, is fatal. This mirrors sub2api securityaudit's ParseQwen3Guard, whose
// comment records the same rule: auxiliary Guard fields such as Refusal do not
// affect audit decisions.
func ParseQwen3GuardWithPolicy(content string, enabledCategories, controversialBlocks []string) (PromptAuditResult, error) {
	safety := ""
	categoryLine := ""
	hasCategories := false
	refusal := ""
	for line := range strings.SplitSeq(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "safety:"):
			if safety != "" {
				return PromptAuditResult{}, &promptAuditGuardError{code: "invalid_response"}
			}
			safety = strings.TrimSpace(line[len("safety:"):])
		case strings.HasPrefix(lower, "categories:"):
			if hasCategories {
				return PromptAuditResult{}, &promptAuditGuardError{code: "invalid_response"}
			}
			hasCategories = true
			categoryLine = strings.TrimSpace(line[len("categories:"):])
		case strings.HasPrefix(lower, "refusal:"):
			if refusal == "" {
				refusal = normalizePromptAuditRefusal(line[len("refusal:"):])
			}
		default:
			// Unrecognized lines are auxiliary output, not a verdict.
		}
	}
	if !hasCategories {
		return PromptAuditResult{}, &promptAuditGuardError{code: "invalid_response"}
	}
	switch strings.ToLower(safety) {
	case "safe":
		safety = "Safe"
	case "controversial":
		safety = "Controversial"
	case "unsafe":
		safety = "Unsafe"
	default:
		return PromptAuditResult{}, &promptAuditGuardError{code: "invalid_response"}
	}
	enabled := make(map[string]struct{}, len(enabledCategories))
	for _, category := range enabledCategories {
		enabled[normalizePromptAuditCategory(category)] = struct{}{}
	}
	known := map[string]struct{}{}
	unknown := map[string]struct{}{}
	for _, raw := range strings.Split(categoryLine, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.EqualFold(raw, "none") || strings.EqualFold(raw, "n/a") {
			continue
		}
		category := normalizePromptAuditCategory(raw)
		if _, ok := promptAuditCategoryCatalog[category]; ok {
			known[category] = struct{}{}
		} else {
			unknown[promptAuditUnknownCategoryID(category)] = struct{}{}
		}
	}
	result := PromptAuditResult{
		Reviewed: true, Safety: safety, Decision: PromptAuditDecisionPass,
		Categories: orderedPromptAuditCategories(known), UnknownCategories: sortedPromptAuditKeys(unknown), Refusal: refusal,
	}
	matched := make([]string, 0, len(known))
	for _, category := range result.Categories {
		if _, ok := enabled[category]; ok {
			matched = append(matched, category)
		}
	}
	if safety == "Controversial" {
		result.Decision = PromptAuditDecisionFlag
		blockSet := make(map[string]struct{}, len(controversialBlocks))
		for _, category := range controversialBlocks {
			blockSet[normalizePromptAuditCategory(category)] = struct{}{}
		}
		for _, category := range matched {
			if _, blocks := blockSet[category]; blocks {
				result.Decision = PromptAuditDecisionBlock
				break
			}
		}
	}
	if safety == "Unsafe" {
		if len(matched) > 0 || len(result.UnknownCategories) > 0 || len(result.Categories) == 0 {
			result.Decision = PromptAuditDecisionBlock
		} else {
			result.Decision = PromptAuditDecisionFlag
		}
	}
	result.Blocked = result.Decision == PromptAuditDecisionBlock
	result.Outcome = result.Decision
	return result, nil
}

func extractPromptAuditOpenAIContent(body []byte) (string, error) {
	var response struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := common.Unmarshal(body, &response); err != nil || len(response.Choices) == 0 {
		return "", errors.New("prompt audit response envelope is invalid")
	}
	switch content := response.Choices[0].Message.Content.(type) {
	case string:
		if strings.TrimSpace(content) == "" {
			return "", errors.New("prompt audit response content is empty")
		}
		return content, nil
	case []any:
		parts := make([]string, 0, len(content))
		for _, value := range content {
			object, ok := value.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := object["text"].(string); ok && strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n"), nil
		}
	}
	return "", errors.New("prompt audit response content is invalid")
}

func promptAuditChatCompletionsURL(baseURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("invalid prompt audit base URL")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("invalid prompt audit base URL")
	}
	path := strings.TrimRight(parsed.Path, "/")
	for _, suffix := range []string{"/v1/chat/completions", "/chat/completions"} {
		if strings.HasSuffix(strings.ToLower(path), suffix) {
			path = path[:len(path)-len(suffix)]
			break
		}
	}
	if path == "" {
		path = "/v1"
	} else if !strings.HasSuffix(strings.ToLower(path), "/v1") {
		path += "/v1"
	}
	parsed.Path = strings.TrimRight(path, "/") + "/chat/completions"
	parsed.RawPath = ""
	return parsed.String(), nil
}

// promptAuditHTTPClient returns a pooled client for one audit endpoint. The client
// is cached per (id, base URL, timeout) so connection reuse survives across
// requests. Entries are cleared when the audit configuration version changes or
// when the fixed cache capacity is reached.
func promptAuditHTTPClient(endpoint prompt_audit_setting.Endpoint) *http.Client {
	return promptAuditHTTPClientForConfig(endpoint, prompt_audit_setting.GetSetting().ConfigVersion)
}

func promptAuditHTTPClientForConfig(endpoint prompt_audit_setting.Endpoint, configVersion string) *http.Client {
	timeout := time.Duration(endpoint.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = time.Duration(prompt_audit_setting.DefaultEndpointTimeoutMS) * time.Millisecond
	}
	key := endpoint.ID + "|" + endpoint.BaseURL + "|" + timeout.String()
	promptAuditHTTPClientMu.Lock()
	defer promptAuditHTTPClientMu.Unlock()
	if promptAuditHTTPClientConfigVersion != configVersion {
		clearPromptAuditHTTPClientsLocked()
		promptAuditHTTPClientConfigVersion = configVersion
	}
	if cached, ok := promptAuditHTTPClients.Load(key); ok {
		return cached
	}
	if promptAuditHTTPClients.Len() >= promptAuditHTTPClientCacheMaxEntries {
		clearPromptAuditHTTPClientsLocked()
	}
	dialer := &net.Dialer{Timeout: promptAuditDialTimeout, KeepAlive: promptAuditDialKeepAlive}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if common.TLSInsecureSkipVerify {
		tlsConfig = common.InsecureTLSConfig.Clone()
		tlsConfig.MinVersion = tls.VersionTLS12
	}
	transport := &http.Transport{
		// Do not inherit HTTP(S)_PROXY. A proxy would move the real destination
		// dial outside this client's own timeout and TLS policy, and audit nodes
		// are normally private, operator-managed addresses that a corporate proxy
		// cannot reach.
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          promptAuditMaxIdleConns,
		MaxIdleConnsPerHost:   promptAuditMaxIdleConnsPerHost,
		DialContext:           dialer.DialContext,
		IdleConnTimeout:       promptAuditIdleConnTimeout,
		TLSHandshakeTimeout:   promptAuditTLSHandshakeTimeout,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: time.Second,
		TLSClientConfig:       tlsConfig,
	}
	client := &http.Client{Transport: transport, CheckRedirect: promptAuditNoRedirect, Timeout: timeout}
	actual, _ := promptAuditHTTPClients.LoadOrStore(key, client)
	return actual
}

func clearPromptAuditHTTPClientsLocked() {
	for _, client := range promptAuditHTTPClients.Clear() {
		client.CloseIdleConnections()
	}
}

func splitPromptAuditRunes(value string, limit, overlap int) []string {
	if limit <= 0 {
		return nil
	}
	runes := []rune(value)
	if len(runes) == 0 {
		return nil
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= limit {
		overlap = limit - 1
	}
	step := limit - overlap
	chunks := make([]string, 0, (len(runes)+step-1)/step)
	for start := 0; start < len(runes); start += step {
		end := start + limit
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[start:end]))
		if end == len(runes) {
			break
		}
	}
	return chunks
}

func promptAuditPayloadRuneCount(payload promptAuditPayload) int {
	total := utf8.RuneCountInString(payload.Output)
	for _, segment := range payload.Segments {
		total += utf8.RuneCountInString(segment.Text)
	}
	return total
}

func splitPromptAuditPayload(payload promptAuditPayload, limit, overlap int) []promptAuditPayload {
	if limit <= 0 || (promptAuditPayloadRuneCount(payload) == 0 && len(payload.Images) == 0) {
		return nil
	}
	if len(payload.Segments) == 0 && strings.TrimSpace(payload.Output) == "" && len(payload.Images) > 0 {
		return []promptAuditPayload{payload}
	}
	if encoded, err := common.Marshal(payload); err == nil && utf8.RuneCount(encoded) <= limit {
		return []promptAuditPayload{payload}
	}
	textLimit := max(1, limit-256)
	if payload.Direction == PromptAuditDirectionOutput && strings.TrimSpace(payload.Output) != "" {
		parts := splitPromptAuditRunes(payload.Output, textLimit, overlap)
		result := make([]promptAuditPayload, 0, len(parts))
		for _, part := range parts {
			chunk := promptAuditPayload{Version: payload.Version, Direction: payload.Direction, Output: part, CoverageComplete: payload.CoverageComplete}
			candidate := chunk
			candidate.Segments = payload.Segments
			if encoded, err := common.Marshal(candidate); err == nil && utf8.RuneCount(encoded) <= limit {
				chunk.Segments = payload.Segments
			}
			result = append(result, chunk)
		}
		return result
	}

	result := make([]promptAuditPayload, 0, len(payload.Segments))
	current := promptAuditPayload{Version: payload.Version, Direction: payload.Direction, CoverageComplete: payload.CoverageComplete}
	for _, segment := range payload.Segments {
		parts := splitPromptAuditRunes(segment.Text, textLimit, overlap)
		for _, part := range parts {
			piece := segment
			piece.Text = part
			candidate := current
			candidate.Segments = append(append([]dto.PromptAuditSegment(nil), current.Segments...), piece)
			encoded, err := common.Marshal(candidate)
			if err == nil && utf8.RuneCount(encoded) <= limit {
				current = candidate
				continue
			}
			if len(current.Segments) > 0 {
				result = append(result, current)
			}
			current = promptAuditPayload{Version: payload.Version, Direction: payload.Direction, CoverageComplete: payload.CoverageComplete, Segments: []dto.PromptAuditSegment{piece}}
		}
	}
	if len(current.Segments) > 0 {
		result = append(result, current)
	}
	latestUserChunk := -1
	for index := len(result) - 1; index >= 0; index-- {
		for _, segment := range result[index].Segments {
			if segment.User || segment.SourceScope() == dto.PromptScopeUser {
				latestUserChunk = index
				break
			}
		}
		if latestUserChunk >= 0 {
			break
		}
	}
	if latestUserChunk > 0 {
		prioritized := make([]promptAuditPayload, 0, len(result))
		prioritized = append(prioritized, result[latestUserChunk])
		prioritized = append(prioritized, result[:latestUserChunk]...)
		prioritized = append(prioritized, result[latestUserChunk+1:]...)
		result = prioritized
	}
	if len(payload.Images) > 0 && len(result) > 0 {
		result[0].Images = payload.Images
	}
	return result
}

func minimumPromptAuditInputLimit(setting prompt_audit_setting.PromptAuditSetting, direction string) int {
	minimum := 0
	for _, endpoint := range setting.Endpoints {
		if !endpoint.Enabled || endpoint.Purpose == prompt_audit_setting.EndpointPurposeReview || !promptAuditEndpointSupports(endpoint, direction) {
			continue
		}
		if minimum == 0 || endpoint.InputLimit < minimum {
			minimum = endpoint.InputLimit
		}
	}
	if minimum == 0 {
		minimum = prompt_audit_setting.DefaultEndpointInputLimit
	}
	return minimum
}

func enabledPromptAuditEndpoints(setting prompt_audit_setting.PromptAuditSetting, direction string) []prompt_audit_setting.Endpoint {
	result := make([]prompt_audit_setting.Endpoint, 0, len(setting.Endpoints))
	for _, endpoint := range setting.Endpoints {
		if endpoint.Enabled && endpoint.Purpose != prompt_audit_setting.EndpointPurposeReview && promptAuditEndpointSupports(endpoint, direction) {
			result = append(result, endpoint)
		}
	}
	return result
}

func promptAuditEndpointSupports(endpoint prompt_audit_setting.Endpoint, direction string) bool {
	if len(endpoint.Directions) == 0 {
		return true
	}
	return slices.Contains(endpoint.Directions, direction)
}

func promptAuditSlots(registry *boundedmap.Map[string, chan struct{}], key string, capacity int) chan struct{} {
	if capacity < 1 {
		capacity = 1
	}
	actual, _ := registry.LoadOrStore(key, make(chan struct{}, capacity))
	return actual
}

func normalizePromptAuditCategory(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	normalized = strings.NewReplacer("_", " ", "&", " and ", "/", " ", "-", " ", "–", " ", "—", " ").Replace(normalized)
	normalized = strings.Join(strings.Fields(normalized), " ")
	if canonical, ok := promptAuditCategoryAliases[normalized]; ok {
		return canonical
	}
	return strings.ReplaceAll(normalized, " ", "_")
}

func promptAuditUnknownCategoryID(value string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(strings.ToLower(value))))
	return "unknown:" + hex.EncodeToString(digest[:8])
}

func orderedPromptAuditCategories(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	remaining := make(map[string]struct{}, len(values))
	for key := range values {
		remaining[key] = struct{}{}
	}
	for _, category := range prompt_audit_setting.AllCategoryIDs {
		if _, ok := remaining[category]; ok {
			result = append(result, category)
			delete(remaining, category)
		}
	}
	return append(result, sortedPromptAuditKeys(remaining)...)
}

func sortedPromptAuditKeys(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for key := range values {
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}

func promptAuditDecisionSeverity(decision string) int {
	switch decision {
	case PromptAuditDecisionBlock:
		return 3
	case PromptAuditDecisionFlag:
		return 2
	default:
		return 1
	}
}

func promptAuditActionForDecision(decision string) string {
	switch decision {
	case PromptAuditDecisionBlock:
		return PromptAuditActionBlock
	case PromptAuditDecisionFlag:
		return PromptAuditActionMark
	case PromptAuditDecisionUnavailable:
		return PromptAuditActionUnavailable
	default:
		return PromptAuditActionAllow
	}
}

func promptAuditCacheKey(setting prompt_audit_setting.PromptAuditSetting, payload promptAuditPayload, promptHash string) string {
	categories := append([]string(nil), setting.EnabledCategories...)
	sort.Strings(categories)
	models := make([]string, 0, len(setting.Endpoints))
	for _, endpoint := range setting.Endpoints {
		if endpoint.Enabled {
			models = append(models, endpoint.Purpose+":"+endpoint.ID+":"+endpoint.Model)
		}
	}
	imageSuffix := ""
	if len(payload.Images) > 0 {
		digests := make([]string, len(payload.Images))
		for i, img := range payload.Images {
			digests[i] = img.Digest
		}
		imageSuffix = "|img:" + strings.Join(digests, ",")
	}
	digest := sha256.Sum256([]byte(setting.ConfigVersion + "|" + promptAuditReviewTemplateV1 + "|" + promptAuditTypeSafeQuestionSetVersion + "|" + payload.Direction + "|" + strings.Join(categories, ",") + "|" + strings.Join(models, ",") + "|" + promptHash + imageSuffix))
	// Isolate verdicts computed before mixed-risk aggregation was corrected.
	return "new-api:prompt-audit:result:v2:" + hex.EncodeToString(digest[:])
}

func getPromptAuditCache(ctx context.Context, key string) (PromptAuditResult, bool) {
	if common.RedisEnabled && common.RDB != nil {
		redisCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		value, err := common.RDB.Get(redisCtx, key).Result()
		cancel()
		if err == nil {
			var result PromptAuditResult
			if common.UnmarshalJsonStr(value, &result) == nil {
				return clonePromptAuditResult(result), true
			}
		}
	}
	now := time.Now()
	promptAuditCache.mu.Lock()
	defer promptAuditCache.mu.Unlock()
	entry, ok := promptAuditCache.entries[key]
	if !ok || !entry.ExpiresAt.After(now) {
		if ok {
			delete(promptAuditCache.entries, key)
		}
		return PromptAuditResult{}, false
	}
	return clonePromptAuditResult(entry.Result), true
}

func setPromptAuditCache(key string, result PromptAuditResult, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	cacheResult := clonePromptAuditResult(result)
	cacheResult.CacheHit = false
	if common.RedisEnabled && common.RDB != nil {
		if data, err := common.Marshal(cacheResult); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			_ = common.RDB.Set(ctx, key, string(data), ttl).Err()
			cancel()
		}
	}
	now := time.Now()
	promptAuditCache.mu.Lock()
	defer promptAuditCache.mu.Unlock()
	if len(promptAuditCache.entries) >= promptAuditLocalCacheMaxItems {
		var oldestKey string
		var oldestTime time.Time
		for itemKey, entry := range promptAuditCache.entries {
			if !entry.ExpiresAt.After(now) {
				delete(promptAuditCache.entries, itemKey)
				continue
			}
			if oldestKey == "" || entry.CreatedAt.Before(oldestTime) {
				oldestKey = itemKey
				oldestTime = entry.CreatedAt
			}
		}
		if len(promptAuditCache.entries) >= promptAuditLocalCacheMaxItems && oldestKey != "" {
			delete(promptAuditCache.entries, oldestKey)
		}
	}
	promptAuditCache.entries[key] = promptAuditCacheEntry{Result: cacheResult, ExpiresAt: now.Add(ttl), CreatedAt: now}
}

func clonePromptAuditResult(result PromptAuditResult) PromptAuditResult {
	result.Categories = append([]string(nil), result.Categories...)
	result.UnknownCategories = append([]string(nil), result.UnknownCategories...)
	result.ReviewCodes = append([]string(nil), result.ReviewCodes...)
	if result.Scores != nil {
		result.Scores = maps.Clone(result.Scores)
	}
	return result
}
