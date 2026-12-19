package model

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/klauspost/compress/zstd"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrPromptAuditContentUnavailable = errors.New("prompt audit content is unavailable; import its archive to view it")

type PromptAuditContentStage string

const (
	PromptAuditContentStageMetadata PromptAuditContentStage = "metadata"
	PromptAuditContentStageUser     PromptAuditContentStage = "user"
	PromptAuditContentStageContext  PromptAuditContentStage = "context"
	PromptAuditContentStageOutput   PromptAuditContentStage = "output"
	PromptAuditContentStageRequest  PromptAuditContentStage = "request"
	PromptAuditContentStageBody     PromptAuditContentStage = "body"
)

// A content identity describes the uncompressed bytes, independently of codecs,
// event direction, inspection policy and the user who owns the event.
type PromptAuditContent struct {
	Hash        string `gorm:"type:varchar(64);primaryKey" json:"hash"`
	Data        []byte `json:"-"`
	RawBytes    int64  `json:"raw_bytes"`
	StoredBytes int64  `json:"stored_bytes"`
	RefCount    int64  `json:"-"`
	CreatedAt   int64  `gorm:"index" json:"created_at"`
}

type PromptAuditContentRef struct {
	AuditID int64  `gorm:"primaryKey;autoIncrement:false"`
	Hash    string `gorm:"type:varchar(64);primaryKey;index"`
	Active  bool
}

type PromptAuditImportedContent struct {
	Hash        string `gorm:"type:varchar(64);primaryKey"`
	Data        []byte
	RawBytes    int64
	StoredBytes int64
	ExpiresAt   int64 `gorm:"index"`
}

type promptAuditStoredSegment struct {
	Fields  map[string]json.RawMessage `json:"fields"`
	TextRef string                     `json:"text_ref"`
}

type promptAuditStoredPayload struct {
	Fields    map[string]json.RawMessage `json:"fields,omitempty"`
	Segments  []promptAuditStoredSegment `json:"segments,omitempty"`
	OutputRef string                     `json:"output_ref,omitempty"`
	OpaqueRef string                     `json:"opaque_ref,omitempty"`
}

type promptAuditContentManifest struct {
	Version       int                       `json:"version"`
	Raw           promptAuditStoredPayload  `json:"raw"`
	Scan          promptAuditStoredPayload  `json:"scan"`
	Snapshot      *promptAuditStoredPayload `json:"snapshot,omitempty"`
	FullTextRef   string                    `json:"full_text_ref,omitempty"`
	LegacyFullRef string                    `json:"legacy_full_ref,omitempty"`
	RawRequestRef string                    `json:"raw_request_ref,omitempty"`
}

const promptAuditCompressedManifestPrefix = "zstd1:"
const promptAuditManifestMaxBytes = 16 << 20

var promptAuditContentEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(3)), zstd.WithEncoderConcurrency(1), zstd.WithZeroFrames(true))
})

func encodePromptAuditContent(data []byte) ([]byte, error) {
	encoder, err := promptAuditContentEncoder()
	if err != nil {
		return nil, err
	}
	return encoder.EncodeAll(data, nil), nil
}

func encodePromptAuditContentManifest(manifest promptAuditContentManifest) (string, error) {
	data, err := common.Marshal(manifest)
	if err != nil {
		return "", err
	}
	return encodePromptAuditContentManifestData(data)
}

func encodePromptAuditContentManifestData(data []byte) (string, error) {
	if len(data) > promptAuditManifestMaxBytes {
		return string(data), nil
	}
	compressed, err := encodePromptAuditContent(data)
	if err != nil {
		return "", err
	}
	encoded := base64.RawStdEncoding.EncodeToString(compressed)
	if len(encoded)+len(promptAuditCompressedManifestPrefix) >= len(data) {
		return string(data), nil
	}
	return promptAuditCompressedManifestPrefix + encoded, nil
}

func decodePromptAuditContentManifestData(value string) ([]byte, error) {
	compressed, ok := strings.CutPrefix(value, promptAuditCompressedManifestPrefix)
	if !ok {
		return []byte(value), nil
	}
	data, err := base64.RawStdEncoding.DecodeString(compressed)
	if err != nil {
		return nil, err
	}
	decoder, err := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	decoded, err := io.ReadAll(io.LimitReader(decoder, promptAuditManifestMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(decoded) > promptAuditManifestMaxBytes {
		return nil, errors.New("prompt audit content manifest exceeds the size limit")
	}
	return decoded, nil
}

func decodePromptAuditContentManifest(value string, manifest *promptAuditContentManifest) error {
	data, err := decodePromptAuditContentManifestData(value)
	if err != nil {
		return err
	}
	return common.Unmarshal(data, manifest)
}

func decodePromptAuditContent(hash string, data []byte, rawBytes int64) ([]byte, error) {
	if rawBytes < 0 || rawBytes == int64(^uint64(0)>>1) {
		return nil, errors.New("invalid archived content size")
	}
	decoder, err := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	decoded, err := io.ReadAll(io.LimitReader(decoder, rawBytes+1))
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(decoded)
	if int64(len(decoded)) != rawBytes || hex.EncodeToString(digest[:]) != hash {
		return nil, errors.New("prompt audit content checksum mismatch")
	}
	return decoded, nil
}

func promptAuditContentHash(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func storePromptAuditPayload(payload []byte, blobs map[string][]byte) (promptAuditStoredPayload, error) {
	stored := promptAuditStoredPayload{}
	if len(payload) == 0 {
		return stored, nil
	}
	var fields map[string]json.RawMessage
	if common.Unmarshal(payload, &fields) != nil || fields == nil {
		stored.OpaqueRef = promptAuditContentHash(payload)
		blobs[stored.OpaqueRef] = payload
		return stored, nil
	}
	var segments []map[string]json.RawMessage
	if raw, ok := fields["segments"]; ok {
		if err := common.Unmarshal(raw, &segments); err != nil {
			return stored, err
		}
		delete(fields, "segments")
	}
	for _, segment := range segments {
		var text string
		if err := common.Unmarshal(segment["text"], &text); err != nil {
			return stored, err
		}
		hash := promptAuditContentHash([]byte(text))
		blobs[hash] = []byte(text)
		delete(segment, "text")
		stored.Segments = append(stored.Segments, promptAuditStoredSegment{Fields: segment, TextRef: hash})
	}
	if raw, ok := fields["output"]; ok {
		var output string
		if err := common.Unmarshal(raw, &output); err != nil {
			return stored, err
		}
		stored.OutputRef = promptAuditContentHash([]byte(output))
		blobs[stored.OutputRef] = []byte(output)
		delete(fields, "output")
	}
	stored.Fields = fields
	return stored, nil
}

func promptAuditPayloadText(payload []byte) (joined, output string, valid bool) {
	var envelope struct {
		Segments []struct {
			Text string `json:"text"`
		} `json:"segments"`
		Output string `json:"output"`
	}
	if common.Unmarshal(payload, &envelope) != nil {
		return "", "", false
	}
	texts := make([]string, 0, len(envelope.Segments)+1)
	for _, segment := range envelope.Segments {
		if strings.TrimSpace(segment.Text) != "" {
			texts = append(texts, segment.Text)
		}
	}
	if strings.TrimSpace(envelope.Output) != "" {
		texts = append(texts, envelope.Output)
	}
	return strings.Join(texts, "\n\n"), envelope.Output, true
}

func persistPromptAuditContents(tx *gorm.DB, audit *PromptAudit) error {
	blobs := make(map[string][]byte)
	manifest := promptAuditContentManifest{Version: 1}
	rawPayload := audit.RawPayload
	if len(rawPayload) == 0 {
		rawPayload = audit.ContentSnapshot
	}
	if len(rawPayload) == 0 {
		rawPayload = audit.ScanPayload
	}
	var err error
	manifest.Raw, err = storePromptAuditPayload(rawPayload, blobs)
	if err != nil {
		return err
	}
	manifest.Scan, err = storePromptAuditPayload(audit.ScanPayload, blobs)
	if err != nil {
		return err
	}
	if len(audit.ContentSnapshot) > 0 && !bytes.Equal(audit.ContentSnapshot, audit.ScanPayload) {
		snapshot, snapshotErr := storePromptAuditPayload(audit.ContentSnapshot, blobs)
		if snapshotErr != nil {
			return snapshotErr
		}
		manifest.Snapshot = &snapshot
	}
	if len(audit.RawRequestBody) > 0 {
		manifest.RawRequestRef = promptAuditContentHash(audit.RawRequestBody)
		blobs[manifest.RawRequestRef] = bytes.Clone(audit.RawRequestBody)
	}
	joined, output, valid := promptAuditPayloadText(rawPayload)
	if audit.Direction == "output" && valid {
		// The raw view of an output contains only the reply. Request blocks stay
		// referenced by the work view and, independently, by the input event.
		legacyFullText := bytes.Clone(audit.FullPrompt)
		manifest.Raw.Segments = nil
		if manifest.Raw.OutputRef == "" {
			manifest.Raw.OutputRef = promptAuditContentHash([]byte(output))
			blobs[manifest.Raw.OutputRef] = []byte(output)
		}
		if len(legacyFullText) > 0 && string(legacyFullText) != joined && string(legacyFullText) != output {
			manifest.LegacyFullRef = promptAuditContentHash(legacyFullText)
			blobs[manifest.LegacyFullRef] = legacyFullText
		}
		audit.FullPrompt = []byte(output)
		audit.PromptLength = utf8.RuneCountInString(output)
	} else if audit.Direction == "output" && !valid && len(audit.FullPrompt) > 0 {
		manifest.LegacyFullRef = promptAuditContentHash(audit.FullPrompt)
		blobs[manifest.LegacyFullRef] = audit.FullPrompt
	} else if len(audit.FullPrompt) > 0 && (!valid || string(audit.FullPrompt) != joined) {
		manifest.FullTextRef = promptAuditContentHash(audit.FullPrompt)
		blobs[manifest.FullTextRef] = audit.FullPrompt
	}
	encoded, err := encodePromptAuditContentManifest(manifest)
	if err != nil {
		return err
	}
	refs := promptAuditManifestRefs(manifest)
	content := make([]PromptAuditContent, 0, len(blobs))
	for _, hash := range refs {
		data, exists := blobs[hash]
		if !exists {
			continue
		}
		compressed, compressErr := encodePromptAuditContent(data)
		if compressErr != nil {
			return compressErr
		}
		content = append(content, PromptAuditContent{Hash: hash, Data: compressed, RawBytes: int64(len(data)), StoredBytes: int64(len(compressed)), CreatedAt: common.GetTimestamp()})
	}
	if len(content) > 0 {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&content, 100).Error; err != nil {
			return err
		}
		hashes := make([]string, 0, len(content))
		for _, blob := range content {
			hashes = append(hashes, blob.Hash)
		}
		var existing []PromptAuditContent
		if err := lockForUpdate(tx).Select("hash", "raw_bytes").Where("hash IN ?", hashes).Order("hash asc").Find(&existing).Error; err != nil {
			return err
		}
		if len(existing) != len(content) {
			return errors.New("prompt audit content row is missing")
		}
		expectedBytes := make(map[string]int64, len(content))
		compressedData := make(map[string][]byte, len(content))
		for _, blob := range content {
			expectedBytes[blob.Hash] = blob.RawBytes
			compressedData[blob.Hash] = blob.Data
		}
		for _, blob := range existing {
			if blob.RawBytes != expectedBytes[blob.Hash] {
				return errors.New("prompt audit content identity collision")
			}
		}
		var evicted []string
		if err := tx.Model(&PromptAuditContent{}).Where("hash IN ? AND data IS NULL", hashes).Pluck("hash", &evicted).Error; err != nil {
			return err
		}
		for _, hash := range evicted {
			data := compressedData[hash]
			if err := tx.Model(&PromptAuditContent{}).Where("hash = ? AND data IS NULL", hash).Updates(map[string]any{"data": data, "stored_bytes": int64(len(data))}).Error; err != nil {
				return err
			}
		}
	}
	audit.ContentManifest = LongText(encoded)
	audit.ContentEvicted = false
	audit.RawRequestBodyAvailable = manifest.RawRequestRef != ""
	audit.FullPrompt, audit.ScanPayload, audit.ContentSnapshot = nil, nil, nil
	audit.RawRequestBody, audit.RawPayload = nil, nil
	return nil
}

// CompactPromptAuditContentManifests re-encodes one locked page of legacy JSON
// manifests. It preserves the manifest bytes, archive fingerprint and reference
// counts while reducing the repeated per-segment JSON stored in each audit row.
func CompactPromptAuditContentManifests(db *gorm.DB, afterID int64, batchSize int) (int64, int64, error) {
	if db == nil {
		return 0, afterID, errors.New("prompt audit database is unavailable")
	}
	if afterID < 0 {
		return 0, afterID, errors.New("invalid prompt audit manifest cursor")
	}
	limit := min(max(batchSize, 1), 500)
	var compacted, nextID int64
	nextID = afterID
	err := db.Transaction(func(tx *gorm.DB) error {
		var audits []PromptAudit
		query := lockForUpdate(tx).Select("id", "content_manifest").
			Where("id > ? AND content_manifest <> '' AND content_manifest NOT LIKE ?", afterID, promptAuditCompressedManifestPrefix+"%").
			Order("id asc").Limit(limit)
		if err := query.Find(&audits).Error; err != nil {
			return err
		}
		for _, audit := range audits {
			nextID = audit.ID
			value := string(audit.ContentManifest)
			var manifest promptAuditContentManifest
			if err := decodePromptAuditContentManifest(value, &manifest); err != nil {
				return fmt.Errorf("decode prompt audit content manifest %d: %w", audit.ID, err)
			}
			if err := validatePromptAuditManifest(manifest); err != nil {
				return fmt.Errorf("validate prompt audit content manifest %d: %w", audit.ID, err)
			}
			encoded, err := encodePromptAuditContentManifestData([]byte(value))
			if err != nil {
				return err
			}
			if !strings.HasPrefix(encoded, promptAuditCompressedManifestPrefix) {
				continue
			}
			if err := tx.Model(&PromptAudit{}).Where("id = ?", audit.ID).UpdateColumn("content_manifest", encoded).Error; err != nil {
				return err
			}
			compacted++
		}
		return nil
	})
	return compacted, nextID, err
}

func promptAuditManifestRefs(manifest promptAuditContentManifest) []string {
	refs := make(map[string]bool)
	for _, payload := range []promptAuditStoredPayload{manifest.Raw, manifest.Scan} {
		for _, segment := range payload.Segments {
			refs[segment.TextRef] = true
		}
		refs[payload.OutputRef], refs[payload.OpaqueRef] = true, true
	}
	if manifest.Snapshot != nil {
		for _, segment := range manifest.Snapshot.Segments {
			refs[segment.TextRef] = true
		}
		refs[manifest.Snapshot.OutputRef], refs[manifest.Snapshot.OpaqueRef] = true, true
	}
	refs[manifest.FullTextRef], refs[manifest.LegacyFullRef], refs[manifest.RawRequestRef] = true, true, true
	delete(refs, "")
	hashes := make([]string, 0, len(refs))
	for hash := range refs {
		hashes = append(hashes, hash)
	}
	slices.Sort(hashes)
	return hashes
}

func applyPromptAuditContentRefDelta(tx *gorm.DB, oldManifest string, oldEvicted bool, newManifest string, newEvicted bool) error {
	var oldContent, newContent promptAuditContentManifest
	if oldManifest != "" {
		if err := decodePromptAuditContentManifest(oldManifest, &oldContent); err != nil {
			return err
		}
	}
	if newManifest != "" {
		if err := decodePromptAuditContentManifest(newManifest, &newContent); err != nil {
			return err
		}
	}
	oldRefs, newRefs := map[string]bool{}, map[string]bool{}
	if oldManifest != "" && !oldEvicted {
		for _, hash := range promptAuditManifestRefs(oldContent) {
			oldRefs[hash] = true
		}
	}
	if newManifest != "" && !newEvicted {
		for _, hash := range promptAuditManifestRefs(newContent) {
			newRefs[hash] = true
		}
	}
	for _, hash := range promptAuditManifestRefs(oldContent) {
		if !oldRefs[hash] {
			continue
		}
		if newRefs[hash] {
			continue
		}
		result := tx.Model(&PromptAuditContent{}).Where("hash = ? AND ref_count > 0", hash).UpdateColumn("ref_count", gorm.Expr("ref_count - 1"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("prompt audit content reference count is inconsistent")
		}
	}
	for _, hash := range promptAuditManifestRefs(newContent) {
		if !newRefs[hash] {
			continue
		}
		if oldRefs[hash] {
			continue
		}
		result := tx.Model(&PromptAuditContent{}).Where("hash = ?", hash).UpdateColumn("ref_count", gorm.Expr("ref_count + 1"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("prompt audit content object is missing")
		}
	}
	return nil
}

func MigratePromptAuditContentRefCounts(db *gorm.DB, batchSize int) error {
	if db == nil {
		return errors.New("prompt audit database is unavailable")
	}
	if batchSize < 1 {
		batchSize = 500
	}
	if !db.Migrator().HasTable(&PromptAuditContentRef{}) {
		return db.Model(&PromptAuditStorageState{}).Where("id = ?", 1).Updates(map[string]any{"content_ref_counts_migrated": true, "content_ref_migration_after": ""}).Error
	}
	for {
		var state PromptAuditStorageState
		if err := db.Where("id = ?", 1).First(&state).Error; err != nil {
			return err
		}
		if state.ContentRefCountsMigrated {
			return db.Migrator().DropTable(&PromptAuditContentRef{})
		}
		var objects []PromptAuditContent
		if err := db.Select("hash").Where("hash > ?", state.ContentRefMigrationAfter).Order("hash asc").Limit(batchSize).Find(&objects).Error; err != nil {
			return err
		}
		hashes := make([]string, 0, len(objects))
		for _, object := range objects {
			hashes = append(hashes, object.Hash)
		}
		type countRow struct {
			Hash  string
			Count int64
		}
		var counts []countRow
		if len(hashes) > 0 {
			if err := db.Model(&PromptAuditContentRef{}).Select("hash, COUNT(*) AS count").Where("active = ? AND hash IN ?", true, hashes).Group("hash").Scan(&counts).Error; err != nil {
				return err
			}
		}
		byHash := make(map[string]int64, len(counts))
		for _, row := range counts {
			byHash[row.Hash] = row.Count
		}
		next := state.ContentRefMigrationAfter
		if len(objects) > 0 {
			next = objects[len(objects)-1].Hash
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			var locked PromptAuditStorageState
			if err := lockForUpdate(tx).Where("id = ?", 1).First(&locked).Error; err != nil {
				return err
			}
			if locked.ContentRefCountsMigrated || locked.ContentRefMigrationAfter != state.ContentRefMigrationAfter {
				return nil
			}
			for _, hash := range hashes {
				if count := byHash[hash]; count > 0 {
					result := tx.Model(&PromptAuditContent{}).Where("hash = ?", hash).UpdateColumn("ref_count", gorm.Expr("ref_count + ?", count))
					if result.Error != nil {
						return result.Error
					}
					if result.RowsAffected != 1 {
						return errors.New("prompt audit content object is missing during reference migration")
					}
				}
			}
			updates := map[string]any{"content_ref_migration_after": next}
			if len(objects) == 0 {
				updates["content_ref_counts_migrated"] = true
				updates["content_ref_migration_after"] = ""
			}
			return tx.Model(&PromptAuditStorageState{}).Where("id = ?", 1).Updates(updates).Error
		})
		if err != nil {
			return err
		}
		if len(objects) == 0 {
			var migrated PromptAuditStorageState
			if err := db.Select("content_ref_counts_migrated").Where("id = ?", 1).First(&migrated).Error; err != nil {
				return err
			}
			if migrated.ContentRefCountsMigrated {
				return db.Migrator().DropTable(&PromptAuditContentRef{})
			}
		}
	}
}

func readPromptAuditContent(tx *gorm.DB, hash string, cache map[string][]byte, allowImported bool) ([]byte, error) {
	if hash == "" {
		return nil, nil
	}
	if err := readPromptAuditContents(tx, []string{hash}, cache, allowImported); err != nil {
		return nil, err
	}
	return cache[hash], nil
}

// readPromptAuditContents loads selected blocks in bounded batches so a long
// conversation does not issue one database query for every message.
func readPromptAuditContents(tx *gorm.DB, hashes []string, cache map[string][]byte, allowImported bool) error {
	missing := make([]string, 0, len(hashes))
	seen := make(map[string]bool, len(hashes))
	for _, hash := range hashes {
		if hash == "" || seen[hash] {
			continue
		}
		seen[hash] = true
		if _, exists := cache[hash]; !exists {
			missing = append(missing, hash)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	type promptAuditContentBlob struct {
		Data     []byte
		RawBytes int64
	}
	blobs := make(map[string]promptAuditContentBlob, len(missing))
	for batch := range slices.Chunk(missing, 500) {
		var local []PromptAuditContent
		if err := tx.Select("hash", "data", "raw_bytes").Where("hash IN ? AND data IS NOT NULL", batch).Find(&local).Error; err != nil {
			return err
		}
		for _, content := range local {
			blobs[content.Hash] = promptAuditContentBlob{Data: content.Data, RawBytes: content.RawBytes}
		}
	}
	if allowImported {
		remaining := make([]string, 0, len(missing)-len(blobs))
		for _, hash := range missing {
			if _, exists := blobs[hash]; !exists {
				remaining = append(remaining, hash)
			}
		}
		for batch := range slices.Chunk(remaining, 500) {
			var imported []PromptAuditImportedContent
			if err := tx.Select("hash", "data", "raw_bytes").Where("hash IN ? AND expires_at > ?", batch, common.GetTimestamp()).Find(&imported).Error; err != nil {
				return err
			}
			for _, content := range imported {
				blobs[content.Hash] = promptAuditContentBlob{Data: content.Data, RawBytes: content.RawBytes}
			}
		}
	}
	for _, hash := range missing {
		blob, exists := blobs[hash]
		if !exists {
			return ErrPromptAuditContentUnavailable
		}
		data, err := decodePromptAuditContent(hash, blob.Data, blob.RawBytes)
		if err != nil {
			return err
		}
		cache[hash] = data
	}
	return nil
}

func loadPromptAuditPayload(tx *gorm.DB, payload promptAuditStoredPayload, cache map[string][]byte, context, imported bool) ([]byte, error) {
	if payload.OpaqueRef != "" {
		return readPromptAuditContent(tx, payload.OpaqueRef, cache, imported)
	}
	if payload.Fields == nil && len(payload.Segments) == 0 && payload.OutputRef == "" {
		return nil, nil
	}
	fields := make(map[string]json.RawMessage, len(payload.Fields)+2)
	for key, value := range payload.Fields {
		fields[key] = value
	}
	if context {
		segments := make([]map[string]json.RawMessage, 0, len(payload.Segments))
		for _, segment := range payload.Segments {
			text, err := readPromptAuditContent(tx, segment.TextRef, cache, imported)
			if err != nil {
				return nil, err
			}
			item := make(map[string]json.RawMessage, len(segment.Fields)+1)
			for key, value := range segment.Fields {
				item[key] = value
			}
			item["text"], err = common.Marshal(string(text))
			if err != nil {
				return nil, err
			}
			segments = append(segments, item)
		}
		if len(segments) > 0 {
			fields["segments"], _ = common.Marshal(segments)
		}
	}
	if payload.OutputRef != "" {
		output, err := readPromptAuditContent(tx, payload.OutputRef, cache, imported)
		if err != nil {
			return nil, err
		}
		fields["output"], err = common.Marshal(string(output))
		if err != nil {
			return nil, err
		}
	}
	return common.Marshal(fields)
}

func promptAuditStoredSegmentIsHumanInput(segment promptAuditStoredSegment) bool {
	var role string
	roleValid := common.Unmarshal(segment.Fields["role"], &role) == nil
	var scope string
	if raw, exists := segment.Fields["scope"]; exists && common.Unmarshal(raw, &scope) != nil {
		return false
	}
	var user bool
	userRaw, hasUser := segment.Fields["user"]
	if hasUser && common.Unmarshal(userRaw, &user) != nil {
		return false
	}
	if scope == "task" {
		return hasUser && user
	}
	if scope != "" && scope != "user" {
		return false
	}
	if hasUser && !user {
		return false
	}
	return scope == "user" || roleValid && strings.EqualFold(role, "user")
}

func promptAuditHumanInputMask(segments []promptAuditStoredSegment, requestKind string) []bool {
	mask := make([]bool, len(segments))
	if requestKind != "" && requestKind != "prompt" && requestKind != "step" && requestKind != "main" {
		return mask
	}
	for index, segment := range segments {
		mask[index] = promptAuditStoredSegmentIsHumanInput(segment)
	}
	return mask
}

// loadPromptAuditPayloadStage reconstructs only the requested source blocks.
// The metadata manifest lets the common user-message path avoid reading or
// decompressing assistant and tool history.
func loadPromptAuditPayloadStage(tx *gorm.DB, payload promptAuditStoredPayload, cache map[string][]byte, requestKind string, stage PromptAuditContentStage, imported bool) ([]byte, error) {
	if payload.OpaqueRef != "" {
		if stage == PromptAuditContentStageContext || stage == PromptAuditContentStageOutput {
			return readPromptAuditContent(tx, payload.OpaqueRef, cache, imported)
		}
		return nil, nil
	}
	if payload.Fields == nil && len(payload.Segments) == 0 && payload.OutputRef == "" {
		return nil, nil
	}
	fields := make(map[string]json.RawMessage, len(payload.Fields)+2)
	for key, value := range payload.Fields {
		fields[key] = value
	}
	humanInputs := promptAuditHumanInputMask(payload.Segments, requestKind)
	selected := make([]int, 0, len(payload.Segments))
	refs := make([]string, 0, len(payload.Segments)+1)
	for index, segment := range payload.Segments {
		include := stage == PromptAuditContentStageContext
		if stage == PromptAuditContentStageUser {
			include = humanInputs[index]
		} else if stage == PromptAuditContentStageContext {
			include = !humanInputs[index]
		}
		if include {
			selected = append(selected, index)
			refs = append(refs, segment.TextRef)
		}
	}
	if (stage == PromptAuditContentStageContext || stage == PromptAuditContentStageOutput) && payload.OutputRef != "" {
		refs = append(refs, payload.OutputRef)
	}
	if err := readPromptAuditContents(tx, refs, cache, imported); err != nil {
		return nil, err
	}
	segments := make([]map[string]json.RawMessage, 0, len(payload.Segments))
	for _, index := range selected {
		segment := payload.Segments[index]
		item := make(map[string]json.RawMessage, len(segment.Fields)+1)
		for key, value := range segment.Fields {
			item[key] = value
		}
		text, err := common.Marshal(string(cache[segment.TextRef]))
		if err != nil {
			return nil, err
		}
		item["text"] = text
		segments = append(segments, item)
	}
	if len(segments) > 0 {
		fields["segments"], _ = common.Marshal(segments)
	}
	if (stage == PromptAuditContentStageContext || stage == PromptAuditContentStageOutput) && payload.OutputRef != "" {
		output, err := readPromptAuditContent(tx, payload.OutputRef, cache, imported)
		if err != nil {
			return nil, err
		}
		fields["output"], err = common.Marshal(string(output))
		if err != nil {
			return nil, err
		}
	}
	return common.Marshal(fields)
}

func filterLegacyPromptAuditPayloadStage(payload []byte, requestKind string, stage PromptAuditContentStage) ([]byte, error) {
	if len(payload) == 0 {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if common.Unmarshal(payload, &fields) != nil || fields == nil {
		if stage == PromptAuditContentStageContext {
			return bytes.Clone(payload), nil
		}
		return nil, nil
	}
	var segments []map[string]json.RawMessage
	if raw, exists := fields["segments"]; exists {
		if common.Unmarshal(raw, &segments) != nil {
			if stage == PromptAuditContentStageContext {
				return bytes.Clone(payload), nil
			}
			return nil, nil
		}
	}
	metadata := make([]promptAuditStoredSegment, len(segments))
	for index, segment := range segments {
		metadata[index] = promptAuditStoredSegment{Fields: segment}
	}
	humanInputs := promptAuditHumanInputMask(metadata, requestKind)
	selected := make([]map[string]json.RawMessage, 0, len(segments))
	for index, segment := range segments {
		include := stage == PromptAuditContentStageContext
		if stage == PromptAuditContentStageUser {
			include = humanInputs[index]
		} else if stage == PromptAuditContentStageContext {
			include = !humanInputs[index]
		}
		if include {
			selected = append(selected, segment)
		}
	}
	if len(selected) == 0 {
		delete(fields, "segments")
	} else {
		fields["segments"], _ = common.Marshal(selected)
	}
	if stage == PromptAuditContentStageUser {
		delete(fields, "output")
	}
	return common.Marshal(fields)
}

func LoadPromptAuditContentStage(tx *gorm.DB, audit *PromptAudit, stage PromptAuditContentStage) error {
	if stage == PromptAuditContentStageRequest {
		if audit.ContentManifest == "" {
			return nil
		}
		var manifest promptAuditContentManifest
		if err := decodePromptAuditContentManifest(string(audit.ContentManifest), &manifest); err != nil {
			return err
		}
		audit.RawRequestBodyAvailable = manifest.RawRequestRef != ""
		if manifest.RawRequestRef == "" {
			return nil
		}
		body, err := readPromptAuditContent(tx, manifest.RawRequestRef, make(map[string][]byte), true)
		audit.RawRequestBody = body
		return err
	}
	if stage == PromptAuditContentStageBody {
		return LoadPromptAuditContent(tx, audit, false)
	}
	if audit.ContentManifest == "" {
		payload, err := filterLegacyPromptAuditPayloadStage(audit.ScanPayload, audit.RequestKind, stage)
		if err != nil {
			return err
		}
		audit.ScanPayload = payload
		return nil
	}
	var manifest promptAuditContentManifest
	if err := decodePromptAuditContentManifest(string(audit.ContentManifest), &manifest); err != nil {
		return err
	}
	if manifest.Version != 1 {
		return errors.New("unsupported prompt audit content version")
	}
	payload, err := loadPromptAuditPayloadStage(tx, manifest.Scan, make(map[string][]byte), audit.RequestKind, stage, true)
	if err != nil {
		return err
	}
	audit.ScanPayload = payload
	audit.ContentState = "hot"
	if audit.ContentEvicted {
		audit.ContentState = "imported"
	}
	audit.LegacyContent = manifest.LegacyFullRef != ""
	return nil
}

func LoadPromptAuditContent(tx *gorm.DB, audit *PromptAudit, work bool) error {
	if work && audit.ContentEvicted {
		return ErrPromptAuditContentUnavailable
	}
	if audit.ContentManifest == "" {
		return nil
	}
	var manifest promptAuditContentManifest
	if err := decodePromptAuditContentManifest(string(audit.ContentManifest), &manifest); err != nil {
		return err
	}
	if manifest.Version != 1 {
		return errors.New("unsupported prompt audit content version")
	}
	audit.RawRequestBodyAvailable = manifest.RawRequestRef != ""
	cache := make(map[string][]byte)
	raw, err := loadPromptAuditPayload(tx, manifest.Raw, cache, audit.Direction != "output", !work)
	if err != nil {
		return err
	}
	joined, output, _ := promptAuditPayloadText(raw)
	if audit.Direction == "output" {
		joined = output
	}
	if manifest.FullTextRef != "" && audit.Direction != "output" {
		text, readErr := readPromptAuditContent(tx, manifest.FullTextRef, cache, !work)
		if readErr != nil {
			return readErr
		}
		joined = string(text)
	}
	audit.FullPrompt = []byte(joined)
	audit.RawPayload = bytes.Clone(raw)
	audit.ContentSnapshot = raw
	if work {
		audit.ScanPayload, err = loadPromptAuditPayload(tx, manifest.Scan, cache, true, false)
		if err != nil {
			return err
		}
		if manifest.Snapshot != nil {
			audit.ContentSnapshot, err = loadPromptAuditPayload(tx, *manifest.Snapshot, cache, true, false)
			if err != nil {
				return err
			}
		} else {
			audit.ContentSnapshot = audit.ScanPayload
		}
	} else {
		audit.ScanPayload, err = loadPromptAuditPayload(tx, manifest.Scan, cache, audit.Direction != "output", true)
		if err != nil {
			return err
		}
	}
	if manifest.RawRequestRef != "" {
		audit.RawRequestBody, err = readPromptAuditContent(tx, manifest.RawRequestRef, cache, !work)
		if err != nil {
			return err
		}
	}
	audit.ContentState = "hot"
	if audit.ContentEvicted {
		audit.ContentState = "imported"
	}
	audit.LegacyContent = manifest.LegacyFullRef != ""
	return nil
}

// Replace only the work view at completion. The immutable original request/reply
// is retained independently, while a finite request-time policy may cap work.
func retainedPromptAuditContentUpdates(tx *gorm.DB, audit *PromptAudit, payload []byte, truncated bool) (map[string]any, error) {
	if audit.ContentManifest == "" {
		return map[string]any{"scan_payload": payload, "content_snapshot": payload, "scan_payload_truncated": truncated}, nil
	}
	var manifest promptAuditContentManifest
	if err := decodePromptAuditContentManifest(string(audit.ContentManifest), &manifest); err != nil {
		return nil, err
	}
	oldManifest, oldEvicted := string(audit.ContentManifest), audit.ContentEvicted
	copy := *audit
	copy.FullPrompt = nil
	copy.ScanPayload, copy.ContentSnapshot = payload, payload
	if err := persistPromptAuditContents(tx, &copy); err != nil {
		return nil, err
	}
	var updated promptAuditContentManifest
	if err := decodePromptAuditContentManifest(string(copy.ContentManifest), &updated); err != nil {
		return nil, err
	}
	manifest.Scan, manifest.Snapshot = updated.Scan, nil
	data, err := encodePromptAuditContentManifest(manifest)
	if err != nil {
		return nil, err
	}
	audit.ContentManifest = LongText(data)
	if err := applyPromptAuditContentRefDelta(tx, oldManifest, oldEvicted, string(data), false); err != nil {
		return nil, err
	}
	return map[string]any{"content_manifest": string(data), "scan_payload": nil, "content_snapshot": nil, "scan_payload_truncated": truncated, "archived_digest": ""}, nil
}

func BackfillPromptAuditContents(db *gorm.DB, batchSize int) (int64, error) {
	batchSize = min(max(batchSize, 1), 200)
	var rows []PromptAudit
	// Select identities first; each transaction reads only its own full body.
	if err := db.Select("id").Where("(content_manifest IS NULL OR content_manifest = '') AND (full_prompt IS NOT NULL OR scan_payload IS NOT NULL OR content_snapshot IS NOT NULL)").Order("id asc").Limit(batchSize).Find(&rows).Error; err != nil {
		return 0, err
	}
	var migrated int64
	for _, row := range rows {
		err := db.Transaction(func(tx *gorm.DB) error {
			var current PromptAudit
			if err := lockForUpdate(tx).Where("id = ?", row.ID).First(&current).Error; err != nil {
				return err
			}
			if current.ContentManifest != "" {
				return nil
			}
			if err := persistPromptAuditContents(tx, &current); err != nil {
				return err
			}
			if current.Direction == "output" {
				current.RedactedPreview = ""
			}
			if err := tx.Model(&PromptAudit{}).Where("id = ?", current.ID).Updates(map[string]any{"content_manifest": current.ContentManifest, "raw_request_body_available": current.RawRequestBodyAvailable, "prompt_length": current.PromptLength, "redacted_preview": current.RedactedPreview, "full_prompt": nil, "scan_payload": nil, "content_snapshot": nil, "archived_digest": ""}).Error; err != nil {
				return err
			}
			if err := applyPromptAuditContentRefDelta(tx, "", false, string(current.ContentManifest), false); err != nil {
				return err
			}
			migrated++
			return nil
		})
		if err != nil {
			return migrated, err
		}
	}
	return migrated, nil
}

func promptAuditReplyResponse(audit *PromptAudit, response *PromptAuditResponse) {
	if audit.Direction != "output" {
		return
	}
	payload := audit.ContentSnapshot
	if len(payload) == 0 {
		payload = audit.ScanPayload
	}
	joined, output, valid := promptAuditPayloadText(payload)
	if !valid {
		response.LegacyContent = audit.LegacyContent || len(audit.FullPrompt) > 0
		response.FullPrompt = nil
		response.FullPromptAvailable = false
		response.ScanPayload = nil
		return
	}
	response.LegacyContent = audit.LegacyContent || len(audit.FullPrompt) > 0 && string(audit.FullPrompt) != joined && string(audit.FullPrompt) != output
	response.FullPrompt = &output
	response.PromptLength = utf8.RuneCountInString(output)
	response.FullPromptAvailable = output != ""
	visiblePayload := audit.ScanPayload
	if audit.ContentManifest == "" || len(visiblePayload) == 0 {
		visiblePayload = payload
	}
	var fields map[string]json.RawMessage
	if common.Unmarshal(visiblePayload, &fields) == nil {
		delete(fields, "segments")
		if data, err := common.Marshal(fields); err == nil {
			text := string(data)
			response.ScanPayload = &text
		}
	}
}

func ensurePromptAuditStorageTables(db *gorm.DB) error {
	return db.AutoMigrate(&PromptAuditContent{}, &PromptAuditImportedContent{}, &PromptAuditArchive{}, &PromptAuditArchiveImport{}, &PromptAuditImportedRecord{}, &PromptAuditStorageState{})
}

func promptAuditStorageEnabled() bool { return prompt_audit_setting.GetSetting().SharedContentEnabled }

func validatePromptAuditHash(hash string) error {
	decoded, err := hex.DecodeString(hash)
	if err != nil || len(decoded) != sha256.Size {
		return fmt.Errorf("invalid content identity")
	}
	return nil
}
