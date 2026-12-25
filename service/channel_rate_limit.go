package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	channelConcurrencyLeaseTTL    = 60 * time.Second
	channelConcurrencyRenewEvery  = 20 * time.Second
	channelAdmissionWaitTTL       = 5 * time.Minute
	channelAdmissionMetricsTTL    = 7 * 24 * time.Hour
	channelAdmissionInitialPoll   = 100 * time.Millisecond
	channelAdmissionMaximumPoll   = time.Second
	channelAdmissionMaximumPrunes = 64
)

type channelRateLimitRedisSource struct {
	client  *redis.Client
	enabled bool
}

var channelRateLimitRedisOverride atomic.Pointer[channelRateLimitRedisSource]

func getChannelRateLimitRedisClient() (*redis.Client, bool) {
	if override := channelRateLimitRedisOverride.Load(); override != nil {
		return override.client, override.enabled && override.client != nil
	}
	client := common.RDB
	return client, common.RedisEnabled && client != nil
}

type ChannelRateLimitGuard struct {
	channelID  int
	scopeKey   string
	userId     int
	leaseID    string
	requestID  string
	leaseTTL   time.Duration
	renewEvery time.Duration
	totalLease bool
	userLease  bool
	// childActiveLease tracks the nested channel active set, which is written
	// for either a child-wide cap or a child per-user concurrency cap.
	childActiveLease bool
	childUserLease   bool
	modelLease       bool
	modelName        string
	observation      *ChannelRateLimitObservation
	stop             chan struct{}
	done             chan struct{}
	releaseOnce      sync.Once
}

type ChannelRateLimitOptions struct {
	WaitTimeout    time.Duration
	Heartbeat      func() error
	RefreshChannel func() (*model.Channel, error)
	NoWait         bool
}

func channelAdmissionConfig(channel *model.Channel) dto.ChannelAdmissionControl {
	settings := dto.ChannelOtherSettings{}
	if channel != nil && channel.OtherSettings != "" {
		if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
			return (dto.ChannelAdmissionControl{}).Normalized()
		}
	}
	if settings.AdmissionControl == nil {
		return (dto.ChannelAdmissionControl{}).Normalized()
	}
	return settings.AdmissionControl.Normalized()
}

func TryAcquireChannelRateLimit(c *gin.Context, channel *model.Channel) (*ChannelRateLimitGuard, bool) {
	return AcquireChannelRateLimit(c, channel, ChannelRateLimitOptions{NoWait: true})
}

// channelRateLimitLayer is one layer of the effective rate-limit policy for a
// single request. An aggregate member has both an aggregate layer (shared by
// every child) and its own layer (a cap scoped to this child); a standalone
// channel only has its own layer.
type channelRateLimitLayer struct {
	RPMLimit              int
	ConcurrencyLimit      int
	UserRPMLimit          int
	UserConcurrencyLimit  int
	Priority              int
	UserConcurrencyLimits map[int]int
	ModelConcurrencyLimit int
	Enabled               bool
}

func newChannelRateLimitLayer(rpmLimit, concurrencyLimit int, limits model.ChannelUserRateLimits, modelConcurrencyLimit, userId int) channelRateLimitLayer {
	layer := channelRateLimitLayer{
		RPMLimit:              rpmLimit,
		ConcurrencyLimit:      concurrencyLimit,
		UserConcurrencyLimits: make(map[int]int, len(limits)),
		ModelConcurrencyLimit: modelConcurrencyLimit,
	}
	if override, ok := limits.ForUser(userId); ok {
		layer.UserRPMLimit = configuredLimit(override.RPMLimit)
		layer.UserConcurrencyLimit = configuredLimit(override.ConcurrencyLimit)
		layer.Priority = override.Priority
	}
	for _, override := range limits {
		layer.UserConcurrencyLimits[override.UserId] = configuredLimit(override.ConcurrencyLimit)
	}
	layer.Enabled = rpmLimit > 0 || concurrencyLimit > 0 || layer.UserRPMLimit > 0 || layer.UserConcurrencyLimit > 0 || modelConcurrencyLimit > 0
	return layer
}

func configuredModelConcurrencyLimit(channel *model.Channel, modelName string) int {
	if channel == nil || modelName == "" {
		return 0
	}
	for _, limit := range channel.GetOtherSettings().ModelConcurrencyLimits {
		if limit.ModelName == modelName {
			return limit.ConcurrencyLimit
		}
	}
	return 0
}

// channelRateLimitLayers splits the channel's effective limits into the
// aggregate layer (the shared total of its aggregate) and the channel's own
// layer. Both apply to a request; neither replaces the other. A standalone
// channel keeps its limits entirely on the aggregate layer, which is the
// primary counter scope for it, so existing channel-only behaviour is
// unchanged; only an aggregate member gains a distinct child layer.
func channelRateLimitLayers(channel *model.Channel, userId int, modelName string) (aggregateLayer, ownLayer channelRateLimitLayer) {
	// Always build fully initialized layers: their concurrency maps must
	// marshal as {} rather than null so the Lua script can index them.
	if channel.AggregateId == nil || *channel.AggregateId <= 0 {
		return newChannelRateLimitLayer(configuredLimit(channel.RpmLimit), configuredLimit(channel.ConcurrencyLimit), channel.UserRateLimits, configuredModelConcurrencyLimit(channel, modelName), userId),
			newChannelRateLimitLayer(0, 0, nil, 0, userId)
	}
	ownLayer = newChannelRateLimitLayer(configuredLimit(channel.RpmLimit), configuredLimit(channel.ConcurrencyLimit), channel.UserRateLimits, configuredModelConcurrencyLimit(channel, modelName), userId)
	aggregateLayer = newChannelRateLimitLayer(0, 0, nil, 0, userId)
	if policy := channel.AggregateRateLimits; policy != nil {
		aggregateLayer = newChannelRateLimitLayer(policy.RPMLimit, policy.ConcurrencyLimit, policy.UserRateLimits, 0, userId)
	}
	return aggregateLayer, ownLayer
}

func AcquireChannelRateLimit(c *gin.Context, channel *model.Channel, options ChannelRateLimitOptions) (*ChannelRateLimitGuard, bool) {
	if c == nil || channel == nil || channel.Id <= 0 {
		return nil, true
	}
	userId := c.GetInt("id")
	modelName := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	aggregateLayer, ownLayer := channelRateLimitLayers(channel, userId, modelName)
	if !aggregateLayer.Enabled && !ownLayer.Enabled {
		return nil, true
	}

	observation := channelRateLimitObservation(c)
	snapshot := channelRateLimitSnapshot{
		ChannelID:                channel.Id,
		UserId:                   userId,
		AggregateRPMLimit:        aggregateLayer.RPMLimit,
		AggregateConcurrency:     aggregateLayer.ConcurrencyLimit,
		AggregateUserRPMLimit:    aggregateLayer.UserRPMLimit,
		AggregateUserConcurrency: aggregateLayer.UserConcurrencyLimit,
		AggregatePriority:        aggregateLayer.Priority,
		ChannelRPMLimit:          ownLayer.RPMLimit,
		ChannelConcurrency:       ownLayer.ConcurrencyLimit,
		ChannelUserRPMLimit:      ownLayer.UserRPMLimit,
		ChannelUserConcurrency:   ownLayer.UserConcurrencyLimit,
		ChannelPriority:          ownLayer.Priority,
		ModelConcurrencyLimit:    max(aggregateLayer.ModelConcurrencyLimit, ownLayer.ModelConcurrencyLimit),
	}
	observation.noteSnapshot(snapshot)

	client, enabled := getChannelRateLimitRedisClient()
	if !enabled {
		observation.noteRedisFailOpen("acquire")
		logger.LogWarn(c, fmt.Sprintf("channel rate limiter failed open: channel=%d request=%s redis disabled", channel.Id, c.GetString(common.RequestIdKey)))
		return nil, true
	}

	policy := channelAdmissionConfig(channel)
	waitTimeout := time.Duration(policy.WaitTimeoutMs) * time.Millisecond
	if options.WaitTimeout > 0 && options.WaitTimeout < waitTimeout {
		waitTimeout = options.WaitTimeout
	}
	if options.NoWait {
		waitTimeout = 0
	}
	leaseID := common.NewRequestId()
	start := time.Now()
	deadline := start.Add(waitTimeout)
	poll := channelAdmissionInitialPoll
	queued := false
	queueMember := ""
	queuedScopeKey := ""
	refreshWarned := false
	var heartbeat <-chan time.Time
	var heartbeatTicker *time.Ticker
	if options.Heartbeat != nil && waitTimeout > 0 {
		heartbeatTicker = time.NewTicker(time.Duration(policy.HeartbeatIntervalMs) * time.Millisecond)
		defer heartbeatTicker.Stop()
		heartbeat = heartbeatTicker.C
	}
	for {
		if queued && !time.Now().Before(deadline) {
			removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "timeout")
			setChannelAdmissionRetryAfter(c, policy)
			observation.noteQueueWait(time.Since(start))
			observation.noteRejected(channel.Id, userId, "concurrency", "queue_timeout")
			return nil, false
		}
		currentChannel := channel
		if queued && options.RefreshChannel != nil {
			refreshedChannel, refreshErr := options.RefreshChannel()
			if refreshErr == nil && refreshedChannel != nil {
				currentChannel = refreshedChannel
			} else if !refreshWarned {
				errText := "channel no longer exists"
				if refreshErr != nil {
					errText = refreshErr.Error()
				}
				logger.LogWarn(c, fmt.Sprintf("channel concurrency refresh failed while queued; using selected snapshot: channel=%d request=%s error=%s", channel.Id, c.GetString(common.RequestIdKey), errText))
				refreshWarned = true
			}
		}
		currentAggregateLayer, currentOwnLayer := channelRateLimitLayers(currentChannel, userId, modelName)
		// A queued request whose channel moved to another aggregate (or was
		// detached) must abandon the old queue; otherwise it would hold a stale
		// entry until the wait TTL and be audited against the wrong scope.
		currentScopeKey := channelRateLimitScopeKey(currentChannel)
		if queued && queuedScopeKey != "" && currentScopeKey != queuedScopeKey {
			removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "scope_changed")
			queueMember = ""
			queuedScopeKey = currentScopeKey
		}
		userConcurrencyLimitsJSON, marshalErr := common.Marshal(currentAggregateLayer.UserConcurrencyLimits)
		if marshalErr != nil {
			common.SysError(fmt.Sprintf("failed to encode channel user concurrency limits: channel=%d error=%v", channel.Id, marshalErr))
			return nil, true
		}
		ownUserConcurrencyLimitsJSON, marshalErr := common.Marshal(currentOwnLayer.UserConcurrencyLimits)
		if marshalErr != nil {
			common.SysError(fmt.Sprintf("failed to encode channel own user concurrency limits: channel=%d error=%v", channel.Id, marshalErr))
			return nil, true
		}
		ctx := c.Request.Context()
		modelConcurrencyLimit := max(currentAggregateLayer.ModelConcurrencyLimit, currentOwnLayer.ModelConcurrencyLimit)
		resultValue, err := client.Eval(ctx, channelAdmissionAcquireScript, channelRateLimitKeysForAcquire(currentChannel, userId, modelName),
			leaseID, currentAggregateLayer.RPMLimit, currentAggregateLayer.ConcurrencyLimit, currentAggregateLayer.UserRPMLimit, currentAggregateLayer.UserConcurrencyLimit,
			channelConcurrencyLeaseTTL.Milliseconds(), currentAggregateLayer.Priority, userId,
			policy.MaxWaitingTotal, policy.MaxWaitingPerUser, channelAdmissionWaitTTL.Milliseconds(),
			policy.SoupMode, *policy.SoupAfterMs, policy.SoupIntervalMs, policy.SoupRatioPercent,
			boolInt(options.NoWait), "channel_rate_limit:{"+currentScopeKey+"}", channelAdmissionMetricsTTL.Milliseconds(), channelAdmissionMaximumPrunes, string(userConcurrencyLimitsJSON),
			channel.Id, currentOwnLayer.RPMLimit, currentOwnLayer.ConcurrencyLimit, currentOwnLayer.UserRPMLimit, currentOwnLayer.UserConcurrencyLimit,
			currentOwnLayer.Priority, string(ownUserConcurrencyLimitsJSON), modelConcurrencyLimit).Result()
		result, validResult := resultValue.([]any)
		if err != nil || !validResult || len(result) != 7 {
			if ctx.Err() != nil {
				if queued {
					removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "cancelled")
				}
				return nil, false
			}
			observation.noteRedisFailOpen("acquire")
			if queued {
				removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "redis_error")
			}
			errText := "invalid Redis response"
			if err != nil {
				errText = err.Error()
			}
			logger.LogWarn(c, fmt.Sprintf("channel rate limiter failed open: channel=%d request=%s error=%s", channel.Id, c.GetString(common.RequestIdKey), errText))
			return nil, true
		}
		queueMember = channelAdmissionResultString(result, 5)
		blockedMask := channelAdmissionResultInt(result, 6)
		noteMaskedRPMRejections(observation, channel.Id, userId, blockedMask)
		switch channelAdmissionResultInt(result, 0) {
		case 1:
			guard := &ChannelRateLimitGuard{
				channelID:        channel.Id,
				scopeKey:         currentScopeKey,
				userId:           userId,
				requestID:        c.GetString(common.RequestIdKey),
				leaseTTL:         channelConcurrencyLeaseTTL,
				renewEvery:       channelConcurrencyRenewEvery,
				totalLease:       currentAggregateLayer.ConcurrencyLimit > 0 || currentAggregateLayer.UserConcurrencyLimit > 0,
				userLease:        currentAggregateLayer.UserConcurrencyLimit > 0,
				childActiveLease: currentOwnLayer.ConcurrencyLimit > 0 || currentOwnLayer.UserConcurrencyLimit > 0,
				childUserLease:   currentOwnLayer.UserConcurrencyLimit > 0,
				modelLease:       modelConcurrencyLimit > 0,
				modelName:        modelName,
				observation:      observation,
			}
			if guard.totalLease || guard.childActiveLease || guard.modelLease {
				guard.leaseID = leaseID
				guard.stop = make(chan struct{})
				guard.done = make(chan struct{})
				observation.noteLeaseAcquired()
				guard.startRenewal(c)
			}
			if queued {
				observation.noteQueueWait(time.Since(start))
			}
			if channelAdmissionResultInt(result, 1) == 2 {
				observation.noteSoupGrant()
			}
			return guard, true
		case -1:
			if queued {
				removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "rpm")
			}
			return nil, false
		case -2:
			setChannelAdmissionRetryAfter(c, policy)
			observation.noteRejected(channel.Id, userId, "concurrency", "queue_full")
			return nil, false
		case -3:
			if queued {
				removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "model_concurrency")
			}
			observation.noteRejectedInScope(channel.Id, userId, "concurrency", "model", "model")
			return nil, false
		case 0:
			if options.NoWait {
				if blockedMask&channelRateLimitMaskChildConcurrency != 0 {
					observation.noteRejectedInScope(channel.Id, userId, "concurrency", "total", "channel")
				} else {
					observation.noteRejected(channel.Id, userId, "concurrency", "total")
				}
				return nil, false
			}
			queued = true
			queuedScopeKey = currentScopeKey
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "timeout")
			setChannelAdmissionRetryAfter(c, policy)
			observation.noteQueueWait(time.Since(start))
			observation.noteRejected(channel.Id, userId, "concurrency", "queue_timeout")
			return nil, false
		}
		wait := min(poll, remaining)
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
			poll = min(poll*2, channelAdmissionMaximumPoll)
		case <-heartbeat:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			if err := options.Heartbeat(); err != nil {
				removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "cancelled")
				return nil, false
			}
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			removeChannelAdmissionWaiter(client, channel, userId, leaseID, queueMember, "cancelled")
			return nil, false
		}
	}
}

func setChannelAdmissionRetryAfter(c *gin.Context, policy dto.ChannelAdmissionControl) {
	if c != nil {
		c.Header("Retry-After", strconv.Itoa(policy.RetryAfterSeconds))
	}
}

func (g *ChannelRateLimitGuard) Release() {
	if g == nil || g.leaseID == "" {
		return
	}
	g.releaseOnce.Do(func() {
		close(g.stop)
		<-g.done
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		client, enabled := getChannelRateLimitRedisClient()
		if !enabled {
			g.observation.noteRedisFailOpen("release")
			return
		}
		if err := client.Eval(ctx, `
if tonumber(ARGV[2]) == 1 then redis.call('ZREM', KEYS[1], ARGV[1]) end
if tonumber(ARGV[3]) == 1 then redis.call('ZREM', KEYS[2], ARGV[1]) end
redis.call('HDEL', KEYS[3], ARGV[1])
if tonumber(ARGV[4]) == 1 then redis.call('ZREM', KEYS[4], ARGV[1]) end
if tonumber(ARGV[5]) == 1 then redis.call('ZREM', KEYS[5], ARGV[1]) end
redis.call('HDEL', KEYS[6], ARGV[1])
if tonumber(ARGV[6]) == 1 then redis.call('ZREM', KEYS[7], ARGV[1]) end
return 1`, channelRateLimitReleaseKeysForGuard(g), g.leaseID, boolInt(g.totalLease), boolInt(g.userLease), boolInt(g.childActiveLease), boolInt(g.childUserLease), boolInt(g.modelLease)).Err(); err != nil {
			g.observation.noteRedisFailOpen("release")
			common.SysError(fmt.Sprintf("failed to release channel concurrency lease: channel=%d user=%d request=%s error=%s", g.channelID, g.userId, g.requestID, err.Error()))
			return
		}
		g.observation.noteLeaseReleased()
	})
}

func (g *ChannelRateLimitGuard) startRenewal(c *gin.Context) {
	startRateLimitLeaseRenewal(g.stop, g.done, g.renewEvery, func() {
		client, enabled := getChannelRateLimitRedisClient()
		if !enabled {
			g.observation.noteRedisFailOpen("renew")
			logger.LogWarn(c, fmt.Sprintf("channel concurrency renewal failed open: channel=%d request=%s redis disabled", g.channelID, g.requestID))
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		result, err := client.Eval(ctx, `
if tonumber(ARGV[3]) == 1 and not redis.call('ZSCORE', KEYS[1], ARGV[1]) then return 0 end
if tonumber(ARGV[4]) == 1 and not redis.call('ZSCORE', KEYS[2], ARGV[1]) then return 0 end
if tonumber(ARGV[5]) == 1 and not redis.call('ZSCORE', KEYS[4], ARGV[1]) then return 0 end
if tonumber(ARGV[6]) == 1 and not redis.call('ZSCORE', KEYS[5], ARGV[1]) then return 0 end
	if tonumber(ARGV[7]) == 1 and not redis.call('ZSCORE', KEYS[7], ARGV[1]) then return 0 end
local now = redis.call('TIME')
local now_ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
if tonumber(ARGV[3]) == 1 then
  redis.call('ZADD', KEYS[1], now_ms, ARGV[1])
  redis.call('PEXPIRE', KEYS[1], tonumber(ARGV[2]) * 2)
end
if tonumber(ARGV[4]) == 1 then
  redis.call('ZADD', KEYS[2], now_ms, ARGV[1])
  redis.call('PEXPIRE', KEYS[2], tonumber(ARGV[2]) * 2)
end
if tonumber(ARGV[5]) == 1 then
  redis.call('ZADD', KEYS[4], now_ms, ARGV[1])
  redis.call('PEXPIRE', KEYS[4], tonumber(ARGV[2]) * 2)
end
if tonumber(ARGV[6]) == 1 then
  redis.call('ZADD', KEYS[5], now_ms, ARGV[1])
  redis.call('PEXPIRE', KEYS[5], tonumber(ARGV[2]) * 2)
end
	if tonumber(ARGV[7]) == 1 then
	  redis.call('ZADD', KEYS[7], now_ms, ARGV[1])
	  redis.call('PEXPIRE', KEYS[7], tonumber(ARGV[2]) * 2)
	end
	return 1`, channelRateLimitReleaseKeysForGuard(g), g.leaseID, g.leaseTTL.Milliseconds(), boolInt(g.totalLease), boolInt(g.userLease), boolInt(g.childActiveLease), boolInt(g.childUserLease), boolInt(g.modelLease)).Int()
		cancel()
		if err != nil || result != 1 {
			g.observation.noteRedisFailOpen("renew")
			errText := "lease missing"
			if err != nil {
				errText = err.Error()
			}
			logger.LogWarn(c, fmt.Sprintf("channel concurrency renewal failed open: channel=%d request=%s error=%s", g.channelID, g.requestID, errText))
			return
		}
		g.observation.noteLeaseRenewed()
	})
}

func NewChannelRateLimitError(c *gin.Context) *hosttypes.NewAPIError {
	key := i18n.MsgChannelUpstreamSaturated
	if c != nil {
		if value, ok := c.Get(channelRateLimitObservationKey); ok {
			if observation, valid := value.(*ChannelRateLimitObservation); valid && observation != nil {
				switch observation.rejectionLayer() {
				case "rpm":
					key = i18n.MsgRateLimitRPMExceeded
				case "concurrency":
					key = i18n.MsgRateLimitConcurrencyExceeded
				}
			}
		}
	}
	return hosttypes.NewErrorWithStatusCode(
		errors.New(i18n.T(c, key)),
		hosttypes.ErrorCode("rate_limit_exceeded"),
		http.StatusTooManyRequests,
		hosttypes.ErrOptionWithSkipRetry(),
	)
}

func channelRateLimitKeys(channelID, userId int) []string {
	return channelRateLimitKeysForScope(channelRateLimitScopeKeyForID(channelID), userId)
}

func channelRateLimitKeysForChannel(channel *model.Channel, userId int) []string {
	if channel == nil {
		return nil
	}
	return channelRateLimitKeysForScope(channelRateLimitScopeKey(channel), userId)
}

func channelRateLimitKeysForScope(scopeKey string, userId int) []string {
	tag := "{" + scopeKey + "}"
	return []string{
		"channel_rate_limit:" + tag + ":rpm",
		"channel_rate_limit:" + tag + ":active",
		fmt.Sprintf("channel_rate_limit:%s:rpm:user:%d", tag, userId),
		fmt.Sprintf("channel_rate_limit:%s:active:user:%d", tag, userId),
		"channel_rate_limit:" + tag + ":waiting",
		"channel_rate_limit:" + tag + ":waiting:meta",
		fmt.Sprintf("channel_rate_limit:%s:waiting:user:%d", tag, userId),
		"channel_rate_limit:" + tag + ":lease:meta",
		"channel_rate_limit:" + tag + ":metrics:values",
		"channel_rate_limit:" + tag + ":metrics:index",
		"channel_rate_limit:" + tag + ":soup",
		"channel_rate_limit:" + tag + ":waiting:sequence",
		"channel_rate_limit:" + tag + ":rpm:users",
	}
}

func channelRateLimitActiveKeys(channelID, userId int) []string {
	return channelRateLimitActiveKeysForScope(channelRateLimitScopeKeyForID(channelID), userId)
}

func channelRateLimitActiveKeysForScope(scopeKey string, userId int) []string {
	tag := "{" + scopeKey + "}"
	return []string{
		"channel_rate_limit:" + tag + ":active",
		fmt.Sprintf("channel_rate_limit:%s:active:user:%d", tag, userId),
		"channel_rate_limit:" + tag + ":lease:meta",
	}
}

// channelRateLimitChildKeysForScope are the aggregate member's own limits when
// they apply on top of the shared aggregate total. They live under the same
// hash tag so a single Lua script can touch both layers atomically.
func channelRateLimitChildKeysForScope(scopeKey string, channelID, userId int) []string {
	tag := "{" + scopeKey + "}"
	return []string{
		fmt.Sprintf("channel_rate_limit:%s:channel:%d:rpm", tag, channelID),
		fmt.Sprintf("channel_rate_limit:%s:channel:%d:active", tag, channelID),
		fmt.Sprintf("channel_rate_limit:%s:channel:%d:rpm:user:%d", tag, channelID, userId),
		fmt.Sprintf("channel_rate_limit:%s:channel:%d:active:user:%d", tag, channelID, userId),
		fmt.Sprintf("channel_rate_limit:%s:channel:%d:lease:meta", tag, channelID),
		fmt.Sprintf("channel_rate_limit:%s:channel:%d:rpm:users", tag, channelID),
	}
}

// channelRateLimitKeysForAcquire returns the script key list: the 13 primary
// scope keys followed by the 6 nested child keys. The child keys are always
// present so the Lua script can index them unconditionally; a standalone
// channel simply never receives child limits and never touches them.
func channelRateLimitKeysForAcquire(channel *model.Channel, userId int, modelName string) []string {
	if channel == nil {
		return nil
	}
	scopeKey := channelRateLimitScopeKey(channel)
	keys := channelRateLimitKeysForScope(scopeKey, userId)
	keys = append(keys, channelRateLimitChildKeysForScope(scopeKey, channel.Id, userId)...)
	keys = append(keys, channelRateLimitModelKey(scopeKey, channel.Id, modelName))
	return keys
}

func channelRateLimitModelKey(scopeKey string, channelID int, modelName string) string {
	modelHash := sha256.Sum256([]byte(modelName))
	return fmt.Sprintf("channel_rate_limit:{%s}:channel:%d:active:model:%s", scopeKey, channelID, hex.EncodeToString(modelHash[:]))
}

func channelConcurrencyKey(channelID int) string {
	return channelRateLimitActiveKeys(channelID, 0)[0]
}

func channelRateLimitScopeKey(channel *model.Channel) string {
	if channel != nil && channel.AggregateId != nil && *channel.AggregateId > 0 {
		return fmt.Sprintf("aggregate:%d", *channel.AggregateId)
	}
	if channel == nil {
		return "channel:0"
	}
	return channelRateLimitScopeKeyForID(channel.Id)
}

func channelRateLimitScopeKeyForID(channelID int) string {
	return fmt.Sprintf("channel:%d", channelID)
}

func (g *ChannelRateLimitGuard) rateLimitScopeKey() string {
	if g.scopeKey != "" {
		return g.scopeKey
	}
	return channelRateLimitScopeKeyForID(g.channelID)
}

// channelRateLimitReleaseKeysForGuard returns the 6 keys a release/renew needs:
// aggregate active, aggregate user active, aggregate lease meta, and the three
// child equivalents. When the guard holds no child lease the last three are
// still listed so every script call has a stable key count.
func channelRateLimitReleaseKeysForGuard(g *ChannelRateLimitGuard) []string {
	if g == nil {
		return nil
	}
	scopeKey := g.rateLimitScopeKey()
	childKeys := channelRateLimitChildKeysForScope(scopeKey, g.channelID, g.userId)
	keys := channelRateLimitActiveKeysForScope(scopeKey, g.userId)
	keys = append(keys, childKeys[1], childKeys[3], childKeys[4])
	return append(keys, channelRateLimitModelKey(scopeKey, g.channelID, g.modelName))
}
