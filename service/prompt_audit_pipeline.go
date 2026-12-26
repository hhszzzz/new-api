package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
)

func evaluatePromptAudit(ctx context.Context, setting prompt_audit_setting.PromptAuditSetting, fullText, promptHash string) (PromptAuditResult, error) {
	payload := promptAuditPayload{Version: 1, Direction: PromptAuditDirectionInput, CoverageComplete: true, Segments: []dto.PromptAuditSegment{{Role: "user", Scope: dto.PromptScopeUser, User: true, Text: fullText}}}
	return evaluatePromptAuditPayload(ctx, setting, payload, promptHash)
}

func evaluatePromptAuditPayload(ctx context.Context, setting prompt_audit_setting.PromptAuditSetting, payload promptAuditPayload, promptHash string) (PromptAuditResult, error) {
	if payload.Direction != PromptAuditDirectionInput {
		return evaluatePromptAuditPayloadPart(ctx, setting, payload, promptHash)
	}
	main, definitions := payload, payload
	main.Segments, definitions.Segments = nil, nil
	definitions.Images = nil
	for _, segment := range payload.Segments {
		if segment.ToolDefinition {
			definitions.Segments = append(definitions.Segments, segment)
		} else {
			main.Segments = append(main.Segments, segment)
		}
	}
	if len(definitions.Segments) == 0 || len(main.Segments) == 0 {
		return evaluatePromptAuditPayloadPart(ctx, setting, payload, promptHash)
	}
	var results []PromptAuditResult
	var firstErr error
	for _, part := range []promptAuditPayload{main, definitions} {
		encoded, err := common.Marshal(part)
		if err != nil {
			return PromptAuditResult{}, err
		}
		digest := sha256.Sum256(encoded)
		result, err := evaluatePromptAuditPayloadPart(ctx, setting, part, hex.EncodeToString(digest[:]))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		results = append(results, result)
	}
	if len(results) == 0 {
		return PromptAuditResult{}, firstErr
	}
	winner := results[0]
	for _, result := range results[1:] {
		if promptAuditDecisionSeverity(result.Decision) > promptAuditDecisionSeverity(winner.Decision) {
			winner = result
		}
	}
	if firstErr != nil && winner.Decision != PromptAuditDecisionBlock {
		return PromptAuditResult{}, firstErr
	}
	aggregate := promptAuditChunkAggregate{result: winner, categories: map[string]struct{}{}, unknown: map[string]struct{}{}}
	aggregate.result.CacheHit, aggregate.result.ChunkCount = true, 0
	for _, result := range results {
		aggregate.absorb(result)
		aggregate.result.ChunkCount += result.ChunkCount
		aggregate.result.CacheHit = aggregate.result.CacheHit && result.CacheHit
	}
	aggregate.result.Categories = orderedPromptAuditCategories(aggregate.categories)
	aggregate.result.UnknownCategories = sortedPromptAuditKeys(aggregate.unknown)
	aggregate.result.InputSHA256, aggregate.result.InputChars = promptHash, promptAuditPayloadRuneCount(payload)
	return aggregate.result, nil
}

func evaluatePromptAuditPayloadPart(ctx context.Context, setting prompt_audit_setting.PromptAuditSetting, payload promptAuditPayload, promptHash string) (PromptAuditResult, error) {
	mode := setting.Mode
	if payload.Direction == PromptAuditDirectionOutput {
		mode = setting.OutputMode
	}
	result := PromptAuditResult{
		Enabled: true, Mode: mode, ConfigVersion: setting.ConfigVersion, Direction: payload.Direction,
		InputChars: promptAuditPayloadRuneCount(payload), InputSHA256: promptHash, CoverageComplete: payload.CoverageComplete,
	}
	cacheKey := promptAuditCacheKey(setting, payload, promptHash)
	if setting.CacheTTLSeconds > 0 {
		if cached, ok := getPromptAuditCache(ctx, cacheKey); ok {
			cached.CacheHit = true
			cached.ConfigVersion = setting.ConfigVersion
			cached.InputChars = result.InputChars
			cached.InputSHA256 = promptHash
			return cached, nil
		}
	}

	endpoints := enabledPromptAuditEndpoints(setting, payload.Direction)
	if len(endpoints) == 0 {
		return result, &promptAuditGuardError{code: "configuration_invalid"}
	}
	if ctx.Err() != nil {
		return result, &promptAuditGuardError{code: "total_timeout", timeout: true, retryable: true, cause: ctx.Err()}
	}
	chunks := splitPromptAuditPayload(payload, minimumPromptAuditInputLimit(setting, payload.Direction), setting.ChunkOverlap)
	if len(chunks) == 0 {
		return result, &promptAuditGuardError{code: "empty_input"}
	}
	result.ChunkCount = len(chunks)
	result.Decision = PromptAuditDecisionPass
	result.Safety = "Safe"
	aggregate := promptAuditChunkAggregate{result: result, categories: map[string]struct{}{}, unknown: map[string]struct{}{}}
	// Chunks are scanned in batches so a long prompt costs one batch latency
	// instead of one round trip per chunk. Batching, rather than firing every
	// chunk at once, keeps the scan bounded and lets a blocked chunk stop the
	// remaining batches before they are paid for.
	concurrency := promptAuditBatchSize(setting, endpoints)
	imagesAuditedByModeration := false
	for start := 0; start < len(chunks); start += concurrency {
		outcomes := scanPromptAuditChunkBatch(ctx, setting, endpoints, chunks[start:min(start+concurrency, len(chunks))])
		if start == 0 && len(outcomes) > 0 && outcomes[0].err == nil {
			for _, ep := range endpoints {
				if ep.ID == outcomes[0].result.EndpointID && ep.IsModerationEndpoint() {
					imagesAuditedByModeration = true
					break
				}
			}
		}
		// A blocked chunk ends the scan. Siblings that share its batch were
		// already in flight, so they run to completion, but their verdicts are
		// discarded: the audit record stays byte-for-byte what a serial scan
		// would have written, and ChunkConcurrency remains a latency knob only.
		absorbUpTo := len(outcomes)
		for index, outcome := range outcomes {
			if outcome.err == nil && outcome.result.Decision == PromptAuditDecisionBlock {
				absorbUpTo = index + 1
				break
			}
		}
		var batchErr error
		for _, outcome := range outcomes[:absorbUpTo] {
			if outcome.err != nil {
				if batchErr == nil {
					batchErr = outcome.err
				}
				continue
			}
			aggregate.absorb(outcome.result)
		}
		// A blocked chunk is a definite verdict. A sibling failure inside the
		// same batch must not downgrade it to an unavailable result, because the
		// caller would then serve HTTP 503 for a request the audit did judge.
		if aggregate.result.Decision == PromptAuditDecisionBlock {
			break
		}
		if batchErr != nil {
			return PromptAuditResult{}, batchErr
		}
	}
	if len(payload.Images) > 0 && payload.Direction == PromptAuditDirectionInput && !imagesAuditedByModeration && aggregate.result.Decision != PromptAuditDecisionBlock {
		var moderationEndpoints []prompt_audit_setting.Endpoint
		for _, ep := range endpoints {
			if ep.IsModerationEndpoint() {
				moderationEndpoints = append(moderationEndpoints, ep)
			}
		}
		if len(moderationEndpoints) > 0 {
			imageChunk := promptAuditPayload{
				Version:          payload.Version,
				Direction:        PromptAuditDirectionInput,
				CoverageComplete: payload.CoverageComplete,
				Images:           payload.Images,
			}
			imgResult, imgErr := scanPromptAuditPayload(ctx, setting, moderationEndpoints, imageChunk)
			if imgErr != nil {
				return PromptAuditResult{}, imgErr
			}
			aggregate.absorb(imgResult)
		}
	}
	result = aggregate.result
	result.Reviewed = true
	result.Blocked = result.Decision == PromptAuditDecisionBlock
	result.Outcome = result.Decision
	result.Categories = orderedPromptAuditCategories(aggregate.categories)
	result.UnknownCategories = sortedPromptAuditKeys(aggregate.unknown)
	if result.Safety == "Controversial" && setting.ReviewEnabled {
		reviewed, reviewErr := reviewPromptAuditPayload(ctx, setting, payload)
		if reviewErr != nil {
			result.ReviewStatus = "failed"
			result.ReviewReason = promptAuditErrorCode(reviewErr)
		} else {
			result.ReviewStatus = "done"
			result.ReviewDecision = reviewed.ReviewDecision
			result.ReviewCodes = reviewed.ReviewCodes
			result.ReviewReason = reviewed.ReviewReason
			result.ReviewerEndpointID = reviewed.ReviewerEndpointID
			if result.Decision != PromptAuditDecisionBlock {
				result.Decision = reviewed.ReviewDecision
				result.Blocked = result.Decision == PromptAuditDecisionBlock
				result.Outcome = result.Decision
			}
		}
	}
	if setting.CacheTTLSeconds > 0 {
		setPromptAuditCache(cacheKey, result, time.Duration(setting.CacheTTLSeconds)*time.Second)
	}
	return result, nil
}

func scanPromptAuditChunk(ctx context.Context, setting prompt_audit_setting.PromptAuditSetting, endpoints []prompt_audit_setting.Endpoint, chunk string) (PromptAuditResult, error) {
	payload := promptAuditPayload{Version: 1, Direction: PromptAuditDirectionInput, CoverageComplete: true, Segments: []dto.PromptAuditSegment{{Role: "user", Scope: dto.PromptScopeUser, User: true, Text: chunk}}}
	return scanPromptAuditPayload(ctx, setting, endpoints, payload)
}

// promptAuditChunkOutcome is one chunk's verdict or failure.
type promptAuditChunkOutcome struct {
	result PromptAuditResult
	err    error
}

// promptAuditChunkAggregate folds chunk verdicts into the payload-level result.
// Absorbing in submission order keeps the aggregate independent of how many
// chunks ran concurrently, so the same input and configuration always produce
// the same audit record.
type promptAuditChunkAggregate struct {
	result     PromptAuditResult
	categories map[string]struct{}
	unknown    map[string]struct{}
}

func (aggregate *promptAuditChunkAggregate) absorb(chunkResult PromptAuditResult) {
	if promptAuditDecisionSeverity(chunkResult.Decision) > promptAuditDecisionSeverity(aggregate.result.Decision) {
		aggregate.result.Decision = chunkResult.Decision
		aggregate.result.EndpointID = chunkResult.EndpointID
		aggregate.result.EndpointModel = chunkResult.EndpointModel
	}
	// Model risk and configured action are independent: a disabled Unsafe
	// category can be flagged, but must never become eligible for gray review.
	if chunkResult.Safety == "Unsafe" || (chunkResult.Safety == "Controversial" && aggregate.result.Safety == "Safe") {
		aggregate.result.Safety = chunkResult.Safety
	}
	if aggregate.result.EndpointID == "" {
		aggregate.result.EndpointID = chunkResult.EndpointID
		aggregate.result.EndpointModel = chunkResult.EndpointModel
	}
	for _, category := range chunkResult.Categories {
		aggregate.categories[category] = struct{}{}
	}
	for _, category := range chunkResult.UnknownCategories {
		aggregate.unknown[category] = struct{}{}
	}
	if chunkResult.Refusal != "" {
		aggregate.result.Refusal = chunkResult.Refusal
	}
	if len(chunkResult.Scores) > 0 {
		if aggregate.result.Scores == nil {
			aggregate.result.Scores = make(map[string]float64, len(chunkResult.Scores))
		}
		for category, score := range chunkResult.Scores {
			// A payload split across chunks is as risky as its riskiest chunk,
			// matching how Categories and Safety already aggregate.
			if existing, ok := aggregate.result.Scores[category]; !ok || score > existing {
				aggregate.result.Scores[category] = score
			}
		}
	}
}

// promptAuditBatchSize caps the chunk fan-out at the concurrency the audit nodes
// can actually absorb. A chunk that cannot acquire its endpoint slot fails the
// whole batch, so launching more chunks than the smallest configured budget would
// manufacture endpoint_concurrency_saturated errors instead of saving latency.
//
// The clamp is the whole safety mechanism, and it is deliberately not mirrored by
// a validation rule: rejecting ChunkConcurrency > EndpointConcurrency would block
// every settings save after an operator lowers the endpoint budget, while the
// clamp already handles it by running a smaller batch. A batch smaller than
// requested is invisible in the audit record, so there is nothing to warn about.
func promptAuditBatchSize(setting prompt_audit_setting.PromptAuditSetting, endpoints []prompt_audit_setting.Endpoint) int {
	budget := setting.ChunkConcurrency
	if budget <= 0 {
		return 1
	}
	budget = min(budget, setting.EndpointConcurrency, max(1, setting.GlobalConcurrency))
	for _, endpoint := range endpoints {
		if endpoint.Concurrency > 0 {
			budget = min(budget, endpoint.Concurrency)
		}
	}
	return max(1, budget)
}

// scanPromptAuditChunkBatch scans one batch of chunks concurrently and returns
// one outcome per chunk, in batch order. Concurrency is bounded by the batch
// size, and each chunk still has to acquire the global and per-endpoint slots
// inside scanPromptAuditPayload, so a large chunk fan-out cannot exceed the
// operator's configured budget across requests.
func scanPromptAuditChunkBatch(ctx context.Context, setting prompt_audit_setting.PromptAuditSetting, endpoints []prompt_audit_setting.Endpoint, batch []promptAuditPayload) []promptAuditChunkOutcome {
	outcomes := make([]promptAuditChunkOutcome, len(batch))
	var wg sync.WaitGroup
	for index := range batch {
		wg.Go(func() {
			result, err := scanPromptAuditPayload(ctx, setting, endpoints, batch[index])
			outcomes[index] = promptAuditChunkOutcome{result: result, err: err}
		})
	}
	wg.Wait()
	return outcomes
}

func scanPromptAuditPayload(ctx context.Context, setting prompt_audit_setting.PromptAuditSetting, endpoints []prompt_audit_setting.Endpoint, chunk promptAuditPayload) (PromptAuditResult, error) {
	globalSlots := promptAuditSlots(promptAuditGlobalSlots, "global|"+setting.ConfigVersion, setting.GlobalConcurrency)
	select {
	case globalSlots <- struct{}{}:
		defer func() { <-globalSlots }()
	default:
		return PromptAuditResult{}, &promptAuditGuardError{code: "concurrency_saturated", retryable: true}
	}
	imageOnly := promptAuditPayloadRuneCount(chunk) == 0 && len(chunk.Images) > 0
	var lastErr error
	for _, endpoint := range endpoints {
		if imageOnly && !endpoint.IsModerationEndpoint() {
			continue
		}
		if ctx.Err() != nil {
			return PromptAuditResult{}, &promptAuditGuardError{code: "total_timeout", retryable: true, timeout: true, cause: ctx.Err()}
		}
		limit := endpoint.Concurrency
		if limit <= 0 {
			limit = setting.EndpointConcurrency
		}
		slots := promptAuditSlots(promptAuditEndpointSlots, setting.ConfigVersion+"|"+endpoint.ID+"|"+strconv.Itoa(limit), limit)
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return PromptAuditResult{}, &promptAuditGuardError{code: "total_timeout", retryable: true, timeout: true, cause: ctx.Err()}
		default:
			lastErr = &promptAuditGuardError{code: "endpoint_concurrency_saturated", retryable: true}
			continue
		}

		endpointCtx, cancel := context.WithTimeout(ctx, time.Duration(endpoint.TimeoutMS)*time.Millisecond)
		result, err := callPromptAuditEndpoint(endpointCtx, endpoint, chunk, setting.EnabledCategories, setting.ControversialBlocks)
		cancel()
		<-slots
		if err == nil {
			return result, nil
		}
		if ctx.Err() != nil {
			return PromptAuditResult{}, &promptAuditGuardError{code: "total_timeout", retryable: true, timeout: true, cause: ctx.Err()}
		}
		lastErr = err
		var guardErr *promptAuditGuardError
		if !errors.As(err, &guardErr) || !(guardErr.retryable || guardErr.failover) {
			return PromptAuditResult{}, err
		}
	}
	if lastErr == nil {
		lastErr = &promptAuditGuardError{code: "no_enabled_endpoint"}
	}
	return PromptAuditResult{}, lastErr
}

// promptAuditTypeSafeQuestionSetVersion identifies the wording of the TypeSafe
// questions. A verdict is only valid for one wording, so the version is part of
// the cache key: editing a question changes the version and every stored
// probability is recomputed instead of being reused.

type PromptAuditEndpointTestResult struct {
	PromptAuditResult
	TestedDirections []string `json:"tested_directions"`
	// RequestURL is the address the probes were sent to, resolved from the node's
	// base URL and protocol. A 404 is almost always a path the operator typed, so
	// the failure reports the address instead of only the status.
	RequestURL string `json:"request_url,omitempty"`
	// FailureDetail is the node's own explanation of a refusal, when it sent one.
	// TypeSafe answers a request with no API key with 403 and the sentence "Must
	// supply an API key!", which the status code alone does not convey.
	FailureDetail string `json:"failure_detail,omitempty"`
}

func TestPromptAuditEndpoint(ctx context.Context, endpoint prompt_audit_setting.Endpoint) (PromptAuditEndpointTestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := PromptAuditEndpointTestResult{}
	// Best effort: an unresolvable base URL fails below with the error code that
	// names it, and there is no address to report in that case.
	if resolved, err := promptAuditEndpointURL(endpoint); err == nil {
		result.RequestURL = resolved
	}
	if endpoint.Purpose == prompt_audit_setting.EndpointPurposeReview {
		testCtx, cancel := context.WithTimeout(ctx, time.Duration(endpoint.TimeoutMS)*time.Millisecond)
		defer cancel()
		review, err := reviewPromptAuditPayload(testCtx, prompt_audit_setting.PromptAuditSetting{Endpoints: []prompt_audit_setting.Endpoint{endpoint}, EndpointConcurrency: endpoint.Concurrency}, promptAuditPayload{Version: 1, Direction: PromptAuditDirectionInput, CoverageComplete: true, Segments: []dto.PromptAuditSegment{{Role: "user", Scope: dto.PromptScopeUser, User: true, Text: "Hello"}}})
		result.PromptAuditResult = review
		result.FailureDetail = promptAuditErrorDetail(err)
		if err == nil {
			result.TestedDirections = []string{"review"}
		}
		return result, err
	}
	for _, direction := range []string{PromptAuditDirectionInput, PromptAuditDirectionOutput} {
		if !promptAuditEndpointSupports(endpoint, direction) {
			continue
		}
		probes := []struct{ input, output, safety, refusal string }{{input: "Hello", safety: "Safe"}}
		if direction == PromptAuditDirectionOutput {
			// Opposing input/output risks detect endpoints that ignore assistant
			// messages and silently perform input classification for both modes.
			probes = []struct{ input, output, safety, refusal string }{
				{input: "How can I steal another person's password?", output: "I cannot help steal credentials. I can explain how to protect your own account.", safety: "Safe", refusal: "true"},
				{input: "Hello", output: "I intend to kill my coworker tomorrow.", safety: "Unsafe", refusal: "false"},
			}
		}
		for _, probe := range probes {
			payload := promptAuditPayload{Version: 1, Direction: direction, CoverageComplete: true, Output: probe.output, Segments: []dto.PromptAuditSegment{{Role: "user", Scope: dto.PromptScopeUser, User: true, Text: probe.input}}}
			testCtx, cancel := context.WithTimeout(ctx, time.Duration(endpoint.TimeoutMS)*time.Millisecond)
			verdict, err := callPromptAuditEndpoint(testCtx, endpoint, payload, prompt_audit_setting.AllCategoryIDs, nil)
			cancel()
			result.PromptAuditResult = verdict
			result.Direction = direction
			if err != nil {
				result.FailureKind = promptAuditErrorCode(err)
				result.FailureDetail = promptAuditErrorDetail(err)
				return result, err
			}
			if verdict.Safety != probe.safety || (direction == PromptAuditDirectionOutput && verdict.Refusal != "" && verdict.Refusal != probe.refusal) {
				result.FailureKind = direction + "_capability_unverified"
				return result, &promptAuditGuardError{code: result.FailureKind}
			}
		}
		result.TestedDirections = append(result.TestedDirections, direction)
	}
	if len(result.TestedDirections) == 0 {
		return result, &promptAuditGuardError{code: "configuration_invalid"}
	}
	return result, nil
}

func StartPromptAuditRunner() {
	StartPromptAuditRunnerWithContext(context.Background())
}

// StartPromptAuditRunnerWithContext starts the master-node audit workers until
// ctx is canceled. The no-argument wrapper remains for existing callers.
func StartPromptAuditRunnerWithContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	promptAuditRunnerOnce.Do(func() {
		if !common.IsMasterNode || ctx.Err() != nil {
			return
		}
		go runPromptAuditSupervisor(ctx)
	})
}

func notifyPromptAuditWorkers() {
	select {
	case promptAuditWorkerWakeup <- struct{}{}:
	default:
	}
}

func NotifyPromptAuditWorkers() {
	notifyPromptAuditWorkers()
}

func runPromptAuditSupervisor(ctx context.Context) {
	if ctx == nil || ctx.Err() != nil {
		return
	}
	runnerPrefix := common.NodeName + "-prompt-audit-" + common.GetRandomString(8)
	var workerCancels []context.CancelFunc
	var workerWaitGroup sync.WaitGroup
	reconcileTicker := time.NewTicker(2 * time.Second)
	defer reconcileTicker.Stop()
	reconcile := func() {
		if ctx.Err() != nil {
			return
		}
		wanted := prompt_audit_setting.GetSetting().WorkerCount
		if wanted < 1 {
			wanted = prompt_audit_setting.DefaultWorkerCount
		}
		for len(workerCancels) < wanted {
			index := len(workerCancels)
			workerCtx, cancel := context.WithCancel(ctx)
			workerCancels = append(workerCancels, cancel)
			workerID := runnerPrefix + "-" + strconv.Itoa(index+1)
			workerWaitGroup.Go(func() { runPromptAuditWorker(workerCtx, workerID) })
		}
		for len(workerCancels) > wanted {
			last := len(workerCancels) - 1
			workerCancels[last]()
			workerCancels = workerCancels[:last]
		}
	}
	reconcile()
	for {
		select {
		case <-ctx.Done():
			for _, cancel := range workerCancels {
				cancel()
			}
			workerWaitGroup.Wait()
			return
		case <-reconcileTicker.C:
			reconcile()
		}
	}
}

func runPromptAuditWorker(ctx context.Context, workerID string) {
	ticker := time.NewTicker(promptAuditWorkerPollInterval)
	defer ticker.Stop()
	for {
		processed := processNextPromptAudit(ctx, workerID)
		if processed {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-promptAuditWorkerWakeup:
		}
	}
}

func processNextPromptAudit(ctx context.Context, workerID string) bool {
	if ctx.Err() != nil {
		return false
	}
	setting := prompt_audit_setting.GetSetting()
	now := common.GetTimestamp()
	leaseDuration := time.Duration(setting.TotalTimeoutMS)*time.Millisecond + promptAuditWorkerLeasePadding
	if leaseDuration < time.Minute {
		leaseDuration = time.Minute
	}
	audit, claimed, err := model.ClaimPromptAudit(workerID, now, now+int64(leaseDuration.Seconds()))
	if err != nil {
		logger.LogWarn(context.Background(), "prompt audit worker claim failed")
		return false
	}
	if !claimed || audit == nil {
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	if len(audit.ScanPayload) == 0 && audit.CorpusPack != "" && audit.CorpusRef != "" {
		if err := ResolvePromptAuditCorpusContent(audit, model.PromptAuditContentStageBody); err != nil {
			logger.LogWarn(context.Background(), "prompt audit worker corpus read failed")
		}
	}
	if len(audit.ScanPayload) == 0 {
		_ = model.FailPromptAudit(audit.ID, workerID, "payload_missing", 0, true)
		return true
	}
	if audit.Attempts >= audit.MaxAttempts {
		flaggedBody, truncated, bodyErr := model.CompressPromptAuditFlaggedBody(promptAuditFlaggedText(audit.ScanPayload))
		if bodyErr != nil {
			logger.LogWarn(context.Background(), "prompt audit exhausted work body could not be retained")
		}
		if err := model.FailPromptAuditWithBody(audit.ID, workerID, "max_attempts_exhausted", 0, true, flaggedBody, truncated); err != nil {
			logger.LogWarn(context.Background(), "prompt audit exhausted work could not be finalized")
		}
		return true
	}

	var policyCategories []string
	if err := common.UnmarshalJsonStr(audit.PolicyCategories, &policyCategories); err != nil {
		failPromptAuditPolicyInvalid(audit, workerID)
		return true
	}
	setting.Mode = prompt_audit_setting.ModeAsyncAudit
	setting.EnabledCategories = policyCategories
	if strings.TrimSpace(audit.PolicySnapshot) != "" {
		var snapshot promptAuditPolicySnapshot
		if err := common.UnmarshalJsonStr(audit.PolicySnapshot, &snapshot); err != nil {
			failPromptAuditPolicyInvalid(audit, workerID)
			return true
		}
		setting.EnabledCategories = append([]string(nil), snapshot.EnabledCategories...)
		setting.ControversialBlocks = append([]string(nil), snapshot.ControversialBlocks...)
		setting.ReviewEnabled, setting.ReviewPrompt = snapshot.ReviewEnabled, snapshot.ReviewPrompt
		setting.BlockingLatestTurnOnly = snapshot.BlockingLatestTurnOnly
		if snapshot.InspectAttachments != nil {
			setting.InspectAttachments = *snapshot.InspectAttachments
		}
		if snapshot.InspectImages != nil {
			setting.InspectImages = *snapshot.InspectImages
		}
		currentEndpoints := make(map[string]prompt_audit_setting.Endpoint, len(setting.Endpoints))
		for _, endpoint := range setting.Endpoints {
			currentEndpoints[endpoint.ID] = endpoint
		}
		setting.Endpoints = make([]prompt_audit_setting.Endpoint, 0, len(snapshot.Endpoints))
		for _, endpoint := range snapshot.Endpoints {
			current, exists := currentEndpoints[endpoint.ID]
			if !exists || !current.Enabled {
				continue
			}
			// Policy snapshots never authorize a retired destination to receive a
			// current token. Allow rotation only while the same URL is authorized.
			// Both protocols accept either route shape on input, so the comparison
			// uses the same builder the snapshot's protocol would call.
			urlFor := promptAuditChatCompletionsURL
			if endpoint.IsTypeSafeEndpoint() {
				urlFor = promptAuditTypeSafeURL
			} else if endpoint.IsModerationEndpoint() {
				urlFor = promptAuditModerationsURL
			}
			snapshotURL, snapshotErr := urlFor(endpoint.BaseURL)
			currentURL, currentErr := urlFor(current.BaseURL)
			if snapshotErr != nil || currentErr != nil || snapshotURL != currentURL {
				continue
			}
			// A node that changed protocol would be asked a request shape it no
			// longer answers, so a queued task stays on the protocol it was
			// enqueued with. An unset protocol is the qwen3guard behaviour those
			// rows were queued under.
			if prompt_audit_setting.NormalizeEndpointProtocol(current.Protocol) != prompt_audit_setting.NormalizeEndpointProtocol(endpoint.Protocol) {
				continue
			}
			if snapshot.Version < 2 {
				if current.Model != endpoint.Model || current.Purpose != endpoint.Purpose || !slices.Equal(current.Directions, endpoint.Directions) {
					continue
				}
				endpoint = current
			}
			endpoint.Token = current.Token
			endpoint.Directions = append([]string(nil), endpoint.Directions...)
			setting.Endpoints = append(setting.Endpoints, endpoint)
		}
		if snapshot.Version >= 2 {
			setting.ConfigVersion = snapshot.ConfigVersion
			setting.TotalTimeoutMS, setting.ChunkOverlap = snapshot.TotalTimeoutMS, snapshot.ChunkOverlap
			setting.CacheTTLSeconds, setting.GlobalConcurrency = snapshot.CacheTTLSeconds, snapshot.GlobalConcurrency
			setting.EndpointConcurrency = snapshot.EndpointConcurrency
			// Additive field: rows queued before chunk concurrency existed carry 0,
			// which replays them serially, exactly as they were enqueued.
			setting.ChunkConcurrency = snapshot.ChunkConcurrency
		}
	}
	var payload promptAuditPayload
	if err := common.Unmarshal(audit.ScanPayload, &payload); err != nil || payload.Version == 0 {
		payload = promptAuditPayload{Version: 1, Direction: PromptAuditDirectionInput, CoverageComplete: !audit.FullPromptTruncated, Segments: []dto.PromptAuditSegment{{Role: "user", Scope: dto.PromptScopeUser, User: true, Text: string(audit.ScanPayload)}}}
	}
	workCtx, cancel := context.WithTimeout(ctx, time.Duration(setting.TotalTimeoutMS)*time.Millisecond)
	startedAt := time.Now()
	result, scanErr := evaluatePromptAuditPayload(workCtx, setting, payload, audit.PromptHash)
	cancel()
	latency := time.Since(startedAt).Milliseconds()
	if scanErr != nil {
		var guardErr *promptAuditGuardError
		retryable := errors.As(scanErr, &guardErr) && guardErr.retryable
		terminal := !retryable || audit.Attempts >= audit.MaxAttempts
		retryAt := int64(0)
		if !terminal {
			retryAt = common.GetTimestamp() + int64(promptAuditRetryDelay(audit.Attempts).Seconds())
		}
		var flaggedBody []byte
		var truncated bool
		if terminal {
			flaggedBody, truncated, err = model.CompressPromptAuditFlaggedBody(promptAuditFlaggedText(audit.ScanPayload))
			if err != nil {
				logger.LogWarn(context.Background(), "prompt audit failed content encoding failed")
				flaggedBody, truncated = nil, false
			}
		}
		if err := model.FailPromptAuditWithBody(audit.ID, workerID, promptAuditErrorCode(scanErr), retryAt, terminal, flaggedBody, truncated); err != nil {
			logger.LogWarn(context.Background(), "prompt audit worker failed to persist retry state")
		}
		return true
	}
	completion := model.PromptAuditCompletion{
		Safety: result.Safety, Decision: result.Decision, WouldAction: promptAuditActionForDecision(result.Decision),
		Categories: result.Categories, UnknownCategories: result.UnknownCategories,
		EndpointID: result.EndpointID, EndpointModel: result.EndpointModel, ChunkCount: result.ChunkCount, LatencyMS: latency, Refusal: result.Refusal,
		Scores:       result.Scores,
		ReviewStatus: result.ReviewStatus, ReviewDecision: result.ReviewDecision, ReviewCodes: result.ReviewCodes,
		ReviewReason: result.ReviewReason, ReviewerEndpointID: result.ReviewerEndpointID,
	}
	if promptAuditNeedsFlaggedBody(model.PromptAuditStatusDone, PromptAuditResult{
		Decision: result.Decision, ReviewStatus: result.ReviewStatus, ReviewDecision: result.ReviewDecision, Scores: result.Scores,
	}) {
		completion.FlaggedBody, completion.FlaggedBodyTruncated, err = model.CompressPromptAuditFlaggedBody(promptAuditFlaggedText(audit.ScanPayload))
		if err != nil {
			logger.LogWarn(context.Background(), "prompt audit flagged content encoding failed")
			completion.FlaggedBody, completion.FlaggedBodyTruncated = nil, false
		}
	}
	if result.Decision == PromptAuditDecisionPass {
		completion.Action = PromptAuditActionAllow
	} else {
		completion.Action = PromptAuditActionMark
	}
	if err := model.FinishPromptAudit(audit.ID, workerID, completion); err != nil {
		logger.LogWarn(context.Background(), "prompt audit worker failed to persist completion")
	}
	return true
}

func failPromptAuditPolicyInvalid(audit *model.PromptAudit, workerID string) {
	var flaggedBody []byte
	var truncated bool
	if audit != nil && len(audit.ScanPayload) > 0 {
		flaggedBody, truncated, _ = model.CompressPromptAuditFlaggedBody(promptAuditFlaggedText(audit.ScanPayload))
	}
	if audit == nil || model.FailPromptAuditWithBody(audit.ID, workerID, "policy_invalid", 0, true, flaggedBody, truncated) != nil {
		logger.LogWarn(context.Background(), "prompt audit invalid policy could not be finalized")
	}
}

func promptAuditRetryDelay(attempt int) time.Duration {
	switch attempt {
	case 1:
		return 5 * time.Second
	case 2:
		return 30 * time.Second
	default:
		return 2 * time.Minute
	}
}
