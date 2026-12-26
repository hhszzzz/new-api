package controller

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
	"github.com/gin-gonic/gin"
)

type distributionRiskEvidenceResponse struct {
	IPs               []string `json:"ips"`
	IPPrefixes        []string `json:"ip_prefixes"`
	UserAgents        []string `json:"user_agents"`
	ClientFamilies    []string `json:"client_families"`
	Models            []string `json:"models"`
	ActiveHours       []string `json:"active_hours"`
	Sessions          []string `json:"session_hashes"`
	Truncated         bool     `json:"truncated,omitempty"`
	SampleLimit       int      `json:"sample_limit,omitempty"`
	TokenIDsTruncated bool     `json:"token_ids_truncated,omitempty"`
}

type distributionRiskTokenResponse struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type distributionRiskEventResponse struct {
	ID             int64                             `json:"id"`
	UserID         int                               `json:"user_id"`
	Username       string                            `json:"username"`
	Tokens         []distributionRiskTokenResponse   `json:"tokens"`
	Score          int                               `json:"score"`
	Level          string                            `json:"level"`
	CategoryScores map[string]int                    `json:"category_scores"`
	Status         string                            `json:"status"`
	CreatedAt      int64                             `json:"created_at"`
	ReviewedAt     int64                             `json:"reviewed_at"`
	ReviewerID     int                               `json:"reviewer_id"`
	ReviewReason   string                            `json:"review_reason"`
	Evidence       *distributionRiskEvidenceResponse `json:"evidence,omitempty"`
	ActionTaken    string                            `json:"action_taken"`
	WindowSeconds  int                               `json:"window_seconds"`
	Summary        string                            `json:"summary"`
	RuleHits       []model.DistributionRiskRuleHit   `json:"rule_hits"`
}

type distributionRiskConfigUpdate struct {
	Enabled                     *bool   `json:"enabled"`
	Mode                        *string `json:"mode"`
	Preset                      *string `json:"preset"`
	ShortWindowMinutes          *int    `json:"short_window_minutes"`
	IPPrefixThreshold           *int    `json:"ip_prefix_threshold"`
	ConcurrentIPPrefixThreshold *int    `json:"concurrent_ip_prefix_threshold"`
	ClientFamilyThreshold       *int    `json:"client_family_threshold"`
	ModelDiversityThreshold     *int    `json:"model_diversity_threshold"`
	RPMThreshold                *int    `json:"rpm_threshold"`
	ConcurrencyThreshold        *int    `json:"concurrency_threshold"`
	ActiveHoursThreshold        *int    `json:"active_hours_threshold"`
	BaselineMinDays             *int    `json:"baseline_min_days"`
	BaselineMinRequests         *int    `json:"baseline_min_requests"`
	BaselineMultiplier          *int    `json:"baseline_multiplier"`
	AlertScore                  *int    `json:"alert_score"`
	RateLimitScore              *int    `json:"rate_limit_score"`
	HoldScore                   *int    `json:"hold_score"`
	RateLimitRPM                *int    `json:"rate_limit_rpm"`
	RateLimitConcurrency        *int    `json:"rate_limit_concurrency"`
	RateLimitTTLMinutes         *int    `json:"rate_limit_ttl_minutes"`
	CascadeUserTokens           *bool   `json:"cascade_user_tokens"`
	// Legacy names remain accepted by old dashboard builds.
	IPFloor           *int `json:"ip_floor"`
	UserAgentFloor    *int `json:"user_agent_floor"`
	RequestsPerMinute *int `json:"requests_per_minute_floor"`
	ConcurrencyFloor  *int `json:"concurrency_floor"`
	MinRequests       *int `json:"min_requests"`
	MinActiveDays     *int `json:"min_active_days"`
}

func GetDistributionRiskConfig(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"success": true, "data": distribution_risk_setting.GetSnapshot()})
}

func UpdateDistributionRiskConfig(c *gin.Context) {
	var update distributionRiskConfigUpdate
	if err := common.DecodeJson(c.Request.Body, &update); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid distribution risk settings"))
		return
	}
	proposed := distribution_risk_setting.GetSnapshot()
	if update.Preset != nil && *update.Preset != "custom" {
		proposed.ApplyPreset(strings.TrimSpace(*update.Preset))
	}
	if update.Mode != nil {
		proposed.Mode = strings.TrimSpace(*update.Mode)
	}
	if update.Enabled != nil && update.Mode == nil {
		if !*update.Enabled {
			proposed.Mode = distribution_risk_setting.ModeDisabled
		} else if proposed.Mode == distribution_risk_setting.ModeDisabled {
			proposed.Mode = distribution_risk_setting.ModeShadow
		}
	}
	applyInt := func(target *int, value *int) {
		if value != nil {
			*target = *value
		}
	}
	applyBool := func(target *bool, value *bool) {
		if value != nil {
			*target = *value
		}
	}
	applyInt(&proposed.ShortWindowMinutes, update.ShortWindowMinutes)
	applyInt(&proposed.IPPrefixThreshold, update.IPPrefixThreshold)
	applyInt(&proposed.ConcurrentIPPrefixThreshold, update.ConcurrentIPPrefixThreshold)
	applyInt(&proposed.ClientFamilyThreshold, update.ClientFamilyThreshold)
	applyInt(&proposed.ModelDiversityThreshold, update.ModelDiversityThreshold)
	applyInt(&proposed.RPMThreshold, update.RPMThreshold)
	applyInt(&proposed.ConcurrencyThreshold, update.ConcurrencyThreshold)
	applyInt(&proposed.ActiveHoursThreshold, update.ActiveHoursThreshold)
	applyInt(&proposed.BaselineMinDays, update.BaselineMinDays)
	applyInt(&proposed.BaselineMinRequests, update.BaselineMinRequests)
	applyInt(&proposed.BaselineMultiplier, update.BaselineMultiplier)
	applyInt(&proposed.AlertScore, update.AlertScore)
	applyInt(&proposed.RateLimitScore, update.RateLimitScore)
	applyInt(&proposed.HoldScore, update.HoldScore)
	applyInt(&proposed.RateLimitRPM, update.RateLimitRPM)
	applyInt(&proposed.RateLimitConcurrency, update.RateLimitConcurrency)
	applyInt(&proposed.RateLimitTTLMinutes, update.RateLimitTTLMinutes)
	applyBool(&proposed.CascadeUserTokens, update.CascadeUserTokens)
	applyInt(&proposed.IPPrefixThreshold, update.IPFloor)
	applyInt(&proposed.ClientFamilyThreshold, update.UserAgentFloor)
	applyInt(&proposed.RPMThreshold, update.RequestsPerMinute)
	applyInt(&proposed.ConcurrencyThreshold, update.ConcurrencyFloor)
	applyInt(&proposed.BaselineMinRequests, update.MinRequests)
	applyInt(&proposed.BaselineMinDays, update.MinActiveDays)
	if update.Preset == nil {
		proposed.Preset = "custom"
	}
	if err := proposed.ValidateConfig(); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid distribution risk settings"))
		return
	}
	configMap, err := config.ConfigToMap(&proposed)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to update distribution risk settings"))
		return
	}
	values := make(map[string]string, len(configMap))
	for key, value := range configMap {
		values["distribution_risk_setting."+key] = value
	}
	if err := model.UpdateOptionsBulk(values); err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to update distribution risk settings"))
		return
	}
	GetDistributionRiskConfig(c)
}

func ListDistributionRiskEvents(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	if status != "" && status != "all" && status != model.DistributionRiskPending && status != model.DistributionRiskConfirmed && status != model.DistributionRiskFalsePositive {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid event status"))
		return
	}
	level := strings.TrimSpace(c.Query("level"))
	if level != "" && level != "all" && level != "medium" && level != "high" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid risk level"))
		return
	}
	scopeKind := strings.TrimSpace(c.Query("scope_kind"))
	if scopeKind != "" && scopeKind != "all" && scopeKind != "user" && scopeKind != "token" && scopeKind != "group" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid event scope"))
		return
	}
	filters := model.DistributionRiskEventFilters{Status: status, Level: level, ScopeKind: scopeKind}
	if rawUserID := strings.TrimSpace(c.Query("user_id")); rawUserID != "" {
		userID, err := strconv.Atoi(rawUserID)
		if err != nil || userID <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid user ID"))
			return
		}
		filters.UserID = userID
	}
	filters.Username = strings.TrimSpace(c.Query("username"))
	startTimestamp := strings.TrimSpace(c.Query("start_timestamp"))
	if startTimestamp != "" {
		parsed, err := strconv.ParseInt(startTimestamp, 10, 64)
		if err != nil || parsed <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid event time range"))
			return
		}
		filters.StartTime = parsed
	}
	endTimestamp := strings.TrimSpace(c.Query("end_timestamp"))
	if endTimestamp != "" {
		parsed, err := strconv.ParseInt(endTimestamp, 10, 64)
		if err != nil || parsed <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid event time range"))
			return
		}
		filters.EndTime = parsed
	}
	if filters.StartTime > 0 && filters.EndTime > 0 && filters.StartTime > filters.EndTime {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid event time range"))
		return
	}
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		page = 1
	}
	pageSize, err := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if err != nil || pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	maxInt := int(^uint(0) >> 1)
	if page > 1 && page-1 > maxInt/pageSize {
		page = 1
	}
	events, total, err := model.ListDistributionRiskEvents(filters, (page-1)*pageSize, pageSize)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load distribution risk events"))
		return
	}
	pending, err := model.CountPendingDistributionRiskEvents()
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load distribution risk events"))
		return
	}
	displayNames, err := model.GetDistributionRiskEventDisplayNames(events)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load distribution risk events"))
		return
	}
	items := make([]distributionRiskEventResponse, 0, len(events))
	for index := range events {
		item, err := distributionRiskEventSummary(&events[index], displayNames)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load distribution risk events"))
			return
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"items": items, "total": total, "pending_count": pending, "page": page, "page_size": pageSize,
	}})
}

func GetDistributionRiskEvent(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid event ID"))
		return
	}
	event, err := model.GetDistributionRiskEvent(id)
	if err != nil {
		writeDistributionRiskEventError(c, err)
		return
	}
	displayNames, err := model.GetDistributionRiskEventDisplayNames([]model.DistributionRiskEvent{*event})
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load distribution risk event"))
		return
	}
	response, err := distributionRiskEventSummary(event, displayNames)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load distribution risk event"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": response})
}

func ReviewDistributionRiskEvent(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid event ID"))
		return
	}
	var request struct {
		Decision            string `json:"decision"`
		Reason              string `json:"reason"`
		FalsePositiveAction string `json:"false_positive_action"`
		ExemptDays          int    `json:"exempt_days"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid review request"))
		return
	}
	request.Decision = strings.TrimSpace(request.Decision)
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Reason == "" || utf8.RuneCountInString(request.Reason) > 512 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Review reason is required and must not exceed 512 characters"))
		return
	}
	var exemption *model.DistributionRiskExemption
	if request.Decision == model.DistributionRiskFalsePositive {
		if request.FalsePositiveAction == "" {
			request.FalsePositiveAction = "release_only"
		}
		switch request.FalsePositiveAction {
		case "release_only":
		case "exempt_temp":
			days := request.ExemptDays
			if days == 0 {
				days = 7
			}
			now := time.Now().Unix()
			maxTimestamp := int64(^uint64(0) >> 1)
			if days < 1 || int64(days) > (maxTimestamp-now)/int64(24*time.Hour/time.Second) {
				common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid exemption duration"))
				return
			}
			exemption = &model.DistributionRiskExemption{Reason: request.Reason, ExpiresAt: now + int64(days)*int64(24*time.Hour/time.Second), CreatedBy: c.GetInt("id")}
		case "exempt_permanent":
			exemption = &model.DistributionRiskExemption{Reason: request.Reason, CreatedBy: c.GetInt("id")}
		default:
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid false-positive action"))
			return
		}
	}
	tokenIDs, err := model.ReviewDistributionRiskEvent(id, request.Decision, c.GetInt("id"), request.Reason, exemption)
	if err != nil {
		writeDistributionRiskEventError(c, err)
		return
	}
	if request.Decision == model.DistributionRiskFalsePositive {
		service.ClearDistributionRiskRestriction(tokenIDs)
		service.RefreshDistributionRiskHoldCache(tokenIDs, id)
		if exemption != nil {
			service.RefreshDistributionRiskExemptions()
		}
	} else {
		service.RefreshDistributionRiskHoldCache(tokenIDs, id)
	}
	model.RecordAuditLog(c, model.AuditLog{
		UserId: c.GetInt("id"), Username: c.GetString("username"), ActorRole: c.GetInt("role"),
		Category: model.AuditCategorySecurity, Action: "distribution_risk.review", Success: true,
		Content: fmt.Sprintf("event_id=%d decision=%s false_positive_action=%s", id, request.Decision, request.FalsePositiveAction),
	})
	markAuditLogged(c)
	common.ApiSuccessT(c, "Distribution risk event reviewed", nil)
}

func ListDistributionRiskExemptions(c *gin.Context) {
	items, err := model.ListDistributionRiskExemptions()
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load distribution risk exemptions"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items}})
}

func CreateDistributionRiskExemption(c *gin.Context) {
	var request struct {
		ScopeKind string `json:"scope_kind"`
		ScopeID   int    `json:"scope_id"`
		ScopeKey  string `json:"scope_key"`
		Reason    string `json:"reason"`
		ExpiresAt *int64 `json:"expires_at"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid distribution risk exemption"))
		return
	}
	exemption := &model.DistributionRiskExemption{ScopeKind: request.ScopeKind, ScopeID: request.ScopeID, ScopeKey: request.ScopeKey, Reason: request.Reason, CreatedBy: c.GetInt("id")}
	if request.ExpiresAt != nil {
		exemption.ExpiresAt = *request.ExpiresAt
	}
	if err := model.CreateDistributionRiskExemption(exemption); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid distribution risk exemption"))
		return
	}
	service.RefreshDistributionRiskExemptions()
	c.JSON(http.StatusOK, gin.H{"success": true, "data": exemption})
}

func DeleteDistributionRiskExemption(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid exemption ID"))
		return
	}
	if err := model.DeleteDistributionRiskExemption(id); err != nil {
		writeDistributionRiskEventError(c, err)
		return
	}
	service.RefreshDistributionRiskExemptions()
	common.ApiSuccessT(c, "Distribution risk exemption deleted", nil)
}

func distributionRiskEventSummary(event *model.DistributionRiskEvent, displayNames model.DistributionRiskEventDisplayNames) (distributionRiskEventResponse, error) {
	tokenIDs, err := model.DistributionRiskEventTokenIDs(event)
	if err != nil {
		return distributionRiskEventResponse{}, err
	}
	var categories map[string]int
	if event.CategoryScores != "" {
		if err := common.UnmarshalJsonStr(string(event.CategoryScores), &categories); err != nil {
			return distributionRiskEventResponse{}, err
		}
	}
	tokens := make([]distributionRiskTokenResponse, 0, len(tokenIDs))
	for _, tokenID := range tokenIDs {
		tokens = append(tokens, distributionRiskTokenResponse{ID: tokenID, Name: displayNames.TokenNames[tokenID]})
	}
	var hits []model.DistributionRiskRuleHit
	if event.RuleHits != "" {
		if err := common.UnmarshalJsonStr(string(event.RuleHits), &hits); err != nil {
			return distributionRiskEventResponse{}, err
		}
	}
	var evidence distributionRiskEvidenceResponse
	if event.Evidence != "" {
		if err := common.UnmarshalJsonStr(string(event.Evidence), &evidence); err != nil {
			return distributionRiskEventResponse{}, err
		}
	}
	return distributionRiskEventResponse{
		ID: event.ID, UserID: event.UserID, Username: displayNames.Usernames[event.UserID], Tokens: tokens, Score: event.Score,
		Level: event.Level, CategoryScores: categories, Status: event.Status, CreatedAt: event.CreatedAt, ReviewedAt: event.ReviewedAt,
		ReviewerID: event.ReviewerID, ReviewReason: event.ReviewReason, Evidence: &evidence, ActionTaken: event.ActionTaken,
		WindowSeconds: event.WindowSeconds, Summary: event.Summary, RuleHits: hits,
	}, nil
}

func writeDistributionRiskEventError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	message := "Failed to process distribution risk event"
	switch {
	case errors.Is(err, model.ErrDistributionRiskNotFound):
		status = http.StatusNotFound
		message = "Distribution risk event not found"
	case errors.Is(err, model.ErrDistributionRiskExemptionNotFound):
		status = http.StatusNotFound
		message = "Distribution risk exemption not found"
	case errors.Is(err, model.ErrDistributionRiskNotPending):
		status = http.StatusConflict
		message = "Distribution risk event is no longer pending"
	case errors.Is(err, model.ErrDistributionRiskDecision):
		status = http.StatusBadRequest
		message = "Invalid distribution risk decision"
	}
	common.ApiErrorStatus(c, status, common.NewMessage(message))
}
