package model

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

const (
	ModelLabModeBoard    = "board"
	ModelLabModeSelfTest = "self_test"

	ModelLabTriggerScheduled = "scheduled"
	ModelLabTriggerManual    = "manual"
	ModelLabTriggerUser      = "user"

	ModelLabRunRunning   = "running"
	ModelLabRunSucceeded = "succeeded"
	ModelLabRunPartial   = "partial"
	ModelLabRunFailed    = "failed"
	ModelLabRunCanceled  = "canceled"

	ModelLabCaseSourceBuiltin = "builtin"
	ModelLabCaseSourceCustom  = "custom"
	ModelLabCaseSourcePlugin  = "plugin"

	ModelLabRendererSVGSandbox = "svg_sandbox"
	ModelLabRendererMarkdown   = "markdown"
	ModelLabRendererCode       = "code"

	ModelLabEvalSVGStructure = "svg_structure"
	ModelLabEvalRuleMatch    = "rule_match"
	ModelLabEvalLLMJudge     = "llm_judge"

	ModelLabResultPassed       = "passed"
	ModelLabResultFailed       = "failed"
	ModelLabResultInconclusive = "inconclusive"
	ModelLabResultError        = "error"
	ModelLabResultUnscored     = "unscored"

	ModelLabMaxArtifactBytes = 256 * 1024
)

var (
	ErrModelLabCaseNotFound = errors.New("model lab case not found")
	ErrModelLabRunNotFound  = errors.New("model lab run not found")
)

// ModelLabLongText stores large JSON/SVG/text blobs safely across SQLite, MySQL, and PostgreSQL.
type ModelLabLongText string

func (ModelLabLongText) GormDataType() string {
	return "text"
}

func (ModelLabLongText) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db.Dialector.Name() == "mysql" {
		return "longtext"
	}
	return "text"
}

func (v ModelLabLongText) Value() (driver.Value, error) {
	return string(v), nil
}

func (v *ModelLabLongText) Scan(source any) error {
	switch src := source.(type) {
	case nil:
		*v = ""
		return nil
	case string:
		*v = ModelLabLongText(src)
		return nil
	case []byte:
		*v = ModelLabLongText(src)
		return nil
	default:
		return fmt.Errorf("unsupported ModelLabLongText scan type %T", source)
	}
}

// ModelLabCase defines a built-in or admin-authored degradation benchmark question.
type ModelLabCase struct {
	ID              int              `json:"id" gorm:"primaryKey"`
	CaseKey         string           `json:"case_key" gorm:"type:varchar(64);uniqueIndex"`
	Source          string           `json:"source" gorm:"type:varchar(24)"`
	Category        string           `json:"category" gorm:"type:varchar(32)"`
	Title           string           `json:"title" gorm:"type:varchar(128)"`
	Description     string           `json:"description" gorm:"type:text"`
	SystemPrompt    ModelLabLongText `json:"system_prompt"`
	Prompt          ModelLabLongText `json:"prompt"`
	Renderer        string           `json:"renderer" gorm:"type:varchar(32)"`
	EvaluatorType   string           `json:"evaluator_type" gorm:"type:varchar(32)"`
	EvaluatorConfig ModelLabLongText `json:"evaluator_config"`
	MaxTokens       int              `json:"max_tokens"`
	Temperature     *float64         `json:"temperature,omitempty"`
	Weight          float64          `json:"weight"`
	Enabled         bool             `json:"enabled"`
	IncludeInBoard  bool             `json:"include_in_board"`
	AllowSelfTest   bool             `json:"allow_self_test"`
	SortOrder       int              `json:"sort_order" gorm:"index:idx_model_lab_case_sort_order"`
	CreatedAt       int64            `json:"created_at" gorm:"bigint"`
	UpdatedAt       int64            `json:"updated_at" gorm:"bigint"`
}

func (ModelLabCase) TableName() string {
	return "model_lab_cases"
}

// ModelLabRun represents one site inspection batch or one user self-test execution.
type ModelLabRun struct {
	ID               int              `json:"id" gorm:"primaryKey"`
	RunID            string           `json:"run_id" gorm:"type:varchar(64);uniqueIndex"`
	Mode             string           `json:"mode" gorm:"type:varchar(24);index:idx_model_lab_run_mode_suite_started,priority:1"`
	Suite            string           `json:"suite" gorm:"type:varchar(24);index:idx_model_lab_run_mode_suite_started,priority:2"`
	TriggerType      string           `json:"trigger_type" gorm:"type:varchar(24)"`
	UserID           int              `json:"user_id" gorm:"index:idx_model_lab_run_user_started,priority:1"`
	SystemTaskID     string           `json:"system_task_id" gorm:"type:varchar(64);index:idx_model_lab_run_system_task_id"`
	Status           string           `json:"status" gorm:"type:varchar(24)"`
	BankBuiltAt      string           `json:"bank_built_at" gorm:"type:varchar(64)"`
	TotalTargets     int              `json:"total_targets"`
	CompletedTargets int              `json:"completed_targets"`
	SummaryJSON      ModelLabLongText `json:"summary_json"`
	ErrorMessage     string           `json:"error_message" gorm:"type:text"`
	StartedAt        int64            `json:"started_at" gorm:"bigint;index:idx_model_lab_run_mode_suite_started,priority:3;index:idx_model_lab_run_user_started,priority:2"`
	FinishedAt       int64            `json:"finished_at" gorm:"bigint"`
}

func (ModelLabRun) TableName() string {
	return "model_lab_runs"
}

// ModelLabResult stores one probe outcome for a (run, target, probe_key).
type ModelLabResult struct {
	ID               int              `json:"id" gorm:"primaryKey"`
	RunID            string           `json:"run_id" gorm:"type:varchar(64);index:,composite:run_target,priority:1"`
	Mode             string           `json:"mode" gorm:"type:varchar(24)"`
	Suite            string           `json:"suite" gorm:"type:varchar(24)"`
	TargetPublicID   string           `json:"target_public_id" gorm:"type:varchar(64);index:,composite:run_target,priority:2;index:,composite:target_created,priority:1"`
	DisplayName      string           `json:"display_name" gorm:"type:varchar(128)"`
	ModelName        string           `json:"model_name" gorm:"type:varchar(128);index"`
	ReasoningEffort  string           `json:"reasoning_effort" gorm:"type:varchar(32)"`
	EndpointType     string           `json:"endpoint_type" gorm:"type:varchar(32)"`
	GroupName        string           `json:"group_name" gorm:"type:varchar(64);index"`
	ChannelID        int              `json:"channel_id" gorm:"index"` // Admin-only: stripped in non-admin DTOs
	ProbeKey         string           `json:"probe_key" gorm:"type:varchar(64);index"`
	Status           string           `json:"status" gorm:"type:varchar(24)"`
	Score            *float64         `json:"score,omitempty"`
	Verdict          string           `json:"verdict" gorm:"type:varchar(32)"`
	DetectedModel    string           `json:"detected_model" gorm:"type:varchar(128)"`
	Confidence       *float64         `json:"confidence,omitempty"`
	Summary          string           `json:"summary" gorm:"type:text"`
	ArtifactType     string           `json:"artifact_type" gorm:"type:varchar(32)"`
	ArtifactContent  ModelLabLongText `json:"artifact_content"`
	DetailsJSON      ModelLabLongText `json:"details_json"`
	LatencyMs        int64            `json:"latency_ms" gorm:"bigint"`
	FirstByteMs      int64            `json:"first_byte_ms" gorm:"bigint"`
	PromptTokens     int              `json:"prompt_tokens"`
	CompletionTokens int              `json:"completion_tokens"`
	QuotaUsed        int              `json:"quota_used"`
	ErrorCode        string           `json:"error_code" gorm:"type:varchar(64)"`
	ErrorMessage     string           `json:"error_message" gorm:"type:text"`
	CreatedAt        int64            `json:"created_at" gorm:"bigint;index:,composite:target_created,priority:2"`
}

func (ModelLabResult) TableName() string {
	return "model_lab_results"
}

func ListModelLabCases(ctx context.Context, enabledOnly bool) ([]ModelLabCase, error) {
	query := DB.WithContext(ctx).Order("sort_order ASC, id ASC")
	if enabledOnly {
		query = query.Where("enabled = ?", true)
	}
	var cases []ModelLabCase
	if err := query.Find(&cases).Error; err != nil {
		return nil, err
	}
	return cases, nil
}

func GetModelLabCaseByID(ctx context.Context, id int) (*ModelLabCase, error) {
	var item ModelLabCase
	err := DB.WithContext(ctx).First(&item, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrModelLabCaseNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func GetModelLabCaseByKey(ctx context.Context, key string) (*ModelLabCase, error) {
	var item ModelLabCase
	err := DB.WithContext(ctx).Where("case_key = ?", strings.TrimSpace(key)).First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrModelLabCaseNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func UpsertBuiltinModelLabCases(ctx context.Context, builtins []ModelLabCase) error {
	now := common.GetTimestamp()
	for _, def := range builtins {
		item := def
		item.Source = ModelLabCaseSourceBuiltin
		item.CreatedAt = now
		item.UpdatedAt = now
		if err := DB.WithContext(ctx).
			Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "case_key"}}, DoNothing: true}).
			Create(&item).Error; err != nil {
			return err
		}
	}
	return nil
}

func CreateModelLabCase(ctx context.Context, item *ModelLabCase) error {
	now := common.GetTimestamp()
	item.CreatedAt = now
	item.UpdatedAt = now
	return DB.WithContext(ctx).Create(item).Error
}

func UpdateModelLabCase(ctx context.Context, item *ModelLabCase) error {
	item.UpdatedAt = common.GetTimestamp()
	return DB.WithContext(ctx).Save(item).Error
}

func DeleteModelLabCase(ctx context.Context, id int) error {
	res := DB.WithContext(ctx).Where("id = ? AND source <> ?", id, ModelLabCaseSourceBuiltin).Delete(&ModelLabCase{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrModelLabCaseNotFound
	}
	return nil
}

func CreateModelLabRun(ctx context.Context, run *ModelLabRun) error {
	if run.StartedAt == 0 {
		run.StartedAt = common.GetTimestamp()
	}
	return DB.WithContext(ctx).Create(run).Error
}

func UpdateModelLabRun(ctx context.Context, run *ModelLabRun) error {
	return DB.WithContext(ctx).Save(run).Error
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func CreateModelLabResult(ctx context.Context, result *ModelLabResult) error {
	if result.CreatedAt == 0 {
		result.CreatedAt = common.GetTimestamp()
	}
	if len(result.ArtifactContent) > ModelLabMaxArtifactBytes {
		result.ArtifactContent = ModelLabLongText(truncateUTF8Bytes(string(result.ArtifactContent), ModelLabMaxArtifactBytes))
	}
	return DB.WithContext(ctx).Create(result).Error
}

func GetLatestBoardRun(ctx context.Context, suite string) (*ModelLabRun, error) {
	query := DB.WithContext(ctx).
		Where("mode = ? AND status IN ?", ModelLabModeBoard, []string{ModelLabRunSucceeded, ModelLabRunPartial})
	if suite != "" {
		query = query.Where("suite IN ?", []string{suite, "all"})
	}
	var run ModelLabRun
	err := query.Order("started_at DESC, id DESC").First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func ListBoardRuns(ctx context.Context, suite string, limit int) ([]ModelLabRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := DB.WithContext(ctx).Where("mode = ?", ModelLabModeBoard)
	if suite != "" {
		query = query.Where("suite IN ?", []string{suite, "all"})
	}
	var runs []ModelLabRun
	if err := query.Order("started_at DESC, id DESC").Limit(limit).Find(&runs).Error; err != nil {
		return nil, err
	}
	return runs, nil
}

func ListCompletedBoardRuns(ctx context.Context, suite string, limit int) ([]ModelLabRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 48
	}
	query := DB.WithContext(ctx).
		Where("mode = ? AND status IN ?", ModelLabModeBoard, []string{ModelLabRunSucceeded, ModelLabRunPartial, ModelLabRunFailed, ModelLabRunCanceled})
	if suite != "" {
		query = query.Where("suite IN ?", []string{suite, "all"})
	}
	var runs []ModelLabRun
	if err := query.Order("started_at DESC, id DESC").Limit(limit).Find(&runs).Error; err != nil {
		return nil, err
	}
	return runs, nil
}

func GetModelLabRunByRunID(ctx context.Context, runID string) (*ModelLabRun, error) {
	var run ModelLabRun
	err := DB.WithContext(ctx).Where("run_id = ?", strings.TrimSpace(runID)).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrModelLabRunNotFound
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func ListModelLabResultsByRun(ctx context.Context, runID string, suite string) ([]ModelLabResult, error) {
	query := DB.WithContext(ctx).Where("run_id = ?", strings.TrimSpace(runID))
	if suite != "" {
		query = query.Where("suite = ?", suite)
	}
	var results []ModelLabResult
	if err := query.Order("id ASC").Find(&results).Error; err != nil {
		return nil, err
	}
	return results, nil
}

func ListModelLabResultsByRunIDs(ctx context.Context, runIDs []string, suite string, omitPayloads bool) ([]ModelLabResult, error) {
	if len(runIDs) == 0 {
		return []ModelLabResult{}, nil
	}
	query := DB.WithContext(ctx).Where("run_id IN ?", runIDs)
	if suite != "" {
		query = query.Where("suite = ?", suite)
	}
	if omitPayloads {
		query = query.Omit("artifact_content", "details_json")
	}
	var results []ModelLabResult
	if err := query.Order("id ASC").Find(&results).Error; err != nil {
		return nil, err
	}
	return results, nil
}

func GetUserSelfTestRunByRunID(ctx context.Context, userID int, runID string) (*ModelLabRun, error) {
	var run ModelLabRun
	err := DB.WithContext(ctx).
		Where("run_id = ? AND mode = ? AND user_id = ?", strings.TrimSpace(runID), ModelLabModeSelfTest, userID).
		First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrModelLabRunNotFound
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func ListUserSelfTestRuns(ctx context.Context, userID int, suite string, limit int) ([]ModelLabRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := DB.WithContext(ctx).Where("mode = ? AND user_id = ?", ModelLabModeSelfTest, userID)
	if suite != "" {
		query = query.Where("suite = ?", suite)
	}
	var runs []ModelLabRun
	if err := query.Order("started_at DESC, id DESC").Limit(limit).Find(&runs).Error; err != nil {
		return nil, err
	}
	return runs, nil
}

func CountUserSelfTestRunsSince(ctx context.Context, userID int, sinceUnix int64) (int64, error) {
	var count int64
	err := DB.WithContext(ctx).
		Model(&ModelLabRun{}).
		Where("mode = ? AND user_id = ? AND started_at >= ?", ModelLabModeSelfTest, userID, sinceUnix).
		Count(&count).Error
	return count, err
}

func DeleteUserSelfTestRun(ctx context.Context, userID int, runID string) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("run_id = ? AND mode = ? AND user_id = ?", runID, ModelLabModeSelfTest, userID).Delete(&ModelLabRun{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrModelLabRunNotFound
		}
		return tx.Where("run_id = ?", runID).Delete(&ModelLabResult{}).Error
	})
}

func DeleteExpiredModelLabData(ctx context.Context, cutoffUnix int64) (int64, error) {
	var deleted int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		expiredRuns := tx.Model(&ModelLabRun{}).Select("run_id").Where("started_at < ?", cutoffUnix)
		if err := tx.Where("run_id IN (?)", expiredRuns).Delete(&ModelLabResult{}).Error; err != nil {
			return err
		}
		res := tx.Where("started_at < ?", cutoffUnix).Delete(&ModelLabRun{})
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected
		return nil
	})
	return deleted, err
}
