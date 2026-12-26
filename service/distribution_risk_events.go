package service

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
	"github.com/go-redis/redis/v8"
)

type distributionRiskEvidence struct {
	IPs               []string `json:"ips"`
	IPPrefixes        []string `json:"ip_prefixes"`
	UserAgents        []string `json:"user_agents"`
	ClientFamilies    []string `json:"client_families"`
	Models            []string `json:"models"`
	ActiveHours       []string `json:"active_hours"`
	Sessions          []string `json:"session_hashes"`
	Truncated         bool     `json:"truncated,omitempty"`
	SampleLimit       int      `json:"sample_limit,omitempty"`
	TokenIDsTruncated bool     `json:"token_ids_truncated,omitempty"`
}

type distributionRiskExemptionSnapshot struct {
	users  map[int]int64
	tokens map[int]int64
	groups map[string]int64
}

var distributionRiskExemptions atomic.Pointer[distributionRiskExemptionSnapshot]

func RefreshDistributionRiskExemptions() {
	if model.DB == nil {
		return
	}
	items, err := model.ListActiveDistributionRiskExemptions()
	if err != nil {
		common.SysError(fmt.Sprintf("distribution risk exemptions refresh failed: %v", err))
		return
	}
	snapshot := &distributionRiskExemptionSnapshot{users: make(map[int]int64), tokens: make(map[int]int64), groups: make(map[string]int64)}
	for _, item := range items {
		switch item.ScopeKind {
		case "user":
			existing, ok := snapshot.users[item.ScopeID]
			if !ok || existing != 0 && (item.ExpiresAt == 0 || item.ExpiresAt > existing) {
				snapshot.users[item.ScopeID] = item.ExpiresAt
			}
		case "token":
			existing, ok := snapshot.tokens[item.ScopeID]
			if !ok || existing != 0 && (item.ExpiresAt == 0 || item.ExpiresAt > existing) {
				snapshot.tokens[item.ScopeID] = item.ExpiresAt
			}
		case "group":
			existing, ok := snapshot.groups[item.ScopeKey]
			if !ok || existing != 0 && (item.ExpiresAt == 0 || item.ExpiresAt > existing) {
				snapshot.groups[item.ScopeKey] = item.ExpiresAt
			}
		}
	}
	distributionRiskExemptions.Store(snapshot)
}

func distributionRiskExempt(userID, tokenID int, group string, now int64) bool {
	snapshot := distributionRiskExemptions.Load()
	if snapshot == nil {
		return false
	}
	if expiry, ok := snapshot.users[userID]; ok && (expiry == 0 || expiry > now) {
		return true
	}
	if expiry, ok := snapshot.tokens[tokenID]; ok && (expiry == 0 || expiry > now) {
		return true
	}
	expiry, ok := snapshot.groups[group]
	return ok && (expiry == 0 || expiry > now)
}

func persistDistributionRiskEvent(result *distributionRiskScopeResult, window *distributionRiskWindow, s distribution_risk_setting.DistributionRiskSetting, now time.Time) (bool, error) {
	action := distributionRiskAction(s.Mode, result.Score, s)
	key := fmt.Sprintf("%s:event:%d:%s:%s", result.ScopeKey, result.TriggerTokenID, s.Mode, action)
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		acquired, err := common.RDB.SetNX(ctx, key, "pending", 30*time.Second).Result()
		cancel()
		if err == nil && !acquired {
			return true, nil
		}
	}
	evidence := distributionRiskEvidence{}
	targets := []*[]string{&evidence.IPPrefixes, &evidence.IPs, &evidence.ClientFamilies, &evidence.Models, &evidence.UserAgents, &evidence.Sessions}
	for i, target := range targets {
		values := make([]string, 0)
		for value := range window.values[i] {
			values = append(values, value)
		}
		if common.RedisEnabled && common.RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			keys := distributionRiskObservationKeys(result.ScopeKey, now.Format("20060102"))
			minScore := now.Add(-time.Duration(s.ShortWindowMinutes) * time.Minute).UnixMilli()
			if shared, err := common.RDB.ZRangeByScore(ctx, keys[i], &redis.ZRangeBy{Min: strconv.FormatInt(minScore, 10), Max: "+inf"}).Result(); err == nil {
				values = shared
			}
			cancel()
		}
		slices.Sort(values)
		if len(values) > distributionRiskEvidenceSample {
			values = values[:distributionRiskEvidenceSample]
			evidence.Truncated = true
		}
		*target = values
	}
	evidence.ActiveHours = make([]string, 0, len(window.hours))
	for hour := range window.hours {
		evidence.ActiveHours = append(evidence.ActiveHours, hour)
	}
	slices.Sort(evidence.ActiveHours)
	if evidence.Truncated {
		evidence.SampleLimit = distributionRiskEvidenceSample
	}
	categories, err := common.Marshal(result.CategoryScores)
	if err != nil {
		return false, err
	}
	hits, err := common.Marshal(result.RuleHits)
	if err != nil {
		return false, err
	}
	proof, err := common.Marshal(evidence)
	if err != nil {
		return false, err
	}
	event := &model.DistributionRiskEvent{UserID: result.UserID, ScopeKind: result.ScopeKind, ScopeID: result.ScopeID, Score: result.Score, Level: result.Level, CategoryScores: model.DistributionRiskJSON(categories), RuleHits: model.DistributionRiskJSON(hits), Evidence: model.DistributionRiskJSON(proof), ActionTaken: action, WindowSeconds: s.ShortWindowMinutes * 60, Summary: result.Summary, CreatedAt: now.Unix()}
	if action == "rate_limit" {
		event.RestrictionExpiresAt = now.Add(time.Duration(s.RateLimitTTLMinutes) * time.Minute).Unix()
	}
	if err := model.CreateDistributionRiskEvent(event, action == "hold", result.TokenIDs); err != nil {
		if common.RedisEnabled && common.RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = common.RDB.Del(ctx, key).Err()
			cancel()
		}
		return false, err
	}
	for _, tokenID := range result.TokenIDs {
		if action == "hold" {
			storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{held: true, expiresAt: time.Now().Add(distributionRiskDBCacheTTL)})
			if common.RedisEnabled && common.RDB != nil {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				_ = common.RDB.SAdd(ctx, distributionRiskHoldEventsKey(tokenID), event.ID).Err()
				cancel()
			}
		}
		if action == "rate_limit" {
			setDistributionRiskRateLimit(tokenID, event.RestrictionExpiresAt)
		}
	}
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = common.RDB.Set(ctx, key, strconv.FormatInt(event.ID, 10), time.Duration(s.ShortWindowMinutes)*time.Minute).Err()
		cancel()
	}
	return true, nil
}

func RefreshDistributionRiskHoldCache(tokenIDs []int, reviewedEventID int64) {
	for _, tokenID := range tokenIDs {
		deleteDistributionRiskHoldCache(tokenID)
		held, err := model.IsDistributionRiskTokenHeld(tokenID)
		if err != nil {
			continue
		}
		storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{held: held, expiresAt: time.Now().Add(distributionRiskDBCacheTTL)})
		if common.RedisEnabled && common.RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = common.RDB.SRem(ctx, distributionRiskHoldEventsKey(tokenID), reviewedEventID).Err()
			if held {
				if ids, err := model.DistributionRiskTokenHoldEventIDs(tokenID); err == nil {
					for _, id := range ids {
						_ = common.RDB.SAdd(ctx, distributionRiskHoldEventsKey(tokenID), id).Err()
					}
				}
			}
			cancel()
		}
		if expiry, err := model.DistributionRiskTokenRateLimitExpiry(tokenID); err == nil {
			setDistributionRiskRateLimit(tokenID, expiry)
		}
	}
}

func ClearDistributionRiskRestriction(tokenIDs []int) {
	for _, tokenID := range tokenIDs {
		deleteDistributionRiskHoldCache(tokenID)
		distributionRiskRateMu.Lock()
		delete(distributionRiskRateLocal, tokenID)
		distributionRiskRateMu.Unlock()
		if common.RedisEnabled && common.RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = common.RDB.Del(ctx, distributionRiskRateLimitKey(tokenID), fmt.Sprintf("dr:v2:rate:token:%d:leases", tokenID)).Err()
			cancel()
		}
	}
}
