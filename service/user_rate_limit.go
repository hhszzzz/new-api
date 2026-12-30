package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/group_rate_limit_setting"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	userRateLimitObservationKey = "user_rate_limit_observation"
	userStreamPacerKey          = "user_stream_pacer"
	userGroupConcurrencyHashTag = "{user_group_concurrency}"

	userConcurrencyLeaseTTL      = 60 * time.Second
	userConcurrencyRenewEvery    = 20 * time.Second
	userConcurrencyWaitTimeout   = 30 * time.Second
	userConcurrencyHeartbeat     = 5 * time.Second
	userConcurrencyInitialPoll   = 100 * time.Millisecond
	userConcurrencyMaximumPoll   = time.Second
	userConcurrencyWaitingLimit  = 20
	groupConcurrencyWaitingLimit = 100
)

type userRateLimitRedisSource struct {
	client  *redis.Client
	enabled bool
}

var userRateLimitRedisOverride atomic.Pointer[userRateLimitRedisSource]

func getUserRateLimitRedisClient() (*redis.Client, bool) {
	if override := userRateLimitRedisOverride.Load(); override != nil {
		return override.client, override.enabled && override.client != nil
	}
	client := common.RDB
	return client, common.RedisEnabled && client != nil
}

type UserRateLimitPolicy struct {
	UserID int
	Group  string

	UserRPMLimit          int
	UserConcurrencyLimit  int
	UserStreamTPSLimit    int
	UserFirstTokenDelayMs int

	MemberRPMLimit          int
	MemberConcurrencyLimit  int
	MemberStreamTPSLimit    int
	MemberFirstTokenDelayMs int

	RPMLimit          int
	ConcurrencyLimit  int
	StreamTPSLimit    int
	FirstTokenDelayMs int

	SharedRPMLimit         int
	SharedConcurrencyLimit int
	SharedStreamTPSLimit   int
}

func (policy UserRateLimitPolicy) HasConcurrencyLimit() bool {
	return policy.ConcurrencyLimit > 0 || policy.SharedConcurrencyLimit > 0
}

func GetUserActiveConcurrency(userID int) (int64, error) {
	if userID <= 0 {
		return 0, errors.New("invalid user id")
	}
	return getActiveConcurrency(userConcurrencyActiveKey(userID))
}

// GetGlobalActiveConcurrency counts current user-request leases across all nodes.
func GetGlobalActiveConcurrency() (int64, error) {
	return getActiveConcurrency(globalConcurrencyActiveKey())
}

func getActiveConcurrency(key string) (int64, error) {
	client, enabled := getUserRateLimitRedisClient()
	if !enabled {
		return 0, errors.New("concurrency tracking is unavailable")
	}
	return client.Eval(context.Background(), `
local now = redis.call('TIME')
local now_ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now_ms - tonumber(ARGV[1]))
return redis.call('ZCARD', KEYS[1])`, []string{key}, userConcurrencyLeaseTTL.Milliseconds()).Int64()
}

type UserRateLimitObservation struct {
	mu sync.Mutex

	group                   string
	userRPMLimit            int
	userConcurrencyLimit    int
	userStreamTPSLimit      int
	userFirstTokenDelayMs   int
	memberRPMLimit          int
	memberConcurrencyLimit  int
	memberStreamTPSLimit    int
	memberFirstTokenDelayMs int
	rpmLimit                int
	concurrencyLimit        int
	streamTPSLimit          int
	firstTokenDelayMs       int
	sharedRPMLimit          int
	sharedConcurrencyLimit  int
	sharedStreamTPSLimit    int
	queueWait               time.Duration
	userQueueWait           time.Duration
	groupQueueWait          time.Duration
	pacingTokens            int64
	pacingWait              time.Duration
	sharedPacingTokens      int64
	sharedPacingWait        time.Duration
	firstTokenWait          time.Duration
	rejectedLayer           string
	redisFailOpen           map[string]bool
}

func (o *UserRateLimitObservation) notePolicy(policy UserRateLimitPolicy) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.group = policy.Group
	o.userRPMLimit = policy.UserRPMLimit
	o.userConcurrencyLimit = policy.UserConcurrencyLimit
	o.userStreamTPSLimit = policy.UserStreamTPSLimit
	o.userFirstTokenDelayMs = policy.UserFirstTokenDelayMs
	o.memberRPMLimit = policy.MemberRPMLimit
	o.memberConcurrencyLimit = policy.MemberConcurrencyLimit
	o.memberStreamTPSLimit = policy.MemberStreamTPSLimit
	o.memberFirstTokenDelayMs = policy.MemberFirstTokenDelayMs
	o.rpmLimit = policy.RPMLimit
	o.concurrencyLimit = policy.ConcurrencyLimit
	o.streamTPSLimit = policy.StreamTPSLimit
	o.firstTokenDelayMs = policy.FirstTokenDelayMs
	o.sharedRPMLimit = policy.SharedRPMLimit
	o.sharedConcurrencyLimit = policy.SharedConcurrencyLimit
	o.sharedStreamTPSLimit = policy.SharedStreamTPSLimit
}

func (o *UserRateLimitObservation) noteQueueWait(userWait, groupWait time.Duration) {
	if o == nil || (userWait <= 0 && groupWait <= 0) {
		return
	}
	o.mu.Lock()
	if groupWait > userWait {
		o.queueWait += groupWait
	} else {
		o.queueWait += userWait
	}
	o.userQueueWait += userWait
	o.groupQueueWait += groupWait
	o.mu.Unlock()
}

func (o *UserRateLimitObservation) notePacing(tokens int, wait time.Duration) {
	if o == nil || tokens <= 0 {
		return
	}
	o.mu.Lock()
	o.pacingTokens += int64(tokens)
	if wait > 0 {
		o.pacingWait += wait
	}
	o.mu.Unlock()
}

func (o *UserRateLimitObservation) noteSharedPacing(tokens int, wait time.Duration) {
	if o == nil || tokens <= 0 {
		return
	}
	o.mu.Lock()
	o.sharedPacingTokens += int64(tokens)
	if wait > 0 {
		o.sharedPacingWait += wait
	}
	o.mu.Unlock()
}

func (o *UserRateLimitObservation) noteFirstTokenWait(wait time.Duration) {
	if o == nil || wait <= 0 {
		return
	}
	o.mu.Lock()
	o.firstTokenWait += wait
	o.mu.Unlock()
}

func (o *UserRateLimitObservation) noteRejectedLayer(layer string) {
	if o == nil || layer == "" {
		return
	}
	o.mu.Lock()
	o.rejectedLayer = layer
	o.mu.Unlock()
}

func (o *UserRateLimitObservation) noteRedisFailOpen(component string) {
	if o == nil || component == "" {
		return
	}
	o.mu.Lock()
	if o.redisFailOpen == nil {
		o.redisFailOpen = make(map[string]bool)
	}
	o.redisFailOpen[component] = true
	o.mu.Unlock()
}

func AppendUserRateLimitAdminInfo(c *gin.Context, other *model.LogOther) {
	if c == nil || other == nil {
		return
	}
	value, ok := c.Get(userRateLimitObservationKey)
	if !ok {
		return
	}
	observation, ok := value.(*UserRateLimitObservation)
	if !ok || observation == nil {
		return
	}
	observation.mu.Lock()
	defer observation.mu.Unlock()
	if observation.rpmLimit <= 0 && observation.concurrencyLimit <= 0 && observation.streamTPSLimit <= 0 && observation.firstTokenDelayMs <= 0 &&
		observation.sharedRPMLimit <= 0 && observation.sharedConcurrencyLimit <= 0 && observation.sharedStreamTPSLimit <= 0 &&
		len(observation.redisFailOpen) == 0 {
		return
	}
	limits := make(map[string]interface{})
	if observation.group != "" {
		limits["group"] = observation.group
	}
	userLimits := rateLimitValuesMap(observation.userRPMLimit, observation.userConcurrencyLimit, observation.userStreamTPSLimit, observation.userFirstTokenDelayMs)
	if len(userLimits) > 0 {
		limits["user_limits"] = userLimits
	}
	memberLimits := rateLimitValuesMap(observation.memberRPMLimit, observation.memberConcurrencyLimit, observation.memberStreamTPSLimit, observation.memberFirstTokenDelayMs)
	if len(memberLimits) > 0 {
		limits["member_limits"] = memberLimits
	}
	if observation.rpmLimit > 0 {
		limits["rpm_limit"] = observation.rpmLimit
	}
	if observation.concurrencyLimit > 0 {
		limits["concurrency_limit"] = observation.concurrencyLimit
	}
	if observation.streamTPSLimit > 0 {
		limits["stream_tps_limit"] = observation.streamTPSLimit
	}
	if observation.firstTokenDelayMs > 0 {
		limits["first_token_delay_ms"] = observation.firstTokenDelayMs
	}
	sharedPool := rateLimitValuesMap(observation.sharedRPMLimit, observation.sharedConcurrencyLimit, observation.sharedStreamTPSLimit, 0)
	if len(sharedPool) > 0 {
		limits["shared_pool"] = sharedPool
	}
	if observation.userQueueWait > 0 {
		limits["user_queue_wait_ms"] = observation.userQueueWait.Milliseconds()
	}
	if observation.groupQueueWait > 0 {
		limits["group_queue_wait_ms"] = observation.groupQueueWait.Milliseconds()
	}
	if observation.queueWait > 0 {
		limits["queue_wait_ms"] = observation.queueWait.Milliseconds()
	}
	if observation.pacingTokens > 0 {
		limits["pacing_tokens"] = observation.pacingTokens
		limits["pacing_wait_ms"] = observation.pacingWait.Milliseconds()
	}
	if observation.sharedPacingTokens > 0 {
		limits["shared_pacing_tokens"] = observation.sharedPacingTokens
		limits["shared_pacing_wait_ms"] = observation.sharedPacingWait.Milliseconds()
	}
	if observation.firstTokenWait > 0 {
		limits["first_token_wait_ms"] = observation.firstTokenWait.Milliseconds()
	}
	if observation.rejectedLayer != "" {
		limits["rejected_layer"] = observation.rejectedLayer
	}
	if len(observation.redisFailOpen) > 0 {
		failOpen := make(map[string]bool, len(observation.redisFailOpen))
		for component, enabled := range observation.redisFailOpen {
			failOpen[component] = enabled
		}
		limits["redis_fail_open"] = failOpen
	}
	other.SetAdmin("user_rate_limits", limits)
}

func rateLimitValuesMap(rpm, concurrency, streamTPS, firstTokenDelayMs int) map[string]interface{} {
	values := make(map[string]interface{}, 4)
	if rpm > 0 {
		values["rpm_limit"] = rpm
	}
	if concurrency > 0 {
		values["concurrency_limit"] = concurrency
	}
	if streamTPS > 0 {
		values["stream_tps_limit"] = streamTPS
	}
	if firstTokenDelayMs > 0 {
		values["first_token_delay_ms"] = firstTokenDelayMs
	}
	return values
}

func UserRateLimitPolicyFromContext(c *gin.Context) UserRateLimitPolicy {
	if c == nil {
		return UserRateLimitPolicy{}
	}
	return buildUserRateLimitPolicy(
		common.GetContextKeyInt(c, constant.ContextKeyUserId),
		requestRateLimitGroup(c),
		common.GetContextKeyInt(c, constant.ContextKeyUserRpmLimit),
		common.GetContextKeyInt(c, constant.ContextKeyUserConcurrencyLimit),
		common.GetContextKeyInt(c, constant.ContextKeyUserStreamTpsLimit),
		common.GetContextKeyInt(c, constant.ContextKeyUserFirstTokenDelayMs),
	)
}

func LoadUserRateLimitPolicy(userID int, groupOverride ...string) (UserRateLimitPolicy, error) {
	if userID <= 0 {
		return UserRateLimitPolicy{}, errors.New("invalid user id")
	}
	var user model.User
	if err := model.DB.Where("id = ?", userID).Take(&user).Error; err != nil {
		return UserRateLimitPolicy{}, err
	}
	group := user.Group
	if len(groupOverride) > 0 && strings.TrimSpace(groupOverride[0]) != "" {
		group = groupOverride[0]
	}
	userRPM := 0
	userConcurrency := 0
	userStreamTPS := 0
	userFirstTokenDelayMs := 0
	if user.RpmLimit != nil {
		userRPM = *user.RpmLimit
	}
	if user.ConcurrencyLimit != nil {
		userConcurrency = *user.ConcurrencyLimit
	}
	if user.StreamTpsLimit != nil {
		userStreamTPS = *user.StreamTpsLimit
	}
	if user.FirstTokenDelayMs != nil {
		userFirstTokenDelayMs = *user.FirstTokenDelayMs
	}
	rpmBonus, concurrencyBonus, _, err := model.GetActiveRedemptionRateBonuses(userID)
	if err != nil {
		return UserRateLimitPolicy{}, err
	}
	if userRPM > 0 && rpmBonus > 0 {
		if int64(userRPM)+int64(rpmBonus) > math.MaxInt32 {
			return UserRateLimitPolicy{}, fmt.Errorf("active RPM bonus exceeds the supported limit")
		}
		userRPM += rpmBonus
	}
	if userConcurrency > 0 && concurrencyBonus > 0 {
		if int64(userConcurrency)+int64(concurrencyBonus) > math.MaxInt32 {
			return UserRateLimitPolicy{}, fmt.Errorf("active concurrency bonus exceeds the supported limit")
		}
		userConcurrency += concurrencyBonus
	}
	return buildUserRateLimitPolicy(userID, group, userRPM, userConcurrency, userStreamTPS, userFirstTokenDelayMs), nil
}

func requestRateLimitGroup(c *gin.Context) string {
	group := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
	if group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	}
	return strings.TrimSpace(group)
}

func buildUserRateLimitPolicy(userID int, group string, userRPM, userConcurrency, userStreamTPS, userFirstTokenDelayMs int) UserRateLimitPolicy {
	policy := UserRateLimitPolicy{
		UserID:                userID,
		Group:                 strings.TrimSpace(group),
		UserRPMLimit:          userRPM,
		UserConcurrencyLimit:  userConcurrency,
		UserStreamTPSLimit:    userStreamTPS,
		UserFirstTokenDelayMs: userFirstTokenDelayMs,
		RPMLimit:              userRPM,
		ConcurrencyLimit:      userConcurrency,
		StreamTPSLimit:        userStreamTPS,
		FirstTokenDelayMs:     userFirstTokenDelayMs,
	}
	snapshot := group_rate_limit_setting.GetSettingSnapshot()
	if snapshot == nil || policy.Group == "" {
		return policy
	}
	groupPolicy, found := snapshot.Policies[policy.Group]
	if !found {
		return policy
	}
	if snapshot.MemberEnabled {
		policy.MemberRPMLimit = configuredLimit(groupPolicy.MemberLimits.RPMLimit)
		policy.MemberConcurrencyLimit = configuredLimit(groupPolicy.MemberLimits.ConcurrencyLimit)
		policy.MemberStreamTPSLimit = configuredLimit(groupPolicy.MemberLimits.StreamTPSLimit)
		policy.MemberFirstTokenDelayMs = configuredLimit(groupPolicy.MemberLimits.FirstTokenDelayMs)
		policy.RPMLimit = minimumPositive(policy.UserRPMLimit, policy.MemberRPMLimit)
		policy.ConcurrencyLimit = minimumPositive(policy.UserConcurrencyLimit, policy.MemberConcurrencyLimit)
		policy.StreamTPSLimit = minimumPositive(policy.UserStreamTPSLimit, policy.MemberStreamTPSLimit)
		policy.FirstTokenDelayMs = maximumPositive(policy.UserFirstTokenDelayMs, policy.MemberFirstTokenDelayMs)
	}
	if snapshot.SharedPoolEnabled {
		policy.SharedRPMLimit = configuredLimit(groupPolicy.SharedPool.RPMLimit)
		policy.SharedConcurrencyLimit = configuredLimit(groupPolicy.SharedPool.ConcurrencyLimit)
		policy.SharedStreamTPSLimit = configuredLimit(groupPolicy.SharedPool.StreamTPSLimit)
	}
	return policy
}

func minimumPositive(left, right int) int {
	if left <= 0 {
		return right
	}
	if right <= 0 || left < right {
		return left
	}
	return right
}

func maximumPositive(left, right int) int {
	if left > right {
		return left
	}
	return right
}
