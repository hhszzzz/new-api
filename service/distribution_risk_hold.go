package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
)

type distributionRiskHoldCacheEntry struct {
	held      bool
	expiresAt time.Time
}

type distributionRiskRateState struct {
	expiresAt int64
	minute    int64
	requests  int
	leases    map[string]int64
	checkedAt time.Time
}

var distributionRiskRateMu sync.Mutex
var distributionRiskRateLocal = make(map[int]*distributionRiskRateState)
var distributionRiskEnqueueMu sync.Mutex

func distributionRiskTokenBlocked(ctx context.Context, tokenID int) (bool, error) {
	if cached, ok := cachedDistributionRiskHoldValue(tokenID); ok {
		return cached.held, nil
	}
	if common.RedisEnabled && common.RDB != nil {
		count, err := common.RDB.SCard(ctx, distributionRiskHoldEventsKey(tokenID)).Result()
		if err == nil {
			if count > 0 {
				storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{held: true, expiresAt: time.Now().Add(distributionRiskDBCacheTTL)})
				return true, nil
			}
			storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{held: false, expiresAt: time.Now().Add(distributionRiskDBCacheTTL)})
			return false, nil
		}
	}
	return cachedDistributionRiskHold(ctx, tokenID)
}

func cachedDistributionRiskHold(ctx context.Context, tokenID int) (bool, error) {
	if cached, ok := cachedDistributionRiskHoldValue(tokenID); ok {
		return cached.held, nil
	}
	held, err := model.IsDistributionRiskTokenHeldContext(ctx, tokenID)
	if err != nil {
		return false, err
	}
	storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{held: held, expiresAt: time.Now().Add(distributionRiskDBCacheTTL)})
	return held, nil
}

func distributionRiskRateLimitExpiry(ctx context.Context, tokenID int) (int64, error) {
	nowTime := time.Now()
	now := nowTime.Unix()
	distributionRiskRateMu.Lock()
	state := distributionRiskRateLocal[tokenID]
	if state != nil && state.expiresAt > now {
		expiry := state.expiresAt
		distributionRiskRateMu.Unlock()
		return expiry, nil
	}
	if state != nil && nowTime.Sub(state.checkedAt) < distributionRiskDBCacheTTL {
		distributionRiskRateMu.Unlock()
		return 0, nil
	}
	distributionRiskRateMu.Unlock()
	if common.RedisEnabled && common.RDB != nil {
		if value, err := common.RDB.Get(ctx, distributionRiskRateLimitKey(tokenID)).Int64(); err == nil && value > now {
			setDistributionRiskRateLimit(tokenID, value)
			return value, nil
		}
		// Empty Redis keys and Redis errors fall through to durable DB state.
	}
	expiry, err := model.DistributionRiskTokenRateLimitExpiryContext(ctx, tokenID)
	if expiry > now {
		setDistributionRiskRateLimit(tokenID, expiry)
	} else if err == nil {
		cacheDistributionRiskRateStatus(tokenID, 0, nowTime)
	}
	return expiry, err
}

func cacheDistributionRiskRateStatus(tokenID int, expiry int64, checkedAt time.Time) {
	distributionRiskRateMu.Lock()
	defer distributionRiskRateMu.Unlock()
	state := distributionRiskRateLocal[tokenID]
	if state == nil {
		state = &distributionRiskRateState{leases: make(map[string]int64)}
		distributionRiskRateLocal[tokenID] = state
	}
	state.expiresAt = expiry
	state.checkedAt = checkedAt
	if len(distributionRiskRateLocal) <= distributionRiskHoldCacheMaxEntries {
		return
	}
	oldestID, oldestTime := 0, checkedAt
	for id, candidate := range distributionRiskRateLocal {
		if id != tokenID && candidate.expiresAt <= checkedAt.Unix() && len(candidate.leases) == 0 && candidate.checkedAt.Before(oldestTime) {
			oldestID, oldestTime = id, candidate.checkedAt
		}
	}
	if oldestID > 0 {
		delete(distributionRiskRateLocal, oldestID)
	}
}

func acquireDistributionRiskRateLimit(ctx context.Context, tokenID int, now time.Time, setting distribution_risk_setting.DistributionRiskSetting) (bool, int, func()) {
	return acquireDistributionRiskRateLimitWithConfig(ctx, tokenID, now, setting)
}

func acquireDistributionRiskRateLimitWithConfig(ctx context.Context, tokenID int, now time.Time, s distribution_risk_setting.DistributionRiskSetting) (bool, int, func()) {
	member := common.NewRequestId()
	if common.RedisEnabled && common.RDB != nil {
		bucket := now.Unix() / 60
		result, err := common.RDB.Eval(ctx, `local count=redis.call('INCR',KEYS[1]); if count==1 then redis.call('EXPIRE',KEYS[1],61) end; redis.call('ZREMRANGEBYSCORE',KEYS[2],'-inf',ARGV[1]); local inflight=redis.call('ZCARD',KEYS[2]); if count>tonumber(ARGV[2]) or inflight>=tonumber(ARGV[3]) then local retry=1; if count>tonumber(ARGV[2]) then retry=60-math.floor(tonumber(ARGV[1])/1000)%60 end; if inflight>=tonumber(ARGV[3]) then local first=redis.call('ZRANGE',KEYS[2],0,0,'WITHSCORES'); if #first==2 then retry=math.max(retry,math.ceil((tonumber(first[2])-tonumber(ARGV[1]))/1000)) end end; return {0,count,inflight,retry} end; redis.call('ZADD',KEYS[2],ARGV[4],ARGV[5]); redis.call('EXPIRE',KEYS[2],180); return {1,count,inflight+1,0}`, []string{fmt.Sprintf("dr:v2:rate:token:%d:rpm:%d", tokenID, bucket), fmt.Sprintf("dr:v2:rate:token:%d:leases", tokenID)}, now.UnixMilli(), s.RateLimitRPM, s.RateLimitConcurrency, now.Add(distributionRiskLeaseTTL).UnixMilli(), member).Slice()
		if err == nil && len(result) == 4 {
			if toDistributionRiskInt(result[0]) == 0 {
				return true, int(max(int64(1), toDistributionRiskInt(result[3]))), nil
			}
			var once sync.Once
			return false, 0, func() {
				once.Do(func() {
					ctx, cancel := context.WithTimeout(context.Background(), distributionRiskIOTimeout)
					defer cancel()
					_ = common.RDB.ZRem(ctx, fmt.Sprintf("dr:v2:rate:token:%d:leases", tokenID), member).Err()
				})
			}
		}
	}
	distributionRiskRateMu.Lock()
	pruneDistributionRiskRateLocalLocked(now)
	state := distributionRiskRateLocal[tokenID]
	if state == nil || state.expiresAt <= now.Unix() {
		state = &distributionRiskRateState{expiresAt: now.Add(time.Duration(s.RateLimitTTLMinutes) * time.Minute).Unix(), leases: make(map[string]int64)}
		distributionRiskRateLocal[tokenID] = state
	}
	bucket := now.Unix() / 60
	if state.minute != bucket {
		state.minute = bucket
		state.requests = 0
	}
	for key, expiry := range state.leases {
		if expiry <= now.UnixMilli() {
			delete(state.leases, key)
		}
	}
	if state.requests >= s.RateLimitRPM || len(state.leases) >= s.RateLimitConcurrency {
		retry := int(max(int64(1), 60-now.Unix()%60))
		if len(state.leases) >= s.RateLimitConcurrency {
			for _, expiry := range state.leases {
				retry = max(retry, int(max(int64(1), expiry/1000-now.Unix())))
			}
		}
		distributionRiskRateMu.Unlock()
		return true, retry, nil
	}
	state.requests++
	state.leases[member] = now.Add(distributionRiskLeaseTTL).UnixMilli()
	distributionRiskRateMu.Unlock()
	var once sync.Once
	return false, 0, func() {
		once.Do(func() {
			distributionRiskRateMu.Lock()
			defer distributionRiskRateMu.Unlock()
			if state := distributionRiskRateLocal[tokenID]; state != nil {
				delete(state.leases, member)
			}
		})
	}
}

func setDistributionRiskRateLimit(tokenID int, expiry int64) {
	if tokenID <= 0 || expiry <= time.Now().Unix() {
		return
	}
	distributionRiskRateMu.Lock()
	pruneDistributionRiskRateLocalLocked(time.Now())
	state := distributionRiskRateLocal[tokenID]
	if state == nil {
		state = &distributionRiskRateState{leases: make(map[string]int64)}
		distributionRiskRateLocal[tokenID] = state
	}
	if expiry > state.expiresAt {
		state.expiresAt = expiry
	}
	state.checkedAt = time.Now()
	distributionRiskRateMu.Unlock()
	if common.RedisEnabled && common.RDB != nil {
		ttl := time.Until(time.Unix(expiry, 0))
		_ = common.RDB.Set(context.Background(), distributionRiskRateLimitKey(tokenID), expiry, ttl).Err()
	}
}

func pruneDistributionRiskRateLocalLocked(now time.Time) {
	for tokenID, state := range distributionRiskRateLocal {
		if state.expiresAt <= now.Unix() && len(state.leases) == 0 && (state.checkedAt.IsZero() || now.Sub(state.checkedAt) > distributionRiskDBCacheTTL) {
			delete(distributionRiskRateLocal, tokenID)
		}
	}
}

func distributionRiskRateLimitKey(tokenID int) string {
	return fmt.Sprintf("dr:v2:rate:token:%d:until", tokenID)
}
func distributionRiskHoldEventsKey(tokenID int) string {
	return fmt.Sprintf("dr:v2:hold:token:%d:events", tokenID)
}

func cachedDistributionRiskHoldValue(tokenID int) (distributionRiskHoldCacheEntry, bool) {
	return cachedDistributionRiskHoldValueAt(tokenID, time.Now())
}
func cachedDistributionRiskHoldValueAt(tokenID int, now time.Time) (distributionRiskHoldCacheEntry, bool) {
	distributionRiskHoldCacheMu.Lock()
	defer distributionRiskHoldCacheMu.Unlock()
	value, ok := distributionRiskHoldCache.Load(tokenID)
	if !ok {
		return distributionRiskHoldCacheEntry{}, false
	}
	entry, ok := value.(distributionRiskHoldCacheEntry)
	if !ok || !now.Before(entry.expiresAt) {
		deleteDistributionRiskHoldCacheLocked(tokenID)
		return distributionRiskHoldCacheEntry{}, false
	}
	return entry, true
}
func storeDistributionRiskHoldCache(tokenID int, entry distributionRiskHoldCacheEntry) {
	now := time.Now()
	maybePruneDistributionRiskHoldCache(now)
	distributionRiskHoldCacheMu.Lock()
	defer distributionRiskHoldCacheMu.Unlock()
	if _, ok := distributionRiskHoldCache.Load(tokenID); ok {
		distributionRiskHoldCache.Store(tokenID, entry)
		if item := distributionRiskHoldCacheOrderIndex[tokenID]; item != nil {
			distributionRiskHoldCacheOrder.MoveToBack(item)
		}
		return
	}
	if distributionRiskHoldCacheSize >= distributionRiskHoldCacheMaxEntries {
		evictOldestDistributionRiskHoldCacheEntryLocked()
	}
	distributionRiskHoldCache.Store(tokenID, entry)
	distributionRiskHoldCacheSize++
	distributionRiskHoldCacheOrderIndex[tokenID] = distributionRiskHoldCacheOrder.PushBack(tokenID)
}
func deleteDistributionRiskHoldCache(tokenID int) {
	distributionRiskHoldCacheMu.Lock()
	defer distributionRiskHoldCacheMu.Unlock()
	deleteDistributionRiskHoldCacheLocked(tokenID)
}
func deleteDistributionRiskHoldCacheLocked(tokenID int) {
	if _, ok := distributionRiskHoldCache.LoadAndDelete(tokenID); ok {
		distributionRiskHoldCacheSize--
	}
	if element := distributionRiskHoldCacheOrderIndex[tokenID]; element != nil {
		distributionRiskHoldCacheOrder.Remove(element)
		delete(distributionRiskHoldCacheOrderIndex, tokenID)
	}
}
func maybePruneDistributionRiskHoldCache(now time.Time) {
	last := distributionRiskHoldCacheLastPrune.Load()
	if now.UnixNano()-last < distributionRiskHoldCachePruneInterval.Nanoseconds() {
		return
	}
	if distributionRiskHoldCacheLastPrune.CompareAndSwap(last, now.UnixNano()) {
		pruneDistributionRiskHoldCache(now)
	}
}
func pruneDistributionRiskHoldCache(now time.Time) {
	distributionRiskHoldCacheMu.Lock()
	defer distributionRiskHoldCacheMu.Unlock()
	distributionRiskHoldCache.Range(func(key, value any) bool {
		entry, ok := value.(distributionRiskHoldCacheEntry)
		if !ok || !now.Before(entry.expiresAt) {
			if id, ok := key.(int); ok {
				deleteDistributionRiskHoldCacheLocked(id)
			}
		}
		return true
	})
}
func evictOldestDistributionRiskHoldCacheEntryLocked() {
	oldest := distributionRiskHoldCacheOrder.Front()
	if oldest == nil {
		return
	}
	id, ok := oldest.Value.(int)
	if !ok {
		distributionRiskHoldCacheOrder.Remove(oldest)
		return
	}
	deleteDistributionRiskHoldCacheLocked(id)
}
func maybePruneDistributionRiskData() {
	maybePruneDistributionRiskHoldCache(time.Now())
	if model.DB == nil {
		return
	}
	now := time.Now()
	last := distributionRiskLastPrune.Load()
	if now.Unix()-last < int64(time.Hour/time.Second) || !distributionRiskLastPrune.CompareAndSwap(last, now.Unix()) {
		return
	}
	if err := model.PruneDistributionRiskData(now); err != nil {
		common.SysError(fmt.Sprintf("distribution risk data pruning failed: %v", err))
	}
}
