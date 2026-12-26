package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

type PromptAuditPartitionStats struct {
	TableCount     int64 `json:"table_count"`
	PartitionCount int64 `json:"partition_count"`
	EstimatedBytes int64 `json:"estimated_bytes"`
	Partitioned    bool  `json:"partitioned"`
}

func SupportsPromptAuditNativePartitions(db *gorm.DB) (bool, error) {
	if db == nil || db.Dialector.Name() != "postgres" {
		return false, nil
	}
	var version int
	if err := db.Raw("SHOW server_version_num").Scan(&version).Error; err != nil {
		return false, err
	}
	return version >= 100000, nil
}

func IsPromptAuditPartitioned(db *gorm.DB) (bool, error) {
	if db == nil || db.Dialector.Name() != "postgres" || !db.Migrator().HasTable(&PromptAudit{}) {
		return false, nil
	}
	var partitioned bool
	err := db.Raw("SELECT EXISTS (SELECT 1 FROM pg_class WHERE oid = to_regclass(?) AND relkind = 'p')", promptAuditTableNameFor(db)).Scan(&partitioned).Error
	return partitioned, err
}

// EnsurePromptAuditPartitions creates today's partition and the requested number
// of future daily partitions. Timestamps and partition boundaries use UTC.
func EnsurePromptAuditPartitions(db *gorm.DB, daysAhead int) error {
	if db == nil || db.Dialector.Name() != "postgres" {
		return nil
	}
	supported, err := SupportsPromptAuditNativePartitions(db)
	if err != nil || !supported {
		return err
	}
	partitioned, err := IsPromptAuditPartitioned(db)
	if err != nil || !partitioned {
		return err
	}
	if daysAhead < 0 {
		daysAhead = 0
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	for offset := range daysAhead + 1 {
		if err := ensurePromptAuditPartitionForDay(db, day.AddDate(0, 0, offset)); err != nil {
			return err
		}
	}
	return nil
}

// DropExpiredPromptAuditPartitions drops whole daily PostgreSQL partitions only
// when their upper boundary is at or before the retention cutoff.
func DropExpiredPromptAuditPartitions(db *gorm.DB, retentionDays int) (int64, error) {
	if db == nil || retentionDays < 0 {
		return 0, errors.New("invalid prompt audit retention")
	}
	if retentionDays == 0 {
		return 0, nil
	}
	partitioned, err := IsPromptAuditPartitioned(db)
	if err != nil || !partitioned {
		return 0, err
	}
	cutoff := time.Now().UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour).Unix()
	var children []struct {
		Schema string
		Name   string
	}
	if err := db.Raw(`
		SELECT child_namespace.nspname AS schema, child.relname AS name
		FROM pg_inherits
		JOIN pg_class parent ON parent.oid = pg_inherits.inhparent
		JOIN pg_class child ON child.oid = pg_inherits.inhrelid
		JOIN pg_namespace child_namespace ON child_namespace.oid = child.relnamespace
		WHERE parent.oid = to_regclass(?)`, promptAuditTableNameFor(db)).Scan(&children).Error; err != nil {
		return 0, err
	}
	var dropped int64
	for _, child := range children {
		day, ok := parsePromptAuditPartitionDay(promptAuditTableNameFor(db), child.Name)
		if !ok || day.AddDate(0, 0, 1).Unix() > cutoff {
			continue
		}
		name := quotePromptAuditIdentifier(child.Schema) + "." + quotePromptAuditIdentifier(child.Name)
		if err := db.Exec("DROP TABLE IF EXISTS " + name).Error; err != nil {
			return dropped, err
		}
		dropped++
	}
	return dropped, nil
}

func GetPromptAuditPartitionStats(db *gorm.DB) (PromptAuditPartitionStats, error) {
	stats := PromptAuditPartitionStats{}
	if db == nil || !db.Migrator().HasTable(&PromptAudit{}) {
		return stats, nil
	}
	stats.TableCount = 1
	if db.Dialector.Name() != "postgres" {
		if db.Dialector.Name() == "sqlite" {
			var pages, pageSize int64
			if err := db.Raw("PRAGMA page_count").Scan(&pages).Error; err != nil {
				return stats, err
			}
			if err := db.Raw("PRAGMA page_size").Scan(&pageSize).Error; err != nil {
				return stats, err
			}
			stats.EstimatedBytes = pages * pageSize
		}
		return stats, nil
	}
	var relation struct {
		Partitioned bool
		Partitions  int64
		Bytes       int64
	}
	err := db.Raw(`
		SELECT parent.relkind = 'p' AS partitioned,
		       (SELECT COUNT(*) FROM pg_inherits WHERE inhparent = parent.oid) AS partitions,
	       pg_total_relation_size(parent.oid) + COALESCE((
	           SELECT SUM(pg_total_relation_size(child.oid))
	           FROM pg_inherits JOIN pg_class child ON child.oid = pg_inherits.inhrelid
	           WHERE pg_inherits.inhparent = parent.oid
	       ), 0) AS bytes
		FROM pg_class parent
		WHERE parent.oid = to_regclass(?)`, promptAuditTableNameFor(db)).Scan(&relation).Error
	if err != nil {
		return stats, err
	}
	stats.Partitioned, stats.PartitionCount, stats.EstimatedBytes = relation.Partitioned, relation.Partitions, relation.Bytes
	stats.TableCount += relation.Partitions
	return stats, nil
}

func CleanupPromptAuditRowsBefore(db *gorm.DB, cutoff int64, batchSize int) (int64, error) {
	return CleanupPromptAuditRowsBeforeContext(context.Background(), db, cutoff, batchSize)
}

func CleanupPromptAuditRowsBeforeContext(ctx context.Context, db *gorm.DB, cutoff int64, batchSize int) (int64, error) {
	if db == nil || cutoff <= 0 {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	db = db.WithContext(ctx)
	batchSize = min(max(batchSize, 1), 5000)
	var deleted int64
	for {
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		var candidates []PromptAudit
		if err := db.Select("id", "content_manifest", "content_evicted").Where("created_at < ?", cutoff).Order("created_at asc, id asc").Limit(batchSize).Find(&candidates).Error; err != nil {
			return deleted, err
		}
		if len(candidates) == 0 {
			return deleted, nil
		}
		batchDeleted := int64(0)
		err := db.Transaction(func(tx *gorm.DB) error {
			for _, candidate := range candidates {
				var current PromptAudit
				err := lockForUpdate(tx).Select("id", "content_manifest", "content_evicted").Where("id = ? AND created_at < ?", candidate.ID, cutoff).Take(&current).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				if current.ContentManifest != "" && !current.ContentEvicted {
					if err := applyPromptAuditContentRefDelta(tx, string(current.ContentManifest), false, "", false); err != nil {
						return err
					}
				}
				result := tx.Where("id = ?", current.ID).Delete(&PromptAudit{})
				if result.Error != nil {
					return result.Error
				}
				batchDeleted += result.RowsAffected
			}
			return nil
		})
		if err != nil {
			return deleted, err
		}
		deleted += batchDeleted
		if batchDeleted == 0 {
			return deleted, nil
		}
	}
}

func createPartitionedPromptAuditParent(db *gorm.DB) error {
	if db.Migrator().HasTable(&PromptAudit{}) {
		return nil
	}
	tableName := promptAuditTableNameFor(db)
	templateTable := promptAuditQualifiedWithBaseName(tableName, "prompt_audit_partition_schema")
	if err := db.Migrator().DropTable(templateTable); err != nil {
		return err
	}
	if err := db.Table(templateTable).AutoMigrate(&PromptAudit{}); err != nil {
		return err
	}
	var sequence string
	if err := db.Raw("SELECT pg_get_serial_sequence(?, 'id')", templateTable).Scan(&sequence).Error; err != nil {
		return err
	}
	if strings.TrimSpace(sequence) == "" {
		return errors.New("prompt audit ID sequence was not created")
	}
	if err := db.Exec(fmt.Sprintf("CREATE TABLE %s (LIKE %s INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING STORAGE) PARTITION BY RANGE (created_at)", quotePromptAuditQualifiedIdentifier(tableName), quotePromptAuditQualifiedIdentifier(templateTable))).Error; err != nil {
		return err
	}
	if err := db.Exec("ALTER TABLE " + quotePromptAuditQualifiedIdentifier(tableName) + " ADD CONSTRAINT prompt_audits_pkey PRIMARY KEY (id, created_at)").Error; err != nil {
		return err
	}
	if err := db.Exec("ALTER SEQUENCE " + quotePromptAuditQualifiedIdentifier(sequence) + " OWNED BY " + quotePromptAuditQualifiedIdentifier(tableName) + ".id").Error; err != nil {
		return err
	}
	return db.Migrator().DropTable(templateTable)
}

func promptAuditTableNameFor(db *gorm.DB) string {
	statement := &gorm.Statement{DB: db}
	if err := statement.Parse(&PromptAudit{}); err != nil || statement.Schema == nil {
		return "prompt_audits"
	}
	return statement.Schema.Table
}

func promptAuditTableBaseName(tableName string) string {
	if _, baseName, ok := strings.Cut(tableName, "."); ok {
		return baseName
	}
	return tableName
}

func promptAuditQualifiedWithBaseName(tableName, baseName string) string {
	if schema, _, ok := strings.Cut(tableName, "."); ok {
		return schema + "." + baseName
	}
	return baseName
}

func promptAuditPartitionName(tableName string, day time.Time) string {
	return promptAuditTableBaseName(tableName) + "_" + day.UTC().Format("20060102")
}

func parsePromptAuditPartitionDay(tableName, name string) (time.Time, bool) {
	date, ok := strings.CutPrefix(name, promptAuditTableBaseName(tableName)+"_")
	if !ok || len(date) != 8 {
		return time.Time{}, false
	}
	if _, err := strconv.Atoi(date); err != nil {
		return time.Time{}, false
	}
	day, err := time.Parse("20060102", date)
	return day.UTC(), err == nil
}

func ensurePromptAuditPartitionForDay(db *gorm.DB, day time.Time) error {
	tableName := promptAuditTableNameFor(db)
	start := day.UTC().Truncate(24 * time.Hour)
	end := start.AddDate(0, 0, 1)
	name := promptAuditQualifiedWithBaseName(tableName, promptAuditPartitionName(tableName, start))
	query := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s PARTITION OF %s FOR VALUES FROM (%d) TO (%d)", quotePromptAuditQualifiedIdentifier(name), quotePromptAuditQualifiedIdentifier(tableName), start.Unix(), end.Unix())
	return db.Exec(query).Error
}

// MigratePromptAuditTableToPartitions copies an existing PostgreSQL heap table
// into a daily partitioned parent. The old table is retained as a rollback copy
// when retainLegacy is true. This function is an explicit cutover helper and is
// deliberately not called by normal startup migration.
func MigratePromptAuditTableToPartitions(db *gorm.DB, daysAhead int, retainLegacy bool) error {
	if db == nil || db.Dialector.Name() != "postgres" {
		return errors.New("prompt audit partition migration requires PostgreSQL")
	}
	supported, err := SupportsPromptAuditNativePartitions(db)
	if err != nil {
		return err
	}
	if !supported {
		return errors.New("native prompt audit partitions require PostgreSQL 10 or newer")
	}
	if daysAhead < 0 {
		daysAhead = 0
	}
	tableName := promptAuditTableNameFor(db)
	if !db.Migrator().HasTable(&PromptAudit{}) {
		if err := createPartitionedPromptAuditParent(db); err != nil {
			return err
		}
		if err := db.AutoMigrate(&PromptAudit{}); err != nil {
			return err
		}
		return EnsurePromptAuditPartitions(db, daysAhead)
	}
	partitioned, err := IsPromptAuditPartitioned(db)
	if err != nil {
		return err
	}
	if partitioned {
		return EnsurePromptAuditPartitions(db, daysAhead)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var sourceStats struct {
			Rows int64
			Min  int64
			Max  int64
		}
		if err := tx.Table(tableName).Select("COUNT(*) AS rows, COALESCE(MIN(created_at), 0) AS min, COALESCE(MAX(created_at), 0) AS max").Scan(&sourceStats).Error; err != nil {
			return err
		}
		legacyTable := promptAuditQualifiedWithBaseName(tableName, promptAuditTableBaseName(tableName)+"_legacy_"+time.Now().UTC().Format("20060102T150405"))
		if tx.Migrator().HasTable(legacyTable) {
			return fmt.Errorf("prompt audit rollback table %q already exists", legacyTable)
		}
		if err := tx.Exec("ALTER TABLE " + quotePromptAuditQualifiedIdentifier(tableName) + " RENAME TO " + quotePromptAuditIdentifier(promptAuditTableBaseName(legacyTable))).Error; err != nil {
			return err
		}
		if err := renamePromptAuditLegacyIndexes(tx, legacyTable); err != nil {
			return err
		}
		if err := createPartitionedPromptAuditParent(tx); err != nil {
			return err
		}
		if sourceStats.Rows > 0 {
			firstDay := time.Unix(sourceStats.Min, 0).UTC().Truncate(24 * time.Hour)
			lastDay := time.Unix(sourceStats.Max, 0).UTC().Truncate(24 * time.Hour)
			for day := firstDay; !day.After(lastDay); day = day.AddDate(0, 0, 1) {
				if err := ensurePromptAuditPartitionForDay(tx, day); err != nil {
					return err
				}
			}
		}
		if err := EnsurePromptAuditPartitions(tx, daysAhead); err != nil {
			return err
		}
		if err := tx.AutoMigrate(&PromptAudit{}); err != nil {
			return err
		}
		columns, err := promptAuditColumnsForLegacyTable(tx, legacyTable)
		if err != nil {
			return err
		}
		if len(columns) == 0 {
			return errors.New("prompt audit legacy table has no compatible columns")
		}
		quotedColumns := make([]string, len(columns))
		for index, column := range columns {
			quotedColumns[index] = quotePromptAuditIdentifier(column)
		}
		columnList := strings.Join(quotedColumns, ", ")
		if err := tx.Exec(fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM %s", quotePromptAuditQualifiedIdentifier(tableName), columnList, columnList, quotePromptAuditQualifiedIdentifier(legacyTable))).Error; err != nil {
			return err
		}
		var copiedRows int64
		if err := tx.Table(tableName).Count(&copiedRows).Error; err != nil {
			return err
		}
		if copiedRows != sourceStats.Rows {
			return fmt.Errorf("prompt audit partition migration copied %d of %d rows", copiedRows, sourceStats.Rows)
		}
		sequence, err := promptAuditIDSequence(tx, tableName)
		if err != nil {
			return err
		}
		if sourceStats.Rows > 0 {
			var maxID int64
			if err := tx.Table(tableName).Select("COALESCE(MAX(id), 1)").Scan(&maxID).Error; err != nil {
				return err
			}
			if err := tx.Exec("SELECT setval(?::regclass, ?, true)", sequence, maxID).Error; err != nil {
				return err
			}
		}
		if !retainLegacy {
			if err := tx.Migrator().DropTable(legacyTable); err != nil {
				return err
			}
		}
		return nil
	})
}

func renamePromptAuditLegacyIndexes(db *gorm.DB, legacyTable string) error {
	schemaName := "public"
	tableName := promptAuditTableBaseName(legacyTable)
	if schema, name, ok := strings.Cut(legacyTable, "."); ok {
		schemaName, tableName = schema, name
	} else if err := db.Raw("SELECT current_schema()").Scan(&schemaName).Error; err != nil {
		return err
	}
	var indexNames []string
	if err := db.Raw("SELECT indexname FROM pg_indexes WHERE schemaname = ? AND tablename = ? ORDER BY indexname", schemaName, tableName).Scan(&indexNames).Error; err != nil {
		return err
	}
	for index, indexName := range indexNames {
		newName := fmt.Sprintf("prompt_audit_legacy_%d_%d", time.Now().Unix(), index)
		if err := db.Exec("ALTER INDEX " + quotePromptAuditIdentifier(schemaName) + "." + quotePromptAuditIdentifier(indexName) + " RENAME TO " + quotePromptAuditIdentifier(newName)).Error; err != nil {
			return err
		}
	}
	return nil
}

func promptAuditColumnsForLegacyTable(db *gorm.DB, legacyTable string) ([]string, error) {
	schemaName := "public"
	tableName := promptAuditTableBaseName(legacyTable)
	if schema, name, ok := strings.Cut(legacyTable, "."); ok {
		schemaName, tableName = schema, name
	} else if err := db.Raw("SELECT current_schema()").Scan(&schemaName).Error; err != nil {
		return nil, err
	}
	var existingColumns []string
	if err := db.Raw("SELECT column_name FROM information_schema.columns WHERE table_schema = ? AND table_name = ?", schemaName, tableName).Scan(&existingColumns).Error; err != nil {
		return nil, err
	}
	existing := make(map[string]struct{}, len(existingColumns))
	for _, column := range existingColumns {
		existing[column] = struct{}{}
	}
	statement := &gorm.Statement{DB: db}
	if err := statement.Parse(&PromptAudit{}); err != nil {
		return nil, err
	}
	columns := make([]string, 0, len(statement.Schema.DBNames))
	for _, column := range statement.Schema.DBNames {
		if _, ok := existing[column]; ok {
			columns = append(columns, column)
		}
	}
	return columns, nil
}

func promptAuditIDSequence(db *gorm.DB, tableName string) (string, error) {
	var sequence string
	err := db.Raw("SELECT pg_get_serial_sequence(?, 'id')", tableName).Scan(&sequence).Error
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(sequence) == "" {
		return "", errors.New("prompt audit ID sequence was not created")
	}
	return sequence, nil
}

func quotePromptAuditIdentifier(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func quotePromptAuditQualifiedIdentifier(value string) string {
	parts := strings.Split(value, ".")
	for index := range parts {
		parts[index] = quotePromptAuditIdentifier(parts[index])
	}
	return strings.Join(parts, ".")
}
