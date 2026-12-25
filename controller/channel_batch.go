package controller

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	channelBatchTargetSelected = "selected"
	channelBatchTargetFiltered = "filtered"
)

var errChannelBatchTargetChanged = errors.New("filtered channel target changed")
var errChannelBatchDatabase = errors.New("channel batch database operation failed")

func respondChannelBatchFilterError(c *gin.Context, err error) {
	if errors.Is(err, errChannelBatchDatabase) {
		logger.LogError(c, "channel batch filter failed: "+err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Failed to load channels"})
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
}

func isChannelBatchValidationError(err error) bool {
	message := err.Error()
	return strings.HasPrefix(message, "channel batch update has no ") ||
		strings.HasPrefix(message, "channel ") ||
		message == "one or more target channels no longer exist" ||
		message == "channel groups changed during batch update; retry the operation"
}

type channelBatchFilter struct {
	Keyword     string `json:"keyword"`
	Group       string `json:"group"`
	Model       string `json:"model"`
	Status      string `json:"status"`
	Type        *int   `json:"type"`
	AggregateID *int   `json:"aggregate_id"`
}

type channelBatchTarget struct {
	Mode        string             `json:"mode"`
	IDs         []int              `json:"ids"`
	Filter      channelBatchFilter `json:"filter"`
	Fingerprint string             `json:"fingerprint"`
}

type channelBatchPreviewRequest struct {
	Filter channelBatchFilter `json:"filter"`
}

type channelBatchUpdateRequest struct {
	Target  channelBatchTarget       `json:"target"`
	Updates model.ChannelBatchUpdate `json:"updates"`
}

func PreviewChannelBatch(c *gin.Context) {
	request := channelBatchPreviewRequest{}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	ids, err := resolveChannelBatchFilterIDs(request.Filter)
	if err != nil {
		respondChannelBatchFilterError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"count":       len(ids),
		"fingerprint": fingerprintChannelIDs(ids),
	})
}

func BatchUpdateChannels(c *gin.Context) {
	request := channelBatchUpdateRequest{}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	if request.Updates.Empty() {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": i18n.T(c, i18n.MsgChannelBatchNoFieldsSelected)})
		return
	}

	ids, err := resolveChannelBatchTargetIDs(request.Target, c)
	if err != nil {
		if errors.Is(err, errChannelBatchTargetChanged) {
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": i18n.T(c, i18n.MsgChannelBatchPreviewStale)})
			return
		}
		respondChannelBatchFilterError(c, err)
		return
	}
	updated, err := model.BatchUpdateChannels(ids, request.Updates)
	if err != nil {
		if isChannelBatchValidationError(err) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		logger.LogError(c, "channel batch update failed: "+err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Failed to update channels"})
		return
	}

	recordManageAudit(c, "channel.batch_update", map[string]interface{}{
		"count":          updated,
		"target_mode":    request.Target.Mode,
		"changed_fields": request.Updates.ChangedFields(),
		"rate_limits": gin.H{
			"rpm_limit":         request.Updates.RpmLimit,
			"concurrency_limit": request.Updates.ConcurrencyLimit,
		},
	})
	common.ApiSuccess(c, gin.H{"updated": updated})
}

func resolveChannelBatchTargetIDs(target channelBatchTarget, c *gin.Context) ([]int, error) {
	switch target.Mode {
	case channelBatchTargetSelected:
		ids := normalizeControllerChannelIDs(target.IDs)
		if len(ids) == 0 {
			return nil, errors.New(i18n.T(c, i18n.MsgChannelBatchNoSelectedChannels))
		}
		return ids, nil
	case channelBatchTargetFiltered:
		if target.Fingerprint == "" {
			return nil, errors.New(i18n.T(c, i18n.MsgChannelBatchFingerprintRequired))
		}
		ids, err := resolveChannelBatchFilterIDs(target.Filter)
		if err != nil {
			return nil, err
		}
		if fingerprintChannelIDs(ids) != target.Fingerprint {
			return nil, errChannelBatchTargetChanged
		}
		if len(ids) == 0 {
			return nil, errors.New(i18n.T(c, i18n.MsgChannelBatchFilteredEmpty))
		}
		return ids, nil
	default:
		return nil, errors.New(i18n.T(c, i18n.MsgChannelBatchUnsupportedMode, map[string]any{"Mode": target.Mode}))
	}
}

func resolveChannelBatchFilterIDs(filter channelBatchFilter) ([]int, error) {
	status := strings.ToLower(strings.TrimSpace(filter.Status))
	if status != "" && status != "all" && status != "enabled" && status != "disabled" && status != "1" && status != "0" {
		return nil, fmt.Errorf("invalid channel status filter")
	}
	if filter.Type != nil && *filter.Type < 0 {
		return nil, fmt.Errorf("invalid channel type filter")
	}
	if filter.AggregateID != nil && *filter.AggregateID < 0 {
		return nil, common.NewMessage("Invalid channel aggregate filter")
	}

	statusFilter := parseStatusFilter(status)
	var query *gorm.DB
	if strings.TrimSpace(filter.Keyword) != "" || strings.TrimSpace(filter.Model) != "" {
		query = model.BuildChannelSearchQuery(filter.Keyword, filter.Group, filter.Model)
		query = applyChannelStatusFilter(query, statusFilter)
		if filter.Type != nil {
			query = query.Where("type = ?", *filter.Type)
		}
		if filter.AggregateID != nil {
			if *filter.AggregateID == 0 {
				query = query.Where("aggregate_id IS NULL")
			} else {
				query = query.Where("aggregate_id = ?", *filter.AggregateID)
			}
		}
	} else {
		typeFilter := -1
		if filter.Type != nil {
			typeFilter = *filter.Type
		}
		query = buildChannelListQuery(filter.Group, statusFilter, typeFilter, filter.AggregateID)
	}

	ids := make([]int, 0)
	if err := query.Order("id ASC").Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("%w: %w", errChannelBatchDatabase, err)
	}
	return normalizeControllerChannelIDs(ids), nil
}

func normalizeControllerChannelIDs(ids []int) []int {
	seen := make(map[int]struct{}, len(ids))
	normalized := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	sort.Ints(normalized)
	return normalized
}

func fingerprintChannelIDs(ids []int) string {
	parts := make([]string, 0, len(ids))
	for _, id := range normalizeControllerChannelIDs(ids) {
		parts = append(parts, strconv.Itoa(id))
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, ","))))
}
