package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

const promptAuditInternalError = "An unexpected error occurred"

func logPromptAuditFailure(c *gin.Context, operation string, err error) {
	if err != nil {
		logger.LogError(c, operation+": "+err.Error())
	}
}

func respondPromptAuditInternalError(c *gin.Context, operation string, err error, status int) {
	if strings.HasPrefix(err.Error(), "failed to update config prompt_audit:") {
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	logPromptAuditFailure(c, operation, err)
	c.JSON(status, gin.H{"success": false, "message": promptAuditInternalError})
}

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
	ScopePolicies           *map[dto.PromptAuditScope]prompt_audit_setting.ScopePolicy `json:"scope_policies"`
	WordFilterEnabled       *bool                                                      `json:"word_filter_enabled"`
	Mode                    *string                                                    `json:"mode"`
	OutputMode              *string                                                    `json:"output_mode"`
	ResumeMode              *string                                                    `json:"resume_mode"`
	ResumeOutputMode        *string                                                    `json:"resume_output_mode"`
	BlockingLatestTurnOnly  *bool                                                      `json:"blocking_latest_turn_only"`
	ProbeBlockEnabled       *bool                                                      `json:"probe_block_enabled"`
	ProbePhrases            *[]string                                                  `json:"probe_phrases"`
	ProbeSemanticEnabled    *bool                                                      `json:"probe_semantic_enabled"`
	ProbeSemanticThreshold  *float64                                                   `json:"probe_semantic_threshold"`
	ProbeIncludeAdmins      *bool                                                      `json:"probe_include_admins"`
	IncludeAdmins           *bool                                                      `json:"include_admins"`
	RecordAll               *bool                                                      `json:"record_all"`
	ExpandBase64            *bool                                                      `json:"expand_base64"`
	InspectAttachments      *bool                                                      `json:"inspect_attachments"`
	InspectImages           *bool                                                      `json:"inspect_images"`
	ManualWordlistAction    *string                                                    `json:"manual_wordlist_action"`
	EnabledCategories       *[]string                                                  `json:"enabled_categories"`
	ControversialBlocks     *[]string                                                  `json:"controversial_block_categories"`
	ReviewEnabled           *bool                                                      `json:"review_enabled"`
	ReviewPrompt            *string                                                    `json:"review_prompt"`
	AllGroups               *bool                                                      `json:"all_groups"`
	Groups                  *[]string                                                  `json:"groups"`
	Endpoints               *[]promptAuditEndpointUpdate                               `json:"endpoints"`
	TotalTimeoutMS          *int                                                       `json:"total_timeout_ms"`
	ChunkOverlap            *int                                                       `json:"chunk_overlap"`
	ChunkConcurrency        *int                                                       `json:"chunk_concurrency"`
	CacheTTLSeconds         *int                                                       `json:"cache_ttl_seconds"`
	WorkerCount             *int                                                       `json:"worker_count"`
	MaxAttempts             *int                                                       `json:"max_attempts"`
	RetentionDays           *int                                                       `json:"retention_days"`
	SharedContentEnabled    *bool                                                      `json:"shared_content_enabled"`
	CorpusEnabled           *bool                                                      `json:"corpus_enabled"`
	CorpusDir               *string                                                    `json:"corpus_dir"`
	CorpusStoreMedia        *bool                                                      `json:"corpus_store_media"`
	CorpusMediaMaxMB        *int                                                       `json:"corpus_media_max_mb"`
	CorpusPackMaxMB         *int                                                       `json:"corpus_pack_max_mb"`
	CorpusPackMaxHours      *int                                                       `json:"corpus_pack_max_hours"`
	CorpusMaxLocalGB        *int                                                       `json:"corpus_max_local_gb"`
	CorpusHotRetentionHours *int                                                       `json:"corpus_hot_retention_hours"`
	GlobalConcurrency       *int                                                       `json:"global_concurrency"`
	EndpointConcurrency     *int                                                       `json:"endpoint_concurrency"`
	OutputMaxBytes          *int                                                       `json:"output_max_bytes"`
	OutputMemoryBytes       *int                                                       `json:"output_memory_bytes"`
	FullPromptMaxRunes      *int                                                       `json:"full_prompt_max_runes"`
}

func GetPromptAuditConfig(c *gin.Context) {
	setting := prompt_audit_setting.GetSetting()
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": promptAuditConfigResponse(setting)})
}

func UpdatePromptAuditConfig(c *gin.Context) {
	var update promptAuditConfigUpdate
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*1024*1024)
	if err := common.DecodeJson(c.Request.Body, &update); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit configuration"})
		return
	}
	current := prompt_audit_setting.GetSetting()
	proposed := current
	values := map[string]string{}
	if update.SharedContentEnabled != nil {
		values["prompt_audit.shared_content_enabled"] = strconv.FormatBool(*update.SharedContentEnabled)
		proposed.SharedContentEnabled = *update.SharedContentEnabled
	}
	if update.CorpusEnabled != nil {
		proposed.CorpusEnabled = *update.CorpusEnabled
		values["prompt_audit.corpus_enabled"] = strconv.FormatBool(*update.CorpusEnabled)
	}
	if update.CorpusDir != nil {
		proposed.CorpusDir = *update.CorpusDir
		values["prompt_audit.corpus_dir"] = *update.CorpusDir
	}
	if update.CorpusStoreMedia != nil {
		proposed.CorpusStoreMedia = *update.CorpusStoreMedia
		values["prompt_audit.corpus_store_media"] = strconv.FormatBool(*update.CorpusStoreMedia)
	}
	for _, field := range []struct {
		value *int
		key   string
		dest  *int
	}{
		{update.CorpusMediaMaxMB, "prompt_audit.corpus_media_max_mb", &proposed.CorpusMediaMaxMB},
		{update.CorpusPackMaxMB, "prompt_audit.corpus_pack_max_mb", &proposed.CorpusPackMaxMB},
		{update.CorpusPackMaxHours, "prompt_audit.corpus_pack_max_hours", &proposed.CorpusPackMaxHours},
		{update.CorpusMaxLocalGB, "prompt_audit.corpus_max_local_gb", &proposed.CorpusMaxLocalGB},
		{update.CorpusHotRetentionHours, "prompt_audit.corpus_hot_retention_hours", &proposed.CorpusHotRetentionHours},
	} {
		if field.value != nil {
			*field.dest = *field.value
			values[field.key] = strconv.Itoa(*field.value)
		}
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
			respondPromptAuditInternalError(c, "prompt audit configuration validation failed", err, http.StatusOK)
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
			respondPromptAuditInternalError(c, "prompt audit configuration serialization failed", err, http.StatusOK)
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
			respondPromptAuditInternalError(c, "prompt audit configuration serialization failed", err, http.StatusOK)
			return
		}
		values["prompt_audit.enabled_categories"] = string(data)
	}
	if update.ControversialBlocks != nil {
		data, err := common.Marshal(*update.ControversialBlocks)
		if err != nil {
			respondPromptAuditInternalError(c, "prompt audit configuration serialization failed", err, http.StatusOK)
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
			respondPromptAuditInternalError(c, "prompt audit configuration serialization failed", err, http.StatusOK)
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
			respondPromptAuditInternalError(c, "prompt audit configuration serialization failed", err, http.StatusOK)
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
	if update.RetentionDays != nil {
		proposed.RetentionDays = *update.RetentionDays
	}
	promptAuditSetInt(values, "prompt_audit.global_concurrency", update.GlobalConcurrency)
	promptAuditSetInt(values, "prompt_audit.endpoint_concurrency", update.EndpointConcurrency)
	promptAuditSetInt(values, "prompt_audit.output_max_bytes", update.OutputMaxBytes)
	promptAuditSetInt(values, "prompt_audit.output_memory_bytes", update.OutputMemoryBytes)
	promptAuditSetInt(values, "prompt_audit.full_prompt_max_runes", update.FullPromptMaxRunes)
	if err := validatePromptWordlistReviewBindings(proposed); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if len(values) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "no prompt audit fields were provided"})
		return
	}
	if update.CorpusEnabled != nil || update.CorpusDir != nil || update.CorpusStoreMedia != nil ||
		update.CorpusMediaMaxMB != nil || update.CorpusPackMaxMB != nil || update.CorpusPackMaxHours != nil ||
		update.CorpusMaxLocalGB != nil || update.CorpusHotRetentionHours != nil {
		if err := proposed.ValidateConfig(); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		values["prompt_audit.corpus_dir"] = proposed.CorpusDir
		values["prompt_audit.corpus_media_max_mb"] = strconv.Itoa(proposed.CorpusMediaMaxMB)
		values["prompt_audit.corpus_pack_max_mb"] = strconv.Itoa(proposed.CorpusPackMaxMB)
		values["prompt_audit.corpus_pack_max_hours"] = strconv.Itoa(proposed.CorpusPackMaxHours)
		values["prompt_audit.corpus_max_local_gb"] = strconv.Itoa(proposed.CorpusMaxLocalGB)
		values["prompt_audit.corpus_hot_retention_hours"] = strconv.Itoa(proposed.CorpusHotRetentionHours)
	}
	if err := model.UpdateOptionsBulk(values); err != nil {
		respondPromptAuditInternalError(c, "prompt audit configuration update failed", err, http.StatusBadRequest)
		return
	}
	setting := prompt_audit_setting.GetSetting()
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": promptAuditConfigResponse(setting)})
}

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
