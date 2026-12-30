package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

type UserConcurrencyWaitOptions struct {
	Heartbeat func() error
}

type userConcurrencyConfig struct {
	leaseTTL          time.Duration
	renewEvery        time.Duration
	waitTimeout       time.Duration
	heartbeat         time.Duration
	initialPoll       time.Duration
	maximumPoll       time.Duration
	waitingLimit      int
	groupWaitingLimit int
}

func defaultUserConcurrencyConfig() userConcurrencyConfig {
	return userConcurrencyConfig{
		leaseTTL:          userConcurrencyLeaseTTL,
		renewEvery:        userConcurrencyRenewEvery,
		waitTimeout:       userConcurrencyWaitTimeout,
		heartbeat:         userConcurrencyHeartbeat,
		initialPoll:       userConcurrencyInitialPoll,
		maximumPoll:       userConcurrencyMaximumPoll,
		waitingLimit:      userConcurrencyWaitingLimit,
		groupWaitingLimit: groupConcurrencyWaitingLimit,
	}
}

type UserConcurrencyLease struct {
	policy      UserRateLimitPolicy
	leaseID     string
	requestID   string
	leaseTTL    time.Duration
	renewEvery  time.Duration
	stop        chan struct{}
	done        chan struct{}
	releaseOnce sync.Once
}

func (l *UserConcurrencyLease) Release() {
	if l == nil || l.leaseID == "" {
		return
	}
	l.releaseOnce.Do(func() {
		close(l.stop)
		<-l.done
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		client, enabled := getUserRateLimitRedisClient()
		if !enabled {
			return
		}
		if err := client.Eval(ctx, `
		redis.call('ZREM', KEYS[1], ARGV[1])
		if tonumber(ARGV[2]) == 1 then redis.call('ZREM', KEYS[2], ARGV[1]) end
	if tonumber(ARGV[3]) == 1 then
	  redis.call('ZREM', KEYS[3], ARGV[1])
	  redis.call('ZREM', KEYS[4], ARGV[1])
	end
		redis.call('ZREM', KEYS[5], ARGV[1])
	return 1`, concurrencyKeys(l.policy), l.leaseID, boolInt(l.policy.ConcurrencyLimit > 0), boolInt(l.policy.SharedConcurrencyLimit > 0)).Err(); err != nil {
			common.SysError(fmt.Sprintf("failed to release concurrency lease: user=%d group=%s request=%s error=%s", l.policy.UserID, l.policy.Group, l.requestID, err.Error()))
		}
	})
}

func (l *UserConcurrencyLease) startRenewal(c *gin.Context, observation *UserRateLimitObservation) {
	if l == nil || l.leaseID == "" {
		return
	}
	startRateLimitLeaseRenewal(l.stop, l.done, l.renewEvery, func() {
		client, enabled := getUserRateLimitRedisClient()
		if !enabled {
			observation.noteRedisFailOpen("concurrency_renew")
			logger.LogWarn(c, fmt.Sprintf("concurrency lease renewal failed open: user=%d group=%s request=%s redis disabled", l.policy.UserID, l.policy.Group, l.requestID))
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		result, err := client.Eval(ctx, `
		if not redis.call('ZSCORE', KEYS[1], ARGV[1]) then return 0 end
	if tonumber(ARGV[4]) == 1 and not redis.call('ZSCORE', KEYS[3], ARGV[1]) then return 0 end
		if not redis.call('ZSCORE', KEYS[5], ARGV[1]) then return 0 end
	local now = redis.call('TIME')
	local now_ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
		redis.call('ZADD', KEYS[1], now_ms, ARGV[1])
		redis.call('PEXPIRE', KEYS[1], ARGV[2])
	if tonumber(ARGV[4]) == 1 then
	  redis.call('ZADD', KEYS[3], now_ms, ARGV[1])
	  redis.call('PEXPIRE', KEYS[3], ARGV[2])
	end
		redis.call('ZADD', KEYS[5], now_ms, ARGV[1])
		redis.call('PEXPIRE', KEYS[5], ARGV[2])
	return 1`, concurrencyKeys(l.policy), l.leaseID, l.leaseTTL.Milliseconds()*2,
			boolInt(l.policy.ConcurrencyLimit > 0), boolInt(l.policy.SharedConcurrencyLimit > 0)).Int()
		cancel()
		if err != nil || result != 1 {
			observation.noteRedisFailOpen("concurrency_renew")
			errText := "lease missing"
			if err != nil {
				errText = err.Error()
			}
			logger.LogWarn(c, fmt.Sprintf("concurrency lease renewal failed open: user=%d group=%s request=%s error=%s", l.policy.UserID, l.policy.Group, l.requestID, errText))
		}
	})
}

type UserRequestRateGuard struct {
	Policy UserRateLimitPolicy
	Lease  *UserConcurrencyLease
	Pacer  *UserStreamPacer

	claimed atomic.Bool
}

func (g *UserRequestRateGuard) Claim() {
	if g != nil {
		g.claimed.Store(true)
	}
}

func (g *UserRequestRateGuard) Unclaim() {
	if g != nil {
		g.claimed.Store(false)
	}
}

func (g *UserRequestRateGuard) Claimed() bool {
	return g != nil && g.claimed.Load()
}

func (g *UserRequestRateGuard) Release() {
	if g != nil && g.Lease != nil {
		g.Lease.Release()
	}
}

func (g *UserRequestRateGuard) Pace(ctx context.Context, payload []byte) error {
	if g == nil || g.Pacer == nil {
		return nil
	}
	return g.Pacer.PacePayload(ctx, payload)
}

func BeginUserRequestRateLimit(c *gin.Context, policy UserRateLimitPolicy, modelName string, options UserConcurrencyWaitOptions) (*UserRequestRateGuard, *hosttypes.NewAPIError) {
	observation := &UserRateLimitObservation{}
	c.Set(userRateLimitObservationKey, observation)
	observation.notePolicy(policy)
	if policy.UserID <= 0 {
		return &UserRequestRateGuard{Policy: policy}, nil
	}
	if policy.RPMLimit > 0 {
		allowed, failOpen := checkUserRPM(c.Request.Context(), policy.UserID, policy.RPMLimit)
		if failOpen != nil {
			if c.Request.Context().Err() != nil {
				return nil, hosttypes.NewError(c.Request.Context().Err(), hosttypes.ErrorCodeClientDisconnected, hosttypes.ErrOptionWithSkipRetry())
			}
			observation.noteRedisFailOpen("rpm")
			logger.LogWarn(c, fmt.Sprintf("user RPM limiter failed open: user=%d request=%s error=%s", policy.UserID, c.GetString(common.RequestIdKey), failOpen.Error()))
		} else if !allowed {
			observation.noteRejectedLayer("individual_rpm")
			return nil, newUserRateLimitError(c, i18n.MsgRateLimitRPMExceeded)
		}
	}
	if policy.SharedRPMLimit > 0 {
		allowed, failOpen := checkGroupRPM(c.Request.Context(), policy.Group, policy.SharedRPMLimit)
		if failOpen != nil {
			if c.Request.Context().Err() != nil {
				return nil, hosttypes.NewError(c.Request.Context().Err(), hosttypes.ErrorCodeClientDisconnected, hosttypes.ErrOptionWithSkipRetry())
			}
			observation.noteRedisFailOpen("shared_rpm")
			logger.LogWarn(c, fmt.Sprintf("group shared RPM limiter failed open: user=%d group=%s request=%s error=%s", policy.UserID, policy.Group, c.GetString(common.RequestIdKey), failOpen.Error()))
		} else if !allowed {
			observation.noteRejectedLayer("group_shared_rpm")
			return nil, newUserRateLimitError(c, i18n.MsgRateLimitRPMExceeded)
		}
	}
	guard := &UserRequestRateGuard{Policy: policy}
	lease, apiErr := acquireRequestConcurrency(c, policy, options, observation, defaultUserConcurrencyConfig())
	if apiErr != nil {
		return nil, apiErr
	}
	guard.Lease = lease
	if policy.StreamTPSLimit > 0 || policy.SharedStreamTPSLimit > 0 || policy.FirstTokenDelayMs > 0 {
		guard.Pacer = newRequestStreamPacer(c, policy, modelName, observation)
	}
	return guard, nil
}

func InstallUserStreamPacer(c *gin.Context, pacer *UserStreamPacer) {
	if c == nil {
		return
	}
	if pacer == nil {
		c.Set(userStreamPacerKey, nil)
		return
	}
	c.Set(userStreamPacerKey, pacer)
}

func PaceUserStreamPayload(c *gin.Context, payload []byte) error {
	if c == nil {
		return nil
	}
	value, ok := c.Get(userStreamPacerKey)
	if !ok {
		return nil
	}
	pacer, ok := value.(*UserStreamPacer)
	if !ok || pacer == nil {
		return nil
	}
	return pacer.PacePayload(c.Request.Context(), payload)
}

func GetUserStreamPacer(c *gin.Context) *UserStreamPacer {
	if c == nil {
		return nil
	}
	value, ok := c.Get(userStreamPacerKey)
	if !ok {
		return nil
	}
	pacer, _ := value.(*UserStreamPacer)
	return pacer
}

func PaceUserStreamPayloadWithPacer(ctx context.Context, pacer *UserStreamPacer, payload []byte) error {
	if pacer == nil {
		return nil
	}
	return pacer.PacePayload(ctx, payload)
}

func IsUserStreamPacing(c *gin.Context) bool {
	if c == nil {
		return false
	}
	value, ok := c.Get(userStreamPacerKey)
	if !ok {
		return false
	}
	pacer, ok := value.(*UserStreamPacer)
	return ok && pacer != nil && pacer.pacingCounter().Load() > 0
}

func newUserRateLimitError(c *gin.Context, key string) *hosttypes.NewAPIError {
	return hosttypes.NewErrorWithStatusCode(
		errors.New(i18n.T(c, key)),
		hosttypes.ErrorCode("rate_limit_exceeded"),
		http.StatusTooManyRequests,
		hosttypes.ErrOptionWithSkipRetry(),
	)
}

func newConcurrencyLimitError(c *gin.Context) *hosttypes.NewAPIError {
	return newUserRateLimitError(c, i18n.MsgRateLimitConcurrencyExceeded)
}

func checkUserRPM(ctx context.Context, userID, limit int) (bool, error) {
	if limit <= 0 {
		return true, nil
	}
	client, enabled := getUserRateLimitRedisClient()
	if !enabled {
		return true, errors.New("redis disabled")
	}
	now, err := client.Time(ctx).Result()
	if err != nil {
		return true, err
	}
	key := fmt.Sprintf("user_rate_limit:rpm:%d:%d", userID, now.Unix()/60)
	pipe := client.TxPipeline()
	count := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, 120*time.Second)
	if _, err := pipe.Exec(ctx); err != nil {
		return true, err
	}
	return count.Val() <= int64(limit), nil
}

func checkGroupRPM(ctx context.Context, group string, limit int) (bool, error) {
	if limit <= 0 || strings.TrimSpace(group) == "" {
		return true, nil
	}
	client, enabled := getUserRateLimitRedisClient()
	if !enabled {
		return true, errors.New("redis disabled")
	}
	now, err := client.Time(ctx).Result()
	if err != nil {
		return true, err
	}
	key := groupRPMKey(group, now.Unix()/60)
	pipe := client.TxPipeline()
	count := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, 120*time.Second)
	if _, err := pipe.Exec(ctx); err != nil {
		return true, err
	}
	return count.Val() <= int64(limit), nil
}

func groupRPMKey(group string, minute int64) string {
	return fmt.Sprintf("group_rate_limit:rpm:%s:%d", groupRateLimitKeyID(group), minute)
}

func userConcurrencyActiveKey(userID int) string {
	return fmt.Sprintf("user_rate_limit:concurrency:%s:active:%d", userGroupConcurrencyHashTag, userID)
}

func userConcurrencyWaitingKey(userID int) string {
	return fmt.Sprintf("user_rate_limit:concurrency:%s:waiting:%d", userGroupConcurrencyHashTag, userID)
}

func groupConcurrencyActiveKey(group string) string {
	return "group_rate_limit:concurrency:" + userGroupConcurrencyHashTag + ":active:" + groupRateLimitKeyID(group)
}

func globalConcurrencyActiveKey() string {
	return "user_rate_limit:concurrency:" + userGroupConcurrencyHashTag + ":active:all"
}

func groupConcurrencyWaitingKey(group string) string {
	return "group_rate_limit:concurrency:" + userGroupConcurrencyHashTag + ":waiting:" + groupRateLimitKeyID(group)
}

func groupRateLimitKeyID(group string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(group))))
}

func concurrencyKeys(policy UserRateLimitPolicy) []string {
	return []string{
		userConcurrencyActiveKey(policy.UserID),
		userConcurrencyWaitingKey(policy.UserID),
		groupConcurrencyActiveKey(policy.Group),
		groupConcurrencyWaitingKey(policy.Group),
		globalConcurrencyActiveKey(),
	}
}

func acquireUserConcurrency(c *gin.Context, userID, limit int, options UserConcurrencyWaitOptions, observation *UserRateLimitObservation, config userConcurrencyConfig) (*UserConcurrencyLease, *hosttypes.NewAPIError) {
	return acquireRequestConcurrency(c, UserRateLimitPolicy{UserID: userID, ConcurrencyLimit: limit}, options, observation, config)
}

func acquireRequestConcurrency(c *gin.Context, policy UserRateLimitPolicy, options UserConcurrencyWaitOptions, observation *UserRateLimitObservation, config userConcurrencyConfig) (*UserConcurrencyLease, *hosttypes.NewAPIError) {
	if policy.UserID <= 0 {
		return nil, nil
	}
	client, enabled := getUserRateLimitRedisClient()
	if !enabled {
		observation.noteRedisFailOpen("concurrency")
		logger.LogWarn(c, fmt.Sprintf("concurrency limiter failed open: user=%d group=%s request=%s redis disabled", policy.UserID, policy.Group, c.GetString(common.RequestIdKey)))
		return nil, nil
	}
	if config.groupWaitingLimit <= 0 {
		config.groupWaitingLimit = groupConcurrencyWaitingLimit
	}
	requestID := c.GetString(common.RequestIdKey)
	leaseID := common.NewRequestId()
	start := time.Now()
	deadline := start.Add(config.waitTimeout)
	poll := config.initialPoll
	queued := false
	waitedOnUser := false
	waitedOnGroup := false
	var heartbeat <-chan time.Time
	var heartbeatTicker *time.Ticker
	if options.Heartbeat != nil {
		heartbeatTicker = time.NewTicker(config.heartbeat)
		defer heartbeatTicker.Stop()
		heartbeat = heartbeatTicker.C
	}
	for {
		if queued && !time.Now().Before(deadline) {
			removeConcurrencyAttempt(policy, leaseID)
			noteConcurrencyQueueWait(observation, start, waitedOnUser, waitedOnGroup)
			observation.noteRejectedLayer(concurrencyRejectedLayer(waitedOnUser, waitedOnGroup))
			return nil, newConcurrencyLimitError(c)
		}
		result, err := client.Eval(c.Request.Context(), `
	local now = redis.call('TIME')
	local now_ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
	local user_limit = tonumber(ARGV[2])
	local group_limit = tonumber(ARGV[3])
	local lease_ttl = tonumber(ARGV[4])
	local wait_ttl = tonumber(ARGV[5])
	local user_enabled = user_limit > 0
	local group_enabled = group_limit > 0
	redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now_ms - lease_ttl)
	if user_enabled then redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now_ms - wait_ttl) end
	if group_enabled then
	  redis.call('ZREMRANGEBYSCORE', KEYS[3], '-inf', now_ms - lease_ttl)
	  redis.call('ZREMRANGEBYSCORE', KEYS[4], '-inf', now_ms - wait_ttl)
	end
	local user_active = redis.call('ZSCORE', KEYS[1], ARGV[1])
	local group_active = (not group_enabled) or redis.call('ZSCORE', KEYS[3], ARGV[1])
		if user_active and group_active then
		  redis.call('ZADD', KEYS[5], now_ms, ARGV[1])
		  redis.call('PEXPIRE', KEYS[5], lease_ttl * 2)
		  return {1, 0, 0}
		end
	if user_enabled and user_active then redis.call('ZREM', KEYS[1], ARGV[1]) end
	if group_enabled and group_active then redis.call('ZREM', KEYS[3], ARGV[1]) end
	local user_blocked = user_enabled and redis.call('ZCARD', KEYS[1]) >= user_limit
	local group_blocked = group_enabled and redis.call('ZCARD', KEYS[3]) >= group_limit
	if not user_blocked and not group_blocked then
	  redis.call('ZADD', KEYS[1], now_ms, ARGV[1])
	  if user_enabled then redis.call('ZREM', KEYS[2], ARGV[1]) end
	  redis.call('PEXPIRE', KEYS[1], lease_ttl * 2)
		  redis.call('ZADD', KEYS[5], now_ms, ARGV[1])
		  redis.call('PEXPIRE', KEYS[5], lease_ttl * 2)
	  if group_enabled then
	    redis.call('ZADD', KEYS[3], now_ms, ARGV[1])
	    redis.call('ZREM', KEYS[4], ARGV[1])
	    redis.call('PEXPIRE', KEYS[3], lease_ttl * 2)
	  end
	  return {1, 0, 0}
	end
	local user_waiting = (not user_enabled) or redis.call('ZSCORE', KEYS[2], ARGV[1])
	local group_waiting = (not group_enabled) or redis.call('ZSCORE', KEYS[4], ARGV[1])
	if (user_enabled and not user_waiting and redis.call('ZCARD', KEYS[2]) >= tonumber(ARGV[6])) or
	   (group_enabled and not group_waiting and redis.call('ZCARD', KEYS[4]) >= tonumber(ARGV[7])) then
	  return {-1, user_blocked and 1 or 0, group_blocked and 1 or 0}
	end
	if user_enabled then
	  redis.call('ZADD', KEYS[2], now_ms, ARGV[1])
	  redis.call('PEXPIRE', KEYS[2], wait_ttl * 2)
	end
	if group_enabled then
	  redis.call('ZADD', KEYS[4], now_ms, ARGV[1])
	  redis.call('PEXPIRE', KEYS[4], wait_ttl * 2)
	end
	return {0, user_blocked and 1 or 0, group_blocked and 1 or 0}`, concurrencyKeys(policy),
			leaseID, policy.ConcurrencyLimit, policy.SharedConcurrencyLimit, config.leaseTTL.Milliseconds(), config.waitTimeout.Milliseconds(), config.waitingLimit, config.groupWaitingLimit).Int64Slice()
		if err != nil {
			if c.Request.Context().Err() != nil {
				removeConcurrencyAttempt(policy, leaseID)
				return nil, hosttypes.NewError(c.Request.Context().Err(), hosttypes.ErrorCodeClientDisconnected, hosttypes.ErrOptionWithSkipRetry())
			}
			observation.noteRedisFailOpen("concurrency")
			removeConcurrencyAttempt(policy, leaseID)
			logger.LogWarn(c, fmt.Sprintf("concurrency limiter failed open: user=%d group=%s request=%s error=%s", policy.UserID, policy.Group, requestID, err.Error()))
			return nil, nil
		}
		if len(result) != 3 {
			observation.noteRedisFailOpen("concurrency")
			removeConcurrencyAttempt(policy, leaseID)
			logger.LogWarn(c, fmt.Sprintf("concurrency limiter failed open: user=%d group=%s request=%s invalid Redis response", policy.UserID, policy.Group, requestID))
			return nil, nil
		}
		waitedOnUser = waitedOnUser || result[1] == 1
		waitedOnGroup = waitedOnGroup || result[2] == 1
		switch result[0] {
		case 1:
			if queued {
				noteConcurrencyQueueWait(observation, start, waitedOnUser, waitedOnGroup)
			}
			lease := &UserConcurrencyLease{
				policy: policy, leaseID: leaseID, requestID: requestID,
				leaseTTL: config.leaseTTL, renewEvery: config.renewEvery,
				stop: make(chan struct{}), done: make(chan struct{}),
			}
			lease.startRenewal(c, observation)
			return lease, nil
		case -1:
			removeConcurrencyAttempt(policy, leaseID)
			observation.noteRejectedLayer(concurrencyRejectedLayer(result[1] == 1, result[2] == 1))
			return nil, newConcurrencyLimitError(c)
		}
		queued = true

		remaining := time.Until(deadline)
		if remaining <= 0 {
			removeConcurrencyAttempt(policy, leaseID)
			noteConcurrencyQueueWait(observation, start, waitedOnUser, waitedOnGroup)
			observation.noteRejectedLayer(concurrencyRejectedLayer(waitedOnUser, waitedOnGroup))
			return nil, newConcurrencyLimitError(c)
		}
		wait := poll
		if wait > remaining {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
			if poll < config.maximumPoll {
				poll *= 2
				if poll > config.maximumPoll {
					poll = config.maximumPoll
				}
			}
		case <-heartbeat:
			if !timer.Stop() {
				<-timer.C
			}
			if err := options.Heartbeat(); err != nil {
				removeConcurrencyAttempt(policy, leaseID)
				return nil, hosttypes.NewError(err, hosttypes.ErrorCodeClientDisconnected, hosttypes.ErrOptionWithSkipRetry())
			}
		case <-c.Request.Context().Done():
			if !timer.Stop() {
				<-timer.C
			}
			removeConcurrencyAttempt(policy, leaseID)
			return nil, hosttypes.NewError(c.Request.Context().Err(), hosttypes.ErrorCodeClientDisconnected, hosttypes.ErrOptionWithSkipRetry())
		}
	}
}

func noteConcurrencyQueueWait(observation *UserRateLimitObservation, start time.Time, user, group bool) {
	wait := time.Since(start)
	var userWait time.Duration
	var groupWait time.Duration
	if user {
		userWait = wait
	}
	if group {
		groupWait = wait
	}
	observation.noteQueueWait(userWait, groupWait)
}

func concurrencyRejectedLayer(user, group bool) string {
	switch {
	case user && group:
		return "individual_and_group_shared_concurrency"
	case group:
		return "group_shared_concurrency"
	default:
		return "individual_concurrency"
	}
}

func removeUserConcurrencyWaiter(userID int, leaseID string) {
	removeConcurrencyAttempt(UserRateLimitPolicy{UserID: userID, ConcurrencyLimit: 1}, leaseID)
}

// removeConcurrencyAttempt clears queued state and any lease a Redis command
// may have committed before its response was lost.
func removeConcurrencyAttempt(policy UserRateLimitPolicy, leaseID string) {
	client, enabled := getUserRateLimitRedisClient()
	if !enabled || leaseID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Eval(ctx, `
	redis.call('ZREM', KEYS[1], ARGV[1])
	if tonumber(ARGV[2]) == 1 then redis.call('ZREM', KEYS[2], ARGV[1]) end
	if tonumber(ARGV[3]) == 1 then
	  redis.call('ZREM', KEYS[3], ARGV[1])
	  redis.call('ZREM', KEYS[4], ARGV[1])
	end
	redis.call('ZREM', KEYS[5], ARGV[1])
	return 1`, concurrencyKeys(policy), leaseID, boolInt(policy.ConcurrencyLimit > 0), boolInt(policy.SharedConcurrencyLimit > 0)).Err(); err != nil {
		common.SysError(fmt.Sprintf("failed to remove concurrency attempt: user=%d group=%s error=%s", policy.UserID, policy.Group, err.Error()))
	}
}

type streamRateWaiter interface {
	WaitN(context.Context, int) error
}

type streamRateWaiterFunc func(context.Context, int) error

func (f streamRateWaiterFunc) WaitN(ctx context.Context, tokens int) error {
	return f(ctx, tokens)
}

type firstTokenDelayWaiter struct {
	deadline time.Time
	now      func() time.Time
	wait     func(context.Context, time.Duration) error
}

func (w *firstTokenDelayWaiter) WaitN(ctx context.Context, _ int) error {
	if w == nil {
		return nil
	}
	now := time.Now
	if w.now != nil {
		now = w.now
	}
	remaining := w.deadline.Sub(now())
	if remaining <= 0 {
		return nil
	}
	wait := waitForContext
	if w.wait != nil {
		wait = w.wait
	}
	return wait(ctx, remaining)
}

func waitForContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
