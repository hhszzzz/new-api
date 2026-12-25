package service

import (
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/account_pool_setting"
)

func loadAccountPoolRuntimeConfig() (accountPoolRuntimeConfig, error) {
	rawURL := strings.TrimSpace(os.Getenv(accountPoolManagementURLEnv))
	key := strings.TrimSpace(os.Getenv(accountPoolManagementKeyEnv))
	if rawURL == "" || key == "" {
		return accountPoolRuntimeConfig{}, ErrAccountPoolNotConfigured
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return accountPoolRuntimeConfig{}, ErrAccountPoolNotConfigured
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return accountPoolRuntimeConfig{}, ErrAccountPoolNotConfigured
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	if !strings.HasSuffix(parsed.Path, "/v0/management") {
		return accountPoolRuntimeConfig{}, ErrAccountPoolNotConfigured
	}
	return accountPoolRuntimeConfig{baseURL: parsed, key: key}, nil
}

func accountPoolManagementEndpoint(config accountPoolRuntimeConfig, suffix string) string {
	endpoint := *config.baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + suffix
	endpoint.RawPath = ""
	return endpoint.String()
}

func setAccountPoolManagementHeaders(request *http.Request, key string) {
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Accept", "application/json")
}

func decodeAccountPoolJSON(reader io.Reader, target interface{}) error {
	data, err := io.ReadAll(io.LimitReader(reader, accountPoolMaxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(data) > accountPoolMaxResponseBytes {
		return ErrAccountPoolUnavailable
	}
	return common.Unmarshal(data, target)
}

func normalizeAccountPoolPayload(body interface{}) (map[string]interface{}, error) {
	if body == nil {
		return nil, ErrAccountPoolUnavailable
	}
	if payload, ok := body.(map[string]interface{}); ok {
		return payload, nil
	}
	if text, ok := body.(string); ok {
		var payload map[string]interface{}
		if err := common.Unmarshal([]byte(text), &payload); err != nil {
			return nil, ErrAccountPoolUnavailable
		}
		return payload, nil
	}
	encoded, err := common.Marshal(body)
	if err != nil {
		return nil, ErrAccountPoolUnavailable
	}
	var payload map[string]interface{}
	if err := common.Unmarshal(encoded, &payload); err != nil {
		return nil, ErrAccountPoolUnavailable
	}
	return payload, nil
}

func isAccountPoolUsageLimitPayload(payload map[string]interface{}) bool {
	for _, scope := range accountPoolErrorScopes(payload) {
		if accountPoolRateLimitType(firstAccountPoolString(scope, "type", "code", "status")) {
			return true
		}
		if errorText, ok := scope["error"].(string); ok && accountPoolRateLimitType(errorText) {
			return true
		}
	}
	return false
}

// accountPoolEnvelopeReset reads the reset a refusal header names, in the forms the
// providers use. A relative header is interpreted against now, so Retry-After works
// whether cliproxyapi forwards it as seconds or as an HTTP date.
func accountPoolEnvelopeReset(header map[string]interface{}, now time.Time) *time.Time {
	for _, name := range accountPoolResetHeaderNames {
		for _, value := range accountPoolHeaderValues(header, name) {
			if resetAt := parseAccountPoolTime(value, now, false); resetAt != nil {
				return resetAt
			}
			// Only Retry-After is a relative age; a reset header is always absolute.
			if !strings.EqualFold(name, "Retry-After") {
				continue
			}
			if parsed, err := http.ParseTime(strings.TrimSpace(value)); err == nil {
				if resetAt := validAccountPoolTime(parsed.UTC()); resetAt != nil {
					return resetAt
				}
			}
			if seconds, ok := accountPoolNumber(value); ok && seconds > 0 {
				resetAt := now.Add(time.Duration(seconds * float64(time.Second)))
				if valid := validAccountPoolTime(resetAt); valid != nil {
					return valid
				}
			}
		}
	}
	return nil
}

// accountPoolHeaderValues resolves one response header to its values, case-insensitively,
// so the lookup does not depend on the casing cliproxyapi preserved.
func accountPoolHeaderValues(header map[string]interface{}, name string) []string {
	for key, value := range header {
		if !strings.EqualFold(key, name) {
			continue
		}
		return accountPoolHeaderStrings(value)
	}
	return nil
}

func accountPoolHeaderStrings(value interface{}) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case []interface{}:
		values := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				values = append(values, text)
			}
		}
		return values
	default:
		return nil
	}
}

// accountPoolErrorScopes returns the payload itself plus the wrappers that hold or nest
// an error envelope. Providers nest the envelope under "error" or "detail", and the
// per-provider fetcher adds a "usage" or "quota" wrapper while keeping the refusal at
// the top level, so every one of them is inspected.
func accountPoolErrorScopes(payload map[string]interface{}) []map[string]interface{} {
	scopes := make([]map[string]interface{}, 0, 3)
	scopes = append(scopes, payload)
	for _, key := range accountPoolErrorScopeKeys {
		if nested, ok := payload[key].(map[string]interface{}); ok {
			scopes = append(scopes, nested)
		}
	}
	return scopes
}

// accountPoolResetAt returns the first reset named by the payload or any scope that
// holds or nests it.
func accountPoolResetAt(payload map[string]interface{}, now time.Time) *time.Time {
	for _, scope := range accountPoolErrorScopes(payload) {
		if resetAt := parseAccountPoolTime(firstAccountPoolValue(scope, "resets_at", "resetsAt", "reset_time", "resetTime"), now, false); resetAt != nil {
			return resetAt
		}
	}
	return nil
}

// accountPoolRateLimitType reports whether a provider error token names an exhausted
// quota window. The comparison is an exact match against the known error types, so
// unrelated text such as a returned credential can never be classified as a limit.
func accountPoolRateLimitType(value string) bool {
	return slices.Contains(accountPoolRateLimitErrorTypes, strings.ToLower(strings.TrimSpace(value)))
}

// isAccountPoolUsageLimitValue classifies a credential's recorded status message, which
// cliproxyapi stores either as the raw error envelope or as the bare provider error type.
func isAccountPoolUsageLimitValue(value interface{}) bool {
	if text, ok := value.(string); ok && accountPoolRateLimitType(text) {
		return true
	}
	payload, err := normalizeAccountPoolPayload(value)
	return err == nil && isAccountPoolUsageLimitPayload(payload)
}

func hasAccountPoolUsageErrorPayload(payload map[string]interface{}) bool {
	if errorValue, exists := payload["error"]; exists {
		switch typed := errorValue.(type) {
		case nil:
			return false
		case string:
			return strings.TrimSpace(typed) != ""
		case map[string]interface{}:
			return len(typed) > 0
		default:
			return true
		}
	}
	return firstAccountPoolString(payload, "type", "code") != "" &&
		firstAccountPoolMap(payload, "rate_limit", "rateLimit") == nil
}

func isCodexAuthFile(file map[string]interface{}) bool {
	return accountPoolFileProvider(file) == account_pool_setting.ProviderCodex
}

func accountPoolFileProvider(file map[string]interface{}) string {
	provider := strings.ToLower(firstAccountPoolString(file, "type", "provider"))
	switch provider {
	case account_pool_setting.ProviderCodex, account_pool_setting.ProviderClaude, account_pool_setting.ProviderAntigravity:
		return provider
	}
	provider = strings.ToLower(firstAccountPoolString(file, "provider", "type"))
	switch provider {
	case account_pool_setting.ProviderCodex, account_pool_setting.ProviderClaude, account_pool_setting.ProviderAntigravity:
		return provider
	}
	return ""
}

func buildAccountPoolAccount(file map[string]interface{}, provider string, idSecret string, now time.Time) (accountPoolAccount, string, string, string, bool) {
	authIndex := normalizeAccountPoolAuthIndex(file["auth_index"])
	name := firstAccountPoolString(file, "name")
	plan := findAccountPoolString(file, "plan_type", "planType", "chatgpt_plan_type")
	subscriptionActiveUntil := findAccountPoolTime(
		file,
		now,
		"subscription_active_until",
		"subscriptionActiveUntil",
		"chatgpt_subscription_active_until",
		"chatgptSubscriptionActiveUntil",
	)
	if subscriptionActiveUntil == nil {
		subscriptionActiveUntil = findAccountPoolNestedSubscriptionTime(file, now)
	}
	authInfo := findAccountPoolCodexAuthInfo(file)
	if plan == "" {
		plan = firstAccountPoolString(authInfo, "plan_type", "planType")
	}
	if subscriptionActiveUntil == nil {
		subscriptionActiveUntil = findAccountPoolSubscriptionTime(authInfo, now)
	}
	account := accountPoolAccount{
		PublicID:                accountPoolPublicID(idSecret, provider, name, authIndex),
		Provider:                provider,
		Email:                   findAccountPoolString(file, "email"),
		Status:                  "available",
		Plan:                    normalizeAccountPoolPlan(plan),
		SubscriptionActiveUntil: subscriptionActiveUntil,
		UpdatedAt:               now,
	}
	status := strings.ToLower(firstAccountPoolString(file, "status"))
	unavailable := firstAccountPoolBool(file, "unavailable")
	if firstAccountPoolBool(file, "disabled") {
		account.Status = "disabled"
		return account, "", "", "", false
	}
	if authIndex == "" {
		account.Status = "error"
		return account, "", "", "", false
	}
	// A credential the upstream last refused is still probeable: the refusal is
	// usually an exhausted window that the quota endpoint reports accurately, so the
	// probe decides the status. Only credentials the operator took out of rotation
	// are skipped without one.
	if unavailable && !isAccountPoolUsageLimitValue(firstAccountPoolValue(file, "status_message", "statusMessage")) {
		account.Status = "unavailable"
		return account, "", "", "", false
	}
	if status == "disabled" {
		account.Status = "disabled"
		return account, "", "", "", false
	}
	projectID := ""
	accountID := ""
	if provider == account_pool_setting.ProviderCodex {
		accountID = findAccountPoolString(file, "chatgpt_account_id", "chatgptAccountId")
		if accountID == "" {
			accountID = firstAccountPoolString(authInfo, "chatgpt_account_id", "chatgptAccountId")
		}
	}
	if provider == account_pool_setting.ProviderAntigravity {
		projectID = firstAccountPoolString(file, "project_id", "projectId")
		if projectID == "" {
			projectID = firstAccountPoolString(authInfo, "project_id", "projectId")
		}
	}
	return account, authIndex, accountID, projectID, true
}

func applyCodexUsagePayload(account *accountPoolAccount, payload map[string]any, now time.Time) (bool, error) {
	plan := firstAccountPoolString(payload, "plan_type", "planType")
	if plan != "" {
		account.Plan = normalizeAccountPoolPlan(plan)
	}
	rateLimit := firstAccountPoolMap(payload, "rate_limit", "rateLimit")
	if rateLimit == nil {
		return false, ErrAccountPoolUnavailable
	}
	primary := firstAccountPoolMap(rateLimit, "primary_window", "primaryWindow")
	secondary := firstAccountPoolMap(rateLimit, "secondary_window", "secondaryWindow")
	primaryWindow := parseAccountPoolWindow(primary, rateLimit, now)
	secondaryWindow := parseAccountPoolWindow(secondary, rateLimit, now)
	primaryWindow, secondaryWindow = normalizeAccountPoolQuotaWindows(primaryWindow, secondaryWindow)
	account.PrimaryWindow = primaryWindow
	account.SecondaryWindow = secondaryWindow
	account.WindowGroups = nil
	if primaryWindow != nil || secondaryWindow != nil {
		account.WindowGroups = []AccountPoolWindowGroup{{
			PrimaryWindow:   primaryWindow,
			SecondaryWindow: secondaryWindow,
		}}
	}
	limited := firstAccountPoolBool(rateLimit, "limit_reached", "limitReached") ||
		hasExplicitAccountPoolFalse(rateLimit, "allowed") ||
		isAccountPoolQuotaWindowLimited(primary, primaryWindow) ||
		isAccountPoolQuotaWindowLimited(secondary, secondaryWindow)
	if primaryWindow == nil && secondaryWindow == nil && !limited {
		return false, ErrAccountPoolUnavailable
	}
	return limited, nil
}

// applyAccountPoolQuotaLimited records the window of an account whose probe the
// upstream refused. A refusal reports no usage numbers, so the window states what the
// refusal itself says: the account is fully used until the reset it names, if it names
// one. Without this the account would fall back to the last known window or to none,
// which is exactly the state where the pool stops showing quota data.
func applyAccountPoolQuotaLimited(account *accountPoolAccount, refusal map[string]interface{}, now time.Time) {
	used := float64(100)
	remaining := float64(0)
	window := AccountPoolWindow{UsedPercent: &used, RemainingPercent: &remaining}
	if resetAt := accountPoolResetAt(refusal, now); resetAt != nil {
		window.ResetAt = resetAt
	}
	account.PrimaryWindow = &window
	account.SecondaryWindow = nil
	account.WindowGroups = []AccountPoolWindowGroup{{PrimaryWindow: &window}}
	applyAccountPoolRefusalPlan(account, refusal)
}

// applyAccountPoolRefusalPlan keeps the plan a refused probe still managed to read: a
// refusal is scoped to the exhausted window, and the plan endpoints answer regardless.
func applyAccountPoolRefusalPlan(account *accountPoolAccount, payload map[string]interface{}) {
	accountPoolQuotaProviderFor(account.Provider).applyRefusalPlan(account, payload)
}

// applyAccountPoolUsagePayload dispatches a successful api-call payload to the
// per-provider parser. A structurally incomplete quota response is unavailable,
// rather than evidence that the account has quota remaining.
func applyAccountPoolUsagePayload(account *accountPoolAccount, payload map[string]any, now time.Time) (bool, error) {
	return accountPoolQuotaProviderFor(account.Provider).applyUsage(account, payload, now)
}

func applyClaudeUsagePayload(account *accountPoolAccount, payload map[string]any, now time.Time) (bool, error) {
	usage := firstAccountPoolMap(payload, "usage")
	if usage == nil {
		return false, ErrAccountPoolUnavailable
	}
	fiveHour := firstAccountPoolMap(usage, "five_hour")
	sevenDay := firstAccountPoolMap(usage, "seven_day")
	account.PrimaryWindow = parseAccountPoolUtilizationWindow(fiveHour, now)
	account.SecondaryWindow = parseAccountPoolUtilizationWindow(sevenDay, now)
	account.WindowGroups = nil
	if account.PrimaryWindow != nil || account.SecondaryWindow != nil {
		account.WindowGroups = []AccountPoolWindowGroup{{
			PrimaryWindow:   account.PrimaryWindow,
			SecondaryWindow: account.SecondaryWindow,
		}}
	}
	if profile := firstAccountPoolMap(payload, "profile"); profile != nil {
		account.Plan = accountPoolClaudePlan(profile)
	}
	if account.PrimaryWindow == nil && account.SecondaryWindow == nil {
		return false, ErrAccountPoolUnavailable
	}
	return isAccountPoolQuotaWindowLimited(nil, account.PrimaryWindow) ||
		isAccountPoolQuotaWindowLimited(nil, account.SecondaryWindow), nil
}

func parseAccountPoolUtilizationWindow(source map[string]interface{}, now time.Time) *AccountPoolWindow {
	if source == nil {
		return nil
	}
	utilization, ok := firstAccountPoolNumber(source, "utilization")
	if !ok {
		return nil
	}
	used := math.Max(0, math.Min(100, utilization))
	remaining := math.Max(0, math.Min(100, 100-used))
	window := AccountPoolWindow{UsedPercent: &used, RemainingPercent: &remaining}
	if resetAt := parseAccountPoolTime(firstAccountPoolValue(source, "resets_at", "resetsAt"), now, false); resetAt != nil {
		window.ResetAt = resetAt
	}
	return &window
}

func accountPoolClaudePlan(profile map[string]interface{}) string {
	accountInfo := firstAccountPoolMap(profile, "account")
	organization := firstAccountPoolMap(profile, "organization")
	organizationType := ""
	if organization != nil {
		organizationType = strings.ToLower(firstAccountPoolString(organization, "organization_type", "organizationType"))
	}
	hasMax := accountInfo != nil && firstAccountPoolBool(accountInfo, "has_claude_max", "hasClaudeMax")
	hasPro := accountInfo != nil && firstAccountPoolBool(accountInfo, "has_claude_pro", "hasClaudePro")
	switch {
	case hasMax:
		return "max"
	case hasPro:
		return "pro"
	case organizationType == "claude_team":
		return "team"
	case organizationType != "" && organizationType != "claude_pro" && organizationType != "unknown":
		return organizationType
	default:
		return "free"
	}
}

func applyAntigravityQuotaPayload(account *accountPoolAccount, payload map[string]any, now time.Time) (bool, error) {
	quota := firstAccountPoolMap(payload, "quota")
	if quota == nil {
		return false, ErrAccountPoolUnavailable
	}
	if assist := firstAccountPoolMap(payload, "code_assist"); assist != nil {
		account.Plan = accountPoolAntigravityPlan(assist)
	}
	groups, _ := quota["groups"].([]interface{})
	if len(groups) == 0 {
		return false, ErrAccountPoolUnavailable
	}
	var windowGroups []AccountPoolWindowGroup
	limited := false
	for _, rawGroup := range groups {
		group, ok := rawGroup.(map[string]interface{})
		if !ok {
			continue
		}
		label := firstAccountPoolString(group, "displayName", "display_name")
		buckets, _ := group["buckets"].([]interface{})
		var primary *AccountPoolWindow
		var secondary *AccountPoolWindow
		for _, rawBucket := range buckets {
			bucket, ok := rawBucket.(map[string]interface{})
			if !ok {
				continue
			}
			window := parseAccountPoolRemainingWindow(bucket, now)
			if window == nil {
				continue
			}
			if isAccountPoolQuotaWindowLimited(nil, window) {
				limited = true
			}
			switch strings.ToLower(firstAccountPoolString(bucket, "window")) {
			case "weekly":
				if secondary == nil {
					secondary = window
				}
			default:
				if primary == nil {
					primary = window
				}
			}
		}
		if primary == nil && secondary == nil {
			continue
		}
		windowGroups = append(windowGroups, AccountPoolWindowGroup{
			Label:           label,
			PrimaryWindow:   primary,
			SecondaryWindow: secondary,
		})
	}
	if len(windowGroups) == 0 {
		return false, ErrAccountPoolUnavailable
	}
	account.WindowGroups = windowGroups
	account.PrimaryWindow = windowGroups[0].PrimaryWindow
	account.SecondaryWindow = windowGroups[0].SecondaryWindow
	return limited, nil
}

func parseAccountPoolRemainingWindow(bucket map[string]interface{}, now time.Time) *AccountPoolWindow {
	if firstAccountPoolBool(bucket, "disabled") {
		return nil
	}
	// Proto3 JSON omits zero values, so an exhausted bucket arrives without
	// remainingFraction. Treating it as missing would drop the bucket, and with it
	// the exhausted group, instead of showing the window at zero.
	fraction, ok := firstAccountPoolNumber(bucket, "remainingFraction", "remaining_fraction")
	if !ok {
		if firstAccountPoolValue(bucket, "resetTime", "reset_time") == nil {
			return nil
		}
		fraction = 0
	}
	fraction = math.Max(0, math.Min(1, fraction))
	remaining := math.Round(fraction * 100)
	used := math.Max(0, math.Min(100, 100-remaining))
	window := AccountPoolWindow{UsedPercent: &used, RemainingPercent: &remaining}
	if resetAt := parseAccountPoolTime(firstAccountPoolValue(bucket, "resetTime", "reset_time"), now, false); resetAt != nil {
		window.ResetAt = resetAt
	}
	return &window
}

func accountPoolAntigravityPlan(assist map[string]interface{}) string {
	tier := firstAccountPoolMap(assist, "paidTier")
	if tier == nil {
		tier = firstAccountPoolMap(assist, "currentTier")
	}
	if tier == nil {
		return "unknown"
	}
	switch strings.ToLower(firstAccountPoolString(tier, "id")) {
	case "free-tier":
		return "free"
	case "g1-pro-tier":
		return "pro"
	case "g1-ultra-tier":
		return "ultra"
	case "g1-ultra-lite-tier":
		return "ultra-lite"
	default:
		return normalizeAccountPoolPlan(firstAccountPoolString(tier, "id"))
	}
}

func isAccountPoolQuotaWindowLimited(source map[string]interface{}, window *AccountPoolWindow) bool {
	if firstAccountPoolBool(source, "limit_reached", "limitReached") || hasExplicitAccountPoolFalse(source, "allowed") {
		return true
	}
	return window != nil && window.RemainingPercent != nil && *window.RemainingPercent <= 0
}

func parseAccountPoolWindow(window map[string]interface{}, limit map[string]interface{}, now time.Time) *AccountPoolWindow {
	if window == nil {
		return nil
	}
	used, hasUsed := firstAccountPoolNumber(window, "used_percent", "usedPercent")
	if !hasUsed && (firstAccountPoolBool(limit, "limit_reached", "limitReached") || hasExplicitAccountPoolFalse(limit, "allowed")) {
		used = 100
		hasUsed = true
	}
	var usedPointer *float64
	var remainingPointer *float64
	if hasUsed {
		used = math.Max(0, math.Min(100, used))
		remaining := math.Max(0, math.Min(100, 100-used))
		usedPointer = &used
		remainingPointer = &remaining
	}
	limitSeconds, hasLimitSeconds := firstAccountPoolNumber(window, "limit_window_seconds", "limitWindowSeconds")
	var limitPointer *int64
	if hasLimitSeconds && limitSeconds >= 0 && limitSeconds <= math.MaxInt64 && limitSeconds == math.Trunc(limitSeconds) {
		seconds := int64(limitSeconds)
		limitPointer = &seconds
	}
	resetAt := parseAccountPoolTime(firstAccountPoolValue(window, "reset_at", "resetAt"), now, false)
	if resetAt == nil {
		resetAfter, ok := firstAccountPoolNumber(window, "reset_after_seconds", "resetAfterSeconds")
		if ok && resetAfter >= 0 && resetAfter <= accountPoolMaxResetAfter {
			parsed := now.Add(time.Duration(resetAfter * float64(time.Second)))
			resetAt = &parsed
		}
	}
	if usedPointer == nil && limitPointer == nil && resetAt == nil {
		return nil
	}
	return &AccountPoolWindow{
		UsedPercent:        usedPointer,
		RemainingPercent:   remainingPointer,
		ResetAt:            resetAt,
		LimitWindowSeconds: limitPointer,
	}
}
