package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	globalsetting "github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/gin-gonic/gin"
)

func GetPromptAuditCategories(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": service.PromptAuditCategories()})
}

func TestPromptAuditNode(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	setting := prompt_audit_setting.GetSetting()
	var selected *prompt_audit_setting.Endpoint
	for index := range setting.Endpoints {
		if setting.Endpoints[index].ID == id {
			selected = &setting.Endpoints[index]
			break
		}
	}
	if selected == nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "prompt audit node not found"})
		return
	}
	startedAt := time.Now()
	result, err := service.TestPromptAuditEndpoint(c.Request.Context(), *selected)
	data := gin.H{
		"endpoint_id": selected.ID, "purpose": selected.Purpose, "latency_ms": time.Since(startedAt).Milliseconds(),
		"safety": result.Safety, "decision": result.Decision, "tested_directions": result.TestedDirections,
		"direction": result.Direction, "error_code": result.FailureKind,
		"request_url": result.RequestURL, "failure_detail": result.FailureDetail,
	}
	if selected.Purpose == prompt_audit_setting.EndpointPurposeReview {
		data["decision"] = result.ReviewDecision
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false, "message": "prompt audit node test failed",
			"data": data,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true, "message": "",
		"data": data,
	})
}

func TestPromptAuditPolicy(c *gin.Context) {
	var request struct {
		Direction string                   `json:"direction"`
		Segments  []dto.PromptAuditSegment `json:"segments"`
		Output    string                   `json:"output"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*1024*1024)
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit test"})
		return
	}
	result, err := service.TestPromptAuditPolicy(c.Request.Context(), request.Direction, dto.PromptAuditSnapshot{Segments: request.Segments}, request.Output)
	if err != nil {
		logPromptAuditFailure(c, "prompt audit policy test failed", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "prompt audit policy test failed", "data": result})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func ListPromptAudits(c *gin.Context) {
	filter, retired, filterErr := promptAuditFilterFromQuery(c)
	if retired != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": promptAuditRetiredFilterMessage(retired)})
		return
	}
	if filterErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": filterErr.Error()})
		return
	}
	page, pageSize := 1, 20
	query := c.Request.URL.Query()
	for key, target := range map[string]*int{"page": &page, "page_size": &pageSize} {
		values, exists := query[key]
		if !exists {
			continue
		}
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit pagination"})
			return
		}
		parsed, err := strconv.Atoi(values[0])
		if err != nil || parsed < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit pagination"})
			return
		}
		*target = parsed
	}
	if pageSize > 200 || page-1 > int(^uint(0)>>1)/pageSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit pagination"})
		return
	}
	audits, total, err := model.ListPromptAudits(filter, page, pageSize)
	if err != nil {
		respondPromptAuditInternalError(c, "prompt audit list failed", err, http.StatusOK)
		return
	}
	items := make([]model.PromptAuditResponse, 0, len(audits))
	for _, audit := range audits {
		items = append(items, audit.ToResponse(false))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true, "message": "",
		"data": gin.H{"items": items, "total": total, "page": page, "page_size": pageSize},
	})
}

func GetPromptAudit(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit id"})
		return
	}
	stage, err := promptAuditContentStageFromQuery(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	canViewFull := authz.Can(c.GetInt("id"), c.GetInt("role"), authz.PromptAuditViewFullPrompt)
	if !canViewFull {
		stage = model.PromptAuditContentStageMetadata
	}
	audit, err := model.GetPromptAuditStage(id, stage)
	if err != nil {
		if errors.Is(err, model.ErrPromptAuditNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
			return
		}
		respondPromptAuditInternalError(c, "prompt audit detail failed", err, http.StatusOK)
		return
	}
	if canViewFull && stage != model.PromptAuditContentStageMetadata {
		if err := service.ResolvePromptAuditCorpusContent(audit, stage); err != nil {
			respondPromptAuditInternalError(c, "prompt audit corpus read failed", err, http.StatusOK)
			return
		}
	}
	if canViewFull && stage != model.PromptAuditContentStageMetadata {
		model.RecordOperationAuditLog(
			c.GetInt("id"),
			c.GetInt("role"),
			"Viewed full prompt audit content",
			c.ClientIP(),
			"prompt_audit.view_full_prompt",
			map[string]interface{}{"prompt_audit_id": audit.ID},
			auditOperatorInfo(c),
			&model.AuditRequestInfo{Method: http.MethodGet, Route: c.FullPath(), Path: c.Request.URL.Path, Status: http.StatusOK, Success: true},
			c,
		)
	}
	var response model.PromptAuditResponse
	if stage == model.PromptAuditContentStageBody {
		response = audit.ToResponse(canViewFull)
	} else {
		response = audit.ToResponse(false)
		if canViewFull && stage == model.PromptAuditContentStageRequest && len(audit.RawRequestBody) > 0 {
			body := string(audit.RawRequestBody)
			response.RawRequestBody = &body
		}
		if canViewFull && len(audit.ScanPayload) > 0 {
			payload := string(audit.ScanPayload)
			response.ScanPayload = &payload
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": response})
}

func GetPromptAuditStats(c *gin.Context) {
	filter, retired, filterErr := promptAuditFilterFromQuery(c)
	if retired != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": promptAuditRetiredFilterMessage(retired)})
		return
	}
	if filterErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": filterErr.Error()})
		return
	}
	stats, err := model.GetPromptAuditStats(filter, prompt_audit_setting.AllCategoryIDs)
	if err != nil {
		respondPromptAuditInternalError(c, "prompt audit statistics failed", err, http.StatusOK)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": stats})
}

func promptAuditConfigResponse(setting prompt_audit_setting.PromptAuditSetting) gin.H {
	return gin.H{
		"scope_policies": setting.EffectiveScopePolicies(), "word_filter_enabled": globalsetting.ShouldCheckPromptSensitive(),
		"mode": setting.Mode, "output_mode": setting.OutputMode,
		"resume_mode": setting.ResumeMode, "resume_output_mode": setting.ResumeOutputMode,
		"manual_wordlist_action":         setting.ManualWordlistAction,
		"blocking_latest_turn_only":      setting.BlockingLatestTurnOnly,
		"probe_block_enabled":            setting.ProbeBlockEnabled,
		"probe_phrases":                  append([]string{}, setting.ProbePhrases...),
		"probe_semantic_enabled":         setting.ProbeSemanticEnabled,
		"probe_semantic_threshold":       setting.ProbeSemanticThreshold,
		"probe_include_admins":           setting.ProbeIncludeAdmins,
		"include_admins":                 setting.IncludeAdmins,
		"record_all":                     setting.RecordAll,
		"expand_base64":                  setting.ExpandBase64,
		"inspect_attachments":            setting.InspectAttachments,
		"inspect_images":                 setting.InspectImages,
		"enabled_categories":             append([]string{}, setting.EnabledCategories...),
		"controversial_block_categories": append([]string{}, setting.ControversialBlocks...),
		"review_enabled":                 setting.ReviewEnabled, "review_prompt": setting.ReviewPrompt,
		"all_groups": setting.AllGroups, "groups": append([]string{}, setting.Groups...),
		"endpoints": setting.SanitizedEndpoints(), "total_timeout_ms": setting.TotalTimeoutMS,
		"chunk_overlap": setting.ChunkOverlap, "chunk_concurrency": setting.ChunkConcurrency,
		"cache_ttl_seconds": setting.CacheTTLSeconds,
		"worker_count":      setting.WorkerCount, "max_attempts": setting.MaxAttempts,
		"retention_days": setting.RetentionDays, "global_concurrency": setting.GlobalConcurrency,
		"shared_content_enabled": setting.SharedContentEnabled,
		"corpus_enabled":         setting.CorpusEnabled, "corpus_dir": setting.CorpusDir,
		"corpus_store_media": setting.CorpusStoreMedia, "corpus_media_max_mb": setting.CorpusMediaMaxMB,
		"corpus_pack_max_mb": setting.CorpusPackMaxMB, "corpus_pack_max_hours": setting.CorpusPackMaxHours,
		"corpus_max_local_gb": setting.CorpusMaxLocalGB, "corpus_hot_retention_hours": setting.CorpusHotRetentionHours,
		"endpoint_concurrency": setting.EndpointConcurrency, "output_max_bytes": setting.OutputMaxBytes,
		"output_memory_bytes": setting.OutputMemoryBytes, "full_prompt_max_runes": setting.FullPromptRetentionLimit(),
		"config_version": setting.ConfigVersion,
	}
}

// promptAuditEndpointID generates an initial identifier from a new node's model.
// Existing node IDs stay stable when the model changes, preserving audit records
// and queued tasks that resolve node credentials by ID.
func promptAuditEndpointID(model string, usedIDs map[string]bool) string {
	var builder strings.Builder
	for _, character := range strings.ToLower(strings.TrimSpace(model)) {
		switch {
		case character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '-':
			builder.WriteRune(character)
		case character == ' ' || character == '_' || character == '/' || character == ':' || character == '.':
			builder.WriteByte('-')
		}
	}
	slug := strings.Trim(builder.String(), "-")
	if slug == "" {
		slug = "audit-model"
	}
	if len(slug) > 64 {
		slug = strings.TrimRight(slug[:64], "-")
	}
	id := slug
	for suffix := 2; usedIDs[id]; suffix++ {
		id = slug + "-" + strconv.Itoa(suffix)
	}
	usedIDs[id] = true
	return id
}

func mergePromptAuditEndpointUpdates(current []prompt_audit_setting.Endpoint, updates []promptAuditEndpointUpdate) []prompt_audit_setting.Endpoint {
	existingEndpoints := make(map[string]prompt_audit_setting.Endpoint, len(current))
	for _, endpoint := range current {
		existingEndpoints[endpoint.ID] = endpoint
	}
	usedIDs := make(map[string]bool)
	for _, endpoint := range updates {
		if id := strings.TrimSpace(endpoint.ID); id != "" {
			usedIDs[id] = true
		}
	}
	endpoints := make([]prompt_audit_setting.Endpoint, 0, len(updates))
	for _, endpoint := range updates {
		lookupID := strings.TrimSpace(endpoint.OriginalID)
		if lookupID == "" {
			lookupID = strings.TrimSpace(endpoint.ID)
		}
		token := ""
		if existing, ok := existingEndpoints[lookupID]; ok &&
			strings.TrimRight(strings.TrimSpace(existing.BaseURL), "/") == strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/") {
			// A stored write-only token may follow an ID rename, but never an
			// endpoint URL change. Otherwise a manage-only administrator could
			// redirect the saved credential to a host they control.
			token = existing.Token
		}
		if endpoint.Token != nil {
			token = *endpoint.Token
		}
		id := strings.TrimSpace(endpoint.ID)
		if id == "" {
			id = promptAuditEndpointID(endpoint.Model, usedIDs)
		}
		name := strings.TrimSpace(endpoint.Name)
		if name == "" {
			name = id
		}
		var blockThreshold, reviewThreshold float64
		if endpoint.BlockThreshold != nil {
			blockThreshold = *endpoint.BlockThreshold
		}
		if endpoint.ReviewThreshold != nil {
			reviewThreshold = *endpoint.ReviewThreshold
		}
		protocol := prompt_audit_setting.NormalizeEndpointProtocol(endpoint.Protocol)
		if existing, ok := existingEndpoints[lookupID]; ok {
			// A request that omits a threshold keeps what is stored rather than
			// resetting it. Non-moderation protocols also keep stored values on 0
			// for clients that predate the field.
			if endpoint.BlockThreshold == nil || (protocol != prompt_audit_setting.EndpointProtocolModeration && blockThreshold == 0) {
				blockThreshold = existing.BlockThreshold
			}
			if endpoint.ReviewThreshold == nil || (protocol != prompt_audit_setting.EndpointProtocolModeration && reviewThreshold == 0) {
				reviewThreshold = existing.ReviewThreshold
			}
		}
		endpoints = append(endpoints, prompt_audit_setting.Endpoint{
			ID: id, Protocol: protocol, Name: name, BaseURL: endpoint.BaseURL, Token: token,
			Model: endpoint.Model, TimeoutMS: endpoint.TimeoutMS, InputLimit: endpoint.InputLimit,
			Concurrency: endpoint.Concurrency, Enabled: endpoint.Enabled, Purpose: endpoint.Purpose, Directions: append([]string(nil), endpoint.Directions...),
			BlockThreshold: blockThreshold, ReviewThreshold: reviewThreshold,
		})
	}
	return endpoints
}

func promptAuditSetInt(values map[string]string, key string, value *int) {
	if value != nil {
		values[key] = strconv.Itoa(*value)
	}
}

// promptAuditFilterFromQuery reads a listing filter from the query string. It
// also names the first retired filter the query still carries, which the caller
// must refuse rather than serve with that filter dropped.
func resolvePromptAuditResumeModes(
	current, proposed prompt_audit_setting.PromptAuditSetting,
	update promptAuditConfigUpdate,
) (string, string, error) {
	resumeMode := strings.ToLower(strings.TrimSpace(current.ResumeMode))
	if resumeMode == "" {
		resumeMode = strings.ToLower(strings.TrimSpace(current.Mode))
	}
	resumeOutputMode := strings.ToLower(strings.TrimSpace(current.ResumeOutputMode))
	if resumeOutputMode == "" {
		resumeOutputMode = strings.ToLower(strings.TrimSpace(current.OutputMode))
	}
	if update.ResumeMode != nil {
		resumeMode = strings.ToLower(strings.TrimSpace(*update.ResumeMode))
		if !validPromptAuditMode(resumeMode) {
			return "", "", errors.New("invalid prompt audit resume mode")
		}
	}
	if update.ResumeOutputMode != nil {
		resumeOutputMode = strings.ToLower(strings.TrimSpace(*update.ResumeOutputMode))
		if !validPromptAuditMode(resumeOutputMode) {
			return "", "", errors.New("invalid prompt audit resume output mode")
		}
	}

	proposedMode := strings.ToLower(strings.TrimSpace(proposed.Mode))
	proposedOutputMode := strings.ToLower(strings.TrimSpace(proposed.OutputMode))
	if proposedMode != prompt_audit_setting.ModeOff || proposedOutputMode != prompt_audit_setting.ModeOff {
		return proposedMode, proposedOutputMode, nil
	}
	if update.ResumeMode == nil && update.ResumeOutputMode == nil {
		currentMode := strings.ToLower(strings.TrimSpace(current.Mode))
		currentOutputMode := strings.ToLower(strings.TrimSpace(current.OutputMode))
		if currentMode != prompt_audit_setting.ModeOff || currentOutputMode != prompt_audit_setting.ModeOff {
			return currentMode, currentOutputMode, nil
		}
	}
	return resumeMode, resumeOutputMode, nil
}

func validPromptAuditMode(mode string) bool {
	return mode == prompt_audit_setting.ModeOff || mode == prompt_audit_setting.ModeAsyncAudit || mode == prompt_audit_setting.ModeBlocking
}

// rejectPromptAuditSelfReference refuses an enabled audit endpoint that points
// back at this deployment. Its request would enter through the gateway's own
// relay route, where prompt inspection runs again before distribution, so every
// audit call would recursively audit itself.
//
// The check deliberately lives in the save path rather than in ValidateConfig:
// ValidateConfig also runs when persisted configuration is loaded, so a later
// change to the server address would make an already-saved node fail to load
// and silently turn auditing off.
