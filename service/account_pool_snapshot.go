package service

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/setting/account_pool_setting"
)

func calculateAccountPoolNextRefresh(accounts []accountPoolAccount, setting account_pool_setting.Setting, now time.Time) (time.Time, bool) {
	interval := time.Duration(setting.RegularRefreshSeconds) * time.Second
	nearInterval := time.Duration(setting.NearResetRefreshSeconds) * time.Second
	threshold := time.Duration(setting.NearResetThresholdSeconds) * time.Second
	postResetDelay := time.Duration(setting.PostResetDelaySeconds) * time.Second
	var earliestDue time.Time
	overdue := false

	for _, account := range accounts {
		for _, window := range accountPoolAccountWindows(account) {
			if window == nil || window.ResetAt == nil {
				continue
			}
			due := window.ResetAt.Add(postResetDelay)
			if earliestDue.IsZero() || due.Before(earliestDue) {
				earliestDue = due
			}
			untilReset := window.ResetAt.Sub(now)
			if untilReset > 0 && untilReset <= threshold && nearInterval < interval {
				interval = nearInterval
			}
			if !due.After(now) {
				overdue = true
			}
		}
	}

	next := nextAccountPoolRefreshBoundary(now, interval)
	if !earliestDue.IsZero() && earliestDue.After(now) && earliestDue.Before(next) {
		next = earliestDue
	}
	if overdue {
		next = nextAccountPoolRefreshBoundary(now, nearInterval)
	}
	return next, overdue
}

func accountPoolAccountWindows(account accountPoolAccount) []*AccountPoolWindow {
	if len(account.WindowGroups) == 0 {
		return []*AccountPoolWindow{account.PrimaryWindow, account.SecondaryWindow}
	}
	windows := make([]*AccountPoolWindow, 0, len(account.WindowGroups)*2)
	for _, group := range account.WindowGroups {
		windows = append(windows, group.PrimaryWindow, group.SecondaryWindow)
	}
	return windows
}

func nextAccountPoolRefreshBoundary(now time.Time, interval time.Duration) time.Time {
	if interval <= 0 {
		return now
	}
	return now.Truncate(interval).Add(interval)
}

func mergeStaleAccountPoolRows(accounts []accountPoolAccount, previous []accountPoolAccount) {
	previousByID := make(map[string]accountPoolAccount, len(previous))
	for _, account := range previous {
		previousByID[account.PublicID] = account
	}
	for index := range accounts {
		if accounts[index].Status != "error" {
			continue
		}
		old, ok := previousByID[accounts[index].PublicID]
		if !ok {
			continue
		}
		if accounts[index].Email == "" {
			accounts[index].Email = old.Email
		}
		if accounts[index].Plan == "unknown" {
			accounts[index].Plan = old.Plan
		}
		if accounts[index].SubscriptionActiveUntil == nil {
			accounts[index].SubscriptionActiveUntil = copyTimePointer(old.SubscriptionActiveUntil)
		}
		accounts[index].PrimaryWindow = copyAccountPoolWindow(old.PrimaryWindow)
		accounts[index].SecondaryWindow = copyAccountPoolWindow(old.SecondaryWindow)
		accounts[index].WindowGroups = copyAccountPoolWindowGroups(old.WindowGroups)
		accounts[index].UpdatedAt = old.UpdatedAt
		accounts[index].Stale = true
	}
}

func renumberAccountPoolDisplayNames(accounts []accountPoolAccount) {
	counters := make(map[string]int, 3)
	for index := range accounts {
		label := accountPoolProviderLabel(accounts[index].Provider)
		counters[accounts[index].Provider]++
		accounts[index].DisplayName = fmt.Sprintf("%s #%d", label, counters[accounts[index].Provider])
	}
}

func accountPoolProviderLabel(provider string) string {
	if label, ok := accountPoolProviderLabels[provider]; ok {
		return label
	}
	return strings.Title(provider)
}

func sortAccountPoolAccounts(accounts []accountPoolAccount) {
	sort.SliceStable(accounts, func(left int, right int) bool {
		leftProvider := accounts[left].Provider
		rightProvider := accounts[right].Provider
		if leftProvider != rightProvider {
			return providerSortOrder(leftProvider) < providerSortOrder(rightProvider)
		}
		leftEmail := strings.ToLower(accounts[left].Email)
		rightEmail := strings.ToLower(accounts[right].Email)
		if leftEmail != rightEmail {
			if leftEmail == "" {
				return false
			}
			if rightEmail == "" {
				return true
			}
			return leftEmail < rightEmail
		}
		return accounts[left].PublicID < accounts[right].PublicID
	})
}

func providerSortOrder(provider string) int {
	switch provider {
	case account_pool_setting.ProviderClaude:
		return 1
	case account_pool_setting.ProviderAntigravity:
		return 2
	default:
		return 0
	}
}

func incrementAccountPoolSummary(summary AccountPoolSummary, status string) AccountPoolSummary {
	switch status {
	case "available":
		summary.Available++
	case "limited":
		summary.Limited++
	default:
		summary.Error++
	}
	summary.Total++
	return summary
}

func summarizeAccountPoolAccounts(accounts []accountPoolAccount) AccountPoolSummary {
	summary := AccountPoolSummary{Total: len(accounts)}
	for _, account := range accounts {
		switch account.Status {
		case "available":
			summary.Available++
		case "limited":
			summary.Limited++
		default:
			summary.Error++
		}
	}
	return summary
}

func cloneAccountPoolSnapshot(snapshot *accountPoolSnapshot) *accountPoolSnapshot {
	if snapshot == nil {
		return nil
	}
	copy := *snapshot
	copy.Accounts = make([]accountPoolAccount, len(snapshot.Accounts))
	for index, account := range snapshot.Accounts {
		copy.Accounts[index] = account
		copy.Accounts[index].SubscriptionActiveUntil = copyTimePointer(account.SubscriptionActiveUntil)
		copy.Accounts[index].PrimaryWindow = copyAccountPoolWindow(account.PrimaryWindow)
		copy.Accounts[index].SecondaryWindow = copyAccountPoolWindow(account.SecondaryWindow)
		copy.Accounts[index].WindowGroups = copyAccountPoolWindowGroups(account.WindowGroups)
	}
	return &copy
}

func copyAccountPoolWindowGroups(groups []AccountPoolWindowGroup) []AccountPoolWindowGroup {
	if groups == nil {
		return nil
	}
	copied := make([]AccountPoolWindowGroup, len(groups))
	for index, group := range groups {
		copied[index] = AccountPoolWindowGroup{
			Label:           group.Label,
			PrimaryWindow:   copyAccountPoolWindow(group.PrimaryWindow),
			SecondaryWindow: copyAccountPoolWindow(group.SecondaryWindow),
		}
	}
	return copied
}

func copyAccountPoolWindow(window *AccountPoolWindow) *AccountPoolWindow {
	if window == nil {
		return nil
	}
	copy := *window
	if window.UsedPercent != nil {
		value := *window.UsedPercent
		copy.UsedPercent = &value
	}
	if window.RemainingPercent != nil {
		value := *window.RemainingPercent
		copy.RemainingPercent = &value
	}
	copy.ResetAt = copyTimePointer(window.ResetAt)
	if window.LimitWindowSeconds != nil {
		value := *window.LimitWindowSeconds
		copy.LimitWindowSeconds = &value
	}
	return &copy
}

func copyTimePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
