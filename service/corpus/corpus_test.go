package corpus

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	return Config{Dir: filepath.Join(t.TempDir(), "corpus"), StoreMedia: true, MediaMaxBytes: 1024, MaxPackRawBytes: 1 << 20,
		MaxPackAge: time.Hour, MaxLocalBytes: 16 << 20, HotRetention: time.Hour, QueueCapacity: 8,
		MaxQueuedBytes: 4 << 20, FrameRawBytes: 1, MaxRecordsPerPack: 100}
}

func TestPackSortsSessionsDeduplicatesMediaAndReadsOneFrame(t *testing.T) {
	cfg := testConfig(t)
	ready := make(chan struct {
		meta  PackMeta
		index *PackIndex
	}, 1)
	cfg.OnPackReady = func(meta PackMeta, index *PackIndex) {
		ready <- struct {
			meta  PackMeta
			index *PackIndex
		}{meta, index}
	}
	spooler, err := New(cfg)
	require.NoError(t, err)
	payload := base64.StdEncoding.EncodeToString([]byte("same-image"))
	for _, record := range []*CorpusRecord{
		{RequestID: "late", SessionKey: "session-b", TS: 3, Model: "m", Messages: []map[string]any{{"role": "user", "content": "hello"}}, Response: Response{Content: "ok"}},
		{RequestID: "second", SessionKey: "session-a", TS: 2, Messages: []map[string]any{{"role": "user", "content": "data:image/png;base64," + payload}}},
		{RequestID: "first", SessionKey: "session-a", TS: 1, Messages: []map[string]any{{"role": "user", "content": "data:image/png;base64," + payload}}},
	} {
		require.NoError(t, spooler.Enqueue(record))
	}
	require.NoError(t, spooler.FlushAndClose())
	result := <-ready
	assert.Equal(t, 3, result.meta.RecordCount)
	assert.Equal(t, 1, result.meta.MediaCount)
	assert.Equal(t, 3, len(result.index.Frames))
	assert.Equal(t, "0", strings.Split(result.index.Records["first"], ":")[2])
	for _, pair := range [][2]string{{"first", "second"}, {"second", "late"}} {
		firstOffset, err := strconv.ParseInt(strings.Split(result.index.Records[pair[0]], ":")[0], 10, 64)
		require.NoError(t, err)
		secondOffset, err := strconv.ParseInt(strings.Split(result.index.Records[pair[1]], ":")[0], 10, 64)
		require.NoError(t, err)
		assert.Less(t, firstOffset, secondOffset)
	}

	reader := spooler.Reader
	for _, id := range []string{"first", "second", "late"} {
		record, err := reader.ReadRecord(result.meta.PackName, result.index.Records[id])
		require.NoError(t, err)
		assert.Equal(t, id, record.RequestID)
		if id != "late" {
			assert.Len(t, record.MediaRefs, 1)
			assert.NotContains(t, record.Messages[0]["content"], payload)
			assert.NotContains(t, record.Messages[0]["content"], "base64")
			assert.Equal(t, "media/"+record.MediaRefs[0].SHA256+".png", record.MediaRefs[0].Path)
		}
	}

	// A provider uploader may move a local pack to hot after remote transfer.
	readyPath := filepath.Join(cfg.Dir, "ready", result.meta.PackName)
	hotPath := filepath.Join(cfg.Dir, "hot", result.meta.PackName)
	require.NoError(t, os.Rename(readyPath, hotPath))
	record, err := reader.ReadRecord(result.meta.PackName, result.index.Records["second"])
	require.NoError(t, err)
	assert.Equal(t, "second", record.RequestID)

	// Verify physical tar member order keeps the data frame directly seekable.
	file, err := os.Open(hotPath)
	require.NoError(t, err)
	defer file.Close()
	header, err := tar.NewReader(file).Next()
	require.NoError(t, err)
	assert.Equal(t, dataFileName, header.Name)
	assert.Equal(t, int64(512), result.index.DataOffset)
}

func TestPendingRecordCanBeReadBeforeSQLPublicationAndAfterSealing(t *testing.T) {
	cfg := testConfig(t)
	publishing, release := make(chan struct{}), make(chan struct{})
	cfg.OnPackReady = func(PackMeta, *PackIndex) {
		close(publishing)
		<-release
	}
	spooler, err := New(cfg)
	require.NoError(t, err)
	// Close seals the accepted record and pauses before a host can attach refs.
	record := &CorpusRecord{RequestID: "waiting-for-pack-ref", RawRequestBody: []byte(`{"model":"example","messages":[]}`), AuditPayload: []byte(`{"version":1,"segments":[{"role":"user","text":"Check the formula"}]}`)}
	require.NoError(t, spooler.Enqueue(record))
	finished := make(chan error, 1)
	go func() { finished <- spooler.FlushAndClose() }()
	<-publishing
	staged, readErr := spooler.ReadPendingRecord(record.RequestID)
	// Always release the worker before a fatal assertion or test cleanup.
	close(release)
	require.NoError(t, <-finished)
	require.NoError(t, readErr)
	assert.Equal(t, record.RawRequestBody, staged.RawRequestBody)
	assert.Equal(t, record.AuditPayload, staged.AuditPayload)
	sealed, err := spooler.ReadPendingRecord(record.RequestID)
	require.NoError(t, err)
	assert.Equal(t, record.RawRequestBody, sealed.RawRequestBody)
	assert.Equal(t, record.AuditPayload, sealed.AuditPayload)
	_, err = spooler.ReadPendingRecord("unknown-request")
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestMediaOmissionAndDiskBudgetFuse(t *testing.T) {
	t.Run("store disabled strips payload", func(t *testing.T) {
		cfg := testConfig(t)
		cfg.StoreMedia = false
		cfg.MediaMaxBytes = 16
		type finalized struct {
			meta  PackMeta
			index *PackIndex
		}
		finished := make(chan finalized, 1)
		cfg.OnPackReady = func(meta PackMeta, index *PackIndex) { finished <- finalized{meta, index} }
		spooler, err := New(cfg)
		require.NoError(t, err)
		payload := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), 128))
		require.NoError(t, spooler.Enqueue(&CorpusRecord{RequestID: "omitted", Messages: []map[string]any{{"role": "user", "content": "data:application/pdf;base64," + payload}}}))
		require.NoError(t, spooler.FlushAndClose())
		assert.Equal(t, uint64(1), spooler.Stats().Stored)
		pack := <-finished
		meta, err := os.ReadFile(filepath.Join(cfg.Dir, "ready", strings.TrimSuffix(pack.meta.PackName, ".tar")+".meta.json"))
		require.NoError(t, err)
		var packMeta PackMeta
		require.NoError(t, common.Unmarshal(meta, &packMeta))
		assert.Equal(t, 0, packMeta.MediaCount)
		record, err := spooler.Reader.ReadRecord(pack.meta.PackName, pack.index.Records["omitted"])
		require.NoError(t, err)
		require.Len(t, record.MediaRefs, 1)
		assert.Equal(t, "storage_disabled", record.MediaRefs[0].OmittedReason)
		assert.Equal(t, int64(128), record.MediaRefs[0].Bytes)
		assert.NotContains(t, record.Messages[0]["content"], payload)
	})

	t.Run("oversized media is omitted with metadata", func(t *testing.T) {
		cfg := testConfig(t)
		cfg.MediaMaxBytes = 16
		finished := make(chan struct {
			meta  PackMeta
			index *PackIndex
		}, 1)
		cfg.OnPackReady = func(meta PackMeta, index *PackIndex) {
			finished <- struct {
				meta  PackMeta
				index *PackIndex
			}{meta, index}
		}
		spooler, err := New(cfg)
		require.NoError(t, err)
		payload := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("y"), 128))
		require.NoError(t, spooler.Enqueue(&CorpusRecord{RequestID: "oversized", Messages: []map[string]any{{"role": "user", "content": "data:application/pdf;base64," + payload}}}))
		require.NoError(t, spooler.FlushAndClose())
		pack := <-finished
		record, err := spooler.Reader.ReadRecord(pack.meta.PackName, pack.index.Records["oversized"])
		require.NoError(t, err)
		require.Len(t, record.MediaRefs, 1)
		assert.Equal(t, "media_too_large", record.MediaRefs[0].OmittedReason)
		assert.Equal(t, int64(128), record.MediaRefs[0].Bytes)
		assert.Equal(t, 0, pack.meta.MediaCount)
	})

	t.Run("budget prevents record persistence", func(t *testing.T) {
		cfg := testConfig(t)
		cfg.MaxLocalBytes = 1
		spooler, err := New(cfg)
		require.NoError(t, err)
		require.NoError(t, spooler.Enqueue(&CorpusRecord{RequestID: "over-budget", Messages: []map[string]any{{"role": "user", "content": "this record cannot fit"}}}))
		require.ErrorIs(t, spooler.FlushAndClose(), ErrDiskFull)
		stats := spooler.Stats()
		assert.Equal(t, uint64(1), stats.Accepted)
		assert.Equal(t, uint64(0), stats.Stored)
		assert.Equal(t, uint64(1), stats.Dropped)
		entries, err := os.ReadDir(filepath.Join(cfg.Dir, "ready"))
		require.NoError(t, err)
		assert.Empty(t, entries)
	})
}

func TestIncompleteJournalTailIsDiscardedDuringRecovery(t *testing.T) {
	cfg := testConfig(t)
	spoolDir := filepath.Join(cfg.Dir, "spool")
	packDir := filepath.Join(spoolDir, "corpus-2026-12-26-123456-012345abcdef")
	require.NoError(t, os.MkdirAll(filepath.Join(packDir, "media"), 0700))
	orphan := []byte("crashed before its record became durable")
	digest := sha256.Sum256(orphan)
	require.NoError(t, os.WriteFile(filepath.Join(packDir, "media", hex.EncodeToString(digest[:])+".bin"), orphan, 0600))
	line, err := common.Marshal(&CorpusRecord{RequestID: "durable", SessionKey: "session", TS: 1, Messages: []map[string]any{{"role": "user", "content": "saved"}}})
	require.NoError(t, err)
	line = append(line, '\n')
	journal := filepath.Join(packDir, "records.jsonl")
	file, err := os.OpenFile(journal, os.O_CREATE|os.O_WRONLY, 0600)
	require.NoError(t, err)
	_, err = file.Write(line)
	require.NoError(t, err)
	_, err = file.WriteString(`{"request_id":"truncated`)
	require.NoError(t, err)
	require.NoError(t, file.Close())

	var recovered struct {
		meta  PackMeta
		index *PackIndex
	}
	var spooler *Spooler
	var recoveredPending *CorpusRecord
	var pendingErr error
	published := make(chan struct{})
	startRecoveryRead := make(chan struct{})
	cfg.OnPackReady = func(meta PackMeta, index *PackIndex) {
		<-startRecoveryRead
		recoveredPending, pendingErr = spooler.ReadPendingRecord("durable")
		recovered = struct {
			meta  PackMeta
			index *PackIndex
		}{meta, index}
		close(published)
	}
	spooler, err = New(cfg)
	require.NoError(t, err)
	close(startRecoveryRead)
	require.NoError(t, spooler.FlushAndClose())
	<-published
	require.NoError(t, pendingErr)
	assert.Equal(t, "saved", recoveredPending.Messages[0]["content"])
	require.Equal(t, 1, recovered.meta.RecordCount)
	assert.Equal(t, 0, recovered.meta.MediaCount)
	record, err := spooler.Reader.ReadRecord(recovered.meta.PackName, recovered.index.Records["durable"])
	require.NoError(t, err)
	assert.Equal(t, "durable", record.RequestID)
}

func TestReaderRejectsOutOfRangeReference(t *testing.T) {
	reader, err := NewReader(t.TempDir())
	require.NoError(t, err)
	_, err = reader.ReadRecord("corpus-2026-12-26-123456-012345abcdef.tar", "0:100000000:0")
	assert.Error(t, err)
	assert.True(t, errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "reference"))
}
