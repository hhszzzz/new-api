package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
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
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

type promptAuditEndpointUpdate struct {
	ID          string   `json:"id"`
	OriginalID  string   `json:"original_id"`
	Protocol    string   `json:"protocol"`
	Name        string   `json:"name"`
	BaseURL     string   `json:"base_url"`
	Token       *string  `json:"token"`
	Model       string   `json:"model"`
	TimeoutMS   int      `json:"timeout_ms"`
	InputLimit  int      `json:"input_limit"`
	Concurrency int      `json:"concurrency"`
	Enabled     bool     `json:"enabled"`
	Purpose     string   `json:"purpose"`
	Directions  []string `json:"directions"`
	// An omitted threshold (nil) keeps the stored value, which is what a page
	// that predates the field sends. An explicit 0 resets moderation nodes back
	// to upstream boolean flags.
	BlockThreshold  *float64 `json:"block_threshold"`
	ReviewThreshold *float64 `json:"review_threshold"`
}

type promptAuditConfigUpdate struct {
	ScopePolicies          *map[dto.PromptAuditScope]prompt_audit_setting.ScopePolicy `json:"scope_policies"`
	WordFilterEnabled      *bool                                                      `json:"word_filter_enabled"`
	Mode                   *string                                                    `json:"mode"`
	OutputMode             *string                                                    `json:"output_mode"`
	ResumeMode             *string                                                    `json:"resume_mode"`
	ResumeOutputMode       *string                                                    `json:"resume_output_mode"`
	BlockingLatestTurnOnly *bool                                                      `json:"blocking_latest_turn_only"`
	ProbeBlockEnabled      *bool                                                      `json:"probe_block_enabled"`
	ProbePhrases           *[]string                                                  `json:"probe_phrases"`
	ProbeSemanticEnabled   *bool                                                      `json:"probe_semantic_enabled"`
	ProbeSemanticThreshold *float64                                                   `json:"probe_semantic_threshold"`
	ProbeIncludeAdmins     *bool                                                      `json:"probe_include_admins"`
	IncludeAdmins          *bool                                                      `json:"include_admins"`
	RecordAll              *bool                                                      `json:"record_all"`
	ExpandBase64           *bool                                                      `json:"expand_base64"`
	InspectAttachments     *bool                                                      `json:"inspect_attachments"`
	InspectImages          *bool                                                      `json:"inspect_images"`
	ManualWordlistAction   *string                                                    `json:"manual_wordlist_action"`
	EnabledCategories      *[]string                                                  `json:"enabled_categories"`
	ControversialBlocks    *[]string                                                  `json:"controversial_block_categories"`
	ReviewEnabled          *bool                                                      `json:"review_enabled"`
	ReviewPrompt           *string                                                    `json:"review_prompt"`
	AllGroups              *bool                                                      `json:"all_groups"`
	Groups                 *[]string                                                  `json:"groups"`
	Endpoints              *[]promptAuditEndpointUpdate                               `json:"endpoints"`
	TotalTimeoutMS         *int                                                       `json:"total_timeout_ms"`
	ChunkOverlap           *int                                                       `json:"chunk_overlap"`
	ChunkConcurrency       *int                                                       `json:"chunk_concurrency"`
	CacheTTLSeconds        *int                                                       `json:"cache_ttl_seconds"`
	WorkerCount            *int                                                       `json:"worker_count"`
	MaxAttempts            *int                                                       `json:"max_attempts"`
	RetentionDays          *int                                                       `json:"retention_days"`
	SharedContentEnabled   *bool                                                      `json:"shared_content_enabled"`
	GlobalConcurrency      *int                                                       `json:"global_concurrency"`
	EndpointConcurrency    *int                                                       `json:"endpoint_concurrency"`
	OutputMaxBytes         *int                                                       `json:"output_max_bytes"`
	OutputMemoryBytes      *int                                                       `json:"output_memory_bytes"`
	FullPromptMaxRunes     *int                                                       `json:"full_prompt_max_runes"`
}

type promptAuditFilterRequest struct {
	IDs       []int64 `json:"ids"`
	GroupIDs  []int64 `json:"group_ids"`
	Status    string  `json:"status"`
	Decision  string  `json:"decision"`
	Category  string  `json:"category"`
	Username  string  `json:"username"`
	Group     string  `json:"group"`
	Protocol  string  `json:"protocol"`
	Model     string  `json:"model"`
	RequestID string  `json:"request_id"`
	Direction string  `json:"direction"`
	Detector  string  `json:"detector"`
	StartTime int64   `json:"start_time"`
	EndTime   int64   `json:"end_time"`
	MaxID     int64   `json:"max_id"`

	// Filters the records screen no longer offers are decoded only to be
	// refused: dropping one silently would widen what a preview or a deletion
	// covers for a client that still sends it, such as a page loaded before the
	// upgrade.
	RetiredUserID     any `json:"user_id"`
	RetiredPromptHash any `json:"prompt_hash"`
	RetiredEndpointID any `json:"endpoint_id"`
}

func (request promptAuditFilterRequest) validate() error {
	if request.StartTime < 0 || request.EndTime < 0 || request.MaxID < 0 {
		return errors.New("invalid prompt audit filter range")
	}
	if request.EndTime > 0 && request.StartTime > request.EndTime {
		return errors.New("invalid prompt audit time range")
	}
	for _, id := range request.IDs {
		if id <= 0 {
			return errors.New("invalid prompt audit ids")
		}
	}
	for _, id := range request.GroupIDs {
		if id <= 0 {
			return errors.New("invalid prompt audit group ids")
		}
	}
	return nil
}

// promptAuditRetiredFilters are the listing filters the records screen no longer
// offers. Every prompt audit endpoint that takes a filter refuses them.
var promptAuditRetiredFilters = []string{"user_id", "prompt_hash", "endpoint_id"}

func promptAuditRetiredFilterMessage(key string) string {
	return fmt.Sprintf("the %s filter is no longer supported; reload the page", key)
}

type promptAuditDeleteRequest struct {
	Filter        promptAuditFilterRequest `json:"filter"`
	ExpectedCount int64                    `json:"expected_count"`
	MaxID         int64                    `json:"max_id"`
}

func GetPromptAuditConfig(c *gin.Context) {
	setting := prompt_audit_setting.GetSetting()
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": promptAuditConfigResponse(setting)})
}

func UpdatePromptAuditConfig(c *gin.Context) {
	var update promptAuditConfigUpdate
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*1024*1024)
	if err := common.DecodeJson(c.Request.Body, &update); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	current := prompt_audit_setting.GetSetting()
	proposed := current
	values := map[string]string{}
	if update.SharedContentEnabled != nil {
		if current.SharedContentEnabled && !*update.SharedContentEnabled {
			common.ApiError(c, errors.New("shared storage cannot be disabled after activation"))
			return
		}
		if *update.SharedContentEnabled && !current.SharedContentEnabled {
			stats, err := model.GetPromptAuditStorageStats(model.DB)
			if err != nil || stats.Unmigrated > 0 {
				common.ApiError(c, errors.New("complete the backed-up storage migration before activation"))
				return
			}
		}
		values["prompt_audit.shared_content_enabled"] = strconv.FormatBool(*update.SharedContentEnabled)
		proposed.SharedContentEnabled = *update.SharedContentEnabled
	}
	if update.ScopePolicies != nil {
		proposed.ScopePolicies = *update.ScopePolicies
		rows, err := model.ListPromptWordlists()
		if err != nil {
			common.ApiError(c, errors.New("wordlists are unavailable"))
			return
		}
		known := map[string]bool{prompt_audit_setting.ManualWordlistID: true}
		for _, row := range rows {
			known[strconv.FormatInt(row.ID, 10)] = true
		}
		for _, policy := range *update.ScopePolicies {
			for _, id := range policy.LibraryIDs {
				if !known[id] {
					c.JSON(400, gin.H{"success": false, "message": "unknown wordlist"})
					return
				}
			}
		}
		data, err := common.Marshal(*update.ScopePolicies)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		values["prompt_audit.scope_policies"] = string(data)
	}
	if update.WordFilterEnabled != nil {
		values["CheckSensitiveEnabled"] = strconv.FormatBool(*update.WordFilterEnabled)
		values["CheckSensitiveOnPromptEnabled"] = strconv.FormatBool(*update.WordFilterEnabled)
	}
	if update.Mode != nil {
		values["prompt_audit.mode"] = *update.Mode
		proposed.Mode = *update.Mode
	}
	if update.OutputMode != nil {
		values["prompt_audit.output_mode"] = *update.OutputMode
		proposed.OutputMode = *update.OutputMode
	}
	resumeMode, resumeOutputMode, err := resolvePromptAuditResumeModes(current, proposed, update)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	proposed.ResumeMode = resumeMode
	proposed.ResumeOutputMode = resumeOutputMode
	if update.ResumeMode != nil || resumeMode != current.ResumeMode {
		values["prompt_audit.resume_mode"] = resumeMode
	}
	if update.ResumeOutputMode != nil || resumeOutputMode != current.ResumeOutputMode {
		values["prompt_audit.resume_output_mode"] = resumeOutputMode
	}
	if update.BlockingLatestTurnOnly != nil {
		values["prompt_audit.blocking_latest_turn_only"] = strconv.FormatBool(*update.BlockingLatestTurnOnly)
	}
	if update.ProbeBlockEnabled != nil {
		values["prompt_audit.probe_block_enabled"] = strconv.FormatBool(*update.ProbeBlockEnabled)
		proposed.ProbeBlockEnabled = *update.ProbeBlockEnabled
	}
	if update.ProbePhrases != nil {
		data, err := common.Marshal(*update.ProbePhrases)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		values["prompt_audit.probe_phrases"] = string(data)
		proposed.ProbePhrases = append([]string{}, (*update.ProbePhrases)...)
	}
	if update.ProbeSemanticEnabled != nil {
		values["prompt_audit.probe_semantic_enabled"] = strconv.FormatBool(*update.ProbeSemanticEnabled)
		proposed.ProbeSemanticEnabled = *update.ProbeSemanticEnabled
	}
	if update.ProbeSemanticThreshold != nil {
		values["prompt_audit.probe_semantic_threshold"] = strconv.FormatFloat(*update.ProbeSemanticThreshold, 'f', -1, 64)
		proposed.ProbeSemanticThreshold = *update.ProbeSemanticThreshold
	}
	if update.ProbeIncludeAdmins != nil {
		values["prompt_audit.probe_include_admins"] = strconv.FormatBool(*update.ProbeIncludeAdmins)
	}
	if update.IncludeAdmins != nil {
		values["prompt_audit.include_admins"] = strconv.FormatBool(*update.IncludeAdmins)
	}
	if update.RecordAll != nil {
		values["prompt_audit.record_all"] = strconv.FormatBool(*update.RecordAll)
	}
	if update.ExpandBase64 != nil {
		values["prompt_audit.expand_base64"] = strconv.FormatBool(*update.ExpandBase64)
	}
	if update.InspectAttachments != nil {
		values["prompt_audit.inspect_attachments"] = strconv.FormatBool(*update.InspectAttachments)
	}
	if update.InspectImages != nil {
		values["prompt_audit.inspect_images"] = strconv.FormatBool(*update.InspectImages)
	}
	if update.ManualWordlistAction != nil {
		values["prompt_audit.manual_wordlist_action"] = *update.ManualWordlistAction
		proposed.ManualWordlistAction = *update.ManualWordlistAction
	}
	if update.EnabledCategories != nil {
		data, err := common.Marshal(*update.EnabledCategories)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		values["prompt_audit.enabled_categories"] = string(data)
	}
	if update.ControversialBlocks != nil {
		data, err := common.Marshal(*update.ControversialBlocks)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		values["prompt_audit.controversial_block_categories"] = string(data)
	}
	if update.ReviewEnabled != nil {
		values["prompt_audit.review_enabled"] = strconv.FormatBool(*update.ReviewEnabled)
	}
	if update.ReviewPrompt != nil {
		values["prompt_audit.review_prompt"] = *update.ReviewPrompt
	}
	if update.AllGroups != nil {
		values["prompt_audit.all_groups"] = strconv.FormatBool(*update.AllGroups)
	}
	if update.Groups != nil {
		data, err := common.Marshal(*update.Groups)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		values["prompt_audit.groups"] = string(data)
	}
	if update.Endpoints != nil {
		endpoints := mergePromptAuditEndpointUpdates(current.Endpoints, *update.Endpoints)
		proposed.Endpoints = endpoints
		if err := rejectPromptAuditSelfReference(endpoints); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		data, err := common.Marshal(endpoints)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		values["prompt_audit.endpoints_secret"] = string(data)
	}
	promptAuditSetInt(values, "prompt_audit.total_timeout_ms", update.TotalTimeoutMS)
	promptAuditSetInt(values, "prompt_audit.chunk_overlap", update.ChunkOverlap)
	promptAuditSetInt(values, "prompt_audit.chunk_concurrency", update.ChunkConcurrency)
	promptAuditSetInt(values, "prompt_audit.cache_ttl_seconds", update.CacheTTLSeconds)
	promptAuditSetInt(values, "prompt_audit.worker_count", update.WorkerCount)
	promptAuditSetInt(values, "prompt_audit.max_attempts", update.MaxAttempts)
	promptAuditSetInt(values, "prompt_audit.retention_days", update.RetentionDays)
	promptAuditSetInt(values, "prompt_audit.global_concurrency", update.GlobalConcurrency)
	promptAuditSetInt(values, "prompt_audit.endpoint_concurrency", update.EndpointConcurrency)
	promptAuditSetInt(values, "prompt_audit.output_max_bytes", update.OutputMaxBytes)
	promptAuditSetInt(values, "prompt_audit.output_memory_bytes", update.OutputMemoryBytes)
	promptAuditSetInt(values, "prompt_audit.full_prompt_max_runes", update.FullPromptMaxRunes)
	if proposed.SharedContentEnabled {
		values["prompt_audit.retention_days"], values["prompt_audit.full_prompt_max_runes"] = "7", "0"
	}
	if err := validatePromptWordlistReviewBindings(proposed); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if len(values) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "no prompt audit fields were provided"})
		return
	}
	if err := model.UpdateOptionsBulk(values); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	setting := prompt_audit_setting.GetSetting()
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": promptAuditConfigResponse(setting)})
}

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
func rejectPromptAuditSelfReference(endpoints []prompt_audit_setting.Endpoint) error {
	selfHost := serverAddressHost(system_setting.ServerAddress)
	if selfHost == "" {
		return nil
	}
	for _, endpoint := range endpoints {
		if !endpoint.Enabled {
			continue
		}
		if serverAddressHost(endpoint.BaseURL) == selfHost {
			return fmt.Errorf("prompt audit endpoint %q points at this server; auditing it would audit the audit request again", endpoint.ID)
		}
	}
	return nil
}

// serverAddressHost reduces an address to a comparable host, dropping the port
// and any case difference so "https://Gateway.example.com:443" and
// "http://gateway.example.com" still match.
func serverAddressHost(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
}

func validatePromptWordlistReviewBindings(configured prompt_audit_setting.PromptAuditSetting) error {
	rows, err := model.ListPromptWordlists()
	if err != nil {
		return errors.New("wordlists are unavailable")
	}
	actions := map[string]string{
		prompt_audit_setting.ManualWordlistID: prompt_audit_setting.NormalizeWordlistAction(configured.ManualWordlistAction),
	}
	for _, row := range rows {
		actions[strconv.FormatInt(row.ID, 10)] = prompt_audit_setting.NormalizeWordlistAction(row.Action)
	}
	hasClassifier := false
	for _, endpoint := range configured.Endpoints {
		if endpoint.Enabled && endpoint.Purpose != prompt_audit_setting.EndpointPurposeReview && (len(endpoint.Directions) == 0 || slices.Contains(endpoint.Directions, "input")) {
			hasClassifier = true
			break
		}
	}
	for _, scope := range dto.PromptAuditScopes() {
		policy := configured.PolicyFor(scope)
		for _, id := range policy.LibraryIDs {
			if actions[id] != prompt_audit_setting.WordlistActionReview {
				continue
			}
			if configured.Mode == prompt_audit_setting.ModeOff || !policy.ModelAudit || !hasClassifier {
				return fmt.Errorf("review wordlist %q requires model audit for source %q and an enabled classification node", id, scope)
			}
		}
	}
	return nil
}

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
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error(), "data": result})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func ReviewPromptAudit(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit id"})
		return
	}
	var request struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit review"})
		return
	}
	if err := model.ReviewPromptAudit(id, c.GetInt("id"), c.GetString("username"), request.Status, request.Reason); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, model.ErrPromptAuditNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, model.ErrPromptAuditNotReviewable) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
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
	// A group id only exists in the collapsed listing, and only as the handle the
	// collapsed row carries; while it is set the response is that one group's
	// requests, capped at the newest ones, with total counting the whole group.
	groupID := int64(0)
	if values, exists := query["group_id"]; exists {
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit group id"})
			return
		}
		var err error
		groupID, err = strconv.ParseInt(values[0], 10, 64)
		if err != nil || groupID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit group id"})
			return
		}
	}
	if groupID > 0 {
		audits, total, err := model.ListPromptAuditGroupRows(filter, groupID)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		items := make([]model.PromptAuditResponse, 0, len(audits))
		for _, audit := range audits {
			items = append(items, audit.ToResponse(false))
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true, "message": "",
			"data": gin.H{"items": items, "total": total, "page": 1, "page_size": len(items)},
		})
		return
	}
	// Collapsing is a way of reading the listing, not a filter: it never reaches
	// the statistics, preview or deletion paths.
	collapseRepeats := false
	if values, exists := query["collapse_repeats"]; exists {
		if len(values) != 1 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit listing mode"})
			return
		}
		parsed, err := strconv.ParseBool(values[0])
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit listing mode"})
			return
		}
		collapseRepeats = parsed
	}
	if collapseRepeats {
		rows, groups, err := model.ListPromptAuditRepeats(filter, page, pageSize)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		items := make([]model.PromptAuditResponse, 0, len(rows))
		for _, row := range rows {
			item := row.Audit.ToResponse(false)
			repeat := row.Repeat
			// A merged row stands for every request in its group, so it reports the
			// most severe decision the group holds rather than the verdict of the
			// request that happens to represent it: a group whose first request
			// passed must not read as a pass when a later one was blocked. A group of
			// one keeps its only request's own verdict, and the action is never
			// replaced — how many requests were refused stays in repeat.blocks and
			// repeat.unavailable.
			if repeat.Count > 1 {
				item.Decision = repeat.WorstDecision
			}
			item.Repeat = &repeat
			items = append(items, item)
		}
		// total counts groups; the requests behind them are the statistics total.
		c.JSON(http.StatusOK, gin.H{
			"success": true, "message": "",
			"data": gin.H{"items": items, "total": groups, "page": page, "page_size": pageSize},
		})
		return
	}
	audits, total, err := model.ListPromptAudits(filter, page, pageSize)
	if err != nil {
		common.ApiError(c, err)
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

type promptAuditReadRequest struct {
	ID        int64
	ContentID int64
	Filter    model.PromptAuditFilter
	Options   model.PromptAuditReadOptions
}

// A question read keeps the listing's filters, while a session index only reads
// the selected time range. Reject other parameters rather than silently widening
// what the caller thinks they are reading.
func promptAuditReadRequestFromQuery(c *gin.Context, kind string) (promptAuditReadRequest, error) {
	request := promptAuditReadRequest{Options: model.PromptAuditReadOptions{Page: 1, PageSize: 20}}
	var err error
	request.ID, err = strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || request.ID <= 0 {
		return request, errors.New("invalid prompt audit id")
	}
	filter, retired, filterErr := promptAuditFilterFromQuery(c)
	if retired != "" {
		return request, errors.New(promptAuditRetiredFilterMessage(retired))
	}
	if filterErr != nil {
		return request, filterErr
	}
	request.Filter = filter
	query := c.Request.URL.Query()
	for key, values := range query {
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			return request, errors.New("invalid prompt audit query parameter")
		}
		switch key {
		case "page", "page_size", "max_id", "start_time", "end_time":
		case "content_id":
			if kind != "group-records" {
				return request, errors.New("invalid prompt audit query parameter")
			}
		case "status", "decision", "category", "username", "group", "protocol", "model", "request_id", "direction", "detector":
			if kind == "session-questions" {
				return request, errors.New("invalid prompt audit query parameter")
			}
		default:
			return request, errors.New("invalid prompt audit query parameter")
		}
	}
	for key, target := range map[string]*int{"page": &request.Options.Page, "page_size": &request.Options.PageSize} {
		if value, exists := query[key]; exists {
			*target, err = strconv.Atoi(value[0])
			if err != nil || *target < 1 {
				return request, errors.New("invalid prompt audit pagination")
			}
		}
	}
	if request.Options.PageSize > 200 || request.Options.Page-1 > int(^uint(0)>>1)/request.Options.PageSize {
		return request, errors.New("invalid prompt audit pagination")
	}
	for key, target := range map[string]*int64{
		"max_id": &request.Options.MaxID, "content_id": &request.ContentID,
		"start_time": &request.Filter.StartTime, "end_time": &request.Filter.EndTime,
	} {
		if value, exists := query[key]; exists {
			*target, err = strconv.ParseInt(value[0], 10, 64)
			if err != nil || *target < 0 || (key == "content_id" && *target == 0) {
				return request, errors.New("invalid prompt audit query parameter")
			}
		}
	}
	if request.Filter.EndTime > 0 && request.Filter.StartTime > request.Filter.EndTime {
		return request, errors.New("invalid prompt audit time range")
	}
	return request, nil
}

func respondPromptAuditRead(c *gin.Context, data any, err error) {
	if errors.Is(err, model.ErrPromptAuditNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, data)
}

func GetPromptAuditGroupContent(c *gin.Context) {
	request, err := promptAuditReadRequestFromQuery(c, "group-content")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	result, err := model.ListPromptAuditGroupContent(request.Filter, request.ID, request.Options)
	respondPromptAuditRead(c, result, err)
}

func GetPromptAuditGroupRecords(c *gin.Context) {
	request, err := promptAuditReadRequestFromQuery(c, "group-records")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	result, err := model.ListPromptAuditGroupRecords(request.Filter, request.ID, request.ContentID, request.Options)
	respondPromptAuditRead(c, result, err)
}

func GetPromptAuditSessionQuestions(c *gin.Context) {
	request, err := promptAuditReadRequestFromQuery(c, "session-questions")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	result, err := model.ListPromptAuditSessionQuestions(request.ID, request.Filter.StartTime, request.Filter.EndTime, request.Options)
	respondPromptAuditRead(c, result, err)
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
		common.ApiError(c, err)
		return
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
		if canViewFull && len(audit.ScanPayload) > 0 {
			payload := string(audit.ScanPayload)
			response.ScanPayload = &payload
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": response})
}

func validPromptAuditContentStage(stage model.PromptAuditContentStage) bool {
	switch stage {
	case model.PromptAuditContentStageMetadata, model.PromptAuditContentStageUser, model.PromptAuditContentStageContext, model.PromptAuditContentStageOutput, model.PromptAuditContentStageBody:
		return true
	default:
		return false
	}
}

func promptAuditContentStageFromQuery(c *gin.Context) (model.PromptAuditContentStage, error) {
	stage := model.PromptAuditContentStageBody
	if values, exists := c.Request.URL.Query()["stage"]; exists {
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			return "", errors.New("invalid prompt audit content stage")
		}
		stage = model.PromptAuditContentStage(values[0])
	}
	if !validPromptAuditContentStage(stage) {
		return "", errors.New("invalid prompt audit content stage")
	}
	return stage, nil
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
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": stats})
}

func RetryPromptAudit(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit id"})
		return
	}
	if err := model.RetryPromptAudit(id, prompt_audit_setting.GetSetting().MaxAttempts); err != nil {
		status := http.StatusConflict
		if errors.Is(err, model.ErrPromptAuditNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	service.NotifyPromptAuditWorkers()
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"id": id, "status": model.PromptAuditStatusQueued}})
}

func PreviewDeletePromptAudits(c *gin.Context) {
	var request promptAuditDeleteRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := request.Filter.validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if retired := request.Filter.retiredFilter(); retired != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": promptAuditRetiredFilterMessage(retired)})
		return
	}
	filter := request.Filter.toModel()
	eligible, active, maxID, err := model.PreviewPromptAuditDelete(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true, "message": "",
		"data": gin.H{"eligible_count": eligible, "active_count": active, "max_id": maxID},
	})
}

func DeletePromptAudits(c *gin.Context) {
	var request promptAuditDeleteRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := request.Filter.validate(); err != nil || request.ExpectedCount < 0 || request.MaxID < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit deletion filter"})
		return
	}
	if retired := request.Filter.retiredFilter(); retired != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": promptAuditRetiredFilterMessage(retired)})
		return
	}
	filter := request.Filter.toModel()
	filter.MaxID = request.MaxID
	_, active, _, err := model.PreviewPromptAuditDelete(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if active > 0 {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": model.ErrPromptAuditActive.Error()})
		return
	}
	deleted, err := model.DeletePromptAudits(request.Filter.toModel(), request.ExpectedCount, request.MaxID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, model.ErrPromptAuditDeleteChanged) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"deleted_count": deleted}})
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
		"endpoint_concurrency":   setting.EndpointConcurrency, "output_max_bytes": setting.OutputMaxBytes,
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
func promptAuditFilterFromQuery(c *gin.Context) (model.PromptAuditFilter, string, error) {
	retired := ""
	for _, key := range promptAuditRetiredFilters {
		if strings.TrimSpace(c.Query(key)) != "" {
			retired = key
			break
		}
	}
	query := c.Request.URL.Query()
	parseTimestamp := func(key string) (int64, error) {
		values, exists := query[key]
		if !exists {
			return 0, nil
		}
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			return 0, errors.New("invalid prompt audit time range")
		}
		value, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil || value < 0 {
			return 0, errors.New("invalid prompt audit time range")
		}
		return value, nil
	}
	startTime, err := parseTimestamp("start_time")
	if err != nil {
		return model.PromptAuditFilter{}, retired, err
	}
	endTime, err := parseTimestamp("end_time")
	if err != nil {
		return model.PromptAuditFilter{}, retired, err
	}
	if endTime > 0 && startTime > endTime {
		return model.PromptAuditFilter{}, retired, errors.New("invalid prompt audit time range")
	}
	return model.PromptAuditFilter{
		Status: strings.TrimSpace(c.Query("status")), Decision: strings.TrimSpace(c.Query("decision")),
		Category: strings.TrimSpace(c.Query("category")), Username: strings.TrimSpace(c.Query("username")),
		Group: strings.TrimSpace(c.Query("group")), Protocol: strings.TrimSpace(c.Query("protocol")),
		Model: strings.TrimSpace(c.Query("model")), RequestID: strings.TrimSpace(c.Query("request_id")),
		Direction: strings.TrimSpace(c.Query("direction")), Detector: strings.TrimSpace(c.Query("detector")),
		StartTime: startTime, EndTime: endTime,
	}, retired, nil
}

// retiredFilter names the first retired filter a request body still carries.
func (request promptAuditFilterRequest) retiredFilter() string {
	switch {
	case request.RetiredUserID != nil:
		return "user_id"
	case request.RetiredPromptHash != nil:
		return "prompt_hash"
	case request.RetiredEndpointID != nil:
		return "endpoint_id"
	default:
		return ""
	}
}

func (request promptAuditFilterRequest) toModel() model.PromptAuditFilter {
	return model.PromptAuditFilter{
		IDs: append([]int64(nil), request.IDs...), GroupIDs: append([]int64(nil), request.GroupIDs...),
		Status: strings.TrimSpace(request.Status), Decision: strings.TrimSpace(request.Decision),
		Category: strings.TrimSpace(request.Category), Username: strings.TrimSpace(request.Username),
		Group: strings.TrimSpace(request.Group), Protocol: strings.TrimSpace(request.Protocol),
		Model: strings.TrimSpace(request.Model), RequestID: strings.TrimSpace(request.RequestID),
		Direction: strings.TrimSpace(request.Direction), Detector: strings.TrimSpace(request.Detector),
		StartTime: request.StartTime, EndTime: request.EndTime, MaxID: request.MaxID,
	}
}
