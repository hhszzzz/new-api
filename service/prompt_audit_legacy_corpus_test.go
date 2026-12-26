package service

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPromptAuditLegacyCorpusExportMergesAndExtractsMedia(t *testing.T) {
	directory := t.TempDir()
	databasePath := filepath.Join(directory, "audit.db")
	db, err := gorm.Open(sqlite.Open(databasePath), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.PromptAudit{}))
	image := base64.StdEncoding.EncodeToString([]byte("image-bytes"))
	require.NoError(t, db.Create(&model.PromptAudit{ID: 1, RequestID: "request-1", Direction: "input", FullPrompt: []byte(`{"messages":[{"content":"data:image/png;base64,` + image + `"}]}`), CreatedAt: 1}).Error)
	require.NoError(t, db.Create(&model.PromptAudit{ID: 2, RequestID: "request-1", Direction: "output", FullPrompt: []byte("answer"), CreatedAt: 2}).Error)

	previousPath, previousType := common.SQLitePath, common.MainDatabaseType()
	t.Cleanup(func() { common.SQLitePath = previousPath; common.SetMainDatabaseType(previousType) })
	t.Setenv("SQL_DSN", "")
	t.Setenv("SQLITE_PATH", databasePath)
	var stdout, stderr bytes.Buffer
	status := RunPromptAuditStorageCLI([]string{"export-legacy-corpus", "--out-dir", filepath.Join(directory, "ready"), "--pack-mb", "1", "--max-packages", "1", "--batch", "1"}, &stdout, &stderr)
	require.Equal(t, 0, status, stderr.String())
	var result map[string]any
	require.NoError(t, common.Unmarshal(stdout.Bytes(), &result))
	assert.EqualValues(t, 1, result["records"])
	assert.EqualValues(t, 0, result["skipped_evicted"])
	assert.Equal(t, false, result["has_more"])
	stdout.Reset()
	status = RunPromptAuditStorageCLI([]string{"export-legacy-corpus", "--out-dir", filepath.Join(directory, "ready"), "--pack-mb", "1", "--max-packages", "1", "--resume-after", "2"}, &stdout, &stderr)
	require.Equal(t, 0, status, stderr.String())
	require.NoError(t, common.Unmarshal(stdout.Bytes(), &result))
	assert.EqualValues(t, 0, result["records"])
	assert.EqualValues(t, 0, result["packages"])
	assert.EqualValues(t, 2, result["resume_after"])
	archives, err := filepath.Glob(filepath.Join(directory, "ready", "*.tar"))
	require.NoError(t, err)
	require.Len(t, archives, 1)
	archiveFile, err := os.Open(archives[0])
	require.NoError(t, err)
	defer archiveFile.Close()
	reader := tar.NewReader(archiveFile)
	entries := map[string][]byte{}
	for {
		header, readErr := reader.Next()
		if readErr == io.EOF {
			break
		}
		require.NoError(t, readErr)
		data, readErr := io.ReadAll(reader)
		require.NoError(t, readErr)
		entries[header.Name] = data
	}
	require.Contains(t, entries, "train.jsonl")
	assert.Equal(t, 1, strings.Count(strings.TrimSpace(string(entries["train.jsonl"])), "\n")+1)
	assert.Contains(t, string(entries["train.jsonl"]), `"role":"user"`)
	assert.Contains(t, string(entries["train.jsonl"]), `"role":"assistant"`)
	assert.NotContains(t, string(entries["train.jsonl"]), "data:image/png;base64")
	assert.Contains(t, string(entries["train.jsonl"]), "media/")
	assert.Equal(t, []byte("image-bytes"), entries[findMediaEntry(entries)])
	assert.FileExists(t, archives[0]+".meta.json")
}

func TestLegacyPromptAuditCorpusReadsOldCASWithLocalSQL(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "legacy.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Table("prompt_audit_contents").AutoMigrate(&legacyPromptAuditContentObject{}))
	original := []byte("legacy prompt kept in the old content table")
	digest := sha256.Sum256(original)
	hash := fmt.Sprintf("%x", digest[:])
	encoder, err := zstd.NewWriter(nil)
	require.NoError(t, err)
	compressed := encoder.EncodeAll(original, nil)
	encoder.Close()
	require.NoError(t, db.Table("prompt_audit_contents").Create(&legacyPromptAuditContentObject{
		Hash: hash, Data: compressed, RawBytes: int64(len(original)),
	}).Error)
	require.NoError(t, db.AutoMigrate(&model.PromptAudit{}))
	require.NoError(t, db.Create(&legacyPromptAuditRow{
		ID: 1, RequestID: "legacy-cas-request", Direction: "input", CreatedAt: 1,
		ContentManifest: fmt.Sprintf(`{"full_text_ref":%q}`, hash),
	}).Error)

	text, err := legacyPromptAuditText(db, &legacyPromptAuditRow{
		ContentManifest: fmt.Sprintf(`{"full_text_ref":%q}`, hash),
	})
	require.NoError(t, err)
	assert.Equal(t, string(original), text)

	outDir := filepath.Join(t.TempDir(), "ready")
	result, err := exportLegacyPromptAuditCorpus(db, legacyCorpusExportOptions{OutDir: outDir, PackMB: 1, Batch: 1})
	require.NoError(t, err)
	assert.EqualValues(t, 1, result["records"])
	archives, err := filepath.Glob(filepath.Join(outDir, "*.tar"))
	require.NoError(t, err)
	require.Len(t, archives, 1)
	file, err := os.Open(archives[0])
	require.NoError(t, err)
	defer file.Close()
	tarReader := tar.NewReader(file)
	header, err := tarReader.Next()
	require.NoError(t, err)
	assert.Equal(t, "train.jsonl", header.Name)
	line, err := io.ReadAll(tarReader)
	require.NoError(t, err)
	assert.Contains(t, string(line), string(original))
}

func TestPromptAuditDropLegacyStorageRequiresConfirmation(t *testing.T) {
	directory := t.TempDir()
	databasePath := filepath.Join(directory, "audit.db")
	t.Setenv("SQL_DSN", "")
	t.Setenv("SQLITE_PATH", databasePath)
	var stdout, stderr bytes.Buffer
	status := RunPromptAuditStorageCLI([]string{"drop-legacy-storage"}, &stdout, &stderr)
	assert.Equal(t, 1, status)
	assert.Contains(t, stderr.String(), "requires --confirm")
	assert.Empty(t, stdout.String())
}

func withLegacyCorpusDatabases(t *testing.T, test func(*testing.T, *gorm.DB)) {
	t.Helper()
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dialector gorm.Dialector
			switch dialect {
			case "sqlite":
				dialector = sqlite.Open(filepath.Join(t.TempDir(), "legacy.db"))
			case "mysql", "postgres":
				env := "NEWAPI_PROMPT_AUDIT_CORPUS_TEST_" + strings.ToUpper(dialect) + "_DSN"
				dsn := os.Getenv(env)
				if dsn == "" {
					t.Skip(env + " must point to an isolated disposable database")
				}
				if dialect == "mysql" {
					dialector = mysql.Open(dsn)
				} else {
					dialector = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
				}
			}
			db, err := gorm.Open(dialector, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			versionSQL := "SELECT version()"
			if dialect == "sqlite" {
				versionSQL = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionSQL).Scan(&version).Error)
			t.Log(version)
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable("prompt_audit_contents", "prompt_audits"))
				assert.NoError(t, sqlDB.Close())
			})
			require.NoError(t, db.AutoMigrate(&legacyPromptAuditRow{}))
			require.NoError(t, db.Table("prompt_audit_contents").AutoMigrate(&legacyPromptAuditContentObject{}))
			test(t, db)
		})
	}
}

func TestLegacyCorpusSkipsEvictedRowsAndKeepsAvailableSides(t *testing.T) {
	withLegacyCorpusDatabases(t, func(t *testing.T, db *gorm.DB) {
		require.NoError(t, db.Table("prompt_audit_contents").Create(&[]legacyPromptAuditContentObject{
			{Hash: "null-data", RawBytes: 42},
			{Hash: "empty-data", RawBytes: 42, Data: []byte{}},
		}).Error)
		rows := []legacyPromptAuditRow{
			{ID: 1, RequestID: "partial-null", ContentManifest: `{"full_text_ref":"null-data"}`},
			{ID: 2, RequestID: "evicted", ContentEvicted: true, FullPrompt: []byte("must not export evicted text"), ContentManifest: "invalid manifest"},
			{ID: 3, RequestID: "missing", ContentManifest: `{"full_text_ref":"missing"}`},
			{ID: 4, RequestID: "partial-output", Direction: "input", FullPrompt: []byte("kept input")},
			{ID: 5, RequestID: "all-evicted", ContentEvicted: true},
			{ID: 6, RequestID: "all-evicted", Direction: "output", ContentManifest: `{"raw":{"output_ref":"missing"}}`},
			{ID: 7, RequestID: "available", FullPrompt: []byte("independent input")},
			{ID: 8, RequestID: "partial-null", Direction: "output", FullPrompt: []byte("kept output")},
			{ID: 9, RequestID: "partial-output", Direction: "output", ContentEvicted: true},
			{ID: 10, RequestID: "empty-data", ContentManifest: `{"full_text_ref":"empty-data"}`},
		}
		require.NoError(t, db.Create(&rows).Error)
		directory := t.TempDir()
		result, err := exportLegacyPromptAuditCorpus(db, legacyCorpusExportOptions{OutDir: directory, PackMB: 1, Batch: 1})
		require.NoError(t, err)
		assert.EqualValues(t, 3, result["records"])
		assert.EqualValues(t, 7, result["skipped_evicted"])
		assert.EqualValues(t, 10, result["resume_after"])
		assert.Equal(t, false, result["has_more"])
		messages := readLegacyCorpusMessages(t, directory)
		assert.Equal(t, [][2]string{{"", "kept output"}, {"kept input", ""}, {"independent input", ""}}, messages)
	})
}

func TestLegacyCorpusRejectsNonemptyCorruptContent(t *testing.T) {
	withLegacyCorpusDatabases(t, func(t *testing.T, db *gorm.DB) {
		original := []byte("intact legacy content")
		digest := sha256.Sum256(original)
		hash := fmt.Sprintf("%x", digest[:])
		encoder, err := zstd.NewWriter(nil)
		require.NoError(t, err)
		defer encoder.Close()
		compressed := encoder.EncodeAll(original, nil)
		require.NoError(t, db.Create(&legacyPromptAuditRow{ID: 1, ContentManifest: fmt.Sprintf(`{"full_text_ref":%q}`, hash)}).Error)
		for _, tc := range []struct {
			name string
			data []byte
			size int64
		}{
			{name: "invalid zstd", data: []byte("corrupt nonempty bytes"), size: int64(len(original))},
			{name: "truncated zstd", data: compressed[:len(compressed)-1], size: int64(len(original))},
			{name: "length mismatch", data: compressed, size: int64(len(original) + 1)},
			{name: "digest mismatch", data: encoder.EncodeAll([]byte("wrong legacy content!"), nil), size: int64(len(original))},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.NoError(t, db.Table("prompt_audit_contents").Save(&legacyPromptAuditContentObject{Hash: hash, Data: tc.data, RawBytes: tc.size}).Error)
				_, err := exportLegacyPromptAuditCorpus(db, legacyCorpusExportOptions{OutDir: t.TempDir(), PackMB: 1, Batch: 1})
				require.ErrorContains(t, err, "checksum mismatch")
				assert.NotErrorIs(t, err, errLegacyPromptAuditContentEvicted)
			})
		}
	})
}

func TestLegacyCorpusKeepsMalformedMediaDataURI(t *testing.T) {
	media := make(map[string]legacyCorpusMedia)
	text, err := sanitizeCorpusString("keep data:image/png;base64,not-valid%%%", media)
	require.NoError(t, err)
	assert.Equal(t, "keep data:image/png;base64,not-valid%%%", text)
	assert.Empty(t, media)
}

func TestLegacyCorpusBoundedExportResumesWithoutLossOrDuplicatePackages(t *testing.T) {
	withLegacyCorpusDatabases(t, func(t *testing.T, db *gorm.DB) {
		rows := []legacyPromptAuditRow{
			{ID: 1, RequestID: "a", FullPrompt: []byte("a" + strings.Repeat("x", 700<<10))},
			{ID: 2, RequestID: "b", FullPrompt: []byte("b" + strings.Repeat("x", 700<<10))},
			{ID: 3, RequestID: "c", FullPrompt: []byte("c" + strings.Repeat("x", 700<<10))},
			{ID: 4, RequestID: "b", Direction: "output", FullPrompt: []byte("answer b")},
			{ID: 5, RequestID: "a", Direction: "output", FullPrompt: []byte("answer a")},
			{ID: 6, RequestID: "d", FullPrompt: []byte("d" + strings.Repeat("x", 700<<10))},
		}
		require.NoError(t, db.Create(&rows).Error)
		for _, batch := range []int{1, 4} {
			t.Run("batch-"+strconv.Itoa(batch), func(t *testing.T) {
				directory := t.TempDir()
				var after int64
				var allMessages [][2]string
				names := make(map[string]bool)
				for page := range 2 {
					result, err := exportLegacyPromptAuditCorpus(db, legacyCorpusExportOptions{OutDir: directory, PackMB: 1, Batch: batch, ResumeAfter: after, MaxPackages: 2})
					require.NoError(t, err)
					assert.EqualValues(t, 2, result["records"])
					assert.EqualValues(t, 2, result["packages"])
					assert.EqualValues(t, 0, result["skipped_evicted"])
					assert.Equal(t, page == 0, result["has_more"])
					next := result["resume_after"].(int64)
					require.Greater(t, next, after)
					if page == 0 {
						assert.EqualValues(t, 2, next)
					}
					after = next
					allMessages = append(allMessages, readLegacyCorpusMessages(t, directory)...)
					archives, err := filepath.Glob(filepath.Join(directory, "*.tar"))
					require.NoError(t, err)
					require.Len(t, archives, 2)
					for _, archive := range archives {
						assert.False(t, names[filepath.Base(archive)], "uploaded package names must stay unique after local deletion")
						names[filepath.Base(archive)] = true
						info, err := os.Stat(archive)
						require.NoError(t, err)
						assert.LessOrEqual(t, info.Size(), int64(1<<20))
						// Simulate HOT_RETENTION_HOURS=0 between batches.
						require.NoError(t, os.Remove(archive))
						require.NoError(t, os.Remove(archive+".meta.json"))
					}
				}
				assert.EqualValues(t, 6, after)
				assert.Equal(t, [][2]string{{string(rows[0].FullPrompt), "answer a"}, {string(rows[1].FullPrompt), "answer b"}, {string(rows[2].FullPrompt), ""}, {string(rows[5].FullPrompt), ""}}, allMessages)
			})
		}
	})
}

func readLegacyCorpusMessages(t *testing.T, directory string) [][2]string {
	t.Helper()
	archives, err := filepath.Glob(filepath.Join(directory, "*.tar"))
	require.NoError(t, err)
	var messages [][2]string
	for _, archive := range archives {
		file, err := os.Open(archive)
		require.NoError(t, err)
		reader := tar.NewReader(file)
		for {
			header, err := reader.Next()
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			if header.Name != "train.jsonl" {
				continue
			}
			data, err := io.ReadAll(reader)
			require.NoError(t, err)
			for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
				var record struct {
					Messages []struct {
						Role    string `json:"role"`
						Content string `json:"content"`
					} `json:"messages"`
				}
				require.NoError(t, common.UnmarshalJsonStr(line, &record))
				require.Len(t, record.Messages, 2)
				assert.Equal(t, "user", record.Messages[0].Role)
				assert.Equal(t, "assistant", record.Messages[1].Role)
				messages = append(messages, [2]string{record.Messages[0].Content, record.Messages[1].Content})
			}
		}
		require.NoError(t, file.Close())
	}
	return messages
}

func findMediaEntry(entries map[string][]byte) string {
	for name := range entries {
		if strings.HasPrefix(name, "media/") {
			return name
		}
	}
	return ""
}
