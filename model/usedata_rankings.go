package model

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"gorm.io/gorm"
)

type RankingQuotaTotal struct {
	ModelName   string `json:"model_name"`
	ModelScope  int    `json:"-"`
	TotalTokens int64  `json:"total_tokens"`
	TotalQuota  int64  `json:"total_quota"`
}

type RankingQuotaBucket struct {
	ModelName  string `json:"model_name"`
	ModelScope int    `json:"-"`
	Bucket     int64  `json:"bucket"`
	Tokens     int64  `json:"tokens"`
	Quota      int64  `json:"quota"`
}

// RankingUserQuotaRow is the user/group/model-level aggregate used by the
// rankings service. ModelScope records whether the model name is the
// client-facing requested model so visibility redaction matches the main
// leaderboard.
type RankingUserQuotaRow struct {
	UserID           int    `json:"-"`
	Username         string `json:"-"`
	UseGroup         string `json:"-"`
	ModelName        string `json:"-"`
	ModelScope       int    `json:"-"`
	HideFromRankings bool   `json:"-"`
	TotalTokens      int64  `json:"total_tokens"`
	TotalQuota       int64  `json:"total_quota"`
}

// viewerGroups is nil for an unscoped view; an empty non-nil slice permits no groups.
func GetRankingQuotaTotals(startTime int64, endTime int64, visibleModelNames []string, canViewPrivate bool, viewerGroups []string) ([]RankingQuotaTotal, error) {
	var legacyRows []RankingQuotaTotal
	query := DB.Table("quota_data").
		Select("model_name, sum(token_used) as total_tokens, sum(quota) as total_quota").
		Group("model_name").
		Having("sum(token_used) > 0 OR sum(quota) > 0").
		Order("total_tokens DESC")
	query = applyRankingQuotaFilters(query, startTime, endTime, viewerGroups)
	err := query.Find(&legacyRows).Error
	if err != nil {
		return nil, err
	}
	var scopedRows []RankingQuotaTotal
	query = DB.Model(&ScopedQuotaData{}).
		Select("model_name, model_scope, sum(token_used) as total_tokens, sum(quota) as total_quota").
		Group("model_name, model_scope").
		Having("sum(token_used) > 0 OR sum(quota) > 0").
		Order("total_tokens DESC")
	query = applyRankingQuotaFilters(query, startTime, endTime, viewerGroups)
	err = query.Find(&scopedRows).Error
	if err != nil {
		return nil, err
	}
	return sanitizeRankingQuotaTotals(append(legacyRows, scopedRows...), visibleModelNames, canViewPrivate), nil
}

type ModelUsageTotal struct {
	ModelName string `json:"model_name"`
	Requests  int64  `json:"requests"`
	Tokens    int64  `json:"tokens"`
}

func applyRankingQuotaTimeRange(query *gorm.DB, startTime int64, endTime int64) *gorm.DB {
	return applyRankingQuotaFilters(query, startTime, endTime, nil)
}

// GetModelUsageTotals sums requests and tokens per model, including models
// that used no tokens.
func GetModelUsageTotals(startTime int64, endTime int64) ([]ModelUsageTotal, error) {
	var rows []ModelUsageTotal
	query := DB.Table("quota_data").
		Select("model_name, sum(count) as requests, sum(token_used) as tokens").
		Where("model_name <> ''").
		Group("model_name")
	query = applyRankingQuotaTimeRange(query, startTime, endTime)
	err := query.Find(&rows).Error
	return rows, err
}

func GetRankingQuotaBuckets(startTime int64, endTime int64, bucketSize int64, bucketAnchor int64, visibleModelNames []string, canViewPrivate bool, viewerGroups []string) ([]RankingQuotaBucket, error) {
	if bucketSize <= 0 {
		bucketSize = 3600
	}
	bucketExpr := rankingBucketExpr(bucketSize, bucketAnchor)
	var legacyRows []RankingQuotaBucket
	query := DB.Table("quota_data").
		Select(fmt.Sprintf("model_name, %s as bucket, sum(token_used) as tokens, sum(quota) as quota", bucketExpr)).
		Group(fmt.Sprintf("model_name, %s", bucketExpr)).
		Having("sum(token_used) > 0 OR sum(quota) > 0").
		Order("bucket ASC")
	query = applyRankingQuotaFilters(query, startTime, endTime, viewerGroups)
	err := query.Find(&legacyRows).Error
	if err != nil {
		return nil, err
	}
	var scopedRows []RankingQuotaBucket
	query = DB.Model(&ScopedQuotaData{}).
		Select(fmt.Sprintf("model_name, model_scope, %s as bucket, sum(token_used) as tokens, sum(quota) as quota", bucketExpr)).
		Group(fmt.Sprintf("model_name, model_scope, %s", bucketExpr)).
		Having("sum(token_used) > 0 OR sum(quota) > 0").
		Order("bucket ASC")
	query = applyRankingQuotaFilters(query, startTime, endTime, viewerGroups)
	err = query.Find(&scopedRows).Error
	if err != nil {
		return nil, err
	}
	return sanitizeRankingQuotaBuckets(append(legacyRows, scopedRows...), visibleModelNames, canViewPrivate), nil
}

// GetRankingUserQuotaTotals returns attributable user/group aggregates for a
// range. Model provenance is redacted with the same visibility rules as the
// main leaderboard before the rows leave this layer. Both export tables are
// read so historical usage remains part of the same leaderboard after an
// upgrade.
func GetRankingUserQuotaTotals(startTime int64, endTime int64, visibleModelNames []string, canViewPrivate bool, viewerGroups []string) ([]RankingUserQuotaRow, error) {
	var legacyRows []RankingUserQuotaRow
	query := DB.Table("quota_data").
		Select("user_id, username, use_group, model_name, sum(token_used) as total_tokens, sum(quota) as total_quota").
		Group("user_id, username, use_group, model_name").
		Having("sum(token_used) > 0 OR sum(quota) > 0")
	query = applyRankingQuotaFilters(query, startTime, endTime, viewerGroups)
	if err := query.Find(&legacyRows).Error; err != nil {
		return nil, err
	}

	var scopedRows []RankingUserQuotaRow
	query = DB.Model(&ScopedQuotaData{}).
		Select("user_id, username, use_group, model_name, model_scope, sum(token_used) as total_tokens, sum(quota) as total_quota").
		Group("user_id, username, use_group, model_name, model_scope").
		Having("sum(token_used) > 0 OR sum(quota) > 0")
	query = applyRankingQuotaFilters(query, startTime, endTime, viewerGroups)
	if err := query.Find(&scopedRows).Error; err != nil {
		return nil, err
	}

	rows := append(legacyRows, scopedRows...)
	hiddenUserIDs, userIDsByUsername, err := rankingUserPrivacy(rows)
	if err != nil {
		return nil, err
	}
	userIDSet := make(map[int]struct{})
	for _, row := range rows {
		if row.UserID > 0 && strings.TrimSpace(row.Username) == "" {
			userIDSet[row.UserID] = struct{}{}
		}
	}
	userIDs := make([]int, 0, len(userIDSet))
	for userID := range userIDSet {
		userIDs = append(userIDs, userID)
	}
	usernamesByID := make(map[int]string, len(userIDs))
	const userLookupBatchSize = 500
	for start := 0; start < len(userIDs); start += userLookupBatchSize {
		end := min(start+userLookupBatchSize, len(userIDs))
		var users []User
		if err := DB.Unscoped().Model(&User{}).
			Select("id", "username").
			Where("id IN ?", userIDs[start:end]).
			Find(&users).Error; err != nil {
			return nil, err
		}
		for _, user := range users {
			if username := strings.TrimSpace(user.Username); username != "" {
				usernamesByID[user.Id] = username
			}
		}
	}

	attributedRows := make([]RankingUserQuotaRow, 0, len(rows))
	for _, row := range rows {
		row.Username = strings.TrimSpace(row.Username)
		if row.UserID <= 0 {
			row.UserID = userIDsByUsername[row.Username]
		}
		_, row.HideFromRankings = hiddenUserIDs[row.UserID]
		if row.Username == "" {
			row.Username = usernamesByID[row.UserID]
		}
		if row.Username == "" {
			continue
		}
		attributedRows = append(attributedRows, row)
	}
	return sanitizeRankingUserQuotaRows(attributedRows, visibleModelNames, canViewPrivate), nil
}

func rankingUserPrivacy(rows []RankingUserQuotaRow) (map[int]struct{}, map[string]int, error) {
	userIDs := make(map[int]struct{})
	usernames := make(map[string]struct{})
	for _, row := range rows {
		if row.UserID > 0 {
			userIDs[row.UserID] = struct{}{}
		} else if username := strings.TrimSpace(row.Username); username != "" {
			usernames[username] = struct{}{}
		}
	}
	if len(userIDs) == 0 && len(usernames) == 0 {
		return nil, nil, nil
	}

	ids := make([]int, 0, len(userIDs))
	for userID := range userIDs {
		ids = append(ids, userID)
	}
	names := make([]string, 0, len(usernames))
	for username := range usernames {
		names = append(names, username)
	}

	hiddenUserIDs := make(map[int]struct{})
	userIDsByUsername := make(map[string]int, len(names))
	const userSettingBatchSize = 400
	for start := 0; start < max(len(ids), len(names)); start += userSettingBatchSize {
		idEnd := min(start+userSettingBatchSize, len(ids))
		nameEnd := min(start+userSettingBatchSize, len(names))
		batchIDs := ids[min(start, len(ids)):idEnd]
		batchNames := names[min(start, len(names)):nameEnd]
		var users []struct {
			ID       int    `gorm:"column:id"`
			Username string `gorm:"column:username"`
			Setting  string `gorm:"column:setting"`
		}
		query := DB.Unscoped().Model(&User{}).Select("id", "username", "setting")
		switch {
		case len(batchIDs) > 0 && len(batchNames) > 0:
			query = query.Where("id IN ? OR username IN ?", batchIDs, batchNames)
		case len(batchIDs) > 0:
			query = query.Where("id IN ?", batchIDs)
		case len(batchNames) > 0:
			query = query.Where("username IN ?", batchNames)
		}
		if err := query.Find(&users).Error; err != nil {
			return nil, nil, err
		}
		for _, user := range users {
			if user.Username != "" {
				userIDsByUsername[user.Username] = user.ID
			}
			if strings.TrimSpace(user.Setting) == "" {
				continue
			}
			var setting dto.UserSetting
			if err := common.Unmarshal([]byte(user.Setting), &setting); err != nil || setting.HideFromRankings {
				// Malformed settings fail closed so a broken preference cannot
				// expose the user's ranking entry.
				hiddenUserIDs[user.ID] = struct{}{}
			}
		}
	}
	return hiddenUserIDs, userIDsByUsername, nil
}

func rankingBucketExpr(bucketSize int64, bucketAnchor int64) string {
	if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
		return fmt.Sprintf("FLOOR((created_at - %d) / %d) * %d + %d", bucketAnchor, bucketSize, bucketSize, bucketAnchor)
	}
	return fmt.Sprintf("((created_at - %d) / %d) * %d + %d", bucketAnchor, bucketSize, bucketSize, bucketAnchor)
}

func applyRankingQuotaFilters(query *gorm.DB, startTime int64, endTime int64, viewerGroups []string) *gorm.DB {
	if startTime > 0 {
		query = query.Where("created_at >= ?", startTime)
	}
	if endTime > 0 {
		query = query.Where("created_at <= ?", endTime)
	}
	if viewerGroups != nil {
		query = query.Where("use_group IN ?", viewerGroups)
	}
	return query
}
