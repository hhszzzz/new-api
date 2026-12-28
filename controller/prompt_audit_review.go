package controller

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/gin-gonic/gin"
)

type promptAuditFilterRequest struct {
	IDs         []int64 `json:"ids"`
	Status      string  `json:"status"`
	Decision    string  `json:"decision"`
	Category    string  `json:"category"`
	Username    string  `json:"username"`
	Group       string  `json:"group"`
	Protocol    string  `json:"protocol"`
	Model       string  `json:"model"`
	Client      string  `json:"client"`
	RequestID   string  `json:"request_id"`
	RequestKind string  `json:"request_kind"`
	Direction   string  `json:"direction"`
	Detector    string  `json:"detector"`
	StartTime   int64   `json:"start_time"`
	EndTime     int64   `json:"end_time"`
	MaxID       int64   `json:"max_id"`

	// Filters the records screen no longer offers are decoded only to be
	// refused: dropping one silently would widen what a preview or a deletion
	// covers for a client that still sends it, such as a page loaded before the
	// upgrade.
	RetiredUserID     any `json:"user_id"`
	RetiredPromptHash any `json:"prompt_hash"`
	RetiredEndpointID any `json:"endpoint_id"`
	RetiredGroupIDs   any `json:"group_ids"`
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
	return nil
}

// promptAuditRetiredFilters are the listing filters the records screen no longer
// offers. Every prompt audit endpoint that takes a filter refuses them.
var promptAuditRetiredFilters = []string{"user_id", "prompt_hash", "endpoint_id", "group_id", "collapse_repeats"}

func promptAuditRetiredFilterMessage(key string) string {
	return fmt.Sprintf("the %s filter is no longer supported; reload the page", key)
}

type promptAuditDeleteRequest struct {
	Filter        promptAuditFilterRequest `json:"filter"`
	ExpectedCount int64                    `json:"expected_count"`
	MaxID         int64                    `json:"max_id"`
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
		message := err.Error()
		if !errors.Is(err, model.ErrPromptAuditNotFound) && !errors.Is(err, model.ErrPromptAuditNotReviewable) {
			logPromptAuditFailure(c, "prompt audit review failed", err)
			message = promptAuditInternalError
		}
		c.JSON(status, gin.H{"success": false, "message": message})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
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
		message := err.Error()
		if !errors.Is(err, model.ErrPromptAuditNotFound) && !errors.Is(err, model.ErrPromptAuditNotRetryable) && !errors.Is(err, model.ErrPromptAuditPayloadMissing) {
			logPromptAuditFailure(c, "prompt audit retry failed", err)
			message = promptAuditInternalError
		}
		c.JSON(status, gin.H{"success": false, "message": message})
		return
	}
	service.NotifyPromptAuditWorkers()
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"id": id, "status": model.PromptAuditStatusQueued}})
}

func PreviewDeletePromptAudits(c *gin.Context) {
	var request promptAuditDeleteRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit deletion request"})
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
		respondPromptAuditInternalError(c, "prompt audit deletion preview failed", err, http.StatusOK)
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
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid prompt audit deletion request"})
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
		respondPromptAuditInternalError(c, "prompt audit deletion preview failed", err, http.StatusOK)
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
		message := err.Error()
		if !errors.Is(err, model.ErrPromptAuditDeleteChanged) {
			logPromptAuditFailure(c, "prompt audit deletion failed", err)
			message = promptAuditInternalError
		}
		c.JSON(status, gin.H{"success": false, "message": message})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"deleted_count": deleted}})
}

func (request promptAuditFilterRequest) retiredFilter() string {
	switch {
	case request.RetiredUserID != nil:
		return "user_id"
	case request.RetiredPromptHash != nil:
		return "prompt_hash"
	case request.RetiredEndpointID != nil:
		return "endpoint_id"
	case request.RetiredGroupIDs != nil:
		return "group_ids"
	default:
		return ""
	}
}

func (request promptAuditFilterRequest) toModel() model.PromptAuditFilter {
	return model.PromptAuditFilter{
		IDs:    append([]int64(nil), request.IDs...),
		Status: strings.TrimSpace(request.Status), Decision: strings.TrimSpace(request.Decision),
		Category: strings.TrimSpace(request.Category), Username: strings.TrimSpace(request.Username),
		Group: strings.TrimSpace(request.Group), Protocol: strings.TrimSpace(request.Protocol),
		Model: strings.TrimSpace(request.Model), Client: strings.TrimSpace(request.Client),
		RequestID:   strings.TrimSpace(request.RequestID),
		RequestKind: strings.TrimSpace(request.RequestKind),
		Direction:   strings.TrimSpace(request.Direction), Detector: strings.TrimSpace(request.Detector),
		StartTime: request.StartTime, EndTime: request.EndTime, MaxID: request.MaxID,
	}
}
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
		Model: strings.TrimSpace(c.Query("model")), Client: strings.TrimSpace(c.Query("client")),
		RequestID:   strings.TrimSpace(c.Query("request_id")),
		RequestKind: strings.TrimSpace(c.Query("request_kind")),
		Direction:   strings.TrimSpace(c.Query("direction")), Detector: strings.TrimSpace(c.Query("detector")),
		StartTime: startTime, EndTime: endTime,
	}, retired, nil
}

// retiredFilter names the first retired filter a request body still carries.
func validPromptAuditContentStage(stage model.PromptAuditContentStage) bool {
	switch stage {
	case model.PromptAuditContentStageMetadata, model.PromptAuditContentStageUser, model.PromptAuditContentStageContext, model.PromptAuditContentStageOutput, model.PromptAuditContentStageRequest, model.PromptAuditContentStageBody:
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
