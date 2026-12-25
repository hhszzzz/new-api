package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/account_pool_setting"
	"golang.org/x/sync/singleflight"
)

const (
	accountPoolManagementURLEnv = "CLIPROXY_MANAGEMENT_URL"
	accountPoolManagementKeyEnv = "CLIPROXY_MANAGEMENT_KEY"

	accountPoolAuthFilesPath = "/auth-files"
	accountPoolAPICallPath   = "/api-call"
	accountPoolCodexUsageURL = "https://chatgpt.com/backend-api/wham/usage"
	accountPoolUsageLimited  = "usage_limit_reached"

	accountPoolClaudeUsageURL   = "https://api.anthropic.com/api/oauth/usage"
	accountPoolClaudeProfileURL = "https://api.anthropic.com/api/oauth/profile"
	accountPoolClaudeBetaHeader = "oauth-2025-04-20"

	accountPoolAntigravityQuotaDailyURL = "https://daily-cloudcode-pa.googleapis.com/v1internal:retrieveUserQuotaSummary"
	accountPoolAntigravityQuotaProdURL  = "https://cloudcode-pa.googleapis.com/v1internal:retrieveUserQuotaSummary"
	accountPoolAntigravityAssistURL     = "https://daily-cloudcode-pa.googleapis.com/v1internal:loadCodeAssist"
	// Google decides which quota groups the summary lists from the client
	// identity. A stale client version is answered with only the third-party
	// pool, so the Gemini pool silently disappears from the summary.
	accountPoolAntigravityUserAgent = "antigravity/cli/2.25.0 (aidev_client; os_type=darwin; arch=arm64)"

	accountPoolPerRequestTimeout = 12 * time.Second
	accountPoolRoundTimeout      = 20 * time.Second
	accountPoolMaxConcurrency    = 4
	accountPoolMaxResponseBytes  = 8 << 20
	accountPoolMaxResetAfter     = 366 * 24 * 60 * 60
)

var (
	ErrAccountPoolNotConfigured = errors.New("account pool management connection is not configured")
	ErrAccountPoolUnavailable   = errors.New("account pool quota data is unavailable")
	errAccountPoolUsageLimited  = errors.New("account pool usage limit reached")

	accountPoolAntigravityQuotaURLs = []string{accountPoolAntigravityQuotaDailyURL, accountPoolAntigravityQuotaProdURL}
	accountPoolProviderLabels       = map[string]string{
		account_pool_setting.ProviderCodex:       "Codex",
		account_pool_setting.ProviderClaude:      "Claude",
		account_pool_setting.ProviderAntigravity: "Antigravity",
	}

	// Upstreams report an exhausted account window through an error envelope whose
	// wording differs per provider: Codex answers usage_limit_reached, Anthropic
	// answers rate_limit_error, and Google answers RESOURCE_EXHAUSTED. All of them
	// mean the same thing here, an exhausted quota window rather than a broken
	// credential or a transient upstream failure.
	accountPoolRateLimitErrorTypes = []string{
		accountPoolUsageLimited,
		"rate_limit_error",
		"rate_limit_exceeded",
		"resource_exhausted",
	}

	// Envelope headers that carry the reset of a window an upstream just refused,
	// most specific first. The provider names its own header and Retry-After is the
	// last resort every provider sets.
	accountPoolResetHeaderNames = []string{
		"Anthropic-Ratelimit-Unified-5h-Reset",
		"Anthropic-Ratelimit-Unified-7d-Reset",
		"Retry-After",
	}

	// Keys whose value may hold or nest an upstream error envelope.
	accountPoolErrorScopeKeys = []string{"error", "detail", "usage", "quota"}
)

type AccountPoolWindow struct {
	UsedPercent        *float64   `json:"used_percent"`
	RemainingPercent   *float64   `json:"remaining_percent"`
	ResetAt            *time.Time `json:"reset_at"`
	LimitWindowSeconds *int64     `json:"limit_window_seconds"`
}

type AccountPoolWindowGroup struct {
	Label           string             `json:"label"`
	PrimaryWindow   *AccountPoolWindow `json:"primary_window"`
	SecondaryWindow *AccountPoolWindow `json:"secondary_window"`
}

type AccountPoolQuotaWindowOverride struct {
	OffsetPercent  float64    `json:"offset_percent"`
	Pinned         bool       `json:"pinned"`
	PinReleaseMode string     `json:"pin_release_mode,omitempty"`
	PinReleaseAt   *time.Time `json:"pin_release_at,omitempty"`
}

type AccountPoolQuotaOverride struct {
	Primary   AccountPoolQuotaWindowOverride `json:"primary"`
	Secondary AccountPoolQuotaWindowOverride `json:"secondary"`
}

type AccountPoolViewAccount struct {
	PublicID                string                   `json:"public_id"`
	Provider                string                   `json:"provider"`
	DisplayName             string                   `json:"display_name"`
	Email                   *string                  `json:"email,omitempty"`
	Status                  string                   `json:"status"`
	Plan                    string                   `json:"plan"`
	SubscriptionActiveUntil *time.Time               `json:"subscription_active_until"`
	PrimaryWindow           *AccountPoolWindow       `json:"primary_window"`
	SecondaryWindow         *AccountPoolWindow       `json:"secondary_window"`
	WindowGroups            []AccountPoolWindowGroup `json:"window_groups"`
	UpdatedAt               time.Time                `json:"updated_at"`
	Stale                   bool                     `json:"stale"`
	// QuotaOverride is only returned to administrators. The displayed windows
	// already carry the adjusted values for every viewer.
	QuotaOverride *AccountPoolQuotaOverride `json:"quota_override,omitempty"`
}

type AccountPoolSummary struct {
	Total     int `json:"total"`
	Available int `json:"available"`
	Limited   int `json:"limited"`
	Error     int `json:"error"`
}

type AccountPoolView struct {
	ServerTime               time.Time `json:"server_time"`
	UpdatedAt                time.Time `json:"updated_at"`
	NextRefreshAt            time.Time `json:"next_refresh_at"`
	ManualRefreshAvailableAt time.Time `json:"manual_refresh_available_at"`
	Stale                    bool      `json:"stale"`
	Partial                  bool      `json:"partial"`
	// Refreshing reports that the served snapshot has passed its own refresh
	// point and a shared round is updating it. It is the normal transient state
	// of an idle pool whose next round has not finished, so it must stay
	// distinct from Stale, which reports data the last round failed to update.
	Refreshing        bool                          `json:"refreshing"`
	Summary           AccountPoolSummary            `json:"summary"`
	ProviderSummaries map[string]AccountPoolSummary `json:"provider_summaries"`
	Accounts          []AccountPoolViewAccount      `json:"accounts"`
}

type AccountPoolSyncStatus struct {
	ManagementKeyConfigured bool       `json:"management_key_configured"`
	ManagementReady         bool       `json:"management_ready"`
	LastSyncAt              *time.Time `json:"last_sync_at"`
	LastSyncStatus          string     `json:"last_sync_status"`
}

type AccountPoolManualRefreshCooldownError struct {
	RetryAfter time.Duration
}

func (err *AccountPoolManualRefreshCooldownError) Error() string {
	return "account pool manual refresh is cooling down"
}

type accountPoolRuntimeConfig struct {
	baseURL *url.URL
	key     string
}

type accountPoolAccount struct {
	PublicID                string
	Provider                string
	DisplayName             string
	Email                   string
	Status                  string
	Plan                    string
	SubscriptionActiveUntil *time.Time
	PrimaryWindow           *AccountPoolWindow
	SecondaryWindow         *AccountPoolWindow
	WindowGroups            []AccountPoolWindowGroup
	UpdatedAt               time.Time
	Stale                   bool
}

type accountPoolSnapshot struct {
	UpdatedAt     time.Time
	NextRefreshAt time.Time
	Stale         bool
	Partial       bool
	Summary       AccountPoolSummary
	Accounts      []accountPoolAccount
}

type accountPoolFetchResult struct {
	accounts  []accountPoolAccount
	attempted int
	succeeded int
	failed    int
}

type accountPoolManager struct {
	mu                       sync.RWMutex
	snapshot                 *accountPoolSnapshot
	manualRefreshAvailableAt time.Time
	lastSyncAt               *time.Time
	lastSyncStatus           string
	now                      func() time.Time
	client                   *http.Client
	refreshGroup             singleflight.Group
	loadRuntimeConfig        func() (accountPoolRuntimeConfig, error)
	loadSetting              func() *account_pool_setting.Setting
	loadQuotaOverrides       func() map[string]account_pool_setting.QuotaOverride
	persistQuotaOverrides    func(map[string]account_pool_setting.QuotaOverride) error
}

type accountPoolRefreshResult struct {
	snapshot  *accountPoolSnapshot
	refreshed bool
}

var (
	defaultAccountPoolManager = newAccountPoolManager()

	// accountPoolQuotaOverrideMu serializes the load-modify-persist cycle so
	// concurrent administrators and background pin releases cannot drop each
	// other's entries. Across multiple gateway instances the last writer wins.
	accountPoolQuotaOverrideMu sync.Mutex
)

func newAccountPoolManager() *accountPoolManager {
	return &accountPoolManager{
		now:                   time.Now,
		client:                newAccountPoolHTTPClient(),
		loadRuntimeConfig:     loadAccountPoolRuntimeConfig,
		loadSetting:           account_pool_setting.GetSettingSnapshot,
		loadQuotaOverrides:    account_pool_setting.GetQuotaOverrides,
		persistQuotaOverrides: model.UpdateAccountPoolQuotaOverrides,
		lastSyncStatus:        "never",
	}
}

func newAccountPoolHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   accountPoolMaxConcurrency,
		MaxConnsPerHost:       accountPoolMaxConcurrency,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: accountPoolPerRequestTimeout,
		ExpectContinueTimeout: time.Second,
		DialContext:           dialer.DialContext,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   accountPoolRoundTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func GetAccountPool(ctx context.Context, role int, userGroups []string, includeEmail bool) (AccountPoolView, error) {
	snapshot, err := defaultAccountPoolManager.get(ctx)
	if err != nil {
		return AccountPoolView{}, err
	}
	return defaultAccountPoolManager.buildView(snapshot, role, userGroups, includeEmail), nil
}

func RefreshAccountPool(ctx context.Context, role int, userGroups []string, includeEmail bool) (AccountPoolView, error) {
	snapshot, err := defaultAccountPoolManager.refreshManually(ctx)
	if err != nil {
		return AccountPoolView{}, err
	}
	return defaultAccountPoolManager.buildView(snapshot, role, userGroups, includeEmail), nil
}

func GetAccountPoolSyncStatus() AccountPoolSyncStatus {
	return defaultAccountPoolManager.syncStatus()
}

func InvalidateAccountPoolCache() {
	defaultAccountPoolManager.invalidate()
}

func SetAccountPoolQuotaOverride(publicID string, override account_pool_setting.QuotaOverride) error {
	return defaultAccountPoolManager.setQuotaOverride(publicID, override)
}

func ClearAccountPoolQuotaOverride(publicID string) error {
	return defaultAccountPoolManager.clearQuotaOverride(publicID)
}

func (manager *accountPoolManager) get(ctx context.Context) (*accountPoolSnapshot, error) {
	now := manager.now()
	manager.mu.RLock()
	snapshot := cloneAccountPoolSnapshot(manager.snapshot)
	manager.mu.RUnlock()
	if snapshot != nil {
		if !now.Before(snapshot.NextRefreshAt) {
			// Quota probes can take an entire refresh round. Let readers use the
			// last snapshot while one shared round updates it in the background.
			// The reader is told the snapshot is being updated through the view's
			// refreshing flag rather than by marking it stale, because nothing
			// about this snapshot failed: it is simply due for its next round.
			manager.startRefresh(account_pool_setting.QuotaRefreshAuto)
		}
		return snapshot, nil
	}
	snapshot, _, err := manager.refresh(ctx, account_pool_setting.QuotaRefreshAuto)
	return snapshot, err
}

func (manager *accountPoolManager) refreshManually(ctx context.Context) (*accountPoolSnapshot, error) {
	now := manager.now()
	setting := manager.loadSetting()
	if setting == nil {
		return nil, ErrAccountPoolUnavailable
	}

	manager.mu.Lock()
	if now.Before(manager.manualRefreshAvailableAt) {
		retryAfter := manager.manualRefreshAvailableAt.Sub(now)
		manager.mu.Unlock()
		return nil, &AccountPoolManualRefreshCooldownError{RetryAfter: retryAfter}
	}
	manager.manualRefreshAvailableAt = now.Add(time.Duration(setting.ManualRefreshCooldown) * time.Second)
	manager.mu.Unlock()

	requestedAt := now
	snapshot, refreshed, err := manager.refresh(ctx, account_pool_setting.QuotaRefreshManual)
	if err != nil {
		return nil, err
	}
	// A manual request may have joined an in-flight automatic round, which only
	// releases automatic pins. Apply the manual release explicitly so pressing
	// refresh always honours a manual-release pin, whoever pressed it.
	if refreshed {
		manager.releaseAccountPoolPinsAfterRefresh(account_pool_setting.QuotaRefreshManual, requestedAt)
	}
	return snapshot, nil
}

func (manager *accountPoolManager) startRefresh(kind string) <-chan singleflight.Result {
	return manager.refreshGroup.DoChan("account-pool", func() (any, error) {
		return manager.performRefresh(kind)
	})
}

func (manager *accountPoolManager) refresh(ctx context.Context, kind string) (*accountPoolSnapshot, bool, error) {
	resultChannel := manager.startRefresh(kind)
	select {
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case result := <-resultChannel:
		if result.Err != nil {
			return nil, false, result.Err
		}
		round, ok := result.Val.(*accountPoolRefreshResult)
		if !ok || round == nil || round.snapshot == nil {
			return nil, false, ErrAccountPoolUnavailable
		}
		return cloneAccountPoolSnapshot(round.snapshot), round.refreshed, nil
	}
}

func (manager *accountPoolManager) performRefresh(kind string) (*accountPoolRefreshResult, error) {
	roundStart := manager.now()
	setting := manager.loadSetting()
	if setting == nil {
		return nil, ErrAccountPoolUnavailable
	}
	config, err := manager.loadRuntimeConfig()
	if err != nil {
		manager.recordFailedSync()
		snapshot, fallbackErr := manager.fallbackSnapshot(setting, err)
		return &accountPoolRefreshResult{snapshot: snapshot}, fallbackErr
	}

	roundContext, cancel := context.WithTimeout(context.Background(), accountPoolRoundTimeout)
	defer cancel()
	result, err := manager.fetchRound(roundContext, config)
	if err != nil {
		manager.recordFailedSync()
		snapshot, fallbackErr := manager.fallbackSnapshot(setting, err)
		return &accountPoolRefreshResult{snapshot: snapshot}, fallbackErr
	}

	now := manager.now()
	manager.mu.RLock()
	previous := cloneAccountPoolSnapshot(manager.snapshot)
	manager.mu.RUnlock()
	if result.failed > 0 && previous != nil {
		mergeStaleAccountPoolRows(result.accounts, previous.Accounts)
	}
	sortAccountPoolAccounts(result.accounts)
	renumberAccountPoolDisplayNames(result.accounts)

	nextRefreshAt, overdue := calculateAccountPoolNextRefresh(result.accounts, *setting, now)
	partial := result.failed > 0
	snapshot := &accountPoolSnapshot{
		UpdatedAt:     now,
		NextRefreshAt: nextRefreshAt,
		Stale:         partial || overdue,
		Partial:       partial,
		Accounts:      result.accounts,
	}
	snapshot.Summary = summarizeAccountPoolAccounts(snapshot.Accounts)

	manager.mu.Lock()
	manager.snapshot = cloneAccountPoolSnapshot(snapshot)
	manager.lastSyncAt = copyTimePointer(&now)
	if partial {
		manager.lastSyncStatus = "partial"
	} else {
		manager.lastSyncStatus = "success"
	}
	manager.mu.Unlock()
	manager.releaseAccountPoolPinsAfterRefresh(kind, roundStart)
	return &accountPoolRefreshResult{snapshot: snapshot, refreshed: true}, nil
}

func (manager *accountPoolManager) fallbackSnapshot(setting *account_pool_setting.Setting, cause error) (*accountPoolSnapshot, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.snapshot == nil {
		if errors.Is(cause, ErrAccountPoolNotConfigured) {
			return nil, ErrAccountPoolNotConfigured
		}
		return nil, ErrAccountPoolUnavailable
	}

	now := manager.now()
	fallback := cloneAccountPoolSnapshot(manager.snapshot)
	fallback.Stale = true
	fallback.Partial = true
	retrySeconds := setting.NearResetRefreshSeconds
	if retrySeconds < 30 {
		retrySeconds = 30
	}
	fallback.NextRefreshAt = nextAccountPoolRefreshBoundary(
		now,
		time.Duration(retrySeconds)*time.Second,
	)
	manager.snapshot = cloneAccountPoolSnapshot(fallback)
	return fallback, nil
}

func (manager *accountPoolManager) recordFailedSync() {
	now := manager.now()
	manager.mu.Lock()
	manager.lastSyncAt = copyTimePointer(&now)
	manager.lastSyncStatus = "failed"
	manager.mu.Unlock()
}

func (manager *accountPoolManager) invalidate() {
	manager.mu.Lock()
	manager.snapshot = nil
	manager.mu.Unlock()
	manager.refreshGroup.Forget("account-pool")
}

func (manager *accountPoolManager) syncStatus() AccountPoolSyncStatus {
	config, configErr := manager.loadRuntimeConfig()
	keyConfigured := strings.TrimSpace(os.Getenv(accountPoolManagementKeyEnv)) != ""
	if configErr == nil {
		keyConfigured = config.key != ""
	}

	manager.mu.RLock()
	status := AccountPoolSyncStatus{
		ManagementKeyConfigured: keyConfigured,
		ManagementReady:         configErr == nil,
		LastSyncAt:              copyTimePointer(manager.lastSyncAt),
		LastSyncStatus:          manager.lastSyncStatus,
	}
	manager.mu.RUnlock()
	return status
}
