package service

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
)

func (manager *accountPoolManager) fetchClaudeUsage(
	ctx context.Context,
	config accountPoolRuntimeConfig,
	authIndex string,
) (map[string]interface{}, error) {
	usagePayload, usageErr := manager.callAccountPoolAPI(ctx, config, authIndex, http.MethodGet, accountPoolClaudeUsageURL, map[string]string{
		"Authorization":  "Bearer $TOKEN$",
		"Accept":         "application/json",
		"Content-Type":   "application/json",
		"anthropic-beta": accountPoolClaudeBetaHeader,
	}, nil)
	limited := errors.Is(usageErr, errAccountPoolUsageLimited)
	// A refused usage probe does not mean a broken credential: the profile endpoint
	// keeps answering and it carries the plan, so both probes stay independent and
	// only a round without usable data counts as a failure.
	profilePayload, profileErr := manager.callAccountPoolAPI(ctx, config, authIndex, http.MethodGet, accountPoolClaudeProfileURL, map[string]string{
		"Authorization": "Bearer $TOKEN$",
		"Accept":        "application/json",
	}, nil)
	if usageErr == nil && profileErr == nil {
		return map[string]interface{}{
			"kind":    "claude",
			"usage":   usagePayload,
			"profile": profilePayload,
		}, nil
	}
	if limited {
		if profileErr == nil {
			// The plan does not depend on the refused window, so a profile that
			// answered is still recorded rather than left to the auth file.
			usagePayload["profile"] = profilePayload
		}
		return usagePayload, errAccountPoolUsageLimited
	}
	return nil, ErrAccountPoolUnavailable
}

func (manager *accountPoolManager) fetchAntigravityQuota(
	ctx context.Context,
	config accountPoolRuntimeConfig,
	authIndex string,
	projectID string,
) (map[string]interface{}, error) {
	if projectID == "" {
		return nil, ErrAccountPoolUnavailable
	}
	quotaHeaders := map[string]string{
		"Authorization": "Bearer $TOKEN$",
		"Content-Type":  "application/json",
		"User-Agent":    accountPoolAntigravityUserAgent,
	}
	// The daily and the production host serve the same account and either may be the
	// one that reports the exhausted window or the complete group list, so a refusal
	// is remembered while the cascade still tries the remaining host, and successful
	// answers are merged instead of ending the cascade at the first one.
	var quotaPayload map[string]interface{}
	var limitedPayload map[string]interface{}
	for _, quotaURL := range accountPoolAntigravityQuotaURLs {
		attemptPayload, attemptErr := manager.callAccountPoolAPI(ctx, config, authIndex, http.MethodPost, quotaURL, quotaHeaders, map[string]interface{}{
			"project": projectID,
		})
		if attemptErr == nil {
			quotaPayload = mergeAccountPoolAntigravityQuota(quotaPayload, attemptPayload)
			// A host can answer with only a subset of the model groups: the Gemini
			// pool went missing this way while the third-party group kept answering.
			// Keep the remaining hosts in the cascade until the Gemini pool is seen.
			if accountPoolAntigravityQuotaHasGemini(quotaPayload) {
				break
			}
			continue
		}
		if limitedPayload == nil && errors.Is(attemptErr, errAccountPoolUsageLimited) {
			limitedPayload = attemptPayload
		}
	}
	if quotaPayload == nil {
		if limitedPayload != nil {
			return limitedPayload, errAccountPoolUsageLimited
		}
		return nil, ErrAccountPoolUnavailable
	}
	assistPayload, err := manager.callAccountPoolAPI(ctx, config, authIndex, http.MethodPost, accountPoolAntigravityAssistURL, quotaHeaders, map[string]interface{}{
		"metadata": map[string]interface{}{"ideType": "ANTIGRAVITY"},
	})
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"kind":        "antigravity",
		"quota":       quotaPayload,
		"code_assist": assistPayload,
	}, nil
}

// mergeAccountPoolAntigravityQuota combines summaries served by different hosts.
// Both hosts report the same account, but either may answer with only a subset of
// the model groups, so groups are keyed by name and their buckets by id, with the
// first value for a key winning.
func mergeAccountPoolAntigravityQuota(base map[string]interface{}, incoming map[string]interface{}) map[string]interface{} {
	incomingGroups, _ := incoming["groups"].([]interface{})
	if len(incomingGroups) == 0 {
		return base
	}
	if base == nil {
		base = map[string]interface{}{}
	}
	if _, exists := base["description"]; !exists {
		if description, ok := incoming["description"]; ok {
			base["description"] = description
		}
	}
	groups, _ := base["groups"].([]interface{})
	for index, rawIncoming := range incomingGroups {
		incomingGroup, ok := rawIncoming.(map[string]interface{})
		if !ok {
			continue
		}
		label := firstAccountPoolString(incomingGroup, "displayName", "display_name")
		var target map[string]interface{}
		for _, rawGroup := range groups {
			group, ok := rawGroup.(map[string]interface{})
			if !ok {
				continue
			}
			if strings.EqualFold(firstAccountPoolString(group, "displayName", "display_name"), label) {
				target = group
				break
			}
		}
		if target == nil {
			// Keep the group order of the host that reported it, so a group missing
			// from an earlier partial answer still lands where upstream puts it.
			groups = slices.Insert(groups, min(index, len(groups)), any(incomingGroup))
			continue
		}
		incomingBuckets, _ := incomingGroup["buckets"].([]interface{})
		buckets, _ := target["buckets"].([]interface{})
		for _, rawBucket := range incomingBuckets {
			bucket, ok := rawBucket.(map[string]interface{})
			if !ok {
				continue
			}
			bucketID := firstAccountPoolString(bucket, "bucketId", "bucket_id")
			exists := false
			for _, rawExisting := range buckets {
				existing, ok := rawExisting.(map[string]interface{})
				if ok && firstAccountPoolString(existing, "bucketId", "bucket_id") == bucketID {
					exists = true
					break
				}
			}
			if !exists {
				buckets = append(buckets, bucket)
			}
		}
		target["buckets"] = buckets
	}
	base["groups"] = groups
	return base
}

// accountPoolAntigravityQuotaHasGemini reports whether the merged summary already
// lists the Gemini pool, which every Antigravity account has. A summary without
// it came from a host that answered with a partial group list.
func accountPoolAntigravityQuotaHasGemini(payload map[string]interface{}) bool {
	groups, _ := payload["groups"].([]interface{})
	for _, rawGroup := range groups {
		group, ok := rawGroup.(map[string]interface{})
		if !ok {
			continue
		}
		if strings.Contains(strings.ToLower(firstAccountPoolString(group, "displayName", "display_name")), "gemini") {
			return true
		}
		buckets, _ := group["buckets"].([]interface{})
		for _, rawBucket := range buckets {
			bucket, ok := rawBucket.(map[string]interface{})
			if ok && strings.HasPrefix(strings.ToLower(firstAccountPoolString(bucket, "bucketId", "bucket_id")), "gemini") {
				return true
			}
		}
	}
	return false
}

func (manager *accountPoolManager) fetchCodexUsage(
	ctx context.Context,
	config accountPoolRuntimeConfig,
	authIndex string,
	accountID string,
) (map[string]interface{}, error) {
	headers := map[string]string{
		"Authorization": "Bearer $TOKEN$",
		"Accept":        "application/json",
		"Content-Type":  "application/json",
		"OpenAI-Beta":   "codex-1",
		"Originator":    "Codex Desktop",
		"User-Agent":    "codex_cli_rs/0.76.0 (Debian 13.0.0; x86_64) WindowsTerminal",
	}
	if accountID != "" {
		headers["Chatgpt-Account-Id"] = accountID
	}
	payload, err := manager.callAccountPoolAPI(ctx, config, authIndex, http.MethodGet, accountPoolCodexUsageURL, headers, nil)
	if errors.Is(err, errAccountPoolUsageLimited) {
		// Unlike Anthropic and Google, Codex names the reset in the refusal body
		// itself, so the payload travels with the limit instead of being dropped.
		return payload, errAccountPoolUsageLimited
	}
	if err != nil {
		return nil, err
	}
	if hasAccountPoolUsageErrorPayload(payload) {
		return nil, ErrAccountPoolUnavailable
	}
	return payload, nil
}
