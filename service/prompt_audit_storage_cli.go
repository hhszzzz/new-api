package service

import (
	"flag"
	"fmt"
	"io"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

func RunPromptAuditStorageCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "prompt-audit: migrate, stats, stats-lite, cleanup, export-legacy-corpus, drop-legacy-storage")
		return 2
	}
	flags := flag.NewFlagSet("prompt-audit "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	batch := flags.Int("batch", 500, "cleanup or legacy export batch size")
	outDir := flags.String("out-dir", "", "legacy corpus output directory")
	packMB := flags.Int("pack-mb", 256, "legacy corpus package size in MiB")
	resumeAfter := flags.Int64("resume-after", 0, "resume legacy corpus export after this prompt audit id")
	maxPackages := flags.Int("max-packages", 0, "maximum legacy corpus packages per export (zero is unlimited)")
	confirm := flags.Bool("confirm", false, "confirm destructive legacy storage removal")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if args[0] == "drop-legacy-storage" && !*confirm {
		fmt.Fprintln(stderr, "drop-legacy-storage requires --confirm")
		return 1
	}
	db, err := model.OpenConfigurationDatabase()
	if err != nil {
		fmt.Fprintln(stderr, "open audit database:", err)
		return 1
	}
	defer func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}()
	var result any
	switch args[0] {
	case "migrate":
		err = model.MigratePromptAuditStorage(db)
	case "stats", "stats-lite":
		result, err = model.GetPromptAuditStorageStats(db)
	case "cleanup":
		var days int
		days, err = model.PromptAuditRetentionDays(db)
		var deleted int64
		if err == nil && days > 0 {
			var partitioned bool
			partitioned, err = model.IsPromptAuditPartitioned(db)
			if err == nil && partitioned {
				_, err = model.DropExpiredPromptAuditPartitions(db, days)
			}
			if err == nil {
				deleted, err = model.CleanupPromptAuditRowsBefore(db, common.GetTimestamp()-int64(days)*86400, *batch)
			}
		}
		if err == nil {
			_, err = model.CleanupPromptAuditOrphanContent(db, *batch)
		}
		result = map[string]any{"deleted": deleted}
	case "export-legacy-corpus":
		result, err = exportLegacyPromptAuditCorpus(db, legacyCorpusExportOptions{OutDir: *outDir, PackMB: *packMB, Batch: *batch, ResumeAfter: *resumeAfter, MaxPackages: *maxPackages})
	case "drop-legacy-storage":
		result, err = dropLegacyPromptAuditStorage(db)
	default:
		err = fmt.Errorf("unknown prompt-audit command %q", args[0])
	}
	if err == nil && result != nil {
		var data []byte
		data, err = common.Marshal(result)
		if err == nil {
			_, err = fmt.Fprintln(stdout, string(data))
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
