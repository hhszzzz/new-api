package service

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	corpuspack "github.com/QuantumNous/new-api/service/corpus"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/gin-gonic/gin"
)

type CorpusRecord struct {
	RequestID     string
	CreatedAt     int64
	Request       PromptAuditRequest
	ScannedPrompt []byte
	UserID        int
	Audit         corpusAuditMetadata
	Record        corpuspack.CorpusRecord
}

type corpusAuditMetadata struct {
	Decision   string
	Action     string
	Scores     string
	Categories string
}

type CorpusSink interface {
	Enqueue(record CorpusRecord) bool
	ReadRecord(pack, ref string) (CorpusRecord, error)
}

type CorpusSinkStats struct {
	LocalBufferBytes      int64 `json:"local_buffer_bytes"`
	HotPackageBytes       int64 `json:"hot_package_bytes"`
	PendingUploadPackages int64 `json:"pending_upload_packages"`
	MaxLocalBytes         int64 `json:"corpus_max_local_bytes"`
}

type CorpusSinkStatsProvider interface {
	Stats(context.Context) (CorpusSinkStats, error)
}

type corpusSinkHolder struct {
	sink CorpusSink
}

var promptAuditCorpusSink atomic.Pointer[corpusSinkHolder]

func setPromptAuditCorpusSink(sink CorpusSink) {
	if sink == nil {
		promptAuditCorpusSink.Store(nil)
		return
	}
	promptAuditCorpusSink.Store(&corpusSinkHolder{sink: sink})
}

func CurrentPromptAuditCorpusSink() CorpusSink {
	holder := promptAuditCorpusSink.Load()
	if holder == nil {
		return nil
	}
	return holder.sink
}

var ErrCorpusRecordCold = errors.New("prompt audit corpus record is in cold storage")

func enqueuePromptAuditCorpus(c *gin.Context, audit *model.PromptAudit, request PromptAuditRequest, scanned []byte) {
	if c == nil || audit == nil || CurrentPromptAuditCorpusSink() == nil || audit.RequestID == "" {
		return
	}
	if audit.CreatedAt == 0 {
		audit.CreatedAt = common.GetTimestamp()
	}
	audit.RawRequestBodyAvailable = len(request.RawRequestBody) > 0
	var record CorpusRecord
	if value, exists := c.Get(promptAuditPendingCorpusKey); exists {
		record, _ = value.(CorpusRecord)
	}
	if record.RequestID == "" {
		record.RequestID = audit.RequestID
		record.UserID = audit.UserID
		record.Request = clonePromptAuditRequestForCorpus(request)
	}
	if request.Direction == PromptAuditDirectionOutput || audit.Direction == PromptAuditDirectionOutput {
		record.Request.Snapshot = clonePromptAuditRequestForCorpus(request).Snapshot
		record.Request.Direction = PromptAuditDirectionOutput
		record.Request.Output = request.Output
		record.Request.DeliveryStatus = request.DeliveryStatus
		record.Request.CoverageComplete = request.CoverageComplete
	} else {
		record.Request = clonePromptAuditRequestForCorpus(request)
	}
	if audit.Decision != "" || audit.Action != "" {
		record.Audit = corpusAuditMetadata{Decision: audit.Decision, Action: audit.Action, Scores: audit.Scores, Categories: audit.Categories}
	}
	record.RequestID = audit.RequestID
	record.CreatedAt = audit.CreatedAt
	record.UserID = audit.UserID
	if len(scanned) > 0 {
		record.ScannedPrompt = append([]byte(nil), scanned...)
	}
	c.Set(promptAuditPendingCorpusKey, record)
}

func clonePromptAuditRequestForCorpus(request PromptAuditRequest) PromptAuditRequest {
	cloneSnapshot := func(snapshot dto.PromptAuditSnapshot) dto.PromptAuditSnapshot {
		snapshot.Segments = append([]dto.PromptAuditSegment(nil), snapshot.Segments...)
		for index := range snapshot.Segments {
			snapshot.Segments[index].GroupingTexts = append([]string(nil), snapshot.Segments[index].GroupingTexts...)
		}
		return snapshot
	}
	request.Snapshot = cloneSnapshot(request.Snapshot)
	request.RawRequestBody = append([]byte(nil), request.RawRequestBody...)
	if request.OriginalSnapshot != nil {
		snapshot := cloneSnapshot(*request.OriginalSnapshot)
		request.OriginalSnapshot = &snapshot
	}
	return request
}

const promptAuditPendingCorpusKey = "prompt_audit_pending_corpus_record"

func corpusMessages(snapshot dto.PromptAuditSnapshot) []map[string]any {
	segments := snapshot.OrderedSegments()
	messages := make([]map[string]any, 0, len(segments))
	for _, segment := range segments {
		role := segment.Role
		if role == "" {
			role = string(segment.SourceScope())
		}
		messages = append(messages, map[string]any{"role": role, "content": segment.Text})
	}
	return messages
}

func corpusAudit(audit corpusAuditMetadata) corpuspack.Audit {
	var scores map[string]float64
	if audit.Scores != "" {
		_ = common.UnmarshalJsonStr(audit.Scores, &scores)
	}
	var categories []string
	if audit.Categories != "" {
		_ = common.UnmarshalJsonStr(audit.Categories, &categories)
	}
	return corpuspack.Audit{Decision: audit.Decision, Action: audit.Action, Scores: scores, Categories: categories}
}

// FinalizePromptAuditCorpus sends one assembled request sample to the bounded
// adapter queue. Record construction and disk I/O happen on its worker.
func FinalizePromptAuditCorpus(c *gin.Context) {
	if c == nil {
		return
	}
	value, exists := c.Get(promptAuditPendingCorpusKey)
	if !exists || value == nil {
		return
	}
	c.Set(promptAuditPendingCorpusKey, nil)
	record, ok := value.(CorpusRecord)
	if !ok || record.RequestID == "" {
		return
	}
	sink := CurrentPromptAuditCorpusSink()
	if sink == nil {
		return
	}
	if !sink.Enqueue(record) {
		logger.LogWarn(c, "prompt audit corpus queue is full")
	}
}

func ResolvePromptAuditCorpusContent(audit *model.PromptAudit, stage model.PromptAuditContentStage) error {
	if audit == nil || stage == model.PromptAuditContentStageMetadata || audit.CorpusPack == "" || audit.CorpusRef == "" {
		return nil
	}
	if len(audit.FlaggedBody) > 0 && stage != model.PromptAuditContentStageRequest {
		return nil
	}
	sink := CurrentPromptAuditCorpusSink()
	if sink == nil {
		audit.ContentState = "cold_archived"
		return nil
	}
	record, err := sink.ReadRecord(audit.CorpusPack, audit.CorpusRef)
	if errors.Is(err, ErrCorpusRecordCold) {
		audit.ContentState = "cold_archived"
		return nil
	}
	if err != nil {
		return err
	}
	if stage == model.PromptAuditContentStageRequest {
		audit.RawRequestBody = append([]byte(nil), record.Record.RawRequestBody...)
		audit.RawRequestBodyAvailable = len(record.Record.RawRequestBody) > 0
	} else if len(audit.FlaggedBody) == 0 {
		payload := record.Record.AuditPayload
		if len(payload) == 0 {
			payload, _ = common.Marshal(record.Record.Messages)
		}
		audit.ScanPayload = append([]byte(nil), payload...)
	}
	audit.ContentState = "hot"
	return nil
}

func GetPromptAuditStorageCorpusStats(ctx context.Context) (CorpusSinkStats, error) {
	maxLocalBytes := int64(prompt_audit_setting.GetSetting().CorpusMaxLocalGB) << 30
	sink := CurrentPromptAuditCorpusSink()
	if sink == nil {
		return CorpusSinkStats{MaxLocalBytes: maxLocalBytes}, nil
	}
	provider, ok := sink.(CorpusSinkStatsProvider)
	if !ok {
		return CorpusSinkStats{MaxLocalBytes: maxLocalBytes}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return provider.Stats(ctx)
}

func GetPromptAuditStorageStats(ctx context.Context) (model.PromptAuditStorageStats, error) {
	stats, err := model.GetPromptAuditStorageStats(model.DB)
	if err != nil {
		return stats, err
	}
	corpus, err := GetPromptAuditStorageCorpusStats(ctx)
	if err != nil {
		return stats, err
	}
	stats.CorpusBufferBytes = corpus.LocalBufferBytes
	stats.CorpusHotBytes = corpus.HotPackageBytes
	stats.PendingCorpusPacks = corpus.PendingUploadPackages
	stats.CorpusMaxLocalBytes = corpus.MaxLocalBytes
	return stats, nil
}
