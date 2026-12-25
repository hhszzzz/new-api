package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

func accountPoolPublicID(secret string, provider string, name string, authIndex string) string {
	digest := hmac.New(sha256.New, []byte(secret))
	_, _ = digest.Write([]byte(provider + "\x00" + strings.TrimSpace(name) + "\x00" + authIndex))
	return hex.EncodeToString(digest.Sum(nil)[:12])
}

func normalizeAccountPoolAuthIndex(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		if !math.IsNaN(typed) && !math.IsInf(typed, 0) && typed == math.Trunc(typed) && typed >= math.MinInt64 && typed <= math.MaxInt64 {
			return strconv.FormatInt(int64(typed), 10)
		}
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case uint64:
		return strconv.FormatUint(typed, 10)
	}
	return ""
}

func findAccountPoolString(file map[string]interface{}, keys ...string) string {
	for _, scope := range accountPoolScopes(file) {
		if value := firstAccountPoolString(scope, keys...); value != "" {
			return value
		}
	}
	return ""
}

func findAccountPoolTime(file map[string]interface{}, now time.Time, keys ...string) *time.Time {
	for _, scope := range accountPoolScopes(file) {
		for _, key := range keys {
			if parsed := parseAccountPoolTime(scope[key], now, false); parsed != nil {
				return parsed
			}
		}
	}
	return nil
}

func accountPoolScopes(file map[string]interface{}) []map[string]interface{} {
	scopes := []map[string]interface{}{file}
	for _, key := range []string{"metadata", "attributes"} {
		if nested, ok := file[key].(map[string]interface{}); ok {
			scopes = append(scopes, nested)
		}
	}
	return scopes
}

func findAccountPoolCodexAuthInfo(file map[string]interface{}) map[string]interface{} {
	for _, scope := range accountPoolScopes(file) {
		payload := parseAccountPoolTokenPayload(scope["id_token"])
		if payload == nil {
			continue
		}
		if nested := firstAccountPoolMap(payload, "https://api.openai.com/auth"); nested != nil {
			return nested
		}
		return payload
	}
	return nil
}

func parseAccountPoolTokenPayload(value interface{}) map[string]interface{} {
	if value == nil {
		return nil
	}
	if payload, ok := value.(map[string]interface{}); ok {
		return payload
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var payload map[string]interface{}
	if common.Unmarshal([]byte(text), &payload) == nil && payload != nil {
		return payload
	}
	segments := strings.Split(text, ".")
	if len(segments) < 2 {
		return nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(segments[1])
	if err != nil {
		return nil
	}
	if common.Unmarshal(decoded, &payload) != nil {
		return nil
	}
	return payload
}

func findAccountPoolSubscriptionTime(authInfo map[string]interface{}, now time.Time) *time.Time {
	if authInfo == nil {
		return nil
	}
	for _, key := range []string{
		"chatgpt_subscription_active_until",
		"chatgptSubscriptionActiveUntil",
		"subscription_active_until",
		"subscriptionActiveUntil",
	} {
		if parsed := parseAccountPoolTime(authInfo[key], now, false); parsed != nil {
			return parsed
		}
	}
	subscription := firstAccountPoolMap(authInfo, "subscription")
	if subscription == nil {
		return nil
	}
	return parseAccountPoolTime(firstAccountPoolValue(subscription, "active_until", "activeUntil"), now, false)
}

func findAccountPoolNestedSubscriptionTime(file map[string]interface{}, now time.Time) *time.Time {
	for _, scope := range accountPoolScopes(file) {
		subscription := firstAccountPoolMap(scope, "subscription")
		if subscription == nil {
			continue
		}
		if parsed := parseAccountPoolTime(firstAccountPoolValue(subscription, "active_until", "activeUntil"), now, false); parsed != nil {
			return parsed
		}
	}
	return nil
}

func firstAccountPoolMap(data map[string]interface{}, keys ...string) map[string]interface{} {
	for _, key := range keys {
		if value, ok := data[key].(map[string]interface{}); ok {
			return value
		}
	}
	return nil
}

func firstAccountPoolString(data map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value, ok := data[key].(string); ok {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func firstAccountPoolBool(data map[string]interface{}, keys ...string) bool {
	for _, key := range keys {
		switch value := data[key].(type) {
		case bool:
			if value {
				return true
			}
		case string:
			parsed, err := strconv.ParseBool(strings.TrimSpace(value))
			if err == nil && parsed {
				return true
			}
		}
	}
	return false
}

func hasExplicitAccountPoolFalse(data map[string]interface{}, key string) bool {
	value, exists := data[key]
	if !exists {
		return false
	}
	switch typed := value.(type) {
	case bool:
		return !typed
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(typed))
		return err == nil && !parsed
	default:
		return false
	}
}

func firstAccountPoolNumber(data map[string]interface{}, keys ...string) (float64, bool) {
	for _, key := range keys {
		if value, ok := accountPoolNumber(data[key]); ok {
			return value, true
		}
	}
	return 0, false
}

func accountPoolNumber(value interface{}) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, !math.IsNaN(typed) && !math.IsInf(typed, 0)
	case float32:
		converted := float64(typed)
		return converted, !math.IsNaN(converted) && !math.IsInf(converted, 0)
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case uint64:
		return float64(typed), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return parsed, err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0)
	default:
		return 0, false
	}
}

func firstAccountPoolValue(data map[string]interface{}, keys ...string) interface{} {
	for _, key := range keys {
		if value, ok := data[key]; ok && value != nil {
			return value
		}
	}
	return nil
}

func parseAccountPoolTime(value interface{}, now time.Time, offset bool) *time.Time {
	if value == nil {
		return nil
	}
	if number, ok := accountPoolNumber(value); ok {
		if offset {
			parsed := now.Add(time.Duration(number * float64(time.Second)))
			return &parsed
		}
		if number > 1e12 {
			parsed := time.UnixMilli(int64(number)).UTC()
			return validAccountPoolTime(parsed)
		}
		if number > 0 {
			parsed := time.Unix(int64(number), 0).UTC()
			return validAccountPoolTime(parsed)
		}
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if parsed, err := time.Parse(time.RFC3339, text); err == nil {
		parsed = parsed.UTC()
		return validAccountPoolTime(parsed)
	}
	if parsed, err := time.Parse("2006-01-02T15:04:05.999999999", text); err == nil {
		parsed = parsed.UTC()
		return validAccountPoolTime(parsed)
	}
	return nil
}

func validAccountPoolTime(value time.Time) *time.Time {
	if value.Year() < 2000 || value.Year() > 2200 {
		return nil
	}
	return &value
}

func normalizeAccountPoolPlan(plan string) string {
	normalized := strings.ToLower(strings.TrimSpace(plan))
	compact := strings.NewReplacer("-", "", "_", "", " ", "").Replace(normalized)
	if compact == "prolite" {
		return "Pro 5x"
	}
	if normalized == "" {
		return "unknown"
	}
	return normalized
}

func normalizeAccountPoolQuotaWindows(primary *AccountPoolWindow, secondary *AccountPoolWindow) (*AccountPoolWindow, *AccountPoolWindow) {
	if isAccountPoolLongWindow(primary) {
		if secondary == nil {
			return nil, primary
		}
		if !isAccountPoolLongWindow(secondary) {
			return secondary, primary
		}
	}
	if primary == nil && secondary != nil && !isAccountPoolLongWindow(secondary) {
		return secondary, nil
	}
	return primary, secondary
}

func isAccountPoolLongWindow(window *AccountPoolWindow) bool {
	return window != nil && window.LimitWindowSeconds != nil && *window.LimitWindowSeconds >= int64((24*time.Hour)/time.Second)
}
