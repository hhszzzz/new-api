package model

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

const (
	DistributionRiskPending       = "pending"
	DistributionRiskConfirmed     = "confirmed"
	DistributionRiskFalsePositive = "false_positive"
	distributionRiskHoldBatchSize = 500
)

var (
	ErrDistributionRiskNotFound          = errors.New("distribution risk event not found")
	ErrDistributionRiskNotPending        = errors.New("distribution risk event is no longer pending")
	ErrDistributionRiskDecision          = errors.New("invalid distribution risk decision")
	ErrDistributionRiskExemptionNotFound = errors.New("distribution risk exemption not found")
)

type DistributionRiskJSON string

type DistributionRiskRuleHit struct {
	Rule      string `json:"rule"`
	Category  string `json:"category"`
	Label     string `json:"label"`
	Value     int    `json:"value"`
	Threshold int    `json:"threshold"`
	Score     int    `json:"score"`
	Detail    string `json:"detail"`
}

func (DistributionRiskJSON) GormDataType() string {
	return "text"
}

func (DistributionRiskJSON) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db.Dialector.Name() == "mysql" {
		return "longtext"
	}
	return "text"
}

func (value DistributionRiskJSON) Value() (driver.Value, error) {
	return string(value), nil
}

func (value *DistributionRiskJSON) Scan(source any) error {
	switch source := source.(type) {
	case nil:
		*value = ""
	case string:
		*value = DistributionRiskJSON(source)
	case []byte:
		*value = DistributionRiskJSON(source)
	default:
		return fmt.Errorf("scan distribution risk JSON from %T", source)
	}
	return nil
}

// DistributionRiskEvent stores an incident summary, not a per-request log.
// Evidence contains the distinct IPs, user agents and hashed client sessions
// observed during the evidence window and is cleared after 30 days.
type DistributionRiskEvent struct {
	ID                   int64                `json:"id" gorm:"primaryKey"`
	UserID               int                  `json:"user_id" gorm:"index"`
	ScopeKind            string               `json:"scope_kind" gorm:"type:varchar(16);index"`
	ScopeID              int                  `json:"scope_id" gorm:"index"`
	TokenIDs             DistributionRiskJSON `json:"token_ids"`
	Score                int                  `json:"score"`
	Level                string               `json:"level" gorm:"type:varchar(16);index"`
	CategoryScores       DistributionRiskJSON `json:"category_scores"`
	Evidence             DistributionRiskJSON `json:"evidence"`
	Status               string               `json:"status" gorm:"type:varchar(24);index"`
	CreatedAt            int64                `json:"created_at" gorm:"index"`
	ReviewedAt           int64                `json:"reviewed_at"`
	ReviewerID           int                  `json:"reviewer_id"`
	ReviewReason         string               `json:"review_reason" gorm:"type:varchar(512)"`
	ActionTaken          string               `json:"action_taken" gorm:"type:varchar(24);index"`
	WindowSeconds        int                  `json:"window_seconds"`
	Summary              string               `json:"summary" gorm:"type:varchar(512)"`
	RuleHits             DistributionRiskJSON `json:"rule_hits"`
	RestrictionExpiresAt int64                `json:"-" gorm:"-"`
}

type DistributionRiskEventFilters struct {
	Status    string
	Level     string
	ScopeKind string
	UserID    int
	Username  string
	StartTime int64
	EndTime   int64
}

type DistributionRiskEventDisplayNames struct {
	Usernames  map[int]string
	TokenNames map[int]string
}

// DistributionRiskHold keeps a high-risk token blocked until an administrator
// reviews the incident. The Redis mirror is only a hot-path cache.
type DistributionRiskHold struct {
	TokenID   int    `json:"token_id" gorm:"primaryKey;autoIncrement:false"`
	EventID   int64  `json:"event_id" gorm:"primaryKey;autoIncrement:false"`
	UserID    int    `json:"user_id" gorm:"index"`
	CreatedAt int64  `json:"created_at" gorm:"index"`
	Action    string `json:"action" gorm:"type:varchar(24)"`
	ExpiresAt int64  `json:"expires_at" gorm:"index"`
}

func CreateDistributionRiskEvent(event *DistributionRiskEvent, hold bool, tokenIDs []int) error {
	if event == nil || event.UserID <= 0 {
		return errors.New("invalid distribution risk event")
	}
	uniqueIDs := make([]int, 0, len(tokenIDs))
	seenIDs := make(map[int]struct{}, len(tokenIDs))
	for _, id := range tokenIDs {
		if _, seen := seenIDs[id]; id > 0 && !seen {
			uniqueIDs = append(uniqueIDs, id)
			seenIDs[id] = struct{}{}
		}
	}
	if len(uniqueIDs) == 0 {
		return errors.New("distribution risk event has no contributing tokens")
	}
	tokenIDsJSON, err := common.Marshal(uniqueIDs)
	if err != nil {
		return err
	}
	event.TokenIDs = DistributionRiskJSON(tokenIDsJSON)
	if event.CreatedAt == 0 {
		event.CreatedAt = time.Now().Unix()
	}
	event.Status = DistributionRiskPending

	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(event).Error; err != nil {
			return err
		}
		if !hold && event.ActionTaken != "rate_limit" {
			return nil
		}
		holds := make([]DistributionRiskHold, 0, len(uniqueIDs))
		for _, tokenID := range uniqueIDs {
			holds = append(holds, DistributionRiskHold{
				TokenID: tokenID, UserID: event.UserID, EventID: event.ID, CreatedAt: event.CreatedAt,
				Action: event.ActionTaken, ExpiresAt: event.RestrictionExpiresAt,
			})
		}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "token_id"}, {Name: "event_id"}}, DoNothing: true}).CreateInBatches(&holds, distributionRiskHoldBatchSize).Error
	})
}

func GetDistributionRiskEvent(id int64) (*DistributionRiskEvent, error) {
	var event DistributionRiskEvent
	if err := DB.First(&event, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDistributionRiskNotFound
		}
		return nil, err
	}
	return &event, nil
}

func ListDistributionRiskEvents(filters DistributionRiskEventFilters, offset, limit int) ([]DistributionRiskEvent, int64, error) {
	if offset < 0 {
		offset = 0
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	query := DB.Model(&DistributionRiskEvent{})
	if filters.Status != "" && filters.Status != "all" {
		query = query.Where("status = ?", filters.Status)
	}
	if filters.Level != "" && filters.Level != "all" {
		query = query.Where("level = ?", filters.Level)
	}
	if filters.ScopeKind != "" && filters.ScopeKind != "all" {
		query = query.Where("scope_kind = ?", filters.ScopeKind)
	}
	if filters.UserID > 0 {
		query = query.Where("user_id = ?", filters.UserID)
	}
	if filters.Username != "" {
		userIDs := DB.Model(&User{}).Select("id").Where("username LIKE ?", "%"+filters.Username+"%")
		query = query.Where("user_id IN (?)", userIDs)
	}
	if filters.StartTime > 0 {
		query = query.Where("created_at >= ?", filters.StartTime)
	}
	if filters.EndTime > 0 {
		query = query.Where("created_at <= ?", filters.EndTime)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var events []DistributionRiskEvent
	if err := query.Order("created_at DESC").Order("id DESC").Offset(offset).Limit(limit).Find(&events).Error; err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

func GetDistributionRiskEventDisplayNames(events []DistributionRiskEvent) (DistributionRiskEventDisplayNames, error) {
	names := DistributionRiskEventDisplayNames{
		Usernames:  make(map[int]string),
		TokenNames: make(map[int]string),
	}
	if DB == nil {
		return names, errors.New("main database is not initialized")
	}

	userIDs := make([]int, 0, len(events))
	seenUserIDs := make(map[int]struct{}, len(events))
	tokenIDs := make([]int, 0, len(events))
	seenTokenIDs := make(map[int]struct{})
	for index := range events {
		if userID := events[index].UserID; userID > 0 {
			if _, exists := seenUserIDs[userID]; !exists {
				userIDs = append(userIDs, userID)
				seenUserIDs[userID] = struct{}{}
			}
		}
		ids, err := DistributionRiskEventTokenIDs(&events[index])
		if err != nil {
			return names, err
		}
		for _, tokenID := range ids {
			if tokenID <= 0 {
				continue
			}
			if _, exists := seenTokenIDs[tokenID]; !exists {
				tokenIDs = append(tokenIDs, tokenID)
				seenTokenIDs[tokenID] = struct{}{}
			}
		}
	}
	slices.Sort(userIDs)
	slices.Sort(tokenIDs)

	for chunk := range slices.Chunk(userIDs, 500) {
		var users []User
		if err := DB.Model(&User{}).Select("id", "username").Where("id IN ?", chunk).Find(&users).Error; err != nil {
			return names, fmt.Errorf("load distribution risk usernames: %w", err)
		}
		for _, user := range users {
			names.Usernames[user.Id] = user.Username
		}
	}
	for chunk := range slices.Chunk(tokenIDs, 500) {
		var tokens []Token
		if err := DB.Model(&Token{}).Select("id", "name").Where("id IN ?", chunk).Find(&tokens).Error; err != nil {
			return names, fmt.Errorf("load distribution risk token names: %w", err)
		}
		for _, token := range tokens {
			names.TokenNames[token.Id] = token.Name
		}
	}

	return names, nil
}

func CountPendingDistributionRiskEvents() (int64, error) {
	var total int64
	err := DB.Model(&DistributionRiskEvent{}).Where("status = ?", DistributionRiskPending).Count(&total).Error
	return total, err
}

func IsDistributionRiskTokenHeld(tokenID int) (bool, error) {
	return IsDistributionRiskTokenHeldContext(context.Background(), tokenID)
}

func IsDistributionRiskTokenHeldContext(ctx context.Context, tokenID int) (bool, error) {
	if tokenID <= 0 {
		return false, nil
	}
	if DB == nil {
		return false, errors.New("main database is not initialized")
	}
	var count int64
	err := DB.WithContext(ctx).Model(&DistributionRiskHold{}).Where("token_id = ? AND (action IS NULL OR action <> ?)", tokenID, "rate_limit").Count(&count).Error
	return count > 0, err
}

func DistributionRiskTokenHoldEventIDs(tokenID int) ([]int64, error) {
	if tokenID <= 0 {
		return nil, nil
	}
	if DB == nil {
		return nil, errors.New("main database is not initialized")
	}
	var eventIDs []int64
	err := DB.Model(&DistributionRiskHold{}).Where("token_id = ? AND (action IS NULL OR action <> ?)", tokenID, "rate_limit").Order("event_id asc").Pluck("event_id", &eventIDs).Error
	return eventIDs, err
}

func DistributionRiskEventTokenIDs(event *DistributionRiskEvent) ([]int, error) {
	if event == nil || strings.TrimSpace(string(event.TokenIDs)) == "" {
		return nil, nil
	}
	var ids []int
	if err := common.UnmarshalJsonStr(string(event.TokenIDs), &ids); err != nil {
		return nil, fmt.Errorf("decode distribution risk token IDs: %w", err)
	}
	return ids, nil
}

func ReviewDistributionRiskEvent(id int64, decision string, reviewerID int, reason string, exemptions ...*DistributionRiskExemption) ([]int, error) {
	if decision != DistributionRiskConfirmed && decision != DistributionRiskFalsePositive {
		return nil, ErrDistributionRiskDecision
	}
	var tokenIDs []int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var event DistributionRiskEvent
		if err := lockForUpdate(tx).First(&event, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDistributionRiskNotFound
			}
			return err
		}
		if event.Status != DistributionRiskPending {
			return ErrDistributionRiskNotPending
		}
		if decision == DistributionRiskFalsePositive {
			for _, exemption := range exemptions {
				if exemption == nil {
					continue
				}
				if event.ScopeKind == "user" {
					exemption.ScopeKind, exemption.ScopeID = "user", event.UserID
				} else {
					exemption.ScopeKind, exemption.ScopeID = "token", event.ScopeID
					if exemption.ScopeID <= 0 {
						ids, err := DistributionRiskEventTokenIDs(&event)
						if err != nil {
							return err
						}
						if len(ids) > 0 {
							exemption.ScopeID = ids[0]
						}
					}
				}
				if err := exemption.Validate(); err != nil {
					return err
				}
				if err := tx.Create(exemption).Error; err != nil {
					return err
				}
			}
		}
		var err error
		tokenIDs, err = DistributionRiskEventTokenIDs(&event)
		if err != nil {
			return err
		}
		if decision == DistributionRiskConfirmed && len(tokenIDs) > 0 {
			tokens := make([]Token, 0)
			for chunk := range slices.Chunk(tokenIDs, 500) {
				var chunkTokens []Token
				if err := tx.Where("user_id = ? AND id IN ?", event.UserID, chunk).Find(&chunkTokens).Error; err != nil {
					return err
				}
				tokens = append(tokens, chunkTokens...)
			}
			if err := invalidateTokensCache(tokens); err != nil {
				return fmt.Errorf("invalidate contributing token cache: %w", err)
			}
			for chunk := range slices.Chunk(tokenIDs, 500) {
				if err := tx.Model(&Token{}).Where("user_id = ? AND id IN ?", event.UserID, chunk).Update("status", common.TokenStatusDisabled).Error; err != nil {
					return err
				}
			}
		}
		now := time.Now().Unix()
		if err := tx.Model(&DistributionRiskEvent{}).Where("id = ? AND status = ?", id, DistributionRiskPending).Updates(map[string]any{
			"status": decision, "reviewed_at": now, "reviewer_id": reviewerID, "review_reason": reason,
		}).Error; err != nil {
			return err
		}
		return tx.Where("event_id = ?", id).Delete(&DistributionRiskHold{}).Error
	})
	if err != nil {
		return nil, err
	}
	return tokenIDs, nil
}

func PruneDistributionRiskData(now time.Time) error {
	if DB == nil {
		return errors.New("main database is not initialized")
	}
	evidenceBefore := now.Add(-30 * 24 * time.Hour).Unix()
	if err := DB.Model(&DistributionRiskEvent{}).
		Where("created_at < ? AND evidence <> ''", evidenceBefore).
		Update("evidence", "").Error; err != nil {
		return err
	}
	metadataBefore := now.Add(-180 * 24 * time.Hour).Unix()
	if err := DB.Where("day < ?", now.AddDate(0, 0, -32).UTC().Format("20060102")).Delete(&DistributionRiskDailyStat{}).Error; err != nil {
		return err
	}
	if err := DB.Where("action = ? AND expires_at <= ?", "rate_limit", now.Unix()).Delete(&DistributionRiskHold{}).Error; err != nil {
		return err
	}
	return DB.Where("created_at < ? AND status <> ?", metadataBefore, DistributionRiskPending).
		Delete(&DistributionRiskEvent{}).Error
}

type DistributionRiskExemption struct {
	ID        int64  `json:"id" gorm:"primaryKey"`
	ScopeKind string `json:"scope_kind" gorm:"type:varchar(16);index"`
	ScopeID   int    `json:"scope_id" gorm:"index"`
	ScopeKey  string `json:"scope_key" gorm:"type:varchar(128);index"`
	Reason    string `json:"reason" gorm:"type:varchar(512)"`
	ExpiresAt int64  `json:"expires_at" gorm:"index"`
	CreatedBy int    `json:"created_by"`
	CreatedAt int64  `json:"created_at" gorm:"index"`
}

func (e *DistributionRiskExemption) Validate() error {
	e.ScopeKind, e.ScopeKey, e.Reason = strings.TrimSpace(e.ScopeKind), strings.TrimSpace(e.ScopeKey), strings.TrimSpace(e.Reason)
	if e.Reason == "" || utf8.RuneCountInString(e.Reason) > 512 || utf8.RuneCountInString(e.ScopeKey) > 128 || e.ExpiresAt < 0 {
		return errors.New("invalid distribution risk exemption")
	}
	switch e.ScopeKind {
	case "user", "token":
		if e.ScopeID <= 0 || e.ScopeKey != "" {
			return errors.New("invalid distribution risk exemption scope")
		}
	case "group":
		if e.ScopeKey == "" || e.ScopeID != 0 {
			return errors.New("invalid distribution risk exemption scope")
		}
	default:
		return errors.New("invalid distribution risk exemption scope")
	}
	if e.CreatedAt == 0 {
		e.CreatedAt = time.Now().Unix()
	}
	return nil
}

func ListDistributionRiskExemptions() ([]DistributionRiskExemption, error) {
	items := make([]DistributionRiskExemption, 0)
	err := DB.Order("id DESC").Find(&items).Error
	return items, err
}

func ListActiveDistributionRiskExemptions() ([]DistributionRiskExemption, error) {
	items := make([]DistributionRiskExemption, 0)
	err := DB.Where("expires_at = 0 OR expires_at > ?", time.Now().Unix()).Find(&items).Error
	return items, err
}

func CreateDistributionRiskExemption(e *DistributionRiskExemption) error {
	if e == nil {
		return errors.New("invalid distribution risk exemption")
	}
	if err := e.Validate(); err != nil {
		return err
	}
	return DB.Create(e).Error
}

func DeleteDistributionRiskExemption(id int64) error {
	result := DB.Delete(&DistributionRiskExemption{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrDistributionRiskExemptionNotFound
	}
	return nil
}

type DistributionRiskDailyStat struct {
	ID                   int64  `json:"id" gorm:"primaryKey"`
	ScopeKind            string `json:"scope_kind" gorm:"type:varchar(16);uniqueIndex:idx_distribution_risk_daily_scope,priority:1"`
	ScopeID              int    `json:"scope_id" gorm:"uniqueIndex:idx_distribution_risk_daily_scope,priority:2"`
	Day                  string `json:"day" gorm:"type:varchar(8);uniqueIndex:idx_distribution_risk_daily_scope,priority:3"`
	Requests             int    `json:"requests"`
	UniqueIPPrefixes     int    `json:"unique_ip_prefixes"`
	UniqueClientFamilies int    `json:"unique_client_families"`
	ActiveHours          int    `json:"active_hours"`
	PeakRPM              int    `json:"peak_rpm"`
	PeakConcurrent       int    `json:"peak_concurrent"`
	Flagged              bool   `json:"flagged"`
	UpdatedAt            int64  `json:"updated_at"`
}

// Requests is a batch delta. Other measurements are daily high-water marks.
func AddDistributionRiskDailyStat(stat DistributionRiskDailyStat) error {
	updates := map[string]any{"requests": gorm.Expr("? + ?", clause.Column{Table: clause.CurrentTable, Name: "requests"}, stat.Requests), "updated_at": stat.UpdatedAt}
	for column, value := range map[string]int{
		"unique_ip_prefixes": stat.UniqueIPPrefixes, "unique_client_families": stat.UniqueClientFamilies,
		"active_hours": stat.ActiveHours, "peak_rpm": stat.PeakRPM, "peak_concurrent": stat.PeakConcurrent,
	} {
		current := clause.Column{Table: clause.CurrentTable, Name: column}
		updates[column] = gorm.Expr("CASE WHEN ? < ? THEN ? ELSE ? END", current, value, value, current)
	}
	if stat.Flagged {
		updates["flagged"] = true
	}
	return DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "scope_kind"}, {Name: "scope_id"}, {Name: "day"}}, DoUpdates: clause.Assignments(updates)}).Create(&stat).Error
}

func ListDistributionRiskBaselineDays(kind string, id int, now time.Time) ([]DistributionRiskDailyStat, error) {
	var stats []DistributionRiskDailyStat
	err := DB.Where("scope_kind = ? AND scope_id = ? AND day >= ? AND day < ? AND flagged = ?", kind, id, now.AddDate(0, 0, -30).Format("20060102"), now.Format("20060102"), false).Order("day").Find(&stats).Error
	return stats, err
}

func DistributionRiskTokenRateLimitExpiry(tokenID int) (int64, error) {
	return DistributionRiskTokenRateLimitExpiryContext(context.Background(), tokenID)
}

func DistributionRiskTokenRateLimitExpiryContext(ctx context.Context, tokenID int) (int64, error) {
	var rows []DistributionRiskHold
	if DB == nil {
		return 0, errors.New("main database is not initialized")
	}
	err := DB.WithContext(ctx).Where("token_id = ? AND action = ? AND expires_at > ?", tokenID, "rate_limit", time.Now().Unix()).Order("expires_at DESC").Limit(1).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return rows[0].ExpiresAt, nil
}
