package model

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"

	"gorm.io/gorm"
)

type PromptAuditStatus string

const (
	PromptAuditStatusQueued     PromptAuditStatus = "queued"
	PromptAuditStatusProcessing PromptAuditStatus = "processing"
	PromptAuditStatusRetry      PromptAuditStatus = "retry"
	PromptAuditStatusDone       PromptAuditStatus = "done"
	PromptAuditStatusFailed     PromptAuditStatus = "failed"
	// PromptAuditStatusStored records a request that was kept without being
	// inspected, because no gate ran for it. It carries no verdict, and the
	// worker never claims it: only queued and retry rows are work items.
	PromptAuditStatusStored PromptAuditStatus = "stored"
)

var (
	ErrPromptAuditNotFound       = errors.New("prompt audit not found")
	ErrPromptAuditActive         = errors.New("active prompt audit cannot be deleted")
	ErrPromptAuditNotRetryable   = errors.New("prompt audit is not retryable")
	ErrPromptAuditNotReviewable  = errors.New("active prompt audit cannot be reviewed")
	ErrPromptAuditPayloadMissing = errors.New("full prompt is unavailable or truncated and cannot be retried safely")
	ErrPromptAuditDeleteChanged  = errors.New("prompt audit deletion candidates changed; preview again")
)

// PromptAudit is both the durable async work item and the final audit event.
// ScanPayload stays complete while queued and is retained according to the
// request's storage policy on completion. Content is restricted to authorized review.
//
// Ip, UserAgent, Method, RequestPath, Origin and Referer capture the client once,
// when the row is created; the async worker must never rewrite them. Their widths
// mirror AuditLog and are enforced by clampPromptAuditColumn, because MySQL and
// PostgreSQL reject an over-long or non-UTF-8 value and the failed insert would
// drop the whole audit row. TokenName, ModelName and GenerationID are clamped in
// the same pass for the same reason: a long administrator-chosen token name, a
// client-supplied model name or an upstream response id would drop every row
// carrying it.
type PromptAudit struct {
	InspectionType       string            `json:"inspection_type" gorm:"type:varchar(16)"`
	WordlistID           string            `json:"wordlist_id" gorm:"type:varchar(32)"`
	WordlistName         string            `json:"wordlist_name" gorm:"type:varchar(128)"`
	WordlistVersion      string            `json:"wordlist_version" gorm:"type:varchar(64)"`
	MatchedScope         string            `json:"matched_scope" gorm:"type:varchar(32)"`
	InspectedScopes      string            `json:"-" gorm:"type:text"`
	ID                   int64             `json:"id" gorm:"primaryKey;index:idx_prompt_audit_claim_retry,priority:3;index:idx_prompt_audit_claim_lease,priority:3;index:idx_prompt_audit_evicted_id,priority:2;index:idx_prompt_audit_created_id,priority:2;index:idx_prompt_audit_user_id,priority:2"`
	RequestID            string            `json:"request_id" gorm:"type:varchar(64);index:idx_prompt_audit_request_id"`
	UserID               int               `json:"user_id" gorm:"index:idx_prompt_audit_user_id,priority:1"`
	TokenID              int               `json:"token_id"`
	TokenName            string            `json:"token_name" gorm:"type:varchar(255)"`
	Username             string            `json:"username" gorm:"type:varchar(64)"`
	GroupName            string            `json:"group" gorm:"type:varchar(64)"`
	Protocol             string            `json:"protocol" gorm:"type:varchar(64)"`
	ModelName            string            `json:"model" gorm:"type:varchar(255)"`
	Stage                string            `json:"stage" gorm:"type:varchar(32)"`
	Direction            string            `json:"direction" gorm:"type:varchar(16)"`
	GenerationID         string            `json:"generation_id" gorm:"type:varchar(128)"`
	DeliveryStatus       string            `json:"delivery_status" gorm:"type:varchar(32)"`
	CoverageComplete     bool              `json:"coverage_complete"`
	ConfigVersion        string            `json:"config_version" gorm:"type:varchar(64)"`
	ExecutionMode        string            `json:"execution_mode" gorm:"type:varchar(32)"`
	Status               PromptAuditStatus `json:"status" gorm:"type:varchar(32);index:idx_prompt_audit_claim_retry,priority:1;index:idx_prompt_audit_claim_lease,priority:1"`
	PromptHash           string            `json:"prompt_hash" gorm:"type:varchar(64)"`
	GroupKey             string            `json:"group_key" gorm:"type:varchar(64);index:idx_prompt_audit_group_key"`
	SessionKey           string            `json:"session_key" gorm:"type:varchar(64);index:idx_prompt_audit_session_key"`
	RequestKind          string            `json:"request_kind" gorm:"type:varchar(32)"`
	PromptLength         int               `json:"prompt_length"`
	SegmentCount         int               `json:"segment_count"`
	ChunkCount           int               `json:"chunk_count"`
	FullPrompt           []byte            `json:"-"`
	FullPromptTruncated  bool              `json:"full_prompt_truncated"`
	RedactedPreview      string            `json:"redacted_preview" gorm:"type:varchar(512)"`
	ScanPayload          []byte            `json:"-"`
	ScanPayloadTruncated bool              `json:"scan_payload_truncated"`
	ContentSnapshot      []byte            `json:"-"`
	ContentManifest      LongText          `json:"-"`
	// WorkPayload is temporary compressed input for durable async work. It is
	// deleted as soon as the verdict is committed. Long-term L2 content belongs
	// in FlaggedBody, which is bounded and scrubbed before persistence.
	WorkPayload             []byte `json:"-"`
	FlaggedBody             []byte `json:"-"`
	FlaggedBodyTruncated    bool   `json:"flagged_body_truncated"`
	CorpusPack              string `json:"corpus_pack,omitempty" gorm:"type:varchar(128)"`
	CorpusRef               string `json:"corpus_ref,omitempty" gorm:"type:varchar(128)"`
	ContentEvicted          bool   `json:"-" gorm:"index:idx_prompt_audit_evicted_id,priority:1"`
	ArchivedDigest          string `json:"-" gorm:"type:varchar(64)"`
	ArchivedAt              int64  `json:"-"`
	ArchivedBundleID        string `json:"-" gorm:"type:varchar(64);index:idx_prompt_audit_archived_bundle_id"`
	RawRequestBodyAvailable bool   `json:"-"`
	RawRequestBody          []byte `json:"-" gorm:"-"`
	CompactContent          bool   `json:"-" gorm:"-"`
	RawPayload              []byte `json:"-" gorm:"-"`
	ContentState            string `json:"-" gorm:"-"`
	LegacyContent           bool   `json:"-" gorm:"-"`
	PolicyCategories        string `json:"-" gorm:"type:text"`
	PolicySnapshot          string `json:"-" gorm:"type:text"`
	Safety                  string `json:"safety" gorm:"type:varchar(32)"`
	Refusal                 string `json:"refusal" gorm:"type:varchar(16)"`
	Decision                string `json:"decision" gorm:"type:varchar(32)"`
	Action                  string `json:"action" gorm:"type:varchar(32)"`
	WouldAction             string `json:"would_action" gorm:"type:varchar(32)"`
	Categories              string `json:"-" gorm:"type:text"`
	UnknownCategories       string `json:"-" gorm:"type:text"`
	EndpointID              string `json:"endpoint_id" gorm:"type:varchar(128)"`
	EndpointModel           string `json:"endpoint_model" gorm:"type:varchar(255)"`
	ReviewStatus            string `json:"review_status" gorm:"type:varchar(32)"`
	ReviewDecision          string `json:"review_decision" gorm:"type:varchar(16)"`
	ReviewCodes             string `json:"-" gorm:"type:text"`
	// Scores holds the raw model probabilities a verdict was derived from, keyed
	// by category. It is stored as JSON and is the record an operator retunes
	// node thresholds against.
	Scores             string `json:"-" gorm:"type:text"`
	ReviewReason       string `json:"review_reason" gorm:"type:varchar(512)"`
	ReviewerEndpointID string `json:"reviewer_endpoint_id" gorm:"type:varchar(128)"`
	HumanReview        string `json:"human_review" gorm:"type:varchar(32)"`
	HumanReviewReason  string `json:"human_review_reason" gorm:"type:varchar(512)"`
	ReviewedBy         int    `json:"reviewed_by"`
	ReviewerName       string `json:"reviewer_name" gorm:"type:varchar(255)"`
	ReviewedAt         int64  `json:"reviewed_at"`
	LatencyMS          int64  `json:"latency_ms"`
	Attempts           int    `json:"attempts"`
	MaxAttempts        int    `json:"max_attempts"`
	NextAttemptAt      int64  `json:"next_attempt_at" gorm:"index:idx_prompt_audit_claim_retry,priority:2"`
	LeaseOwner         string `json:"-" gorm:"type:varchar(128)"`
	LeaseUntil         int64  `json:"-" gorm:"index:idx_prompt_audit_claim_lease,priority:2"`
	ErrorCode          string `json:"error_code" gorm:"type:varchar(64)"`
	Ip                 string `json:"ip" gorm:"type:varchar(64)"`
	UserAgent          string `json:"user_agent" gorm:"type:varchar(512)"`
	Method             string `json:"method" gorm:"type:varchar(16)"`
	RequestPath        string `json:"request_path" gorm:"type:varchar(255)"`
	Origin             string `json:"origin" gorm:"type:varchar(255)"`
	Referer            string `json:"referer" gorm:"type:varchar(255)"`
	CreatedAt          int64  `json:"created_at" gorm:"index:idx_prompt_audit_created_id,priority:1"`
	UpdatedAt          int64  `json:"updated_at"`
	CompletedAt        int64  `json:"completed_at"`
}

type PromptAuditResponse struct {
	InspectionType          string             `json:"inspection_type"`
	WordlistID              string             `json:"wordlist_id"`
	WordlistName            string             `json:"wordlist_name"`
	WordlistVersion         string             `json:"wordlist_version"`
	MatchedScope            string             `json:"matched_scope"`
	InspectedScopes         []string           `json:"inspected_scopes"`
	ID                      int64              `json:"id"`
	RequestID               string             `json:"request_id"`
	UserID                  int                `json:"user_id"`
	TokenID                 int                `json:"token_id"`
	TokenName               string             `json:"token_name"`
	Username                string             `json:"username"`
	GroupName               string             `json:"group"`
	Protocol                string             `json:"protocol"`
	ModelName               string             `json:"model"`
	Stage                   string             `json:"stage"`
	Direction               string             `json:"direction"`
	GenerationID            string             `json:"generation_id"`
	DeliveryStatus          string             `json:"delivery_status"`
	CoverageComplete        bool               `json:"coverage_complete"`
	ConfigVersion           string             `json:"config_version"`
	ExecutionMode           string             `json:"execution_mode"`
	Status                  PromptAuditStatus  `json:"status"`
	PromptHash              string             `json:"prompt_hash"`
	GroupKey                string             `json:"group_key"`
	SessionKey              string             `json:"session_key"`
	RequestKind             string             `json:"request_kind"`
	PromptLength            int                `json:"prompt_length"`
	SegmentCount            int                `json:"segment_count"`
	ChunkCount              int                `json:"chunk_count"`
	FullPrompt              *string            `json:"full_prompt,omitempty"`
	FullPromptAvailable     bool               `json:"full_prompt_available"`
	RawRequestBody          *string            `json:"raw_request_body,omitempty"`
	RawRequestBodyAvailable bool               `json:"raw_request_body_available"`
	ContentState            string             `json:"content_state"`
	CorpusPack              string             `json:"corpus_pack,omitempty"`
	CorpusRef               string             `json:"corpus_ref,omitempty"`
	PolicySnapshot          string             `json:"policy_snapshot,omitempty"`
	LegacyContent           bool               `json:"legacy_content"`
	FullPromptTruncated     bool               `json:"full_prompt_truncated"`
	ScanPayload             *string            `json:"scan_payload,omitempty"`
	ScanPayloadTruncated    bool               `json:"scan_payload_truncated"`
	FlaggedBodyTruncated    bool               `json:"flagged_body_truncated"`
	RedactedPreview         string             `json:"redacted_preview"`
	Safety                  string             `json:"safety"`
	Refusal                 string             `json:"refusal"`
	Decision                string             `json:"decision"`
	Action                  string             `json:"action"`
	WouldAction             string             `json:"would_action"`
	Categories              []string           `json:"categories"`
	UnknownCategories       []string           `json:"unknown_categories"`
	EndpointID              string             `json:"endpoint_id"`
	EndpointModel           string             `json:"endpoint_model"`
	ReviewStatus            string             `json:"review_status"`
	ReviewDecision          string             `json:"review_decision"`
	ReviewCodes             []string           `json:"review_codes"`
	Scores                  map[string]float64 `json:"scores,omitempty"`
	ReviewReason            string             `json:"review_reason"`
	ReviewerEndpointID      string             `json:"reviewer_endpoint_id"`
	HumanReview             string             `json:"human_review"`
	HumanReviewReason       string             `json:"human_review_reason"`
	ReviewedBy              int                `json:"reviewed_by"`
	ReviewerName            string             `json:"reviewer_name"`
	ReviewedAt              int64              `json:"reviewed_at"`
	LatencyMS               int64              `json:"latency_ms"`
	Attempts                int                `json:"attempts"`
	MaxAttempts             int                `json:"max_attempts"`
	NextAttemptAt           int64              `json:"next_attempt_at"`
	ErrorCode               string             `json:"error_code"`
	Ip                      string             `json:"ip"`
	UserAgent               string             `json:"user_agent"`
	Method                  string             `json:"method"`
	RequestPath             string             `json:"request_path"`
	Origin                  string             `json:"origin"`
	Referer                 string             `json:"referer"`
	CreatedAt               int64              `json:"created_at"`
	UpdatedAt               int64              `json:"updated_at"`
	CompletedAt             int64              `json:"completed_at"`
}

// PromptAuditFilter mirrors the fields an operator can narrow a listing by.
type PromptAuditFilter struct {
	IDs         []int64
	Status      string
	Decision    string
	Category    string
	Username    string
	Group       string
	Protocol    string
	Model       string
	Client      string
	RequestID   string
	RequestKind string
	Direction   string
	Detector    string
	StartTime   int64
	EndTime     int64
	MaxID       int64
}

type PromptAuditStats struct {
	Total      int64            `json:"total"`
	Statuses   map[string]int64 `json:"statuses"`
	Decisions  map[string]int64 `json:"decisions"`
	Categories map[string]int64 `json:"categories"`
	Unknown    int64            `json:"unknown_categories"`
}

type PromptAuditCompletion struct {
	Safety               string
	Decision             string
	Action               string
	WouldAction          string
	Categories           []string
	UnknownCategories    []string
	EndpointID           string
	EndpointModel        string
	ChunkCount           int
	LatencyMS            int64
	ErrorCode            string
	Refusal              string
	ReviewStatus         string
	ReviewDecision       string
	ReviewCodes          []string
	Scores               map[string]float64
	ReviewReason         string
	ReviewerEndpointID   string
	FlaggedBody          []byte
	FlaggedBodyTruncated bool
}

func (audit *PromptAudit) BeforeCreate(_ *gorm.DB) error {
	now := common.GetTimestamp()
	if audit.CreatedAt == 0 {
		audit.CreatedAt = now
	}
	if audit.UpdatedAt == 0 {
		audit.UpdatedAt = now
	}
	// Clamp so the in-memory row matches the stored row, and so no single
	// over-long or non-UTF-8 value can cost the whole audit record. The identity
	// and model names are included because they are just as unbounded: a token
	// name comes from an administrator, a model name from the client's request
	// body and a generation id from the upstream response, and an over-long one
	// would otherwise drop every audit row that carries it.
	audit.TokenName = clampPromptAuditColumn(audit.TokenName, 255)
	audit.Username = clampPromptAuditColumn(audit.Username, 64)
	audit.ModelName = clampPromptAuditColumn(audit.ModelName, 255)
	audit.GenerationID = clampPromptAuditColumn(audit.GenerationID, 128)
	audit.EndpointModel = clampPromptAuditColumn(audit.EndpointModel, 255)
	audit.Ip = clampPromptAuditColumn(audit.Ip, 64)
	audit.UserAgent = clampPromptAuditColumn(audit.UserAgent, 512)
	audit.Method = clampPromptAuditColumn(audit.Method, 16)
	audit.RequestPath = clampPromptAuditColumn(audit.RequestPath, 255)
	audit.Origin = clampPromptAuditColumn(audit.Origin, 255)
	audit.Referer = clampPromptAuditColumn(audit.Referer, 255)
	audit.CorpusPack = clampPromptAuditColumn(audit.CorpusPack, 128)
	audit.CorpusRef = clampPromptAuditColumn(audit.CorpusRef, 128)
	audit.RedactedPreview = promptAuditTextPrefix(strings.ToValidUTF8(audit.RedactedPreview, "\uFFFD"), 256)
	return nil
}

func (audit *PromptAudit) ToResponse(includeFullPrompt bool) PromptAuditResponse {
	fullPromptAvailable := len(audit.FullPrompt) > 0
	rawRequestBodyAvailable := audit.RawRequestBodyAvailable
	if audit.CorpusPack != "" && audit.CorpusRef != "" {
		fullPromptAvailable = true
	}
	if len(audit.FlaggedBody) > 0 && audit.Status != PromptAuditStatusQueued && audit.Status != PromptAuditStatusProcessing && audit.Status != PromptAuditStatusRetry {
		fullPromptAvailable = true
	}
	if audit.ContentManifest != "" {
		var manifest promptAuditContentManifest
		if decodePromptAuditContentManifest(string(audit.ContentManifest), &manifest) == nil {
			if !fullPromptAvailable && !audit.ContentEvicted {
				fullPromptAvailable = manifest.FullTextRef != "" || manifest.LegacyFullRef != "" ||
					manifest.Raw.OpaqueRef != "" || manifest.Raw.OutputRef != "" || len(manifest.Raw.Segments) > 0 || audit.Direction == "output"
			}
			if !rawRequestBodyAvailable {
				rawRequestBodyAvailable = manifest.RawRequestRef != ""
			}
		}
	}
	if audit.ContentEvicted && audit.ArchivedBundleID == "" {
		rawRequestBodyAvailable = false
	}
	response := PromptAuditResponse{
		InspectionType: audit.InspectionType, WordlistID: audit.WordlistID, WordlistName: audit.WordlistName,
		WordlistVersion: audit.WordlistVersion, MatchedScope: audit.MatchedScope, InspectedScopes: decodePromptAuditStrings(audit.InspectedScopes),
		ID: audit.ID, RequestID: audit.RequestID, UserID: audit.UserID,
		TokenID: audit.TokenID, TokenName: audit.TokenName, GroupName: audit.GroupName, Username: audit.Username,
		Protocol: audit.Protocol, ModelName: audit.ModelName, Stage: audit.Stage,
		Direction: audit.Direction, GenerationID: audit.GenerationID, DeliveryStatus: audit.DeliveryStatus,
		CoverageComplete: audit.CoverageComplete,
		ConfigVersion:    audit.ConfigVersion, ExecutionMode: audit.ExecutionMode,
		Status: audit.Status, PromptHash: audit.PromptHash, GroupKey: audit.GroupKey, SessionKey: audit.SessionKey,
		RequestKind: audit.RequestKind, PromptLength: audit.PromptLength,
		SegmentCount: audit.SegmentCount, ChunkCount: audit.ChunkCount,
		FullPromptAvailable: fullPromptAvailable,
		ContentState:        audit.ContentState, CorpusPack: audit.CorpusPack, CorpusRef: audit.CorpusRef,
		PolicySnapshot: audit.PolicySnapshot, LegacyContent: audit.LegacyContent,
		RawRequestBodyAvailable: rawRequestBodyAvailable,
		FullPromptTruncated:     audit.FullPromptTruncated, ScanPayloadTruncated: audit.ScanPayloadTruncated,
		FlaggedBodyTruncated: audit.FlaggedBodyTruncated, RedactedPreview: audit.RedactedPreview,
		Safety: audit.Safety, Refusal: audit.Refusal, Decision: audit.Decision, Action: audit.Action, WouldAction: audit.WouldAction,
		Categories:        decodePromptAuditStrings(audit.Categories),
		UnknownCategories: decodePromptAuditStrings(audit.UnknownCategories),
		EndpointID:        audit.EndpointID, EndpointModel: audit.EndpointModel,
		ReviewStatus: audit.ReviewStatus, ReviewDecision: audit.ReviewDecision,
		ReviewCodes: decodePromptAuditStrings(audit.ReviewCodes), Scores: decodePromptAuditScores(audit.Scores), ReviewReason: audit.ReviewReason,
		ReviewerEndpointID: audit.ReviewerEndpointID, HumanReview: audit.HumanReview,
		HumanReviewReason: audit.HumanReviewReason, ReviewedBy: audit.ReviewedBy,
		ReviewerName: audit.ReviewerName, ReviewedAt: audit.ReviewedAt,
		LatencyMS: audit.LatencyMS, Attempts: audit.Attempts,
		MaxAttempts: audit.MaxAttempts, NextAttemptAt: audit.NextAttemptAt,
		ErrorCode: audit.ErrorCode, CreatedAt: audit.CreatedAt, UpdatedAt: audit.UpdatedAt,
		CompletedAt: audit.CompletedAt,
		Ip:          audit.Ip, UserAgent: audit.UserAgent, Method: audit.Method,
		RequestPath: audit.RequestPath, Origin: audit.Origin, Referer: audit.Referer,
	}
	if response.ContentState == "" {
		response.ContentState = "hot"
		if audit.ContentEvicted {
			response.ContentState = "archived"
		}
		if audit.ContentManifest == "" && len(audit.FullPrompt) == 0 && len(audit.FlaggedBody) == 0 && (audit.CorpusPack == "" || audit.CorpusRef == "") {
			response.ContentState = "missing"
		}
	}
	// Old previews were derived from the mixed request/reply snapshot. Do not
	// show request text in an output row while its legacy format is unresolved.
	if audit.Direction == "output" && audit.ContentManifest == "" {
		response.RedactedPreview = ""
	}
	if response.Status == PromptAuditStatusStored {
		response.InspectionType = "stored"
		response.ExecutionMode = prompt_audit_setting.ModeOff
		response.Decision, response.Action, response.WouldAction = "", "", ""
		response.Safety, response.Refusal = "", ""
		response.Categories, response.UnknownCategories, response.Scores = []string{}, []string{}, nil
		response.EndpointID, response.EndpointModel, response.InspectedScopes = "", "", []string{}
		response.ReviewStatus, response.ReviewDecision, response.ReviewReason = "", "", ""
		response.ReviewCodes, response.ReviewerEndpointID = []string{}, ""
	} else if response.InspectionType == "" {
		response.InspectionType = "model"
	}
	if includeFullPrompt && len(audit.FullPrompt) > 0 {
		value := string(audit.FullPrompt)
		response.FullPrompt = &value
	}
	if includeFullPrompt && len(audit.RawRequestBody) > 0 {
		value := string(audit.RawRequestBody)
		response.RawRequestBody = &value
	}
	if includeFullPrompt {
		payload := audit.ContentSnapshot
		if audit.ContentManifest != "" {
			payload = audit.ScanPayload
		}
		if len(payload) == 0 {
			payload = audit.ScanPayload
		}
		if len(payload) > 0 {
			value := string(payload)
			response.ScanPayload = &value
		}
		if response.ScanPayload == nil && len(audit.FlaggedBody) > 0 && audit.Status != PromptAuditStatusQueued && audit.Status != PromptAuditStatusProcessing && audit.Status != PromptAuditStatusRetry {
			if flagged, err := DecompressPromptAuditFlaggedBody(audit.FlaggedBody); err == nil {
				value := string(flagged)
				response.ScanPayload = &value
				response.ContentState = "hot"
			}
		}
		promptAuditReplyResponse(audit, &response)
	}
	return response
}

func CreatePromptAudit(audit *PromptAudit) error {
	if audit == nil {
		return errors.New("prompt audit is required")
	}
	if DB == nil {
		return errors.New("database is not initialized")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := StorePromptAuditPolicyVersion(tx, audit.ConfigVersion, audit.PolicySnapshot); err != nil {
			return err
		}
		// Preserve the bounded scan payload on the row. The legacy full-prompt and
		// snapshot columns remain empty on new records.
		audit.PolicySnapshot = ""
		if audit.ContentManifest != "" || audit.CorpusPack != "" && audit.CorpusRef != "" {
			audit.ScanPayload = nil
		}
		audit.FullPrompt, audit.ContentSnapshot = nil, nil
		audit.ContentManifest = ""
		audit.RawRequestBody, audit.RawPayload = nil, nil
		if audit.RedactedPreview != "" {
			audit.RedactedPreview = promptAuditTextPrefix(audit.RedactedPreview, 256)
		}
		return tx.Create(audit).Error
	})
}

func promptAuditTextPrefix(text string, maxRunes int) string {
	if maxRunes <= 0 {
		return text
	}
	count := 0
	for offset := range text {
		if count == maxRunes {
			return text[:offset]
		}
		count++
	}
	return text
}

func GetPromptAudit(id int64) (*PromptAudit, error) {
	var audit PromptAudit
	if err := DB.Where("id = ?", id).First(&audit).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPromptAuditNotFound
		}
		return nil, err
	}
	if err := LoadPromptAuditContent(DB, &audit, false); err != nil {
		if !errors.Is(err, ErrPromptAuditContentUnavailable) {
			return nil, err
		}
		audit.ContentState = "archived"
		audit.FullPrompt, audit.ScanPayload, audit.ContentSnapshot = nil, nil, nil
	}
	if err := LoadPromptAuditPolicyVersion(DB, &audit); err != nil {
		return nil, err
	}

	return &audit, nil
}

func GetPromptAuditStage(id int64, stage PromptAuditContentStage) (*PromptAudit, error) {
	if stage == PromptAuditContentStageBody {
		return GetPromptAudit(id)
	}
	var audit PromptAudit
	if err := DB.Omit("full_prompt", "scan_payload", "content_snapshot").Where("id = ?", id).First(&audit).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPromptAuditNotFound
		}
		return nil, err
	}
	if stage != PromptAuditContentStageMetadata {
		if err := LoadPromptAuditContentStage(DB, &audit, stage); err != nil {
			if !errors.Is(err, ErrPromptAuditContentUnavailable) {
				return nil, err
			}
			audit.ContentState = "archived"
		}
	}
	if err := LoadPromptAuditPolicyVersion(DB, &audit); err != nil {
		return nil, err
	}

	return &audit, nil
}

func ListPromptAudits(filter PromptAuditFilter, page, pageSize int) ([]*PromptAudit, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}
	var total int64
	if err := applyPromptAuditFilter(DB.Model(&PromptAudit{}), filter).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var audits []*PromptAudit
	if err := applyPromptAuditFilter(DB.Model(&PromptAudit{}), filter).
		Order("id desc").Limit(pageSize).Offset((page - 1) * pageSize).Find(&audits).Error; err != nil {
		return nil, 0, err
	}
	return audits, total, nil
}

func GetPromptAuditStats(filter PromptAuditFilter, categories []string) (PromptAuditStats, error) {
	stats := PromptAuditStats{
		Statuses:   map[string]int64{},
		Decisions:  map[string]int64{},
		Categories: map[string]int64{},
	}
	filtered := func() *gorm.DB {
		return applyPromptAuditFilter(DB.Model(&PromptAudit{}), filter)
	}
	if err := filtered().Count(&stats.Total).Error; err != nil {
		return stats, err
	}
	type countRow struct {
		Value string
		Count int64
	}
	var rows []countRow
	if err := filtered().Select("status AS value, COUNT(*) AS count").Group("status").Scan(&rows).Error; err != nil {
		return stats, err
	}
	for _, row := range rows {
		stats.Statuses[row.Value] = row.Count
	}
	rows = nil
	if err := filtered().Select("decision AS value, COUNT(*) AS count").Group("decision").Scan(&rows).Error; err != nil {
		return stats, err
	}
	for _, row := range rows {
		if row.Value != "" {
			stats.Decisions[row.Value] = row.Count
		}
	}
	selectParts := make([]string, 0, len(categories)+1)
	args := make([]any, 0, len(categories)+2)
	for index, category := range categories {
		selectParts = append(selectParts, fmt.Sprintf("COALESCE(SUM(CASE WHEN categories LIKE ? THEN 1 ELSE 0 END), 0) AS category_%d", index))
		args = append(args, "%\""+category+"\"%")
	}
	selectParts = append(selectParts, "COALESCE(SUM(CASE WHEN unknown_categories <> ? AND unknown_categories <> ? THEN 1 ELSE 0 END), 0) AS unknown_count")
	args = append(args, "", "[]")
	categoryRows, err := filtered().Select(strings.Join(selectParts, ", "), args...).Rows()
	if err != nil {
		return stats, err
	}
	defer categoryRows.Close()
	values := make([]int64, len(selectParts))
	destinations := make([]any, len(values))
	for index := range values {
		destinations[index] = &values[index]
	}
	if categoryRows.Next() {
		if err := categoryRows.Scan(destinations...); err != nil {
			return stats, err
		}
	}
	if err := categoryRows.Err(); err != nil {
		return stats, err
	}
	for index, category := range categories {
		stats.Categories[category] = values[index]
	}
	stats.Unknown = values[len(categories)]
	return stats, nil
}

func ClaimPromptAudit(owner string, now, leaseUntil int64) (*PromptAudit, bool, error) {
	if strings.TrimSpace(owner) == "" {
		return nil, false, errors.New("prompt audit lease owner is required")
	}
	var candidates []PromptAudit
	err := DB.Where(
		"((attempts < max_attempts AND ((status = ?) OR (status = ? AND next_attempt_at <= ?) OR (status = ? AND lease_until < ?))) OR (attempts >= max_attempts AND ((status = ? AND next_attempt_at <= ?) OR (status = ? AND lease_until < ?))))",
		PromptAuditStatusQueued, PromptAuditStatusRetry, now, PromptAuditStatusProcessing, now,
		PromptAuditStatusRetry, now, PromptAuditStatusProcessing, now,
	).Order("id asc").Limit(32).Find(&candidates).Error
	if err != nil {
		return nil, false, err
	}
	for _, candidate := range candidates {
		query := DB.Model(&PromptAudit{}).Where("id = ?", candidate.ID)
		var result *gorm.DB
		if candidate.Attempts >= candidate.MaxAttempts {
			result = query.Where("attempts >= max_attempts AND ((status = ? AND next_attempt_at <= ?) OR (status = ? AND lease_until < ?))",
				PromptAuditStatusRetry, now, PromptAuditStatusProcessing, now).Updates(map[string]any{
				"status": PromptAuditStatusProcessing, "lease_owner": owner, "lease_until": leaseUntil,
				"next_attempt_at": int64(0), "updated_at": now,
			})
		} else {
			result = query.Where(
				"attempts < max_attempts AND ((status = ?) OR (status = ? AND next_attempt_at <= ?) OR (status = ? AND lease_until < ?))",
				PromptAuditStatusQueued, PromptAuditStatusRetry, now, PromptAuditStatusProcessing, now,
			).Updates(map[string]any{
				"status": PromptAuditStatusProcessing, "lease_owner": owner, "lease_until": leaseUntil,
				"attempts": gorm.Expr("attempts + 1"), "next_attempt_at": int64(0), "updated_at": now,
			})
		}
		if result.Error != nil {
			return nil, false, result.Error
		}
		if result.RowsAffected == 0 {
			continue
		}
		var claimed PromptAudit
		if err := DB.Where("id = ?", candidate.ID).First(&claimed).Error; err != nil {
			return nil, false, err
		}
		if err := LoadPromptAuditPolicyVersion(DB, &claimed); err != nil {
			return nil, false, err
		}
		if err := LoadPromptAuditContent(DB, &claimed, true); err != nil {
			return nil, false, err
		}
		return &claimed, true, nil
	}
	return nil, false, nil
}

func FinishPromptAudit(id int64, owner string, completion PromptAuditCompletion) error {
	categories, err := encodePromptAuditStrings(completion.Categories)
	if err != nil {
		return err
	}
	unknown, err := encodePromptAuditStrings(completion.UnknownCategories)
	if err != nil {
		return err
	}
	reviewCodes, err := encodePromptAuditStrings(completion.ReviewCodes)
	if err != nil {
		return err
	}
	scores, err := encodePromptAuditScores(completion.Scores)
	if err != nil {
		return err
	}
	now := common.GetTimestamp()
	updates := map[string]any{
		"status":                 PromptAuditStatusDone,
		"safety":                 completion.Safety,
		"refusal":                completion.Refusal,
		"decision":               completion.Decision,
		"action":                 completion.Action,
		"would_action":           completion.WouldAction,
		"categories":             categories,
		"unknown_categories":     unknown,
		"endpoint_id":            completion.EndpointID,
		"endpoint_model":         clampPromptAuditColumn(completion.EndpointModel, 255),
		"review_status":          completion.ReviewStatus,
		"review_decision":        completion.ReviewDecision,
		"review_codes":           reviewCodes,
		"scores":                 scores,
		"review_reason":          completion.ReviewReason,
		"reviewer_endpoint_id":   completion.ReviewerEndpointID,
		"chunk_count":            completion.ChunkCount,
		"latency_ms":             completion.LatencyMS,
		"error_code":             completion.ErrorCode,
		"lease_owner":            "",
		"lease_until":            int64(0),
		"completed_at":           now,
		"updated_at":             now,
		"flagged_body":           completion.FlaggedBody,
		"flagged_body_truncated": completion.FlaggedBodyTruncated,
		"work_payload":           nil,
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var audit PromptAudit
		if err := lockForUpdate(tx).Where("id = ? AND status = ? AND lease_owner = ?", id, PromptAuditStatusProcessing, owner).First(&audit).Error; err != nil {
			return err
		}
		return persistPromptAuditWorkResult(tx, &audit, updates)
	})
}

func FailPromptAudit(id int64, owner, errorCode string, retryAt int64, terminal bool) error {
	return FailPromptAuditWithBody(id, owner, errorCode, retryAt, terminal, nil, false)
}

func FailPromptAuditWithBody(id int64, owner, errorCode string, retryAt int64, terminal bool, flaggedBody []byte, truncated bool) error {
	now := common.GetTimestamp()
	updates := map[string]any{
		"error_code":   errorCode,
		"lease_owner":  "",
		"lease_until":  int64(0),
		"updated_at":   now,
		"would_action": "unavailable",
	}
	if terminal {
		updates["status"] = PromptAuditStatusFailed
		updates["completed_at"] = now
		updates["flagged_body"] = flaggedBody
		updates["flagged_body_truncated"] = truncated
		updates["work_payload"] = nil
	} else {
		updates["status"] = PromptAuditStatusRetry
		updates["next_attempt_at"] = retryAt
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var audit PromptAudit
		if err := lockForUpdate(tx).Where("id = ? AND status = ? AND lease_owner = ?", id, PromptAuditStatusProcessing, owner).First(&audit).Error; err != nil {
			return err
		}
		if terminal {
			return persistPromptAuditWorkResult(tx, &audit, updates)
		}
		updates["archived_digest"] = ""
		return tx.Model(&PromptAudit{}).Where("id = ?", id).Updates(updates).Error
	})
}

func persistPromptAuditWorkResult(tx *gorm.DB, audit *PromptAudit, updates map[string]any) error {
	if audit.ContentManifest != "" {
		if err := applyPromptAuditContentRefDelta(tx, string(audit.ContentManifest), false, "", false); err != nil {
			return err
		}
	}
	updates["full_prompt"] = nil
	updates["scan_payload"] = nil
	updates["content_snapshot"] = nil
	updates["content_manifest"] = ""
	updates["work_payload"] = nil
	updates["archived_digest"] = ""
	return tx.Model(&PromptAudit{}).Where("id = ?", audit.ID).Updates(updates).Error
}

func RetryPromptAudit(id int64, maxAttempts int) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var audit PromptAudit
		if err := lockForUpdate(tx).Where("id = ?", id).First(&audit).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPromptAuditNotFound
			}
			return err
		}
		if audit.Status != PromptAuditStatusFailed {
			return ErrPromptAuditNotRetryable
		}
		if audit.FlaggedBodyTruncated {
			return ErrPromptAuditPayloadMissing
		}
		payload, err := DecompressPromptAuditFlaggedBody(audit.FlaggedBody)
		if err != nil {
			return ErrPromptAuditPayloadMissing
		}
		workBody, err := CompressPromptAuditWorkBody(payload)
		if err != nil {
			return err
		}
		now := common.GetTimestamp()
		updates := map[string]any{
			"status":                 PromptAuditStatusQueued,
			"scan_payload":           nil,
			"work_payload":           workBody,
			"flagged_body":           nil,
			"flagged_body_truncated": false,
			"action":                 "pending",
			"safety":                 "",
			"decision":               "",
			"would_action":           "pending",
			"categories":             "",
			"unknown_categories":     "",
			"endpoint_id":            "",
			"endpoint_model":         "",
			"latency_ms":             int64(0),
			"chunk_count":            0,
			"attempts":               0,
			"max_attempts":           maxAttempts,
			"next_attempt_at":        int64(0),
			"lease_owner":            "",
			"lease_until":            int64(0),
			"error_code":             "",
			"completed_at":           int64(0),
			"updated_at":             now,
			"archived_digest":        "",
		}
		return tx.Model(&PromptAudit{}).Where("id = ? AND status = ?", id, PromptAuditStatusFailed).Updates(updates).Error
	})
}

func PreviewPromptAuditDelete(filter PromptAuditFilter) (eligible, active, maxID int64, err error) {
	filtered := func() *gorm.DB {
		return applyPromptAuditFilter(DB.Model(&PromptAudit{}), filter)
	}
	if err = filtered().Where("status IN ?", promptAuditTerminalStatuses()).Count(&eligible).Error; err != nil {
		return
	}
	if err = filtered().Where("status IN ?", promptAuditActiveStatuses()).Count(&active).Error; err != nil {
		return
	}
	if eligible > 0 {
		var audit PromptAudit
		err = filtered().Where("status IN ?", promptAuditTerminalStatuses()).Order("id desc").Select("id").First(&audit).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = nil
		} else if err == nil {
			maxID = audit.ID
		}
	}
	return
}

func DeletePromptAudits(filter PromptAuditFilter, expectedCount, maxID int64) (int64, error) {
	if expectedCount < 0 || maxID <= 0 {
		return 0, errors.New("prompt audit deletion confirmation is invalid")
	}
	filter.MaxID = maxID
	var deleted int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		eligible := func(query *gorm.DB) *gorm.DB {
			return applyPromptAuditFilter(query, filter).Where("status IN ?", promptAuditTerminalStatuses())
		}
		var count int64
		if err := eligible(tx.Model(&PromptAudit{})).Count(&count).Error; err != nil {
			return err
		}
		if count != expectedCount {
			return ErrPromptAuditDeleteChanged
		}
		if count == 0 {
			return nil
		}
		var after int64
		for {
			var candidates []PromptAudit
			query := eligible(tx.Model(&PromptAudit{}).Select("id")).Where("id > ?", after)
			if err := query.Order("id asc").Limit(200).Find(&candidates).Error; err != nil {
				return err
			}
			if len(candidates) == 0 {
				break
			}
			ids := make([]int64, 0, len(candidates))
			for _, candidate := range candidates {
				after = candidate.ID
				var current PromptAudit
				err := eligible(lockForUpdate(tx).Select("id", "content_manifest", "content_evicted")).Where("id = ?", candidate.ID).Take(&current).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				if current.ContentManifest != "" && !current.ContentEvicted {
					if err := applyPromptAuditContentRefDelta(tx, string(current.ContentManifest), false, "", false); err != nil {
						return err
					}
				}
				ids = append(ids, current.ID)
			}
			if len(ids) == 0 {
				continue
			}
			if deleted+int64(len(ids)) > expectedCount {
				return ErrPromptAuditDeleteChanged
			}
			result := tx.Where("id IN ?", ids).Delete(&PromptAudit{})
			if result.Error != nil {
				return result.Error
			}
			deleted += result.RowsAffected
		}
		if deleted != expectedCount {
			return ErrPromptAuditDeleteChanged
		}
		return nil
	})
	return deleted, err
}

func CleanupPromptAuditPromptsBefore(cutoff int64, batchSize int) (int64, error) {
	return CleanupPromptAuditPromptsBeforeOn(DB, cutoff, batchSize)
}

func CleanupPromptAuditPromptsBeforeOn(db *gorm.DB, cutoff int64, batchSize int) (int64, error) {
	return CleanupPromptAuditRowsBefore(db, cutoff, batchSize)
}

func applyPromptAuditFilter(query *gorm.DB, filter PromptAuditFilter) *gorm.DB {
	if len(filter.IDs) > 0 {
		query = query.Where("id IN ?", filter.IDs)
	}
	if filter.MaxID > 0 {
		query = query.Where("id <= ?", filter.MaxID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.Decision != "" {
		query = query.Where("decision = ?", filter.Decision)
	}
	if filter.Category != "" {
		query = query.Where("categories LIKE ?", "%\""+filter.Category+"\"%")
	}
	if filter.Username != "" {
		// The name is snapshotted when a row is written. Rows written before the
		// column existed, or whose lookup failed, hold none, so they are matched
		// through the account that holds the name now.
		query = query.Where("(username = ? OR ((username IS NULL OR username = '') AND user_id IN (?)))",
			filter.Username, DB.Model(&User{}).Select("id").Where("username = ?", filter.Username))
	}
	if filter.Group != "" {
		query = query.Where("group_name = ?", filter.Group)
	}
	if filter.Protocol != "" {
		query = query.Where("protocol = ?", filter.Protocol)
	}
	if filter.Model != "" {
		query = query.Where("model_name = ?", filter.Model)
	}
	if filter.Client != "" {
		client := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(filter.Client))
		query = query.Where("LOWER(user_agent) LIKE ? ESCAPE '!'", "%"+client+"%")
	}
	if filter.RequestID != "" {
		query = query.Where("request_id = ?", filter.RequestID)
	}
	if filter.RequestKind != "" {
		if filter.RequestKind == "prompt" {
			query = query.Where("(request_kind = ? OR request_kind = '' OR request_kind IS NULL)", filter.RequestKind)
		} else {
			query = query.Where("request_kind = ?", filter.RequestKind)
		}
	}
	if filter.Direction != "" {
		query = query.Where("direction = ?", filter.Direction)
	}
	switch filter.Detector {
	case "":
	case "wordlist":
		query = query.Where("inspection_type = ?", "wordlist")
	case "model":
		query = query.Where("COALESCE(status, '') <> ?", PromptAuditStatusStored).
			Where("(inspection_type IS NULL OR inspection_type NOT IN ?)", []string{"wordlist", "probe_block", "probe_phrase", "probe_semantic", "probe_fast_pass"})
	case "probe":
		query = query.Where("inspection_type IN ?", []string{"probe_block", "probe_phrase", "probe_semantic", "probe_fast_pass"})
	default:
		query = query.Where("inspection_type = ?", filter.Detector)
	}
	if filter.StartTime > 0 {
		query = query.Where("created_at >= ?", filter.StartTime)
	}
	if filter.EndTime > 0 {
		query = query.Where("created_at <= ?", filter.EndTime)
	}
	return query
}

func ReviewPromptAudit(id int64, reviewerID int, reviewerName, status, reason string) error {
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "false_positive" && status != "confirmed_violation" {
		return errors.New("review must be false_positive or confirmed_violation")
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 512 {
		return errors.New("review reason must not exceed 512 characters")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var audit PromptAudit
		if err := lockForUpdate(tx).Select("id", "status").Where("id = ?", id).First(&audit).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPromptAuditNotFound
			}
			return err
		}
		if audit.Status != PromptAuditStatusDone && audit.Status != PromptAuditStatusFailed {
			return ErrPromptAuditNotReviewable
		}
		now := common.GetTimestamp()
		return tx.Model(&PromptAudit{}).Where("id = ? AND status IN ?", id, promptAuditTerminalStatuses()).Updates(map[string]any{
			"human_review": status, "human_review_reason": reason, "reviewed_by": reviewerID,
			"reviewer_name": strings.TrimSpace(reviewerName), "reviewed_at": now, "updated_at": now,
			"archived_digest": "",
		}).Error
	})
}

func UpdatePromptAuditDelivery(id int64, status string) error {
	if id <= 0 {
		return nil
	}
	status = strings.TrimSpace(status)
	updates := map[string]any{"delivery_status": status, "updated_at": common.GetTimestamp(), "archived_digest": ""}
	if status == "delivery_failed" {
		updates["action"] = "unavailable"
	}
	result := DB.Model(&PromptAudit{}).Where("id = ?", id).Updates(updates)
	return result.Error
}

func MigratePromptAuditDefaults() error {
	if err := DB.Model(&PromptWordlist{}).Where("action IS NULL OR action = ?", "").Update("action", prompt_audit_setting.WordlistActionBlock).Error; err != nil {
		return err
	}
	if err := DB.Model(&PromptAudit{}).Where("direction IS NULL OR direction = ?", "").Updates(map[string]any{
		"direction": "input", "delivery_status": "not_applicable", "coverage_complete": true,
	}).Error; err != nil {
		return err
	}
	if err := DB.Model(&PromptAudit{}).Where("(action IS NULL OR action = ?) AND decision = ?", "", "block").Update("action", "block").Error; err != nil {
		return err
	}
	if err := DB.Model(&PromptAudit{}).Where("action IS NULL OR action = ?", "").Update("action", "allow").Error; err != nil {
		return err
	}
	if err := migratePromptAuditIndexes(DB); err != nil {
		common.SysError(common.LogText("failed to clean up prompt audit indexes: %s", err.Error()))
	}
	return nil
}

func migratePromptAuditIndexes(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&PromptAudit{}) {
		return nil
	}
	table := db.NamingStrategy.TableName("PromptAudit")
	targets := map[string]struct{}{
		"idx_prompt_audit_claim_retry":        {},
		"idx_prompt_audit_claim_lease":        {},
		"idx_prompt_audit_evicted_id":         {},
		"idx_prompt_audit_created_id":         {},
		"idx_prompt_audit_user_id":            {},
		"idx_prompt_audit_request_id":         {},
		"idx_prompt_audit_group_key":          {},
		"idx_prompt_audit_session_key":        {},
		"idx_prompt_audit_archived_bundle_id": {},
	}
	legacyFields := []string{
		"inspection_type", "wordlist_id", "request_id", "user_id", "token_id", "username",
		"group_name", "protocol", "model_name", "direction", "generation_id", "delivery_status",
		"config_version", "execution_mode", "status", "prompt_hash", "group_key", "session_key",
		"request_kind", "content_evicted", "archived_bundle_id", "safety", "decision", "action",
		"would_action", "endpoint_id", "review_status", "human_review", "reviewed_by", "reviewed_at",
		"next_attempt_at", "lease_owner", "lease_until", "error_code", "created_at", "updated_at",
		"completed_at",
	}
	migrator := db.Migrator()
	for _, field := range legacyFields {
		indexNames := []string{
			db.NamingStrategy.IndexName(table, field),
			"idx_prompt_audit_" + field,
			"idx_prompt_audits_" + field,
		}
		for _, indexName := range indexNames {
			if _, keep := targets[indexName]; keep || !migrator.HasIndex(&PromptAudit{}, indexName) {
				continue
			}
			if err := migrator.DropIndex(&PromptAudit{}, indexName); err != nil {
				return fmt.Errorf("drop legacy prompt audit index %q: %w", indexName, err)
			}
		}
	}
	return nil
}

func promptAuditActiveStatuses() []PromptAuditStatus {
	return []PromptAuditStatus{PromptAuditStatusQueued, PromptAuditStatusProcessing, PromptAuditStatusRetry}
}

func promptAuditTerminalStatuses() []PromptAuditStatus {
	return []PromptAuditStatus{PromptAuditStatusDone, PromptAuditStatusFailed, PromptAuditStatusStored}
}

// clampPromptAuditColumn makes a client- or upstream-supplied value storable in
// every supported database. It first repairs the bytes: Go's HTTP server accepts
// any byte above 0x7F in a header and a decoded %00 in a path, while MySQL and
// PostgreSQL reject invalid UTF-8 and PostgreSQL rejects NUL. It then truncates
// by rune, mirroring the treatment AuditLog applies to UserAgent, because MySQL
// and PostgreSQL reject a value wider than its column. Either rejection would
// lose the whole audit row where SQLite stored it silently — and in async mode a
// lost row is a request that is never inspected.
func clampPromptAuditColumn(value string, limit int) string {
	value = strings.ReplaceAll(strings.ToValidUTF8(value, "\uFFFD"), "\x00", "")
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}

// encodePromptAuditScores stores the raw model probabilities as JSON. A nil map
// is stored as an empty string so a label-based verdict, which has no scores,
// leaves the column empty rather than holding "null".
func encodePromptAuditScores(scores map[string]float64) (string, error) {
	if len(scores) == 0 {
		return "", nil
	}
	data, err := common.Marshal(scores)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func decodePromptAuditScores(value string) map[string]float64 {
	value = strings.TrimSpace(value)
	if value == "" || value == "null" {
		return nil
	}
	var scores map[string]float64
	if err := common.UnmarshalJsonStr(value, &scores); err != nil || len(scores) == 0 {
		return nil
	}
	return scores
}

func encodePromptAuditStrings(values []string) (string, error) {
	if values == nil {
		values = []string{}
	}
	data, err := common.Marshal(values)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func decodePromptAuditStrings(value string) []string {
	if value == "" {
		return []string{}
	}
	var result []string
	if err := common.UnmarshalJsonStr(value, &result); err != nil {
		common.SysError(fmt.Sprintf("decode prompt audit categories failed: %v", err))
		return []string{}
	}
	if result == nil {
		return []string{}
	}
	return result
}
