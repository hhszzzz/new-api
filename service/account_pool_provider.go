package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/account_pool_setting"
)

func (manager *accountPoolManager) fetchRound(ctx context.Context, config accountPoolRuntimeConfig) (accountPoolFetchResult, error) {
	requestContext, cancel := context.WithTimeout(ctx, accountPoolPerRequestTimeout)
	files, err := manager.fetchAuthFiles(requestContext, config)
	cancel()
	if err != nil {
		return accountPoolFetchResult{}, ErrAccountPoolUnavailable
	}

	now := manager.now()
	result := accountPoolFetchResult{accounts: make([]accountPoolAccount, 0, len(files))}
	type preparedAccount struct {
		account   accountPoolAccount
		authIndex string
		accountID string
		projectID string
		ready     bool
	}
	prepared := make([]preparedAccount, 0, len(files))
	preparedByID := make(map[string]int, len(files))
	for _, file := range files {
		provider := accountPoolFileProvider(file)
		account, authIndex, accountID, projectID, ready := buildAccountPoolAccount(file, provider, config.key, now)
		if existingIndex, exists := preparedByID[account.PublicID]; exists {
			existing := &prepared[existingIndex]
			if !existing.ready && ready {
				*existing = preparedAccount{account: account, authIndex: authIndex, accountID: accountID, projectID: projectID, ready: true}
				continue
			}
			if existing.account.Email == "" {
				existing.account.Email = account.Email
			}
			if existing.account.Plan == "unknown" && account.Plan != "unknown" {
				existing.account.Plan = account.Plan
			}
			if existing.account.SubscriptionActiveUntil == nil {
				existing.account.SubscriptionActiveUntil = copyTimePointer(account.SubscriptionActiveUntil)
			}
			continue
		}
		preparedByID[account.PublicID] = len(prepared)
		prepared = append(prepared, preparedAccount{
			account: account, authIndex: authIndex, accountID: accountID, projectID: projectID, ready: ready,
		})
	}
	type pendingAccount struct {
		index     int
		provider  string
		authIndex string
		accountID string
		projectID string
	}
	pending := make([]pendingAccount, 0, len(prepared))
	for _, candidate := range prepared {
		result.accounts = append(result.accounts, candidate.account)
		if candidate.ready {
			pending = append(pending, pendingAccount{
				index:     len(result.accounts) - 1,
				provider:  candidate.account.Provider,
				authIndex: candidate.authIndex,
				accountID: candidate.accountID,
				projectID: candidate.projectID,
			})
		} else if candidate.account.Status == "error" {
			result.failed++
		}
	}
	result.attempted = len(pending)
	if len(pending) == 0 {
		if result.failed > 0 {
			return result, ErrAccountPoolUnavailable
		}
		return result, nil
	}

	semaphore := make(chan struct{}, accountPoolMaxConcurrency)
	type quotaResult struct {
		index   int
		payload map[string]interface{}
		err     error
	}
	resultChannel := make(chan quotaResult, len(pending))
	var waitGroup sync.WaitGroup
	for _, account := range pending {
		account := account
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			select {
			case semaphore <- struct{}{}:
				defer func() { <-semaphore }()
			case <-ctx.Done():
				resultChannel <- quotaResult{index: account.index, err: ctx.Err()}
				return
			}
			requestContext, requestCancel := context.WithTimeout(ctx, accountPoolPerRequestTimeout)
			payload, requestErr := manager.fetchAccountPoolQuota(requestContext, config, account.provider, account.authIndex, account.accountID, account.projectID)
			requestCancel()
			resultChannel <- quotaResult{index: account.index, err: requestErr, payload: payload}
		}()
	}
	waitGroup.Wait()
	close(resultChannel)

	for quota := range resultChannel {
		if errors.Is(quota.err, errAccountPoolUsageLimited) {
			// A refusal reports no usage numbers, so the window is synthesized from the
			// refusal itself rather than left empty; an empty window is exactly the state
			// where the pool stops showing quota data.
			applyAccountPoolQuotaLimited(&result.accounts[quota.index], quota.payload, now)
			result.accounts[quota.index].Status = "limited"
			result.accounts[quota.index].UpdatedAt = now
			result.accounts[quota.index].Stale = false
			result.succeeded++
			continue
		}
		if quota.err != nil {
			result.failed++
			result.accounts[quota.index].Status = "error"
			result.accounts[quota.index].Stale = true
			continue
		}
		limited, applyErr := applyAccountPoolUsagePayload(&result.accounts[quota.index], quota.payload, now)
		if applyErr != nil {
			result.failed++
			result.accounts[quota.index].Status = "error"
			result.accounts[quota.index].Stale = true
			continue
		}
		if limited {
			result.accounts[quota.index].Status = "limited"
		} else {
			result.accounts[quota.index].Status = "available"
		}
		result.accounts[quota.index].UpdatedAt = now
		result.accounts[quota.index].Stale = false
		result.succeeded++
	}
	if result.attempted > 0 && result.succeeded == 0 {
		return result, ErrAccountPoolUnavailable
	}
	return result, nil
}

func (manager *accountPoolManager) fetchAuthFiles(ctx context.Context, config accountPoolRuntimeConfig) ([]map[string]interface{}, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, accountPoolManagementEndpoint(config, accountPoolAuthFilesPath), nil)
	if err != nil {
		return nil, err
	}
	setAccountPoolManagementHeaders(request, config.key)
	response, err := manager.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, ErrAccountPoolUnavailable
	}

	var payload struct {
		Files []map[string]interface{} `json:"files"`
	}
	if err := decodeAccountPoolJSON(response.Body, &payload); err != nil {
		return nil, err
	}
	files := make([]map[string]interface{}, 0, len(payload.Files))
	for _, file := range payload.Files {
		if accountPoolFileProvider(file) != "" {
			files = append(files, file)
		}
	}
	return files, nil
}

type accountPoolQuotaProvider interface {
	fetchQuota(context.Context, *accountPoolManager, accountPoolRuntimeConfig, string, string, string) (map[string]interface{}, error)
	applyUsage(*accountPoolAccount, map[string]any, time.Time) (bool, error)
	applyRefusalPlan(*accountPoolAccount, map[string]interface{})
}

type codexAccountPoolProvider struct{}
type claudeAccountPoolProvider struct{}
type antigravityAccountPoolProvider struct{}

var accountPoolQuotaProviders = map[string]accountPoolQuotaProvider{
	account_pool_setting.ProviderCodex:       codexAccountPoolProvider{},
	account_pool_setting.ProviderClaude:      claudeAccountPoolProvider{},
	account_pool_setting.ProviderAntigravity: antigravityAccountPoolProvider{},
}

func accountPoolQuotaProviderFor(provider string) accountPoolQuotaProvider {
	if quotaProvider := accountPoolQuotaProviders[provider]; quotaProvider != nil {
		return quotaProvider
	}
	return codexAccountPoolProvider{}
}

func (codexAccountPoolProvider) fetchQuota(ctx context.Context, manager *accountPoolManager, config accountPoolRuntimeConfig, authIndex string, accountID string, _ string) (map[string]interface{}, error) {
	return manager.fetchCodexUsage(ctx, config, authIndex, accountID)
}

func (codexAccountPoolProvider) applyUsage(account *accountPoolAccount, payload map[string]any, now time.Time) (bool, error) {
	return applyCodexUsagePayload(account, payload, now)
}

func (codexAccountPoolProvider) applyRefusalPlan(_ *accountPoolAccount, _ map[string]interface{}) {}

func (claudeAccountPoolProvider) fetchQuota(ctx context.Context, manager *accountPoolManager, config accountPoolRuntimeConfig, authIndex string, _, _ string) (map[string]interface{}, error) {
	return manager.fetchClaudeUsage(ctx, config, authIndex)
}

func (claudeAccountPoolProvider) applyUsage(account *accountPoolAccount, payload map[string]any, now time.Time) (bool, error) {
	return applyClaudeUsagePayload(account, payload, now)
}

func (claudeAccountPoolProvider) applyRefusalPlan(account *accountPoolAccount, payload map[string]interface{}) {
	if profile := firstAccountPoolMap(payload, "profile"); profile != nil {
		account.Plan = accountPoolClaudePlan(profile)
	}
}

func (antigravityAccountPoolProvider) fetchQuota(ctx context.Context, manager *accountPoolManager, config accountPoolRuntimeConfig, authIndex string, _, projectID string) (map[string]interface{}, error) {
	return manager.fetchAntigravityQuota(ctx, config, authIndex, projectID)
}

func (antigravityAccountPoolProvider) applyUsage(account *accountPoolAccount, payload map[string]any, now time.Time) (bool, error) {
	return applyAntigravityQuotaPayload(account, payload, now)
}

func (antigravityAccountPoolProvider) applyRefusalPlan(account *accountPoolAccount, payload map[string]interface{}) {
	if assist := firstAccountPoolMap(payload, "code_assist"); assist != nil {
		account.Plan = accountPoolAntigravityPlan(assist)
	}
}

// fetchAccountPoolQuota probes per-account usage through a provider-specific adapter.
func (manager *accountPoolManager) fetchAccountPoolQuota(
	ctx context.Context,
	config accountPoolRuntimeConfig,
	provider string,
	authIndex string,
	accountID string,
	projectID string,
) (map[string]interface{}, error) {
	return accountPoolQuotaProviderFor(provider).fetchQuota(ctx, manager, config, authIndex, accountID, projectID)
}

func (manager *accountPoolManager) callAccountPoolAPI(
	ctx context.Context,
	config accountPoolRuntimeConfig,
	authIndex string,
	method string,
	url string,
	headers map[string]string,
	data map[string]any,
) (map[string]interface{}, error) {
	requestPayload := map[string]interface{}{
		"auth_index": authIndex,
		"method":     method,
		"url":        url,
		"header":     headers,
	}
	if data != nil {
		encodedData, err := common.Marshal(data)
		if err != nil {
			return nil, err
		}
		requestPayload["data"] = string(encodedData)
	}
	body, err := common.Marshal(requestPayload)
	if err != nil {
		return nil, err
	}
	return manager.postAccountPoolAPICall(ctx, config, body)
}

func (manager *accountPoolManager) postAccountPoolAPICall(ctx context.Context, config accountPoolRuntimeConfig, body []byte) (map[string]interface{}, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		accountPoolManagementEndpoint(config, accountPoolAPICallPath),
		bytes.NewReader(body),
	)
	if err != nil {
		return nil, err
	}
	setAccountPoolManagementHeaders(request, config.key)
	request.Header.Set("Content-Type", "application/json")
	response, err := manager.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, ErrAccountPoolUnavailable
	}

	var apiResponse struct {
		StatusCode int                    `json:"status_code"`
		Header     map[string]interface{} `json:"header"`
		Body       interface{}            `json:"body"`
	}
	if err := decodeAccountPoolJSON(response.Body, &apiResponse); err != nil {
		return nil, err
	}
	payload, err := normalizeAccountPoolPayload(apiResponse.Body)
	if err != nil {
		return nil, err
	}
	if isAccountPoolUsageLimitPayload(payload) {
		// A refusal body names the exhausted window but rarely its reset, and the
		// response headers are the only other reset evidence the envelope carries.
		// Recording it here keeps the reset with the payload the caller renders.
		if accountPoolResetAt(payload, manager.now()) == nil {
			if resetAt := accountPoolEnvelopeReset(apiResponse.Header, manager.now()); resetAt != nil {
				payload["resets_at"] = resetAt.Format(time.RFC3339Nano)
			}
		}
		return payload, errAccountPoolUsageLimited
	}
	if apiResponse.StatusCode < http.StatusOK || apiResponse.StatusCode >= http.StatusMultipleChoices {
		return nil, ErrAccountPoolUnavailable
	}
	return payload, nil
}
