package controller

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
)

const (
	modelLabLeaseTTL       = 30 * time.Minute
	modelLabLeaseHeartbeat = modelLabLeaseTTL / 3
	modelLabMaxCooldown    = 10 * time.Minute
)

var (
	modelLabGuardAcquireScript = `
local now = tonumber(ARGV[1])
local owner = ARGV[2]
local lease_ttl = tonumber(ARGV[3])
local max_concurrent = tonumber(ARGV[4])
local cooldown_ms = tonumber(ARGV[5])
local db_count = tonumber(ARGV[6])
local daily_limit = tonumber(ARGV[7])
local daily_ttl = tonumber(ARGV[8])

redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now)
if redis.call('ZCARD', KEYS[1]) >= max_concurrent then
  return -1
end
if cooldown_ms > 0 then
  local last = redis.call('GET', KEYS[2])
  if last then
    local remaining = cooldown_ms - (now - tonumber(last))
    if remaining > 0 then
      return -1000 - math.ceil(remaining / 1000)
    end
  end
end
if daily_limit > 0 then
  local count = redis.call('GET', KEYS[3])
  if not count then
    count = db_count
    redis.call('SET', KEYS[3], count, 'PX', daily_ttl, 'NX')
    count = redis.call('GET', KEYS[3])
  end
  count = tonumber(count)
  if count < db_count then
    count = db_count
    redis.call('SET', KEYS[3], count, 'PX', daily_ttl)
  end
  if count >= daily_limit then
    return -2
  end
  redis.call('INCR', KEYS[3])
  redis.call('PEXPIRE', KEYS[3], daily_ttl)
end
redis.call('ZADD', KEYS[1], now + lease_ttl, owner)
redis.call('PEXPIRE', KEYS[1], lease_ttl * 2)
if cooldown_ms > 0 then
  redis.call('SET', KEYS[2], now, 'PX', cooldown_ms)
end
return 1
`
	modelLabGuardRenewScript = `
if not redis.call('ZSCORE', KEYS[1], ARGV[1]) then
  return 0
end
redis.call('ZADD', KEYS[1], ARGV[2], ARGV[1])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1
`
	modelLabGuardReleaseScript = `
redis.call('ZREM', KEYS[1], ARGV[1])
if redis.call('ZCARD', KEYS[1]) == 0 then
  redis.call('DEL', KEYS[1])
end
return 1
`
)

type modelLabSelfTestGuard struct {
	mu               sync.Mutex
	activeByUser     map[int]int
	lastRunAt        map[int]time.Time
	lastRunCleanupAt time.Time
	dailyCountDate   string
	dailyCountByUser map[int]int64
}

var defaultModelLabSelfTestGuard = &modelLabSelfTestGuard{}

func (g *modelLabSelfTestGuard) Acquire(ctx context.Context, userID int, cfg *model_lab_setting.Setting) (func(), int, string, int, string) {
	if cfg == nil {
		return nil, http.StatusServiceUnavailable, "model_lab_unavailable", 0, "Model Lab configuration is unavailable"
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	dailyCount := int64(0)
	if cfg.SelfTestDailyLimitPerUser > 0 {
		count, err := model.CountUserSelfTestRunsSince(ctx, userID, dayStart.Unix())
		if err != nil {
			return nil, http.StatusServiceUnavailable, "model_lab_limit_unavailable", 0, "Self-test limits are temporarily unavailable"
		}
		dailyCount = count
	}
	if common.RedisEnabled {
		if common.RDB == nil {
			return nil, http.StatusServiceUnavailable, "model_lab_limit_unavailable", 0, "Self-test limits are temporarily unavailable"
		}
		return g.acquireRedis(ctx, userID, cfg, now, dayStart, dailyCount)
	}
	return g.acquireLocal(userID, cfg, now, dayStart, dailyCount)
}

func (g *modelLabSelfTestGuard) acquireLocal(userID int, cfg *model_lab_setting.Setting, now, dayStart time.Time, dbCount int64) (func(), int, string, int, string) {
	maxConcurrent := max(cfg.SelfTestMaxConcurrentPerUsr, 1)
	cooldown := time.Duration(max(cfg.SelfTestCooldownSeconds, 0)) * time.Second
	dailyLimit := cfg.SelfTestDailyLimitPerUser
	dayKey := dayStart.Format("2006-01-02")

	g.mu.Lock()
	if g.activeByUser == nil {
		g.activeByUser = make(map[int]int)
	}
	if g.lastRunAt == nil {
		g.lastRunAt = make(map[int]time.Time)
	}
	if g.dailyCountDate != dayKey {
		g.dailyCountDate = dayKey
		g.dailyCountByUser = make(map[int]int64)
	}
	if len(g.lastRunAt) > 1024 && (g.lastRunCleanupAt.IsZero() || now.Sub(g.lastRunCleanupAt) >= modelLabMaxCooldown) {
		for id, lastRun := range g.lastRunAt {
			if now.Sub(lastRun) >= modelLabMaxCooldown {
				delete(g.lastRunAt, id)
			}
		}
		g.lastRunCleanupAt = now
	}
	if g.activeByUser[userID] >= maxConcurrent {
		g.mu.Unlock()
		return nil, http.StatusTooManyRequests, "model_lab_concurrent_limit", 5, "Too many concurrent self-test runs in progress"
	}
	if cooldown > 0 {
		if last, ok := g.lastRunAt[userID]; ok {
			if remaining := cooldown - now.Sub(last); remaining > 0 {
				g.mu.Unlock()
				return nil, http.StatusTooManyRequests, "model_lab_cooldown", max(int(remaining.Seconds())+1, 1), "Self-test is cooling down; please retry shortly"
			}
		}
	}
	count := max(g.dailyCountByUser[userID], dbCount)
	if dailyLimit > 0 && count >= int64(dailyLimit) {
		g.mu.Unlock()
		return nil, http.StatusTooManyRequests, "model_lab_daily_limit", 60, "Daily self-test limit reached"
	}
	if dailyLimit > 0 {
		g.dailyCountByUser[userID] = count + 1
	}
	g.activeByUser[userID]++
	if cooldown > 0 {
		g.lastRunAt[userID] = now
	}
	g.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			if active := g.activeByUser[userID] - 1; active > 0 {
				g.activeByUser[userID] = active
			} else {
				delete(g.activeByUser, userID)
			}
			g.mu.Unlock()
		})
	}, 0, "", 0, ""
}

func (g *modelLabSelfTestGuard) acquireRedis(ctx context.Context, userID int, cfg *model_lab_setting.Setting, now, dayStart time.Time, dbCount int64) (func(), int, string, int, string) {
	activeKey := fmt.Sprintf("model_lab:self_test:active:%d", userID)
	cooldownKey := fmt.Sprintf("model_lab:self_test:cooldown:%d", userID)
	dailyKey := fmt.Sprintf("model_lab:self_test:daily:%d:%s", userID, dayStart.Format("2006-01-02"))
	owner := common.GetUUID()
	cooldown := time.Duration(max(cfg.SelfTestCooldownSeconds, 0)) * time.Second
	dailyTTL := time.Until(dayStart.AddDate(0, 0, 2))
	if dailyTTL <= 0 {
		dailyTTL = 24 * time.Hour
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, err := common.RDB.Eval(checkCtx, modelLabGuardAcquireScript,
		[]string{activeKey, cooldownKey, dailyKey},
		now.UnixMilli(), owner, modelLabLeaseTTL.Milliseconds(), max(cfg.SelfTestMaxConcurrentPerUsr, 1),
		cooldown.Milliseconds(), dbCount, cfg.SelfTestDailyLimitPerUser, dailyTTL.Milliseconds(),
	).Int64()
	if err != nil {
		return nil, http.StatusServiceUnavailable, "model_lab_limit_unavailable", 0, "Self-test limits are temporarily unavailable"
	}
	switch {
	case result == -1:
		return nil, http.StatusTooManyRequests, "model_lab_concurrent_limit", 5, "Too many concurrent self-test runs in progress"
	case result == -2:
		return nil, http.StatusTooManyRequests, "model_lab_daily_limit", 60, "Daily self-test limit reached"
	case result < -1000:
		return nil, http.StatusTooManyRequests, "model_lab_cooldown", int(-result - 1000), "Self-test is cooling down; please retry shortly"
	case result != 1:
		return nil, http.StatusServiceUnavailable, "model_lab_limit_unavailable", 0, "Self-test limits are temporarily unavailable"
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(modelLabLeaseHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				renewCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, _ = common.RDB.Eval(renewCtx, modelLabGuardRenewScript, []string{activeKey}, owner,
					time.Now().Add(modelLabLeaseTTL).UnixMilli(), (2 * modelLabLeaseTTL).Milliseconds()).Result()
				cancel()
			}
		}
	}()
	var once sync.Once
	release := func() {
		once.Do(func() {
			close(stop)
			<-done
			releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = common.RDB.Eval(releaseCtx, modelLabGuardReleaseScript, []string{activeKey}, owner).Result()
		})
	}
	return release, 0, "", 0, ""
}
