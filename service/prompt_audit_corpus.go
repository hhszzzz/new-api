package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	corpuspack "github.com/QuantumNous/new-api/service/corpus"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/gin-gonic/gin"
)

type CorpusRecord struct {
	RequestID     string
	CreatedAt     int64
	CacheRevision uint64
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
		record.ScannedPrompt = mergePromptAuditCorpusPayload(record.ScannedPrompt, scanned)
	}
	c.Set(promptAuditPendingCorpusKey, record)
	if sink, ok := CurrentPromptAuditCorpusSink().(interface{ Stage(CorpusRecord) uint64 }); ok {
		record.CacheRevision = sink.Stage(record)
		c.Set(promptAuditPendingCorpusKey, record)
	}
}

func mergePromptAuditCorpusPayload(existing, incoming []byte) []byte {
	if len(existing) == 0 {
		return append([]byte(nil), incoming...)
	}
	var merged, next promptAuditPayload
	if common.Unmarshal(existing, &merged) != nil || common.Unmarshal(incoming, &next) != nil {
		return append([]byte(nil), incoming...)
	}
	if next.Version != 0 {
		merged.Version = next.Version
	}
	if len(next.Segments) > 0 {
		merged.Segments = next.Segments
	}
	if next.Direction == PromptAuditDirectionOutput || next.Output != "" {
		merged.Output = next.Output
	}
	if next.Direction == PromptAuditDirectionOutput || merged.Direction == "" {
		merged.Direction = next.Direction
		merged.CoverageComplete = next.CoverageComplete
	} else if next.Direction != "" && len(next.Segments) > 0 {
		merged.CoverageComplete = next.CoverageComplete
	}
	encoded, err := common.Marshal(merged)
	if err != nil {
		return append([]byte(nil), incoming...)
	}
	return encoded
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

type promptAuditCorpusSegmentMessageKey struct {
	role string
	text string
}

func compactPromptAuditCorpusPayload(payload []byte, messages []map[string]any) []byte {
	if len(payload) == 0 || len(messages) == 0 {
		return append([]byte(nil), payload...)
	}
	var display promptAuditPayload
	if common.Unmarshal(payload, &display) != nil || len(display.Segments) == 0 {
		return append([]byte(nil), payload...)
	}

	messageIndexes := make(map[promptAuditCorpusSegmentMessageKey][]int, len(messages))
	for index, message := range messages {
		role, roleOK := message["role"].(string)
		text, textOK := message["content"].(string)
		if !roleOK || !textOK || strings.Contains(text, "data:") {
			continue
		}
		key := promptAuditCorpusSegmentMessageKey{role: role, text: text}
		messageIndexes[key] = append(messageIndexes[key], index)
	}

	refs := make([]int, len(display.Segments))
	for index := range refs {
		refs[index] = -1
	}
	cursors := make(map[promptAuditCorpusSegmentMessageKey]int, len(messageIndexes))
	compacted := false
	for index := range display.Segments {
		segment := &display.Segments[index]
		if segment.Text == "" || strings.Contains(segment.Text, "data:") {
			continue
		}
		role := segment.Role
		if role == "" {
			role = string(segment.SourceScope())
		}
		key := promptAuditCorpusSegmentMessageKey{role: role, text: segment.Text}
		indexes := messageIndexes[key]
		cursor := cursors[key]
		if cursor >= len(indexes) {
			continue
		}
		refs[index] = indexes[cursor]
		cursors[key] = cursor + 1
		segment.Text = ""
		compacted = true
	}
	if !compacted {
		return append([]byte(nil), payload...)
	}
	display.SegmentMessageRefs = refs
	encoded, err := common.Marshal(display)
	if err != nil {
		return append([]byte(nil), payload...)
	}
	return encoded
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
	if audit == nil || stage == model.PromptAuditContentStageMetadata {
		return nil
	}
	if len(audit.FlaggedBody) > 0 && stage != model.PromptAuditContentStageRequest {
		return nil
	}
	if audit.CorpusPack == "" || audit.CorpusRef == "" {
		if sink, ok := CurrentPromptAuditCorpusSink().(interface {
			ReadPending(string) (CorpusRecord, error)
		}); ok && audit.RequestID != "" {
			record, err := sink.ReadPending(audit.RequestID)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err == nil {
				if stage == model.PromptAuditContentStageRequest {
					audit.RawRequestBody = append([]byte(nil), record.Record.RawRequestBody...)
					audit.RawRequestBodyAvailable = len(audit.RawRequestBody) > 0
				} else if err := projectPromptAuditCorpusContent(audit, promptAuditCorpusPayload(record.Record), stage); err != nil {
					return err
				}
				audit.ContentState = "hot"
				return nil
			}
		}
		// Older SQL snapshots have already been selected by the model layer. Only
		// the stored, non-inspected user view needs its presentation normalized.
		if audit.Status == model.PromptAuditStatusStored && stage == model.PromptAuditContentStageUser {
			return projectPromptAuditCorpusContent(audit, audit.ScanPayload, stage)
		}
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
		payload := promptAuditCorpusPayload(record.Record)
		if err := projectPromptAuditCorpusContent(audit, payload, stage); err != nil {
			return err
		}
	}
	audit.ContentState = "hot"
	return nil
}

func promptAuditCorpusPayload(record corpuspack.CorpusRecord) []byte {
	payload := record.AuditPayload
	var display promptAuditPayload
	if len(payload) > 0 {
		if common.Unmarshal(payload, &display) != nil {
			return payload
		}
	} else {
		var output string
		if content, ok := record.Response.Content.(string); ok {
			output = content
		} else if record.Response.Content != nil {
			encoded, err := common.Marshal(record.Response.Content)
			if err != nil {
				return nil
			}
			output = string(encoded)
		}
		display = promptAuditPayload{Version: 1, Output: output}
	}
	if len(display.SegmentMessageRefs) > 0 {
		if len(display.SegmentMessageRefs) == len(display.Segments) {
			for segmentIndex, messageIndex := range display.SegmentMessageRefs {
				if messageIndex < 0 || messageIndex >= len(record.Messages) || display.Segments[segmentIndex].Text != "" {
					continue
				}
				message := record.Messages[messageIndex]
				role, roleOK := message["role"].(string)
				text, textOK := message["content"].(string)
				segment := &display.Segments[segmentIndex]
				expectedRole := segment.Role
				if expectedRole == "" {
					expectedRole = string(segment.SourceScope())
				}
				if roleOK && textOK && role == expectedRole && !strings.Contains(text, "data:") {
					segment.Text = text
				}
			}
		}
		display.SegmentMessageRefs = nil
		encoded, err := common.Marshal(display)
		if err == nil {
			payload = encoded
		}
	}
	if len(display.Segments) == 0 {
		rawBodyParsed := false
		if len(record.RawRequestBody) > 0 {
			format := relaytypes.RelayFormat(record.Protocol)
			if format == "openai_chat" {
				format = relaytypes.RelayFormatOpenAI
			}
			if snapshot, err := PromptAuditSnapshotFromBody(format, "", record.RawRequestBody); err == nil {
				display.Segments = snapshot.OrderedSegments()
				rawBodyParsed = true
			}
		}
		if !rawBodyParsed && len(record.Messages) > 0 {
			body, err := common.Marshal(map[string]any{"messages": record.Messages})
			if err == nil {
				var request dto.GeneralOpenAIRequest
				if common.Unmarshal(body, &request) == nil {
					display.Segments = request.GetPromptAuditSnapshot().OrderedSegments()
				}
			}
		}
	}
	if len(payload) == 0 || len(display.Segments) > 0 {
		encoded, err := common.Marshal(display)
		if err == nil {
			return encoded
		}
	}
	return payload
}

// A corpus sample pairs input and output, and both audit rows reference it.
// Select the requested view here instead of returning that mixed sample as
// every stage. This only projects retained content; it never edits audit policy
// sources or the archived request.
func projectPromptAuditCorpusContent(audit *model.PromptAudit, payload []byte, stage model.PromptAuditContentStage) error {
	if len(payload) == 0 {
		return nil
	}
	var display promptAuditPayload
	if err := common.Unmarshal(payload, &display); err != nil {
		return err
	}
	snapshot := dto.PromptAuditSnapshot{Segments: display.Segments}
	if audit.Direction == PromptAuditDirectionOutput || stage == model.PromptAuditContentStageOutput {
		display.Segments = nil
		display.Direction = PromptAuditDirectionOutput
		audit.FullPrompt = []byte(display.Output)
	} else {
		display.Direction, display.Output = PromptAuditDirectionInput, ""
		if stage == model.PromptAuditContentStageBody {
			audit.FullPrompt = []byte(snapshot.Text())
		}
		if stage == model.PromptAuditContentStageUser {
			display.Segments = nil
			if audit.Status == model.PromptAuditStatusStored {
				question := dto.HumanPrompt(snapshot)
				if question != "" {
					display.Segments = []dto.PromptAuditSegment{{Role: "user", Scope: dto.PromptScopeUser, User: true, Text: question}}
					// Correct old previews in the opened detail response without a
					// database rewrite or a pack read for every row in the list.
					audit.RedactedPreview = promptAuditQuestionPreview(question)
				}
			} else {
				for _, segment := range snapshot.Segments {
					if segment.SourceScope() == dto.PromptScopeUser || (segment.SourceScope() == dto.PromptScopeTask && segment.User) {
						display.Segments = append(display.Segments, segment)
					}
				}
			}
		}
	}
	encoded, err := common.Marshal(display)
	if err != nil {
		return err
	}
	audit.ScanPayload = encoded
	return nil
}

func promptAuditQuestionPreview(question string) string {
	value := strings.TrimSpace(redactPromptAuditText(promptAuditReadableBlock(question)))
	runes := []rune(value)
	if len(runes) > promptAuditPreviewSourceRunes {
		return string(runes[:promptAuditPreviewSourceRunes]) + "…"
	}
	return value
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
