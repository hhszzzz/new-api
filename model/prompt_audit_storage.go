package model

import (
	"errors"
	"strconv"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PromptAuditStorageState struct {
	ID                       int `gorm:"primaryKey;autoIncrement:false"`
	ContentRefCountsMigrated bool
	ContentRefMigrationAfter string `gorm:"type:varchar(64)"`
}

type PromptAuditStorageStats struct {
	TableCount          int64 `json:"table_count"`
	PartitionCount      int64 `json:"partition_count"`
	EstimatedBytes      int64 `json:"estimated_bytes"`
	RetentionDays       int   `json:"retention_days"`
	AuditRows           int64 `json:"audit_rows"`
	FlaggedBodyBytes    int64 `json:"flagged_body_bytes"`
	LegacyCASRows       int64 `json:"legacy_cas_rows"`
	PolicyVersionCount  int64 `json:"policy_version_count"`
	CorpusBufferBytes   int64 `json:"corpus_buffer_bytes"`
	CorpusHotBytes      int64 `json:"corpus_hot_bytes"`
	CorpusMaxLocalBytes int64 `json:"corpus_max_local_bytes"`
	PendingCorpusPacks  int64 `json:"pending_corpus_packs"`
}

func GetPromptAuditStorageStats(db *gorm.DB) (PromptAuditStorageStats, error) {
	stats := PromptAuditStorageStats{}
	if db == nil {
		return stats, errors.New("prompt audit database is unavailable")
	}
	partitions, err := GetPromptAuditPartitionStats(db)
	if err != nil {
		return stats, err
	}
	stats.TableCount, stats.PartitionCount, stats.EstimatedBytes = partitions.TableCount, partitions.PartitionCount, partitions.EstimatedBytes
	stats.RetentionDays, err = PromptAuditRetentionDays(db)
	if err != nil {
		return stats, err
	}
	if db.Migrator().HasTable(&PromptAudit{}) {
		if err := db.Model(&PromptAudit{}).Count(&stats.AuditRows).Error; err != nil {
			return stats, err
		}
		sizeExpression := "COALESCE(SUM(OCTET_LENGTH(flagged_body)), 0)"
		if db.Dialector.Name() == "sqlite" {
			sizeExpression = "COALESCE(SUM(LENGTH(flagged_body)), 0)"
		}
		if err := db.Model(&PromptAudit{}).Select(sizeExpression).Scan(&stats.FlaggedBodyBytes).Error; err != nil {
			return stats, err
		}
	}
	if db.Migrator().HasTable(&PromptAuditContent{}) {
		if err := db.Model(&PromptAuditContent{}).Count(&stats.LegacyCASRows).Error; err != nil {
			return stats, err
		}
	}
	if db.Migrator().HasTable(&PromptAuditPolicyVersion{}) {
		if err := db.Model(&PromptAuditPolicyVersion{}).Count(&stats.PolicyVersionCount).Error; err != nil {
			return stats, err
		}
	}
	return stats, nil
}

func PromptAuditSharedContentEnabled(db *gorm.DB) (bool, error) {
	if db == nil {
		return false, errors.New("prompt audit database is unavailable")
	}
	if !db.Migrator().HasTable(&Option{}) {
		return false, nil
	}
	var option Option
	err := db.Where(map[string]any{"key": "prompt_audit.shared_content_enabled"}).First(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return option.Value == "true", nil
}

func PromptAuditRetentionDays(db *gorm.DB) (int, error) {
	days := 30
	if db == nil {
		return 0, errors.New("prompt audit database is unavailable")
	}
	if !db.Migrator().HasTable(&Option{}) {
		return days, nil
	}
	var option Option
	err := db.Where(map[string]any{"key": "prompt_audit.retention_days"}).First(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return days, nil
	}
	if err != nil {
		return 0, err
	}
	value, err := strconv.Atoi(option.Value)
	if err != nil || value < 0 {
		return days, nil
	}
	return value, nil
}

func MigratePromptAuditStorage(db *gorm.DB) error {
	if db == nil {
		return errors.New("prompt audit database is unavailable")
	}
	if db.Dialector.Name() == "postgres" && !db.Migrator().HasTable(&PromptAudit{}) {
		supported, err := SupportsPromptAuditNativePartitions(db)
		if err != nil {
			return err
		}
		if supported {
			if err := createPartitionedPromptAuditParent(db); err != nil {
				return err
			}
		}
	}
	if err := db.AutoMigrate(&PromptAudit{}); err != nil {
		return err
	}
	if db.Dialector.Name() == "postgres" {
		if err := EnsurePromptAuditPartitions(db, 3); err != nil {
			return err
		}
	}
	if err := ensurePromptAuditStorageTables(db); err != nil {
		return err
	}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&PromptAuditStorageState{ID: 1}).Error; err != nil {
		return err
	}
	if err := MigratePromptAuditContentRefCounts(db, 500); err != nil {
		return err
	}
	return nil
}

func CleanupPromptAuditOrphanContent(db *gorm.DB, batchSize int) (int64, error) {
	if db == nil || !db.Migrator().HasTable(&PromptAuditContent{}) {
		return 0, nil
	}
	limit := min(max(batchSize, 1), 5000)
	if db.Migrator().HasTable(&PromptAuditContentRef{}) {
		if err := db.Where("audit_id NOT IN (SELECT id FROM prompt_audits)").Delete(&PromptAuditContentRef{}).Error; err != nil {
			return 0, err
		}
	}
	var hashes []string
	query := db.Model(&PromptAuditContent{}).Where("ref_count <= 0")
	if db.Migrator().HasTable(&PromptAuditContentRef{}) {
		activeRefs := db.Model(&PromptAuditContentRef{}).Select("hash").Where("active = ?", true)
		query = db.Model(&PromptAuditContent{}).Where("hash NOT IN (?)", activeRefs)
	}
	if err := query.Order("hash asc").Limit(limit).Pluck("hash", &hashes).Error; err != nil {
		return 0, err
	}
	if len(hashes) == 0 {
		return 0, nil
	}
	deleteQuery := db.Where("hash IN ?", hashes)
	if !db.Migrator().HasTable(&PromptAuditContentRef{}) {
		deleteQuery = deleteQuery.Where("ref_count <= 0")
	}
	result := deleteQuery.Delete(&PromptAuditContent{})
	return result.RowsAffected, result.Error
}
