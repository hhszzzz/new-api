package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

const distributionRiskObserveScript = `
local evidence_ttl = tonumber(ARGV[2])
local function add_bounded(set_key, value, limit, overflow_key)
  if value == '' then
    return
  end
  if redis.call('SISMEMBER', set_key, value) == 1 then
    redis.call('EXPIRE', set_key, evidence_ttl)
    if redis.call('EXISTS', overflow_key) == 1 then
      redis.call('EXPIRE', overflow_key, evidence_ttl)
    end
    return
  end
  if redis.call('SCARD', set_key) < limit then
    redis.call('SADD', set_key, value)
    redis.call('EXPIRE', set_key, evidence_ttl)
  else
    redis.call('SET', overflow_key, '1', 'EX', evidence_ttl)
  end
end
add_bounded(KEYS[4], ARGV[4], tonumber(ARGV[9]), KEYS[8])
add_bounded(KEYS[5], ARGV[5], tonumber(ARGV[10]), KEYS[9])
add_bounded(KEYS[6], ARGV[6], tonumber(ARGV[11]), KEYS[10])
if ARGV[8] == 'user' then
  add_bounded(KEYS[7], ARGV[7], tonumber(ARGV[12]), KEYS[11])
end
local requests = redis.call('HINCRBY', KEYS[1], 'requests', 1)
local rate = redis.call('INCR', KEYS[2])
redis.call('EXPIRE', KEYS[2], ARGV[1])
redis.call('ZREMRANGEBYSCORE', KEYS[3], '-inf', ARGV[14])
redis.call('ZADD', KEYS[3], ARGV[13], ARGV[15])
local inflight = redis.call('ZCARD', KEYS[3])
redis.call('EXPIRE', KEYS[3], ARGV[3])
local peak_rate = tonumber(redis.call('HGET', KEYS[1], 'peak_rate') or '0')
local peak_concurrent = tonumber(redis.call('HGET', KEYS[1], 'peak_concurrent') or '0')
if rate > peak_rate then
  peak_rate = rate
  redis.call('HSET', KEYS[1], 'peak_rate', peak_rate)
end
if inflight > peak_concurrent then
  peak_concurrent = inflight
  redis.call('HSET', KEYS[1], 'peak_concurrent', peak_concurrent)
end
redis.call('EXPIRE', KEYS[1], ARGV[2])
return {requests, peak_rate, peak_concurrent}`

const distributionRiskReleaseScript = `
redis.call('ZREM', KEYS[1], ARGV[1])
local value = redis.call('ZCARD', KEYS[1])
if value == 0 then
  redis.call('DEL', KEYS[1])
end
return value`

func observeDistributionRiskScope(ctx context.Context, scopeKind string, scopeID, tokenID, userID int, date string, now time.Time, ip, userAgent, session, requestMember string) (distributionRiskScopeResult, string, string, error) {
	scopeKey := fmt.Sprintf("dr:v1:{%s:%d}", scopeKind, scopeID)
	dayKey := scopeKey + ":day:" + date
	minuteKey := scopeKey + ":minute:" + strconv.FormatInt(now.Unix()/60, 10)
	inflightKey := scopeKey + ":inflight:active"
	ip = trimDistributionRiskValue(ip, 128)
	userAgent = trimDistributionRiskValue(userAgent, 512)
	observed, err := common.RDB.Eval(ctx, distributionRiskObserveScript, []string{
		dayKey + ":stats", minuteKey, inflightKey, dayKey + ":ips", dayKey + ":agents",
		dayKey + ":sessions", dayKey + ":tokens", dayKey + ":ips:overflow",
		dayKey + ":agents:overflow", dayKey + ":sessions:overflow", dayKey + ":tokens:overflow",
	}, 120, int(distributionRiskEvidenceTTL.Seconds()), int((36 * time.Hour).Seconds()),
		ip, userAgent, session, tokenID, scopeKind,
		distributionRiskMaxIPEvidence, distributionRiskMaxUAEvidence,
		distributionRiskMaxSessions, distributionRiskMaxUserTokens,
		now.Unix(), now.Add(-36*time.Hour).Unix(), requestMember,
	).Slice()
	if err != nil || len(observed) != 3 {
		if err == nil {
			err = errors.New("invalid distribution risk counter response")
		}
		return distributionRiskScopeResult{}, "", "", err
	}
	countsPipe := common.RDB.Pipeline()
	ipCount := countsPipe.SCard(ctx, dayKey+":ips")
	uaCount := countsPipe.SCard(ctx, dayKey+":agents")
	sessionCount := countsPipe.SCard(ctx, dayKey+":sessions")
	if _, err := countsPipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		_ = common.RDB.Eval(context.Background(), distributionRiskReleaseScript, []string{inflightKey}, requestMember).Err()
		return distributionRiskScopeResult{}, "", "", err
	}
	requests := int(toDistributionRiskInt(observed[0]))
	peakRate := int(toDistributionRiskInt(observed[1]))
	peakConcurrent := int(toDistributionRiskInt(observed[2]))
	return distributionRiskScopeResult{
		ScopeKey: scopeKey, DayKey: dayKey, ScopeKind: scopeKind, ScopeID: scopeID,
		UserID: userID, TriggerTokenID: tokenID,
		Current: distributionRiskSample{
			IPs: int(ipCount.Val()), UserAgents: int(uaCount.Val()), Sessions: int(sessionCount.Val()),
			Requests: requests, PeakRate: peakRate, PeakConcurrent: peakConcurrent,
		},
		TokenIDs: []int{tokenID},
	}, inflightKey, requestMember, nil
}

func distributionRiskFlaggedDayKey(scopeKey, date string) string {
	return scopeKey + ":flagged:" + date
}

func hashDistributionRiskSession(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || len(sessionID) > 4096 {
		return ""
	}
	key := []byte("distribution-risk-session-v1:" + common.SessionSecret)
	return common.GenerateHMACWithKey(key, sessionID)
}

func trimDistributionRiskValue(value string, maxBytes int) string {
	value = strings.TrimSpace(value)
	if len(value) <= maxBytes {
		return value
	}
	return strings.ToValidUTF8(value[:maxBytes], "")
}

func toDistributionRiskInt(value any) int64 {
	switch result := value.(type) {
	case int64:
		return result
	case string:
		parsed, _ := strconv.ParseInt(result, 10, 64)
		return parsed
	case []byte:
		parsed, _ := strconv.ParseInt(string(result), 10, 64)
		return parsed
	default:
		return 0
	}
}
