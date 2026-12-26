package service

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/klauspost/compress/zstd"
	"gorm.io/gorm"
)

const legacyCorpusFormat = "prompt-audit-corpus-v1"

var errLegacyPromptAuditContentEvicted = errors.New("legacy prompt audit content was evicted")

type legacyPromptAuditRow struct {
	ID              int64  `gorm:"column:id"`
	RequestID       string `gorm:"column:request_id"`
	Direction       string `gorm:"column:direction"`
	CreatedAt       int64  `gorm:"column:created_at"`
	FullPrompt      []byte `gorm:"column:full_prompt"`
	ScanPayload     []byte `gorm:"column:scan_payload"`
	ContentSnapshot []byte `gorm:"column:content_snapshot"`
	ContentManifest string `gorm:"column:content_manifest"`
	ContentEvicted  bool   `gorm:"column:content_evicted"`
}

func (legacyPromptAuditRow) TableName() string { return "prompt_audits" }

type legacyPromptAuditManifest struct {
	Raw struct {
		Segments []struct {
			TextRef string `json:"text_ref"`
		} `json:"segments"`
		OutputRef string `json:"output_ref"`
	} `json:"raw"`
	FullTextRef   string `json:"full_text_ref"`
	LegacyFullRef string `json:"legacy_full_ref"`
}

type legacyPromptAuditContentObject struct {
	Hash     string `gorm:"column:hash;primaryKey"`
	Data     []byte `gorm:"column:data"`
	RawBytes int64  `gorm:"column:raw_bytes"`
}

func decodeLegacyPromptAuditManifest(value string, manifest *legacyPromptAuditManifest) error {
	if compressed, ok := strings.CutPrefix(value, "zstd1:"); ok {
		data, err := base64.RawStdEncoding.DecodeString(compressed)
		if err != nil {
			return err
		}
		decoder, err := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return err
		}
		defer decoder.Close()
		decoded, err := io.ReadAll(io.LimitReader(decoder, 16<<20+1))
		if err != nil {
			return err
		}
		if len(decoded) > 16<<20 {
			return errors.New("legacy prompt audit content manifest exceeds the size limit")
		}
		return common.Unmarshal(decoded, manifest)
	}
	return common.UnmarshalJsonStr(value, manifest)
}

func readLegacyPromptAuditContent(db *gorm.DB, hash string) ([]byte, error) {
	var object legacyPromptAuditContentObject
	if err := db.Table("prompt_audit_contents").Select("data, raw_bytes").Where("hash = ?", hash).Take(&object).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errLegacyPromptAuditContentEvicted
		}
		return nil, fmt.Errorf("load legacy prompt audit content %s: %w", hash, err)
	}
	if len(object.Data) == 0 && object.RawBytes > 0 {
		return nil, errLegacyPromptAuditContentEvicted
	}
	if object.RawBytes < 0 || object.RawBytes > 1<<30 {
		return nil, errors.New("legacy prompt audit content size is invalid")
	}
	decoder, err := zstd.NewReader(bytes.NewReader(object.Data), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
	if err != nil {
		return nil, fmt.Errorf("legacy prompt audit content checksum mismatch: %w", err)
	}
	defer decoder.Close()
	data, err := io.ReadAll(io.LimitReader(decoder, object.RawBytes+1))
	if err != nil {
		return nil, fmt.Errorf("legacy prompt audit content checksum mismatch: %w", err)
	}
	digest := sha256.Sum256(data)
	if int64(len(data)) != object.RawBytes || fmt.Sprintf("%x", digest[:]) != hash {
		return nil, errors.New("legacy prompt audit content checksum mismatch")
	}
	return data, nil
}

type legacyCorpusExportOptions struct {
	OutDir      string
	PackMB      int
	Batch       int
	ResumeAfter int64
	MaxPackages int
}

type legacyCorpusMedia struct {
	Name string
	Data []byte
}

type legacyCorpusConversation struct {
	RequestID      string
	Input          string
	Output         string
	FirstID        int64
	LastID         int64
	SkippedEvicted int64
}

type legacyCorpusPack struct {
	directory  string
	day        string
	limit      int64
	index      int
	startIndex int
	records    [][]byte
	media      map[string]legacyCorpusMedia
	bytes      int64
	firstID    int64
	lastID     int64
}

var corpusMediaPattern = regexp.MustCompile(`(?i)data:([^;\s]+);base64,([A-Za-z0-9+/=_-]+)`)

func exportLegacyPromptAuditCorpus(db *gorm.DB, options legacyCorpusExportOptions) (map[string]any, error) {
	if options.OutDir == "" {
		return nil, errors.New("--out-dir is required")
	}
	if options.PackMB <= 0 {
		return nil, errors.New("--pack-mb must be greater than zero")
	}
	if options.Batch <= 0 {
		return nil, errors.New("--batch must be greater than zero")
	}
	if options.MaxPackages < 0 {
		return nil, errors.New("--max-packages must not be negative")
	}
	if options.PackMB > int(^uint64(0)>>20) {
		return nil, errors.New("--pack-mb is too large")
	}
	if err := os.MkdirAll(options.OutDir, 0700); err != nil {
		return nil, err
	}
	// Uploaded batches may have been removed locally. Include the cursor so a
	// later batch cannot reuse their remote package names.
	day := fmt.Sprintf("%s-after-%d", time.Now().Format("2006-01-02"), options.ResumeAfter)
	pack, err := newLegacyCorpusPack(options.OutDir, day, int64(options.PackMB)*1024*1024)
	if err != nil {
		return nil, err
	}
	after := options.ResumeAfter
	var records, skippedEvicted int64
	hasMore := false
exportLoop:
	for {
		var audits []legacyPromptAuditRow
		query := db.Table("prompt_audits").Select("id, request_id, direction, created_at, full_prompt, scan_payload, content_snapshot, content_manifest, content_evicted").Where("id > ?", after).Order("id asc").Limit(options.Batch)
		if err := query.Find(&audits).Error; err != nil {
			return nil, err
		}
		if len(audits) == 0 {
			break
		}
		for i := range audits {
			audit := &audits[i]
			conversation, first, err := legacyPromptAuditConversation(db, audit)
			if err != nil && !errors.Is(err, errLegacyPromptAuditContentEvicted) {
				return nil, fmt.Errorf("load prompt audit %d: %w", audit.ID, err)
			}
			if !first {
				after = audit.ID
				continue
			}
			if errors.Is(err, errLegacyPromptAuditContentEvicted) {
				skippedEvicted += conversation.SkippedEvicted
				after = audit.ID
				continue
			}
			line, media, err := legacyCorpusJSONL(*conversation)
			if err != nil {
				return nil, err
			}
			added, err := pack.add(line, media, conversation.FirstID, conversation.LastID, options.MaxPackages)
			if err != nil {
				return nil, err
			}
			if !added {
				hasMore = true
				break exportLoop
			}
			records++
			skippedEvicted += conversation.SkippedEvicted
			// Related rows can be interleaved with other conversations. Advancing
			// to LastID here would skip conversations that have not been exported.
			after = audit.ID
		}
	}
	if err := pack.finish(); err != nil {
		return nil, err
	}
	return map[string]any{"records": records, "packages": int64(pack.index - pack.startIndex), "skipped_evicted": skippedEvicted, "resume_after": after, "has_more": hasMore, "out_dir": options.OutDir}, nil
}

func legacyPromptAuditText(db *gorm.DB, audit *legacyPromptAuditRow) (string, error) {
	if audit.ContentEvicted {
		return "", errLegacyPromptAuditContentEvicted
	}
	if audit.ContentManifest != "" && db.Migrator().HasTable("prompt_audit_contents") {
		var manifest legacyPromptAuditManifest
		if err := decodeLegacyPromptAuditManifest(audit.ContentManifest, &manifest); err != nil {
			return "", err
		}
		if audit.Direction == "output" && manifest.Raw.OutputRef != "" {
			data, err := readLegacyPromptAuditContent(db, manifest.Raw.OutputRef)
			if err != nil {
				return "", err
			}
			return string(data), nil
		}
		ref := manifest.FullTextRef
		if ref == "" {
			ref = manifest.LegacyFullRef
		}
		if ref != "" {
			data, err := readLegacyPromptAuditContent(db, ref)
			if err != nil {
				return "", err
			}
			return string(data), nil
		}
		parts := make([]string, 0, len(manifest.Raw.Segments)+1)
		for _, segment := range manifest.Raw.Segments {
			if segment.TextRef == "" {
				continue
			}
			data, err := readLegacyPromptAuditContent(db, segment.TextRef)
			if err != nil {
				return "", err
			}
			parts = append(parts, string(data))
		}
		if manifest.Raw.OutputRef != "" {
			data, err := readLegacyPromptAuditContent(db, manifest.Raw.OutputRef)
			if err != nil {
				return "", err
			}
			parts = append(parts, string(data))
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n\n"), nil
		}
	}
	if len(audit.FullPrompt) != 0 {
		return string(audit.FullPrompt), nil
	}
	if len(audit.ScanPayload) != 0 {
		return string(audit.ScanPayload), nil
	}
	return string(audit.ContentSnapshot), nil
}

// A request can straddle two keyset pages. The first row for a request loads
// the bounded set of rows sharing that request_id, so the resulting JSONL line
// still contains both sides even when --batch is one.
func legacyPromptAuditConversation(db *gorm.DB, audit *legacyPromptAuditRow) (*legacyCorpusConversation, bool, error) {
	requestID := audit.RequestID
	if requestID == "" {
		requestID = "audit-" + strconv.FormatInt(audit.ID, 10)
	}
	rows := []legacyPromptAuditRow{*audit}
	if audit.RequestID != "" {
		var related []legacyPromptAuditRow
		if err := db.Table("prompt_audits").Select("id, request_id, direction, created_at, full_prompt, scan_payload, content_snapshot, content_manifest, content_evicted").Where("request_id = ?", audit.RequestID).Order("id asc").Find(&related).Error; err != nil {
			return nil, false, err
		}
		if len(related) > 0 {
			rows = related
		}
	}
	if rows[0].ID != audit.ID {
		return nil, false, nil
	}
	conversation := &legacyCorpusConversation{RequestID: requestID, FirstID: rows[0].ID, LastID: rows[0].ID}
	for i := range rows {
		conversation.LastID = rows[i].ID
		text, err := legacyPromptAuditText(db, &rows[i])
		if errors.Is(err, errLegacyPromptAuditContentEvicted) {
			conversation.SkippedEvicted++
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if rows[i].Direction == "output" {
			conversation.Output = text
		} else if conversation.Input == "" || rows[i].Direction != "output" {
			conversation.Input = text
		}
	}
	if conversation.SkippedEvicted == int64(len(rows)) {
		return conversation, true, errLegacyPromptAuditContentEvicted
	}
	// Preserve an available side when its counterpart was evicted. The absent
	// side remains an empty message in the exported conversation.
	return conversation, true, nil
}

func legacyCorpusJSONL(conversation legacyCorpusConversation) ([]byte, map[string]legacyCorpusMedia, error) {
	media := make(map[string]legacyCorpusMedia)
	input, err := sanitizeCorpusText(conversation.Input, media)
	if err != nil {
		return nil, nil, err
	}
	output, err := sanitizeCorpusText(conversation.Output, media)
	if err != nil {
		return nil, nil, err
	}
	value := map[string]any{
		"messages": []any{
			map[string]any{"role": "user", "content": input},
			map[string]any{"role": "assistant", "content": output},
		},
	}
	data, err := common.Marshal(value)
	if err != nil {
		return nil, nil, err
	}
	return append(data, '\n'), media, nil
}

func sanitizeCorpusText(text string, media map[string]legacyCorpusMedia) (any, error) {
	return sanitizeCorpusString(text, media)
}

func sanitizeCorpusString(text string, media map[string]legacyCorpusMedia) (string, error) {
	var firstErr error
	result := corpusMediaPattern.ReplaceAllStringFunc(text, func(match string) string {
		if firstErr != nil {
			return match
		}
		parts := corpusMediaPattern.FindStringSubmatch(match)
		data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(parts[2], "="))
		if err != nil {
			data, err = base64.StdEncoding.DecodeString(parts[2])
		}
		if err != nil {
			data, err = base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[2], "="))
		}
		if err != nil {
			// Keep malformed media text in the corpus record. Media extraction is
			// best-effort and must not discard an otherwise usable prompt. CAS
			// content integrity errors are still returned by readLegacyPromptAuditContent.
			return match
		}
		digest := sha256.Sum256(data)
		extension := "bin"
		if parts[1] == "image/png" {
			extension = "png"
		} else if parts[1] == "image/jpeg" {
			extension = "jpg"
		} else if parts[1] == "image/webp" {
			extension = "webp"
		}
		name := fmt.Sprintf("media/%x.%s", digest[:], extension)
		if _, exists := media[name]; !exists {
			media[name] = legacyCorpusMedia{Name: name, Data: data}
		}
		return name
	})
	return result, firstErr
}

func newLegacyCorpusPack(directory, day string, limit int64) (*legacyCorpusPack, error) {
	if limit <= 0 {
		return nil, errors.New("legacy corpus package size must be positive")
	}
	index := 1
	for {
		pattern := filepath.Join(directory, fmt.Sprintf("corpus-legacy-%s-%03d.tar", day, index))
		if _, err := os.Stat(pattern); errors.Is(err, os.ErrNotExist) {
			break
		}
		index++
	}
	return &legacyCorpusPack{directory: directory, day: day, limit: limit, index: index, startIndex: index, media: make(map[string]legacyCorpusMedia)}, nil
}

func (pack *legacyCorpusPack) add(line []byte, media map[string]legacyCorpusMedia, firstID, lastID int64, maxPackages int) (bool, error) {
	mediaBytes := int64(0)
	for name, item := range media {
		if _, exists := pack.media[name]; !exists {
			mediaBytes += legacyTarEntryBytes(int64(len(item.Data)))
		}
	}
	lineBytes := legacyTarEntryBytes(int64(len(line)))
	if len(pack.records) != 0 && pack.bytes+lineBytes+mediaBytes+1024 > pack.limit {
		if err := pack.finish(); err != nil {
			return false, err
		}
		if maxPackages > 0 && pack.index-pack.startIndex >= maxPackages {
			return false, nil
		}
		// Deduplication starts afresh in the next package.
		mediaBytes = 0
		for _, item := range media {
			mediaBytes += legacyTarEntryBytes(int64(len(item.Data)))
		}
	}
	if len(pack.records) == 0 && lineBytes+mediaBytes+1024 > pack.limit {
		return false, fmt.Errorf("single legacy corpus record exceeds --pack-mb (%d bytes)", pack.limit)
	}
	pack.records = append(pack.records, line)
	for name, item := range media {
		pack.media[name] = item
	}
	pack.bytes += lineBytes + mediaBytes
	if pack.firstID == 0 || firstID < pack.firstID {
		pack.firstID = firstID
	}
	if lastID > pack.lastID {
		pack.lastID = lastID
	}
	return true, nil
}

func legacyTarEntryBytes(size int64) int64 {
	return 512 + ((size + 511) / 512 * 512)
}

func (pack *legacyCorpusPack) finish() error {
	if len(pack.records) == 0 {
		return nil
	}
	temporary, err := os.MkdirTemp(pack.directory, ".corpus-pack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	trainPath := filepath.Join(temporary, "train.jsonl")
	if err := os.WriteFile(trainPath, bytes.Join(pack.records, nil), 0600); err != nil {
		return err
	}
	for name, item := range pack.media {
		path := filepath.Join(temporary, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(path, item.Data, 0600); err != nil {
			return err
		}
	}
	tarName := fmt.Sprintf("corpus-legacy-%s-%03d.tar", pack.day, pack.index)
	tarPath := filepath.Join(pack.directory, "."+tarName+".part")
	file, err := os.OpenFile(tarPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	writer := tar.NewWriter(file)
	entries := []string{"train.jsonl"}
	for name := range pack.media {
		entries = append(entries, name)
	}
	sort.Strings(entries)
	for _, name := range entries {
		path := filepath.Join(temporary, filepath.FromSlash(name))
		info, statErr := os.Stat(path)
		if statErr != nil {
			_ = file.Close()
			return statErr
		}
		header, headerErr := tar.FileInfoHeader(info, "")
		if headerErr != nil {
			_ = file.Close()
			return headerErr
		}
		header.Name = filepath.ToSlash(name)
		if err := writer.WriteHeader(header); err != nil {
			_ = file.Close()
			return err
		}
		input, openErr := os.Open(path)
		if openErr != nil {
			_ = file.Close()
			return openErr
		}
		_, copyErr := io.Copy(writer, input)
		_ = input.Close()
		if copyErr != nil {
			_ = file.Close()
			return copyErr
		}
	}
	if err := writer.Close(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	finalPath := filepath.Join(pack.directory, tarName)
	if err := os.Rename(tarPath, finalPath); err != nil {
		return err
	}
	digest, size, err := hashFile(finalPath)
	if err != nil {
		return err
	}
	metadata := map[string]any{"format": legacyCorpusFormat, "created_at": time.Now().UTC().Format(time.RFC3339), "record_count": len(pack.records), "bytes": size, "sha256": digest, "first_id": pack.firstID, "last_id": pack.lastID}
	data, err := common.Marshal(metadata)
	if err != nil {
		return err
	}
	metaPath := filepath.Join(pack.directory, tarName+".meta.json")
	if err := os.WriteFile(metaPath+".tmp", append(data, '\n'), 0600); err != nil {
		return err
	}
	if err := os.Rename(metaPath+".tmp", metaPath); err != nil {
		return err
	}
	pack.index++
	pack.records = nil
	pack.media = make(map[string]legacyCorpusMedia)
	pack.bytes, pack.firstID, pack.lastID = 0, 0, 0
	return nil
}

func hashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), size, nil
}

func dropLegacyPromptAuditStorage(db *gorm.DB) (map[string]any, error) {
	tables := []string{"prompt_audit_imported_records", "prompt_audit_imported_contents", "prompt_audit_archive_imports", "prompt_audit_content_refs", "prompt_audit_contents", "prompt_audit_archives", "prompt_audit_storage_states"}
	if err := db.Transaction(func(tx *gorm.DB) error {
		for _, table := range tables {
			if !tx.Migrator().HasTable(table) {
				continue
			}
			if err := tx.Migrator().DropTable(table); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return map[string]any{
		"dropped":    tables,
		"next_steps": []string{"remove obsolete prompt_audits content columns after confirming the corpus upload", "run VACUUM FULL prompt_audits during a maintenance window"},
	}, nil
}
