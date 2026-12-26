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
	spooler *corpuspack.Spooler
	queue   chan CorpusRecord
	done    chan struct{}
	mu      sync.RWMutex
	closed  bool
}

func newPromptAuditCorpusAdapter(spooler *corpuspack.Spooler) *promptAuditCorpusAdapter {
	adapter := &promptAuditCorpusAdapter{spooler: spooler, queue: make(chan CorpusRecord, 128), done: make(chan struct{})}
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
		packed := corpuspack.CorpusRecord{
			RequestID: record.RequestID, SessionKey: record.Request.SessionKey,
			TS: record.CreatedAt * 1000, Model: record.Request.Model, Protocol: record.Request.Protocol,
			Messages: corpusMessages(record.Request.Snapshot), RawRequestBody: append([]byte(nil), record.Request.RawRequestBody...),
			AuditPayload: append([]byte(nil), record.ScannedPrompt...), Audit: corpusAudit(record.Audit),
			Response: corpuspack.Response{Content: record.Request.Output},
		}
		if record.UserID > 0 {
			digest := sha256.Sum256([]byte(strconv.Itoa(record.UserID)))
			packed.UserHash = hex.EncodeToString(digest[:])
		}
		if len(packed.RawRequestBody) > 0 {
			var source any
			if common.Unmarshal(packed.RawRequestBody, &source) == nil {
				packed.SourceRequest = source
			}
		}
		if err := adapter.spooler.Enqueue(&packed); err != nil {
			common.SysError(common.LogText("prompt audit corpus enqueue failed: %v", err))
		}
	}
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
	config.OnPackReady = func(meta corpuspack.PackMeta, index *corpuspack.PackIndex) {
		if index == nil || len(index.Records) == 0 || model.DB == nil {
			return
		}
		requestIDs := make([]string, 0, len(index.Records))
		for requestID := range index.Records {
			requestIDs = append(requestIDs, requestID)
		}
		slices.Sort(requestIDs)
		err := model.DB.Transaction(func(tx *gorm.DB) error {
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
		if err != nil {
			logger.LogError(nil, fmt.Sprintf("prompt audit corpus reference update failed: %v", err))
		}
	}
	spooler, err := corpuspack.New(config)
	if err != nil {
		return err
	}
	setPromptAuditCorpusSink(newPromptAuditCorpusAdapter(spooler))
	return nil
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
