package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	corpuspack "github.com/QuantumNous/new-api/service/corpus"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"gorm.io/gorm"
)

type promptAuditCorpusAdapter struct {
	spooler     *corpuspack.Spooler
	queue       chan CorpusRecord
	done        chan struct{}
	mu          sync.RWMutex
	closed      bool
	recentMu    sync.RWMutex
	recent      map[string]recentCorpusRecord
	recentOrder []string
	recentBytes int64
	revision    uint64
	queued      map[string]uint64
}

type recentCorpusRecord struct {
	revision uint64
	record   corpuspack.CorpusRecord
}

const (
	promptAuditRecentCorpusMaxBytes   = 32 << 20
	promptAuditRecentCorpusMaxRecords = 512
)

func newPromptAuditCorpusAdapter(spooler *corpuspack.Spooler) *promptAuditCorpusAdapter {
	adapter := &promptAuditCorpusAdapter{
		spooler: spooler, queue: make(chan CorpusRecord, 128), done: make(chan struct{}),
		recent: make(map[string]recentCorpusRecord), queued: make(map[string]uint64),
	}
	go adapter.run()
	return adapter
}

func (adapter *promptAuditCorpusAdapter) Enqueue(record CorpusRecord) bool {
	adapter.mu.RLock()
	defer adapter.mu.RUnlock()
	if adapter.closed {
		return false
	}
	select {
	case adapter.queue <- record:
		return true
	default:
		return false
	}
}

func (adapter *promptAuditCorpusAdapter) ReadRecord(pack, ref string) (CorpusRecord, error) {
	record, err := adapter.spooler.ReadRecord(pack, ref)
	if errors.Is(err, os.ErrNotExist) {
		return CorpusRecord{}, ErrCorpusRecordCold
	}
	if err != nil {
		return CorpusRecord{}, err
	}
	return CorpusRecord{RequestID: record.RequestID, Record: *record}, nil
}

// Stage keeps a bounded copy of an active request so authorized detail views
// can read its snapshot before the upstream call ends and the pack is sealed.
func (adapter *promptAuditCorpusAdapter) Stage(record CorpusRecord) uint64 {
	if record.RequestID == "" {
		return 0
	}
	packed := corpusRecordForStorage(record, false)
	bytes := corpusRecordCacheSize(packed)
	if bytes > promptAuditRecentCorpusMaxBytes {
		adapter.recentMu.Lock()
		adapter.removeRecentRecord(record.RequestID)
		adapter.recentMu.Unlock()
		return 0
	}
	adapter.recentMu.Lock()
	adapter.removeRecentRecord(record.RequestID)
	for adapter.recentBytes+bytes > promptAuditRecentCorpusMaxBytes || len(adapter.recent) >= promptAuditRecentCorpusMaxRecords {
		if len(adapter.recentOrder) == 0 {
			adapter.recentMu.Unlock()
			return 0
		}
		oldest := adapter.recentOrder[0]
		adapter.recentOrder = adapter.recentOrder[1:]
		adapter.recentBytes -= corpusRecordCacheSize(adapter.recent[oldest].record)
		delete(adapter.recent, oldest)
	}
	adapter.revision++
	adapter.recent[record.RequestID] = recentCorpusRecord{revision: adapter.revision, record: packed}
	adapter.recentOrder = append(adapter.recentOrder, record.RequestID)
	adapter.recentBytes += bytes
	revision := adapter.revision
	adapter.recentMu.Unlock()
	return revision
}

func (adapter *promptAuditCorpusAdapter) removeRecentRecord(requestID string) {
	if previous, exists := adapter.recent[requestID]; exists {
		adapter.recentBytes -= corpusRecordCacheSize(previous.record)
		delete(adapter.recent, requestID)
		for index, cachedID := range adapter.recentOrder {
			if cachedID == requestID {
				adapter.recentOrder = append(adapter.recentOrder[:index], adapter.recentOrder[index+1:]...)
				break
			}
		}
	}
}

func corpusRecordCacheSize(record corpuspack.CorpusRecord) int64 {
	bytes := len(record.RawRequestBody) + len(record.AuditPayload)
	if output, ok := record.Response.Content.(string); ok {
		bytes += len(output)
	}
	for _, message := range record.Messages {
		if content, ok := message["content"].(string); ok {
			bytes += len(content)
		}
	}
	return int64(2 * bytes)
}

func (adapter *promptAuditCorpusAdapter) ReadPending(requestID string) (CorpusRecord, error) {
	adapter.recentMu.RLock()
	record, exists := adapter.recent[requestID]
	adapter.recentMu.RUnlock()
	if exists {
		return CorpusRecord{RequestID: record.record.RequestID, Record: record.record}, nil
	}
	stored, err := adapter.spooler.ReadPendingRecord(requestID)
	if err != nil {
		return CorpusRecord{}, err
	}
	return CorpusRecord{RequestID: stored.RequestID, Record: *stored}, nil
}

func (adapter *promptAuditCorpusAdapter) Stats(ctx context.Context) (CorpusSinkStats, error) {
	if err := ctx.Err(); err != nil {
		return CorpusSinkStats{}, err
	}
	stats, err := adapter.spooler.StorageStats()
	if err != nil {
		return CorpusSinkStats{}, err
	}
	return CorpusSinkStats{
		LocalBufferBytes: stats.LocalBufferBytes, HotPackageBytes: stats.HotPackageBytes,
		PendingUploadPackages: stats.PendingUploadPackages, MaxLocalBytes: stats.MaxLocalBytes,
	}, nil
}

func (adapter *promptAuditCorpusAdapter) run() {
	defer close(adapter.done)
	for record := range adapter.queue {
		packed := corpusRecordForStorage(record, true)
		adapter.recentMu.Lock()
		if record.CacheRevision != 0 {
			adapter.queued[record.RequestID] = record.CacheRevision
		}
		adapter.recentMu.Unlock()
		if err := adapter.spooler.Enqueue(&packed); err != nil {
			adapter.recentMu.Lock()
			if adapter.queued[record.RequestID] == record.CacheRevision {
				delete(adapter.queued, record.RequestID)
			}
			adapter.recentMu.Unlock()
			common.SysError(common.LogText("prompt audit corpus enqueue failed: %v", err))
		}
	}
}

func corpusRecordForStorage(record CorpusRecord, includeSource bool) corpuspack.CorpusRecord {
	messages := corpusMessages(record.Request.Snapshot)
	packed := corpuspack.CorpusRecord{
		RequestID: record.RequestID, SessionKey: record.Request.SessionKey,
		TS: record.CreatedAt * 1000, Model: record.Request.Model, Protocol: record.Request.Protocol,
		Messages: messages, RawRequestBody: append([]byte(nil), record.Request.RawRequestBody...),
		AuditPayload: compactPromptAuditCorpusPayload(record.ScannedPrompt, messages), Audit: corpusAudit(record.Audit),
		Response: corpuspack.Response{Content: record.Request.Output},
	}
	if record.UserID > 0 {
		digest := sha256.Sum256([]byte(strconv.Itoa(record.UserID)))
		packed.UserHash = hex.EncodeToString(digest[:])
	}
	if includeSource && len(packed.RawRequestBody) > 0 {
		var source any
		if common.Unmarshal(packed.RawRequestBody, &source) == nil {
			packed.SourceRequest = source
		}
	}
	return packed
}

func (adapter *promptAuditCorpusAdapter) Close() error {
	adapter.mu.Lock()
	if !adapter.closed {
		adapter.closed = true
		close(adapter.queue)
	}
	adapter.mu.Unlock()
	<-adapter.done
	return adapter.spooler.FlushAndClose()
}

func configurePromptAuditCorpus(settings prompt_audit_setting.PromptAuditSetting) error {
	if !settings.CorpusEnabled {
		return nil
	}
	if existing := CurrentPromptAuditCorpusSink(); existing != nil {
		return nil
	}
	config := corpuspack.ConfigFromSettings(settings)
	var adapter *promptAuditCorpusAdapter
	config.OnPackReady = func(meta corpuspack.PackMeta, index *corpuspack.PackIndex) {
		if index == nil || len(index.Records) == 0 {
			return
		}
		requestIDs := make([]string, 0, len(index.Records))
		for requestID := range index.Records {
			requestIDs = append(requestIDs, requestID)
		}
		slices.Sort(requestIDs)
		var err error
		databaseUpdated := false
		if model.DB != nil {
			err = model.DB.Transaction(func(tx *gorm.DB) error {
				const batchSize = 100
				for start := 0; start < len(requestIDs); start += batchSize {
					batch := requestIDs[start:min(start+batchSize, len(requestIDs))]
					var expression strings.Builder
					expression.WriteString("CASE request_id ")
					args := make([]any, 0, len(batch)*2)
					for _, requestID := range batch {
						expression.WriteString("WHEN ? THEN ? ")
						args = append(args, requestID, index.Records[requestID])
					}
					expression.WriteString("ELSE corpus_ref END")
					if err := tx.Model(&model.PromptAudit{}).Where("request_id IN ?", batch).Updates(map[string]any{
						"corpus_pack": meta.PackName,
						"corpus_ref":  gorm.Expr(expression.String(), args...),
					}).Error; err != nil {
						return fmt.Errorf("update corpus refs for batch starting at %s: %w", batch[0], err)
					}
				}
				return nil
			})
			databaseUpdated = err == nil
		}
		if adapter != nil && databaseUpdated {
			adapter.releasePackedRecords(index)
		}
		if err != nil {
			logger.LogError(nil, fmt.Sprintf("prompt audit corpus reference update failed: %v", err))
		}
	}
	spooler, err := corpuspack.New(config)
	if err != nil {
		return err
	}
	adapter = newPromptAuditCorpusAdapter(spooler)
	setPromptAuditCorpusSink(adapter)
	return nil
}

func (adapter *promptAuditCorpusAdapter) releasePackedRecords(index *corpuspack.PackIndex) {
	if index == nil || len(index.Records) == 0 {
		return
	}
	adapter.recentMu.Lock()
	defer adapter.recentMu.Unlock()
	for requestID := range index.Records {
		revision, queued := adapter.queued[requestID]
		if !queued {
			continue
		}
		delete(adapter.queued, requestID)
		cached, exists := adapter.recent[requestID]
		if !exists || cached.revision != revision {
			continue
		}
		adapter.recentBytes -= corpusRecordCacheSize(cached.record)
		delete(adapter.recent, requestID)
		for position, cachedID := range adapter.recentOrder {
			if cachedID == requestID {
				adapter.recentOrder = append(adapter.recentOrder[:position], adapter.recentOrder[position+1:]...)
				break
			}
		}
	}
}

func StartPromptAuditCorpusManager() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var mu sync.Mutex
	lastConfig := ""
	reconcile := func() {
		settings := prompt_audit_setting.GetSetting()
		config := strings.Join([]string{
			strconv.FormatBool(settings.CorpusEnabled), settings.CorpusDir,
			strconv.FormatBool(settings.CorpusStoreMedia), strconv.Itoa(settings.CorpusMediaMaxMB),
			strconv.Itoa(settings.CorpusPackMaxMB), strconv.Itoa(settings.CorpusPackMaxHours),
			strconv.Itoa(settings.CorpusMaxLocalGB), strconv.Itoa(settings.CorpusHotRetentionHours),
		}, "|")
		mu.Lock()
		defer mu.Unlock()
		if config == lastConfig {
			return
		}
		if err := stopPromptAuditCorpus(); err != nil {
			common.SysError(common.LogText("failed to close prompt audit corpus spooler: %v", err))
		}
		if settings.CorpusEnabled {
			if err := configurePromptAuditCorpus(settings); err != nil {
				common.SysError(common.LogText("failed to start prompt audit corpus spooler: %v", err))
				return
			}
		}
		lastConfig = config
	}
	reconcile()
	go func() {
		defer close(done)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				reconcile()
			}
		}
	}()
	return func() {
		cancel()
		<-done
		mu.Lock()
		defer mu.Unlock()
		if err := stopPromptAuditCorpus(); err != nil {
			common.SysError(common.LogText("failed to close prompt audit corpus spooler: %v", err))
		}
	}
}

func stopPromptAuditCorpus() error {
	sink, ok := CurrentPromptAuditCorpusSink().(*promptAuditCorpusAdapter)
	if !ok {
		return nil
	}
	setPromptAuditCorpusSink(nil)
	return sink.Close()
}
