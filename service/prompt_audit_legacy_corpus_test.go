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
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	status := RunPromptAuditStorageCLI([]string{"export-legacy-corpus", "--out-dir", filepath.Join(directory, "ready"), "--pack-mb", "1", "--batch", "1"}, &stdout, &stderr)
	require.Equal(t, 0, status, stderr.String())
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

func findMediaEntry(entries map[string][]byte) string {
	for name := range entries {
		if strings.HasPrefix(name, "media/") {
			return name
		}
	}
	return ""
}
