// Package corpus stores complete training samples outside the audit database.
// Callers assemble one input/output pair per request and enqueue it after the
// request finishes. No database, relay, or billing state is accessed here.
package corpus

import "time"

// CorpusRecord uses Unix milliseconds for TS. Messages contain the standard
// role/content conversation and may retain provider-specific structured parts.
// Usage is copied verbatim by the caller and is never used for accounting here.
type CorpusRecord struct {
	RequestID      string           `json:"request_id"`
	SessionKey     string           `json:"session_key"`
	TS             int64            `json:"ts"`
	Model          string           `json:"model"`
	Protocol       string           `json:"protocol"`
	UserHash       string           `json:"user_hash"`
	RawRequestBody []byte           `json:"raw_request_body,omitempty"`
	AuditPayload   []byte           `json:"audit_payload,omitempty"`
	SourceRequest  any              `json:"source_request,omitempty"`
	Messages       []map[string]any `json:"messages"`
	Tools          any              `json:"tools,omitempty"`
	Response       Response         `json:"response"`
	Audit          Audit            `json:"audit"`
	MediaRefs      []MediaRef       `json:"media_refs,omitempty"`
}

type Response struct {
	Content          any    `json:"content"`
	ReasoningContent any    `json:"reasoning_content,omitempty"`
	ToolCalls        any    `json:"tool_calls,omitempty"`
	FinishReason     string `json:"finish_reason,omitempty"`
	Usage            any    `json:"usage,omitempty"`
}

type Audit struct {
	Decision   string             `json:"decision"`
	Action     string             `json:"action"`
	Scores     map[string]float64 `json:"scores,omitempty"`
	Categories []string           `json:"categories,omitempty"`
}

type MediaRef struct {
	Type          string `json:"type"`
	SHA256        string `json:"sha256,omitempty"`
	MIME          string `json:"mime"`
	Bytes         int64  `json:"bytes"`
	Path          string `json:"path,omitempty"`
	OmittedReason string `json:"omitted_reason,omitempty"`
}

// Frame offsets are relative to the beginning of data.jsonl.zst. Line indexes
// in record references are zero-based within their frame.
type Frame struct {
	Offset    int64 `json:"offset"`
	Length    int64 `json:"length"`
	RawBytes  int64 `json:"raw_bytes"`
	FirstLine int   `json:"first_line"`
	LineCount int   `json:"line_count"`
}

type PackIndex struct {
	Version    int               `json:"version"`
	DataFile   string            `json:"data_file"`
	DataOffset int64             `json:"data_offset"`
	Frames     []Frame           `json:"frames"`
	Records    map[string]string `json:"records"`
}

// PackMeta is published last as <pack base>.meta.json. Its presence tells an
// uploader the pack is complete. SHA256 and Bytes describe the entire tar file.
type PackMeta struct {
	PackName    string    `json:"pack_name"`
	RecordCount int       `json:"record_count"`
	MediaCount  int       `json:"media_count"`
	Bytes       int64     `json:"bytes"`
	SHA256      string    `json:"sha256"`
	CreatedAt   time.Time `json:"created_at"`
}
