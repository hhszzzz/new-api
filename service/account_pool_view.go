package service

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
)

func (manager *accountPoolManager) buildView(snapshot *accountPoolSnapshot, role int, userGroups []string, includeEmail bool) AccountPoolView {
	now := manager.now()
	setting := manager.loadSetting()
	overrides := manager.loadQuotaOverrides()
	manager.mu.RLock()
	manualAvailableAt := manager.manualRefreshAvailableAt
	manager.mu.RUnlock()
	if manualAvailableAt.IsZero() || manualAvailableAt.Before(now) {
		manualAvailableAt = now
	}

	view := AccountPoolView{
		ServerTime:               now,
		UpdatedAt:                snapshot.UpdatedAt,
		NextRefreshAt:            snapshot.NextRefreshAt,
		ManualRefreshAvailableAt: manualAvailableAt,
		Stale:                    snapshot.Stale,
		Partial:                  snapshot.Partial,
		Refreshing:               !now.Before(snapshot.NextRefreshAt),
		ProviderSummaries:        map[string]AccountPoolSummary{},
		Accounts:                 make([]AccountPoolViewAccount, 0, len(snapshot.Accounts)),
	}
	for _, account := range snapshot.Accounts {
		if setting == nil || !setting.CanAccessProvider(role, userGroups, account.Provider) {
			continue
		}
		item := AccountPoolViewAccount{
			PublicID:                account.PublicID,
			Provider:                account.Provider,
			DisplayName:             account.DisplayName,
			Status:                  account.Status,
			Plan:                    account.Plan,
			SubscriptionActiveUntil: copyTimePointer(account.SubscriptionActiveUntil),
			PrimaryWindow:           copyAccountPoolWindow(account.PrimaryWindow),
			SecondaryWindow:         copyAccountPoolWindow(account.SecondaryWindow),
			WindowGroups:            copyAccountPoolWindowGroups(account.WindowGroups),
			UpdatedAt:               account.UpdatedAt,
			Stale:                   account.Stale,
		}
		if includeEmail && strings.TrimSpace(account.Email) != "" {
			email := account.Email
			item.Email = &email
		}
		if override, exists := overrides[account.PublicID]; exists {
			effect := applyAccountPoolQuotaOverride(&item, override, now)
			item.Status = accountPoolOverrideStatus(item.Status, effect)
			if role >= common.RoleAdminUser {
				item.QuotaOverride = accountPoolQuotaOverrideView(override, now)
			}
		}
		view.ProviderSummaries[account.Provider] = incrementAccountPoolSummary(view.ProviderSummaries[account.Provider], item.Status)
		view.Summary = incrementAccountPoolSummary(view.Summary, item.Status)
		view.Accounts = append(view.Accounts, item)
	}
	return view
}
