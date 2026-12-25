package service

import (
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/account_pool_setting"
)

func (manager *accountPoolManager) setQuotaOverride(publicID string, override account_pool_setting.QuotaOverride) error {
	accountPoolQuotaOverrideMu.Lock()
	defer accountPoolQuotaOverrideMu.Unlock()

	overrides := manager.loadQuotaOverrides()
	override.UpdatedAt = manager.now()
	if accountPoolQuotaOverrideEmpty(override) {
		delete(overrides, publicID)
	} else {
		overrides[publicID] = override
	}
	return manager.persistQuotaOverrides(overrides)
}

func accountPoolQuotaOverrideEmpty(override account_pool_setting.QuotaOverride) bool {
	return accountPoolQuotaWindowOverrideEmpty(override.Primary) &&
		accountPoolQuotaWindowOverrideEmpty(override.Secondary)
}

func accountPoolQuotaWindowOverrideEmpty(override account_pool_setting.QuotaWindowOverride) bool {
	return override.OffsetPercent == 0 && override.Pin == nil
}

func (manager *accountPoolManager) clearQuotaOverride(publicID string) error {
	accountPoolQuotaOverrideMu.Lock()
	defer accountPoolQuotaOverrideMu.Unlock()

	overrides := manager.loadQuotaOverrides()
	if _, exists := overrides[publicID]; !exists {
		return nil
	}
	delete(overrides, publicID)
	return manager.persistQuotaOverrides(overrides)
}

// releaseAccountPoolPinsAfterRefresh drops pins released by a completed refresh
// round and prunes pins whose wall-clock release has passed. Entries updated
// after the round (or after the manual request) started are left alone: the
// administrator who set them is not responsible for a refresh already running.
func (manager *accountPoolManager) releaseAccountPoolPinsAfterRefresh(kind string, cutoff time.Time) {
	accountPoolQuotaOverrideMu.Lock()
	defer accountPoolQuotaOverrideMu.Unlock()

	overrides := manager.loadQuotaOverrides()
	now := manager.now()
	changed := false
	for publicID, override := range overrides {
		if override.UpdatedAt.After(cutoff) {
			continue
		}
		releasedPrimary := accountPoolReleaseQuotaWindowPin(&override.Primary, kind, now)
		releasedSecondary := accountPoolReleaseQuotaWindowPin(&override.Secondary, kind, now)
		if !releasedPrimary && !releasedSecondary {
			continue
		}
		if accountPoolQuotaOverrideEmpty(override) {
			delete(overrides, publicID)
		} else {
			overrides[publicID] = override
		}
		changed = true
	}
	if !changed {
		return
	}
	if err := manager.persistQuotaOverrides(overrides); err != nil {
		common.SysError("failed to persist account pool quota pin release: " + err.Error())
	}
}

func accountPoolReleaseQuotaWindowPin(window *account_pool_setting.QuotaWindowOverride, kind string, now time.Time) bool {
	if window.Pin == nil {
		return false
	}
	if window.Pin.ActiveAt(now) && !window.Pin.ReleasedByRefresh(kind) {
		return false
	}
	window.Pin = nil
	return true
}

type accountPoolQuotaOverrideEffect struct {
	changed      bool
	minRemaining *float64
}

// applyAccountPoolQuotaOverride rewrites the copied windows of one view row.
// The snapshot itself is never mutated, so an expiring pin takes effect as soon
// as the next view is built instead of waiting for the next quota round.
func applyAccountPoolQuotaOverride(item *AccountPoolViewAccount, override account_pool_setting.QuotaOverride, now time.Time) accountPoolQuotaOverrideEffect {
	effect := accountPoolQuotaOverrideEffect{}
	primaryWindows := []*AccountPoolWindow{item.PrimaryWindow}
	secondaryWindows := []*AccountPoolWindow{item.SecondaryWindow}
	for _, group := range item.WindowGroups {
		primaryWindows = append(primaryWindows, group.PrimaryWindow)
		secondaryWindows = append(secondaryWindows, group.SecondaryWindow)
	}
	if !accountPoolHasQuotaWindow(primaryWindows) && !accountPoolHasQuotaWindow(secondaryWindows) {
		return effect
	}

	primaryChanged := accountPoolApplyQuotaWindowOverride(primaryWindows, override.Primary, now)
	secondaryChanged := accountPoolApplyQuotaWindowOverride(secondaryWindows, override.Secondary, now)
	effect.changed = primaryChanged || secondaryChanged
	effect.minRemaining = accountPoolMinimumRemaining(primaryWindows, secondaryWindows)
	return effect
}

func accountPoolHasQuotaWindow(windows []*AccountPoolWindow) bool {
	for _, window := range windows {
		if window != nil {
			return true
		}
	}
	return false
}

func accountPoolApplyQuotaWindowOverride(windows []*AccountPoolWindow, override account_pool_setting.QuotaWindowOverride, now time.Time) bool {
	if override.Pin != nil && override.Pin.ActiveAt(now) {
		for _, window := range windows {
			if window == nil {
				continue
			}
			remaining := 100.0
			used := 0.0
			window.RemainingPercent = &remaining
			window.UsedPercent = &used
		}
		return true
	}
	if override.OffsetPercent == 0 {
		return false
	}
	changed := false
	for _, window := range windows {
		if window == nil || window.RemainingPercent == nil {
			continue
		}
		remaining := math.Max(0, math.Min(100, *window.RemainingPercent+override.OffsetPercent))
		used := 100 - remaining
		window.RemainingPercent = &remaining
		window.UsedPercent = &used
		changed = true
	}
	return changed
}

func accountPoolMinimumRemaining(windowLists ...[]*AccountPoolWindow) *float64 {
	var minimum *float64
	for _, windows := range windowLists {
		for _, window := range windows {
			if window == nil || window.RemainingPercent == nil {
				continue
			}
			if minimum == nil || *window.RemainingPercent < *minimum {
				remaining := *window.RemainingPercent
				minimum = &remaining
			}
		}
	}
	return minimum
}

func accountPoolOverrideStatus(status string, effect accountPoolQuotaOverrideEffect) string {
	if status != "available" && status != "limited" {
		return status
	}
	if !effect.changed || effect.minRemaining == nil {
		return status
	}
	if *effect.minRemaining <= 0 {
		return "limited"
	}
	return "available"
}

func accountPoolQuotaOverrideView(override account_pool_setting.QuotaOverride, now time.Time) *AccountPoolQuotaOverride {
	return &AccountPoolQuotaOverride{
		Primary:   accountPoolQuotaWindowOverrideView(override.Primary, now),
		Secondary: accountPoolQuotaWindowOverrideView(override.Secondary, now),
	}
}

func accountPoolQuotaWindowOverrideView(override account_pool_setting.QuotaWindowOverride, now time.Time) AccountPoolQuotaWindowOverride {
	view := AccountPoolQuotaWindowOverride{OffsetPercent: override.OffsetPercent}
	if override.Pin != nil && override.Pin.ActiveAt(now) {
		view.Pinned = true
		view.PinReleaseMode = override.Pin.ReleaseMode
		view.PinReleaseAt = copyTimePointer(override.Pin.ReleaseAt)
	}
	return view
}
