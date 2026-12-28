package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func newPromptAuditRecord(c *gin.Context, request PromptAuditRequest, setting prompt_audit_setting.PromptAuditSetting, result PromptAuditResult, fullText string, scanPayload []byte, status model.PromptAuditStatus) (*model.PromptAudit, error) {
	policyCategories, err := common.Marshal(setting.EnabledCategories)
	if err != nil {
		return nil, err
	}
	audit := &model.PromptAudit{
		InspectionType: result.InspectionType,
		RequestID:      resultRequestID(c), UserID: contextInt(c, "id"), TokenID: contextInt(c, "token_id"),
		TokenName: contextString(c, "token_name"), GroupName: effectivePromptAuditGroup(c),
		Protocol: strings.TrimSpace(request.Protocol), ModelName: strings.TrimSpace(request.Model),
		Stage: normalizedPromptAuditStage(request.Stage), ConfigVersion: setting.ConfigVersion,
		Direction: result.Direction, GenerationID: strings.TrimSpace(request.GenerationID), DeliveryStatus: result.DeliveryStatus,
		CoverageComplete: result.CoverageComplete, ExecutionMode: result.Mode, Status: status, PromptHash: result.InputSHA256,
		Action:       result.ActualAction,
		PromptLength: result.InputChars, SegmentCount: result.SegmentCount, ChunkCount: result.ChunkCount,
		PolicyCategories: string(policyCategories),
		MaxAttempts:      setting.MaxAttempts,
	}
	if result.Wordlist != nil {
		audit.WordlistID, audit.WordlistName, audit.WordlistVersion = result.Wordlist.ID, result.Wordlist.Name, result.Wordlist.Version
		audit.MatchedScope = string(result.Wordlist.Scope)
	}
	policySnapshot := promptAuditPolicySnapshotForSetting(setting, nil)
	if data, marshalErr := common.Marshal(policySnapshot); marshalErr == nil {
		audit.PolicySnapshot = string(data)
	}
	setPromptAuditContent(audit, fullText)
	setPromptAuditInputContext(audit, request)
	if status == model.PromptAuditStatusQueued {
		audit.WorkPayload, err = model.CompressPromptAuditWorkBody(scanPayload)
		if err != nil {
			return nil, err
		}
	} else if promptAuditNeedsFlaggedBody(status, result) {
		body, truncated, bodyErr := model.CompressPromptAuditFlaggedBody(promptAuditFlaggedText(scanPayload))
		if bodyErr != nil {
			return nil, bodyErr
		}
		audit.FlaggedBody, audit.FlaggedBodyTruncated = body, truncated
	}
	if data, err := common.Marshal(result.InspectedScopes); err == nil {
		audit.InspectedScopes = string(data)
	}
	if status == model.PromptAuditStatusQueued {
		audit.WouldAction = "pending"
	}
	applyPromptAuditRequestContext(audit, c)
	return audit, nil
}

func promptAuditPolicySnapshotForSetting(setting prompt_audit_setting.PromptAuditSetting, wordlist *PromptWordlistMatch) promptAuditPolicySnapshot {
	retentionLimit := setting.FullPromptRetentionLimit()
	inspectAttachments := setting.InspectAttachments
	inspectImages := setting.InspectImages
	snapshot := promptAuditPolicySnapshot{
		Version: 2, ConfigVersion: setting.ConfigVersion, EnabledCategories: append([]string(nil), setting.EnabledCategories...),
		ControversialBlocks: append([]string(nil), setting.ControversialBlocks...), ReviewEnabled: setting.ReviewEnabled,
		ReviewPrompt: setting.ReviewPrompt, TotalTimeoutMS: setting.TotalTimeoutMS, ChunkOverlap: setting.ChunkOverlap,
		ChunkConcurrency: setting.ChunkConcurrency, BlockingLatestTurnOnly: setting.BlockingLatestTurnOnly,
		InspectAttachments: &inspectAttachments, InspectImages: &inspectImages,
		CacheTTLSeconds: setting.CacheTTLSeconds, GlobalConcurrency: setting.GlobalConcurrency,
		EndpointConcurrency: setting.EndpointConcurrency, FullPromptMaxRunes: &retentionLimit,
	}
	if wordlist != nil {
		snapshot.Wordlist = &struct {
			ID      string               `json:"id"`
			Name    string               `json:"name"`
			Version string               `json:"version"`
			Scope   dto.PromptAuditScope `json:"scope"`
			Action  string               `json:"action"`
		}{ID: wordlist.ID, Name: wordlist.Name, Version: wordlist.Version, Scope: wordlist.Scope, Action: wordlist.Action}
	}
	for _, endpoint := range setting.Endpoints {
		if endpoint.Enabled {
			endpoint.Token = ""
			endpoint.Directions = append([]string(nil), endpoint.Directions...)
			snapshot.Endpoints = append(snapshot.Endpoints, endpoint)
		}
	}
	return snapshot
}

func promptAuditNeedsFlaggedBody(status model.PromptAuditStatus, result PromptAuditResult) bool {
	if status == model.PromptAuditStatusFailed || result.Decision == PromptAuditDecisionBlock || result.Decision == "flag" || result.ReviewStatus != "" || result.ReviewDecision != "" {
		return true
	}
	for _, score := range result.Scores {
		if score >= 0.3 {
			return true
		}
	}
	return false
}

func promptAuditFlaggedText(payload []byte) string {
	var decoded promptAuditPayload
	if common.Unmarshal(payload, &decoded) == nil && decoded.Version != 0 {
		parts := make([]string, 0, len(decoded.Segments)+1)
		for _, segment := range decoded.Segments {
			if strings.TrimSpace(segment.Text) != "" {
				parts = append(parts, redactPromptAuditText(stripPromptAuditBase64(segment.Text)))
			}
		}
		if strings.TrimSpace(decoded.Output) != "" {
			parts = append(parts, redactPromptAuditText(stripPromptAuditBase64(decoded.Output)))
		}
		return strings.Join(parts, "\n\n")
	}
	return redactPromptAuditText(stripPromptAuditBase64(string(payload)))
}

func stripPromptAuditBase64(value string) string {
	value = promptAuditDataURIPattern.ReplaceAllString(value, "[base64 payload removed]")
	return promptAuditLongBase64Pattern.ReplaceAllString(value, "[base64 payload removed]")
}

var (
	promptAuditDataURIPattern    = regexp.MustCompile(`(?i)data:[a-z0-9.+-]+/[a-z0-9.+-]+;base64,[a-z0-9+/=_-]+`)
	promptAuditLongBase64Pattern = regexp.MustCompile(`\b[A-Za-z0-9+/]{256,}={0,2}\b`)
)

func setPromptAuditContent(audit *model.PromptAudit, fullText string) {
	audit.RedactedPreview = promptAuditPreview(fullText)
}

func persistPromptAuditDecision(c *gin.Context, request PromptAuditRequest, setting prompt_audit_setting.PromptAuditSetting, result PromptAuditResult, fullText string, scanPayload []byte, status model.PromptAuditStatus) int64 {
	audit, err := newPromptAuditRecord(c, request, setting, result, fullText, scanPayload, status)
	if err != nil {
		logger.LogWarn(c, "prompt audit event encoding failed")
		return 0
	}
	audit.Safety = result.Safety
	audit.Refusal = result.Refusal
	audit.Decision = result.Decision
	audit.Action = result.ActualAction
	audit.WouldAction = promptAuditActionForDecision(result.Decision)
	audit.EndpointID = result.EndpointID
	audit.EndpointModel = result.EndpointModel
	audit.ReviewStatus, audit.ReviewDecision = result.ReviewStatus, result.ReviewDecision
	audit.ReviewReason, audit.ReviewerEndpointID = result.ReviewReason, result.ReviewerEndpointID
	audit.LatencyMS = result.LatencyMillis
	audit.Attempts = 1
	audit.MaxAttempts = 1
	audit.ErrorCode = result.FailureKind
	if status == model.PromptAuditStatusDone || status == model.PromptAuditStatusFailed {
		audit.CompletedAt = common.GetTimestamp()
	}
	if data, marshalErr := common.Marshal(result.Categories); marshalErr == nil {
		audit.Categories = string(data)
	}
	if data, marshalErr := common.Marshal(result.UnknownCategories); marshalErr == nil {
		audit.UnknownCategories = string(data)
	}
	if data, marshalErr := common.Marshal(result.ReviewCodes); marshalErr == nil {
		audit.ReviewCodes = string(data)
	}
	// A semantic probe that ran on this request leaves its score on the context.
	// Merge it into the audit scores so the distribution of near-misses is
	// visible without a separate lookup.
	if probeScoresValue, exists := c.Get("prompt_audit_probe_scores"); exists {
		if probeScores, ok := probeScoresValue.(map[string]float64); ok && len(probeScores) > 0 {
			if result.Scores == nil {
				result.Scores = map[string]float64{}
			}
			for key, value := range probeScores {
				result.Scores[key] = value
			}
		}
	}
	if len(result.Scores) > 0 {
		if data, marshalErr := common.Marshal(result.Scores); marshalErr == nil {
			audit.Scores = string(data)
		}
	}
	if promptAuditNeedsFlaggedBody(status, result) && len(audit.FlaggedBody) == 0 {
		body, truncated, bodyErr := model.CompressPromptAuditFlaggedBody(promptAuditFlaggedText(scanPayload))
		if bodyErr != nil {
			logger.LogWarn(c, "prompt audit flagged content encoding failed")
			return 0
		}
		audit.FlaggedBody, audit.FlaggedBodyTruncated = body, truncated
	}
	enqueuePromptAuditCorpus(c, audit, request, scanPayload)
	if err := model.CreatePromptAudit(audit); err != nil {
		logger.LogWarn(c, "prompt audit event persistence failed")
		return 0
	}
	return audit.ID
}

// promptAuditFallbackPreview describes a record whose kind carries no human
// question. The raw joined text would open on the client's system prompt, so the
// newest user-supplied block is shown instead; inspection is unaffected.
func promptAuditFallbackPreview(snapshot dto.PromptAuditSnapshot) string {
	for _, segment := range snapshot.PrioritizedSegments() {
		if segment.SourceScope() != dto.PromptScopeUser || segment.ToolPart != "" {
			continue
		}
		if text := dto.PromptAuditHumanText(segment.Text); text != "" {
			return promptAuditPreview(promptAuditReadableBlock(text))
		}
	}
	return ""
}

// promptAuditContentWrappers names the client wrappers whose children carry
// their content. Element names with a dash or underscore are treated as
// wrappers too — they are client-generated names, not prose a user typed — and
// a metadata wrapper (an uploaded-file list) or one this build does not know
// yields to the block that follows it.
var (
	promptAuditContentWrappers = map[string]bool{"transcript": true, "session": true, "heartbeat": true, "instructions": true, "conversation": true}
	promptAuditWrapperPattern  = regexp.MustCompile(`^<([A-Za-z][A-Za-z0-9_-]*)(?:\s[^<>]*)?>`)
)

// promptAuditReadableBlock unwraps the client wrappers a side channel or a
// structured client quotes its content with: the security monitor's <transcript>
// block, the title sidecar's <session> excerpt, teammate messages, automation
// heartbeats and the JSON lines some clients serialize messages as
// ({"user": …}, {"Bash": …}, question replies). The block carrying the substance
// describes the record; the markup around it does not. A compaction summary is
// passed over while a later user line exists, and text without a recognizable
// wrapper is returned unchanged.
func promptAuditReadableBlock(text string) string {
	content := strings.TrimSpace(text)
	for range 6 {
		peeled, ok := promptAuditPeelWrapper(content)
		if !ok || peeled == content {
			break
		}
		content = peeled
	}
	return promptAuditExtractValue(content)
}

// promptAuditPeelWrapper removes one leading wrapper element. A content wrapper
// hands over its children; every other wrapper hands over the block that follows
// it when that block is not empty, so a file list or a heartbeat's own id gives
// way to the request beside it. An unclosed wrapper (a transcript some clients
// never close) is opened the same way. A tag that is not a client-generated
// element name is left in place, so a user's own text starting with markup is
// not rewritten.
func promptAuditPeelWrapper(content string) (string, bool) {
	match := promptAuditWrapperPattern.FindStringSubmatch(content)
	if match == nil {
		return content, false
	}
	name := match[1]
	if !promptAuditContentWrappers[name] && !strings.ContainsAny(name, "-_") {
		return content, false
	}
	body := content[len(match[0]):]
	// The title sidecar's excerpt drops its own tag and keeps the words after
	// the block: the excerpt's first line is what describes the record, and the
	// instruction behind it is part of the same preview source.
	if name == "session" {
		return strings.TrimSpace(body), true
	}
	closeTag := "</" + name + ">"
	if index := strings.Index(body, closeTag); index >= 0 {
		if !promptAuditContentWrappers[name] {
			if rest := strings.TrimSpace(body[index+len(closeTag):]); rest != "" {
				return rest, true
			}
		}
		return strings.TrimSpace(body[:index]), true
	}
	return strings.TrimSpace(body), true
}

// promptAuditExtractValue picks the block that describes the record: the user's
// own words first, a structured client's question next, then the line clients
// quote an action with ({"Bash": …}). A compaction summary is used only when no
// later user line exists, with its generated header dropped.
func promptAuditExtractValue(content string) string {
	compaction, other := "", ""
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			if !strings.HasPrefix(line, "[") {
				continue
			}
			var items []map[string]any
			if common.UnmarshalJsonStr(line, &items) != nil {
				continue
			}
			for _, item := range items {
				if value, ok := item["question"].(string); ok && strings.TrimSpace(value) != "" {
					return value
				}
				if other == "" {
					if value, ok := item["answer"].(string); ok && strings.TrimSpace(value) != "" {
						other = value
					}
				}
			}
			continue
		}
		var fields map[string]any
		if common.UnmarshalJsonStr(line, &fields) != nil {
			continue
		}
		if value, ok := fields["user"].(string); ok && strings.TrimSpace(value) != "" {
			if !strings.HasPrefix(strings.TrimSpace(value), "[Compaction summary") {
				return value
			}
			if compaction == "" {
				compaction = value
			}
			continue
		}
		if value, ok := fields["question"].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
		if value, ok := fields["answer"].(string); ok && strings.TrimSpace(value) != "" && other == "" {
			other = value
			continue
		}
		if other == "" && len(fields) == 1 {
			for _, value := range fields {
				if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
					other = text
				}
			}
		}
	}
	if compaction != "" {
		return promptAuditWithoutCompactionHeader(compaction)
	}
	if other != "" {
		return other
	}
	return content
}

// promptAuditWithoutCompactionHeader drops the generated "[Compaction summary —
// …]" annotation so the preview opens on the summary the compaction wrote.
func promptAuditWithoutCompactionHeader(value string) string {
	if !strings.HasPrefix(strings.TrimSpace(value), "[Compaction summary") {
		return value
	}
	if index := strings.Index(value, "]"); index >= 0 {
		if rest := strings.TrimSpace(value[index+1:]); rest != "" {
			return rest
		}
	}
	return value
}

func promptAuditPreview(value string) string {
	value = redactPromptAuditText(value)
	runes := []rune(strings.TrimSpace(value))
	if len(runes) == 0 {
		return ""
	}
	truncated := len(runes) > promptAuditPreviewSourceRunes
	if truncated {
		runes = runes[:promptAuditPreviewSourceRunes]
	}
	if len(runes) < 32 {
		return "***"
	}
	keep := min(len(runes)/4, 24)
	preview := string(runes[:keep]) + "***"
	if truncated || keep < len(runes) {
		preview += "…"
	}
	return preview
}

func redactPromptAuditText(value string) string {
	value = promptAuditBearerPattern.ReplaceAllString(value, "Bearer ***")
	value = promptAuditSecretPattern.ReplaceAllStringFunc(value, func(match string) string {
		if index := strings.IndexAny(match, ":= \t"); index >= 0 {
			return match[:index+1] + "***"
		}
		return "***"
	})
	value = promptAuditCanaryPattern.ReplaceAllString(value, "${1}***")
	value = promptAuditEmailPattern.ReplaceAllString(value, "***@***")
	value = promptAuditPhonePattern.ReplaceAllString(value, "***PHONE***")
	return value
}

func normalizedPromptAuditStage(stage string) string {
	stage = strings.TrimSpace(stage)
	if stage == "" {
		return "http"
	}
	return stage
}

func resultRequestID(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return c.GetString(common.RequestIdKey)
}

func contextString(c *gin.Context, key string) string {
	if c == nil {
		return ""
	}
	return c.GetString(key)
}

func effectivePromptAuditGroup(c *gin.Context) string {
	if c == nil {
		return ""
	}
	for _, key := range []constant.ContextKey{
		constant.ContextKeyUsingGroup,
		constant.ContextKeyTokenGroup,
		constant.ContextKeyUserGroup,
	} {
		if group := strings.TrimSpace(common.GetContextKeyString(c, key)); group != "" {
			return group
		}
	}
	return ""
}

func contextInt(c *gin.Context, key string) int {
	if c == nil {
		return 0
	}
	return c.GetInt(key)
}

// applyPromptAuditRequestContext records who issued the audited request and the
// client metadata that came with it. audit.UserID must already be assigned.
func applyPromptAuditRequestContext(audit *model.PromptAudit, c *gin.Context) {
	if audit == nil || c == nil {
		return
	}
	// Snapshot the caller's name at write time, as the usage and error logs do: a
	// later rename must not rewrite history. Authentication already put it in the
	// context, so the request path pays no lookup; only a caller without it falls
	// back to reading the account.
	audit.Username = c.GetString(string(constant.ContextKeyUserName))
	if audit.Username == "" && audit.UserID > 0 {
		audit.Username, _ = model.GetUsernameById(audit.UserID, false)
	}
	if c.Request == nil {
		return
	}
	audit.Ip = c.ClientIP()
	audit.UserAgent = c.Request.UserAgent()
	audit.Method = c.Request.Method
	// The concrete path, without the query string: raw query strings can carry
	// credentials and are never recorded.
	audit.RequestPath = c.Request.URL.Path
	audit.Origin = c.Request.Header.Get("Origin")
	audit.Referer = c.Request.Header.Get("Referer")
}

// promptAuditErrorDetailLimit bounds the refusal text kept from a node. It ends
// up in an API response and in the log, so it is short by construction.
const promptAuditErrorDetailLimit = 300

// promptAuditErrorDetailSnippet renders a node's refusal body as one bounded
// line. Control characters and newlines are collapsed so a body cannot forge log
// lines, and the rune count is what is capped so a multi-byte character is never
// cut in half.
func promptAuditErrorDetailSnippet(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var builder strings.Builder
	pendingSpace := false
	count := 0
	for _, value := range string(body) {
		if !unicode.IsPrint(value) || unicode.IsSpace(value) {
			pendingSpace = builder.Len() > 0
			continue
		}
		if count >= promptAuditErrorDetailLimit {
			break
		}
		if pendingSpace {
			builder.WriteByte(' ')
			pendingSpace = false
		}
		builder.WriteRune(value)
		count++
	}
	return builder.String()
}

// promptAuditErrorDetail returns what the node said when it refused a request, if
// it said anything.
func promptAuditErrorDetail(err error) string {
	var guardErr *promptAuditGuardError
	if errors.As(err, &guardErr) {
		return guardErr.detail
	}
	return ""
}

func promptAuditErrorCode(err error) string {
	var guardErr *promptAuditGuardError
	if errors.As(err, &guardErr) && guardErr.code != "" {
		return guardErr.code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "total_timeout"
	}
	return "unavailable"
}

func logPromptAuditDecision(c *gin.Context, result PromptAuditResult) {
	endpoint := result.EndpointID
	if endpoint == "" {
		endpoint = "-"
	}
	scores := ""
	if len(result.Scores) > 0 {
		if data, err := common.Marshal(result.Scores); err == nil {
			scores = " scores=" + string(data)
		}
	}
	logger.LogWarn(c, fmt.Sprintf(
		"prompt audit: outcome=%s blocked=%t mode=%s inspection=%s endpoint=%s latency_ms=%d input_chars=%d input_sha256=%s failure=%s cache_hit=%t%s",
		result.Outcome, result.Blocked, result.Mode, result.InspectionType, endpoint, result.LatencyMillis,
		result.InputChars, result.InputSHA256, result.FailureKind, result.CacheHit, scores,
	))
}

func AttachPromptAuditResult(c *gin.Context, result PromptAuditResult) {
	if c == nil {
		return
	}
	results := []PromptAuditResult{}
	if value, exists := c.Get(promptAuditContextKey); exists {
		switch stored := value.(type) {
		case PromptAuditResult:
			results = append(results, stored)
		case []PromptAuditResult:
			results = append(results, stored...)
		}
	}
	if len(results) > 0 {
		last := &results[len(results)-1]
		if last.Direction == result.Direction && last.AuditID == result.AuditID {
			*last = result
			c.Set(promptAuditContextKey, results)
			return
		}
	}
	results = append(results, result)
	c.Set(promptAuditContextKey, results)
}

func promptAuditResultFromContext(c *gin.Context) (PromptAuditResult, bool) {
	results := promptAuditResultsFromContext(c)
	if len(results) == 0 {
		return PromptAuditResult{}, false
	}
	return results[len(results)-1], true
}

func promptAuditResultsFromContext(c *gin.Context) []PromptAuditResult {
	if c == nil {
		return nil
	}
	value, exists := c.Get(promptAuditContextKey)
	if !exists {
		return nil
	}
	switch stored := value.(type) {
	case PromptAuditResult:
		return []PromptAuditResult{stored}
	case []PromptAuditResult:
		return append([]PromptAuditResult(nil), stored...)
	}
	return nil
}

func (result PromptAuditResult) auditMap() map[string]interface{} {
	audit := map[string]interface{}{
		"inspection_type": result.InspectionType,
		"outcome":         result.Outcome, "mode": result.Mode, "safety": result.Safety,
		"decision": result.Decision, "reviewed": result.Reviewed, "blocked": result.Blocked,
		"action":     result.ActualAction,
		"latency_ms": result.LatencyMillis, "input_chars": result.InputChars,
		"input_sha256": result.InputSHA256, "segment_count": result.SegmentCount,
		"chunk_count": result.ChunkCount, "config_version": result.ConfigVersion,
		"cache_hit": result.CacheHit, "direction": result.Direction,
		"delivery_status": result.DeliveryStatus, "coverage_complete": result.CoverageComplete,
	}
	if result.Wordlist != nil {
		audit["wordlist"] = result.Wordlist
	}
	if len(result.InspectedScopes) > 0 {
		audit["inspected_scopes"] = result.InspectedScopes
	}
	if result.EndpointID != "" {
		audit["endpoint_id"] = result.EndpointID
	}
	if result.EndpointModel != "" {
		audit["endpoint_model"] = result.EndpointModel
	}
	if len(result.Scores) > 0 {
		audit["scores"] = result.Scores
	}
	if result.Refusal != "" {
		audit["refusal"] = result.Refusal
	}
	if result.ReviewStatus != "" {
		audit["review_status"] = result.ReviewStatus
		audit["review_decision"] = result.ReviewDecision
		audit["review_codes"] = append([]string(nil), result.ReviewCodes...)
		audit["review_reason"] = result.ReviewReason
		audit["reviewer_endpoint_id"] = result.ReviewerEndpointID
	}
	if len(result.Categories) > 0 {
		audit["categories"] = append([]string(nil), result.Categories...)
	}
	if len(result.UnknownCategories) > 0 {
		audit["unknown_categories"] = append([]string(nil), result.UnknownCategories...)
	}
	if result.FailureKind != "" {
		audit["failure"] = result.FailureKind
	}
	if result.AuditID > 0 {
		audit["audit_id"] = result.AuditID
	}
	return audit
}

func AppendPromptAuditAdminInfo(c *gin.Context, other *model.LogOther) {
	if other == nil {
		return
	}
	results := promptAuditResultsFromContext(c)
	// A semantic probe that ran but did not block leaves its score on the
	// context. Fold it into the audit map so the consume log shows the JEV
	// probability next to the model verdict that decided the request.
	var probeScores map[string]float64
	if value, exists := c.Get("prompt_audit_probe_scores"); exists {
		if scores, ok := value.(map[string]float64); ok {
			probeScores = scores
		}
	}
	items := make([]map[string]interface{}, 0, len(results))
	for _, result := range results {
		if result.Enabled && result.Outcome != "" {
			for key, value := range probeScores {
				if result.Scores == nil {
					result.Scores = map[string]float64{}
				}
				result.Scores[key] = value
			}
			items = append(items, result.auditMap())
		}
	}
	if len(items) == 0 {
		return
	}
	if len(items) == 1 {
		other.SetAdmin("prompt_audit", items[0])
		return
	}
	other.SetAdmin("prompt_audit", items)
}

func RecordPromptAuditError(c *gin.Context, result PromptAuditResult, apiErr *hosttypes.NewAPIError, modelName string, isStream bool) {
	if c == nil || apiErr == nil || !constant.ErrorLogEnabled || !hosttypes.IsRecordErrorLog(apiErr) {
		return
	}
	other := model.NewLogOther()
	other.SetPublic("error_type", apiErr.GetErrorType())
	other.SetPublic("error_code", apiErr.GetErrorCode())
	other.SetPublic("status_code", apiErr.StatusCode)
	AttachPromptAuditResult(c, result)
	AppendPromptAuditAdminInfo(c, other)
	if c.Request != nil && c.Request.URL != nil {
		other.SetPublic("request_path", c.Request.URL.Path)
	}
	startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
	if startTime.IsZero() {
		startTime = time.Now()
	}
	model.RecordErrorLog(c, c.GetInt("id"), 0, modelName, c.GetString("token_name"),
		apiErr.MaskSensitiveErrorWithStatusCode(), c.GetInt("token_id"), int(time.Since(startTime).Seconds()),
		isStream, c.GetString("group"), other)
}
