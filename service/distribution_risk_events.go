package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
	"github.com/go-redis/redis/v8"
)

type distributionRiskEvidence struct {
	IPs               []string `json:"ips"`
	UserAgents        []string `json:"user_agents"`
	Sessions          []string `json:"session_hashes"`
	Truncated         bool     `json:"truncated,omitempty"`
	SampleLimit       int      `json:"sample_limit,omitempty"`
	TokenIDsTruncated bool     `json:"token_ids_truncated,omitempty"`
}

func distributionRiskSetValues(ctx context.Context, key, overflowKey string) ([]string, bool, error) {
	pipe := common.RDB.Pipeline()
	countCommand := pipe.SCard(ctx, key)
	valuesCommand := pipe.SRandMemberN(ctx, key, int64(distributionRiskEvidenceSample))
	overflowCommand := pipe.Exists(ctx, overflowKey)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, false, err
	}
	count, err := countCommand.Result()
	if err != nil {
		return nil, false, err
	}
	values, err := valuesCommand.Result()
	if err != nil {
		return nil, false, err
	}
	overflow, err := overflowCommand.Result()
	if err != nil {
		return nil, false, err
	}
	sort.Strings(values)
	return values, overflow > 0 || count > int64(len(values)), nil
}

func distributionRiskUserTokenIDs(ctx context.Context, dayKey string, triggerTokenID int) ([]int, bool, error) {
	tokenKey := dayKey + ":tokens"
	pipe := common.RDB.Pipeline()
	countCommand := pipe.SCard(ctx, tokenKey)
	valuesCommand := pipe.SMembers(ctx, tokenKey)
	overflowCommand := pipe.Exists(ctx, dayKey+":tokens:overflow")
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, false, err
	}
	count, err := countCommand.Result()
	if err != nil {
		return nil, false, err
	}
	values, err := valuesCommand.Result()
	if err != nil {
		return nil, false, err
	}
	overflow, err := overflowCommand.Result()
	if err != nil {
		return nil, false, err
	}
	ids := make([]int, 0, len(values)+1)
	for _, value := range values {
		id, err := strconv.Atoi(value)
		if err != nil || id <= 0 {
			continue
		}
		ids = append(ids, id)
	}
	if triggerTokenID > 0 && !slices.Contains(ids, triggerTokenID) {
		ids = append(ids, triggerTokenID)
	}
	sort.Ints(ids)
	return ids, overflow > 0 || count > int64(len(values)), nil
}

func persistDistributionRiskEvent(ctx context.Context, result *distributionRiskScopeResult, mode string, hold bool) (int64, bool, error) {
	modeKey := "shadow"
	if mode == distribution_risk_setting.ModeEnforce {
		modeKey = "enforce"
	}
	dedupeKey := result.ScopeKey + ":event:" + strings.TrimPrefix(result.DayKey, result.ScopeKey+":day:") + ":" + modeKey + ":" + result.Level + ":" + strconv.Itoa(result.TriggerTokenID)
	// Keep an in-progress claim short so a process crash before the database
	// write cannot suppress a reviewable incident for the full retention window.
	created, err := common.RDB.SetNX(ctx, dedupeKey, "pending", 30*time.Second).Result()
	if err != nil {
		return 0, false, err
	}
	if !created {
		return 0, false, nil
	}
	if result.ScopeKind == "user" {
		result.TokenIDs, result.TokenIDsTruncated, err = distributionRiskUserTokenIDs(ctx, result.DayKey, result.TriggerTokenID)
		if err != nil {
			_ = common.RDB.Del(ctx, dedupeKey).Err()
			return 0, false, fmt.Errorf("load distribution risk user token evidence: %w", err)
		}
	}
	evidence := distributionRiskEvidence{}
	var ipTruncated, userAgentTruncated, sessionTruncated bool
	if evidence.IPs, ipTruncated, err = distributionRiskSetValues(ctx, result.DayKey+":ips", result.DayKey+":ips:overflow"); err != nil {
		_ = common.RDB.Del(ctx, dedupeKey).Err()
		return 0, false, fmt.Errorf("load distribution risk IP evidence: %w", err)
	}
	if evidence.UserAgents, userAgentTruncated, err = distributionRiskSetValues(ctx, result.DayKey+":agents", result.DayKey+":agents:overflow"); err != nil {
		_ = common.RDB.Del(ctx, dedupeKey).Err()
		return 0, false, fmt.Errorf("load distribution risk user-agent evidence: %w", err)
	}
	if evidence.Sessions, sessionTruncated, err = distributionRiskSetValues(ctx, result.DayKey+":sessions", result.DayKey+":sessions:overflow"); err != nil {
		_ = common.RDB.Del(ctx, dedupeKey).Err()
		return 0, false, fmt.Errorf("load distribution risk session evidence: %w", err)
	}
	evidence.Truncated = ipTruncated || userAgentTruncated || sessionTruncated
	if evidence.Truncated {
		evidence.SampleLimit = distributionRiskEvidenceSample
	}
	evidence.TokenIDsTruncated = result.TokenIDsTruncated
	tokenIDsJSON, err := common.Marshal(result.TokenIDs)
	if err != nil {
		_ = common.RDB.Del(ctx, dedupeKey).Err()
		return 0, false, err
	}
	categoriesJSON, err := common.Marshal(result.CategoryScores)
	if err != nil {
		_ = common.RDB.Del(ctx, dedupeKey).Err()
		return 0, false, err
	}
	evidenceJSON, err := common.Marshal(evidence)
	if err != nil {
		_ = common.RDB.Del(ctx, dedupeKey).Err()
		return 0, false, err
	}
	event := &model.DistributionRiskEvent{
		UserID:         result.UserID,
		ScopeKind:      result.ScopeKind,
		ScopeID:        result.ScopeID,
		TokenIDs:       model.DistributionRiskJSON(tokenIDsJSON),
		Score:          result.Score,
		Level:          result.Level,
		CategoryScores: model.DistributionRiskJSON(categoriesJSON),
		Evidence:       model.DistributionRiskJSON(evidenceJSON),
	}
	if err := model.CreateDistributionRiskEvent(event, hold, result.TokenIDs); err != nil {
		_ = common.RDB.Del(ctx, dedupeKey).Err()
		return 0, false, err
	}
	if err := common.RDB.Set(ctx, dedupeKey, strconv.FormatInt(event.ID, 10), 48*time.Hour).Err(); err != nil {
		common.SysLog(common.LogText("distribution risk event deduplication cache write failed: %s", err.Error()))
	}
	if hold {
		for _, id := range result.TokenIDs {
			deleteDistributionRiskHoldCache(id)
			if err := common.RDB.SAdd(ctx, distributionRiskHoldEventsKey(id), event.ID).Err(); err != nil {
				common.SysLog(common.LogText("distribution risk hold cache write failed: %s", err.Error()))
			}
		}
	}
	return event.ID, true, nil
}

func RefreshDistributionRiskHoldCache(tokenIDs []int, reviewedEventID int64) {
	for _, tokenID := range tokenIDs {
		deleteDistributionRiskHoldCache(tokenID)
		held, err := model.IsDistributionRiskTokenHeld(tokenID)
		if err != nil {
			common.SysLog(common.LogText("distribution risk hold refresh failed: %s", err.Error()))
			continue
		}
		if held {
			storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{held: true, expiresAt: time.Now().Add(distributionRiskDBCacheTTL)})
		}
		if !common.RedisEnabled || common.RDB == nil {
			continue
		}
		if err := common.RDB.SRem(context.Background(), distributionRiskHoldEventsKey(tokenID), reviewedEventID).Err(); err != nil {
			common.SysLog(common.LogText("distribution risk hold cache clear failed: %s", err.Error()))
		}
		if held {
			eventIDs, err := model.DistributionRiskTokenHoldEventIDs(tokenID)
			if err != nil {
				common.SysLog(common.LogText("distribution risk hold refresh failed: %s", err.Error()))
				continue
			}
			members := make([]any, 0, len(eventIDs))
			for _, eventID := range eventIDs {
				members = append(members, eventID)
			}
			if len(members) > 0 {
				if err := common.RDB.SAdd(context.Background(), distributionRiskHoldEventsKey(tokenID), members...).Err(); err != nil {
					common.SysLog(common.LogText("distribution risk hold refresh failed: %s", err.Error()))
				}
			}
		}
	}
}

func SuppressDistributionRisk(event *model.DistributionRiskEvent, tokenIDs []int) {
	if event == nil {
		return
	}
	const suppressionTTL = 48 * time.Hour
	if common.RedisEnabled && common.RDB != nil && event.ScopeKind != "" && event.ScopeID > 0 {
		if err := common.RDB.Set(context.Background(), distributionRiskSuppressKey(event.ScopeKind, event.ScopeID), "1", suppressionTTL).Err(); err != nil {
			common.SysLog(common.LogText("distribution risk suppression write failed: %s", err.Error()))
		}
	}
	for _, tokenID := range tokenIDs {
		deleteDistributionRiskHoldCache(tokenID)
		if common.RedisEnabled && common.RDB != nil {
			if err := common.RDB.Del(context.Background(), distributionRiskThrottleKey(tokenID)).Err(); err != nil {
				common.SysLog(common.LogText("distribution risk throttle clear failed: %s", err.Error()))
			}
			if event.ScopeKind == "user" {
				if err := common.RDB.Set(context.Background(), distributionRiskSuppressKey("token", tokenID), "1", suppressionTTL).Err(); err != nil {
					common.SysLog(common.LogText("distribution risk token suppression write failed: %s", err.Error()))
				}
			}
		}
	}
}

func distributionRiskThrottleKey(tokenID int) string {
	return fmt.Sprintf("dr:v1:throttle:token:%d", tokenID)
}

func distributionRiskSuppressKey(scopeKind string, scopeID int) string {
	return fmt.Sprintf("dr:v1:suppress:%s:%d", scopeKind, scopeID)
}
