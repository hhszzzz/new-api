package service

import (
	"context"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type distributionRiskHoldCacheEntry struct {
	held      bool
	expiresAt time.Time
}

func StartDistributionRiskPruneTask() {
	distributionRiskPruneOnce.Do(func() {
		go func() {
			maybePruneDistributionRiskData()
			ticker := time.NewTicker(distributionRiskHoldCachePruneInterval)
			defer ticker.Stop()
			for range ticker.C {
				maybePruneDistributionRiskData()
			}
		}()
	})
}

func distributionRiskTokenBlocked(ctx context.Context, tokenID int) (bool, error) {
	key := distributionRiskHoldEventsKey(tokenID)
	if common.RedisEnabled && common.RDB != nil {
		count, err := common.RDB.SCard(ctx, key).Result()
		if err == nil && count > 0 {
			return true, nil
		}
		if err != nil {
			return model.IsDistributionRiskTokenHeld(tokenID)
		}
		if cached, ok := cachedDistributionRiskHoldValue(tokenID); ok {
			return cached.held, nil
		}
	}
	return cachedDistributionRiskHold(tokenID)
}

func cachedDistributionRiskHold(tokenID int) (bool, error) {
	if cached, ok := cachedDistributionRiskHoldValue(tokenID); ok {
		return cached.held, nil
	}
	held, err := model.IsDistributionRiskTokenHeld(tokenID)
	if err != nil {
		return false, err
	}
	storeDistributionRiskHoldCache(tokenID, distributionRiskHoldCacheEntry{held: held, expiresAt: time.Now().Add(distributionRiskDBCacheTTL)})
	if held && common.RedisEnabled && common.RDB != nil {
		eventIDs, err := model.DistributionRiskTokenHoldEventIDs(tokenID)
		if err == nil && len(eventIDs) > 0 {
			members := make([]any, 0, len(eventIDs))
			for _, eventID := range eventIDs {
				members = append(members, eventID)
			}
			_ = common.RDB.SAdd(context.Background(), distributionRiskHoldEventsKey(tokenID), members...).Err()
		}
	}
	return held, nil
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

	if _, exists := distributionRiskHoldCache.Load(tokenID); exists {
		distributionRiskHoldCache.Store(tokenID, entry)
		if element, ok := distributionRiskHoldCacheOrderIndex[tokenID]; ok {
			distributionRiskHoldCacheOrder.MoveToBack(element)
		} else {
			distributionRiskHoldCacheOrderIndex[tokenID] = distributionRiskHoldCacheOrder.PushBack(tokenID)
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
	if _, loaded := distributionRiskHoldCache.LoadAndDelete(tokenID); loaded {
		distributionRiskHoldCacheSize--
	}
	if element, ok := distributionRiskHoldCacheOrderIndex[tokenID]; ok {
		distributionRiskHoldCacheOrder.Remove(element)
		delete(distributionRiskHoldCacheOrderIndex, tokenID)
	}
}

func maybePruneDistributionRiskHoldCache(now time.Time) {
	nowUnix := now.UnixNano()
	last := distributionRiskHoldCacheLastPrune.Load()
	if nowUnix-last < distributionRiskHoldCachePruneInterval.Nanoseconds() {
		return
	}
	if distributionRiskHoldCacheLastPrune.CompareAndSwap(last, nowUnix) {
		pruneDistributionRiskHoldCache(now)
	}
}

func pruneDistributionRiskHoldCache(now time.Time) {
	distributionRiskHoldCacheMu.Lock()
	defer distributionRiskHoldCacheMu.Unlock()
	pruneDistributionRiskHoldCacheLocked(now)
}

func pruneDistributionRiskHoldCacheLocked(now time.Time) {
	distributionRiskHoldCache.Range(func(key, value any) bool {
		entry, ok := value.(distributionRiskHoldCacheEntry)
		if !ok || !now.Before(entry.expiresAt) {
			if tokenID, ok := key.(int); ok {
				deleteDistributionRiskHoldCacheLocked(tokenID)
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
	tokenID, ok := oldest.Value.(int)
	if !ok {
		distributionRiskHoldCacheOrder.Remove(oldest)
		return
	}
	deleteDistributionRiskHoldCacheLocked(tokenID)
}

func maybePruneDistributionRiskData() {
	maybePruneDistributionRiskHoldCache(time.Now())
	if model.DB == nil {
		return
	}
	now := time.Now()
	last := distributionRiskLastPrune.Load()
	if now.Unix()-last < int64(time.Hour/time.Second) {
		return
	}
	if !distributionRiskLastPrune.CompareAndSwap(last, now.Unix()) {
		return
	}
	if common.RedisEnabled && common.RDB != nil {
		acquired, err := common.RDB.SetNX(context.Background(), "dr:v1:prune-lock", "1", time.Hour).Result()
		if err != nil || !acquired {
			return
		}
	}
	if err := model.PruneDistributionRiskData(now); err != nil {
		common.SysLog(common.LogText("distribution risk data pruning failed: %s", err.Error()))
	}
}

func distributionRiskHoldEventsKey(tokenID int) string {
	return fmt.Sprintf("dr:v1:hold:token:%d:events", tokenID)
}
