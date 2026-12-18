package modellab

import (
	"context"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// CallMessage represents a single chat message passed to ModelCaller.
type CallMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CallRequest is a protocol-agnostic text generation request executed by either
// the user relay caller or the admin channel probe caller.
type CallRequest struct {
	Model           string        `json:"model"`
	Group           string        `json:"group,omitempty"`
	ChannelID       int           `json:"channel_id,omitempty"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	EndpointType    string        `json:"endpoint_type,omitempty"`
	Messages        []CallMessage `json:"messages"`
	MaxTokens       int           `json:"max_tokens,omitempty"`
	Temperature     *float64      `json:"temperature,omitempty"`
}

// CallResponse holds the extracted text and accounting telemetry of one invocation.
type CallResponse struct {
	Content          string `json:"content"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
	UpstreamModel    string `json:"upstream_model,omitempty"`
	LatencyMs        int64  `json:"latency_ms"`
	FirstByteMs      int64  `json:"first_byte_ms"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	QuotaUsed        int    `json:"quota_used"`
	ErrorCode        string `json:"error_code,omitempty"`
}

// ModelCaller abstracts model invocation so probes stay decoupled from routing,
// protocol adaptation, and billing.
type ModelCaller interface {
	Invoke(ctx context.Context, req CallRequest) (*CallResponse, error)
}

// ProgressEvent is emitted over SSE during interactive self-tests.
type ProgressEvent struct {
	Type    string `json:"type"` // run_started | probe_started | sample_update | probe_done | run_done | error
	RunID   string `json:"run_id,omitempty"`
	Suite   string `json:"suite,omitempty"`
	Key     string `json:"key,omitempty"`
	Message string `json:"message,omitempty"`
	Data    any    `json:"data,omitempty"`
}

// ProgressEmitter receives live progress updates during a run.
type ProgressEmitter func(ev ProgressEvent)

// EvalOutcome is the structured result of grading one probe.
type EvalOutcome struct {
	Status          string   `json:"status"`
	Score           *float64 `json:"score,omitempty"`
	Verdict         string   `json:"verdict,omitempty"`
	DetectedModel   string   `json:"detected_model,omitempty"`
	Confidence      *float64 `json:"confidence,omitempty"`
	Summary         string   `json:"summary"`
	ArtifactType    string   `json:"artifact_type,omitempty"`
	ArtifactContent string   `json:"artifact_content,omitempty"`
	Details         any      `json:"details,omitempty"`
}

// BoardResultDTO is the response shape returned to clients. ChannelID and raw
// upstream errors are omitted for non-admins.
type BoardResultDTO struct {
	ID               int      `json:"id"`
	RunID            string   `json:"run_id"`
	Mode             string   `json:"mode"`
	Suite            string   `json:"suite"`
	TargetPublicID   string   `json:"target_public_id"`
	DisplayName      string   `json:"display_name"`
	ModelName        string   `json:"model_name"`
	ReasoningEffort  string   `json:"reasoning_effort,omitempty"`
	EndpointType     string   `json:"endpoint_type,omitempty"`
	GroupName        string   `json:"group_name,omitempty"`
	ChannelID        int      `json:"channel_id,omitempty"`
	ProbeKey         string   `json:"probe_key"`
	ProbeLabel       string   `json:"probe_label,omitempty"`
	Status           string   `json:"status"`
	Score            *float64 `json:"score,omitempty"`
	Verdict          string   `json:"verdict,omitempty"`
	DetectedModel    string   `json:"detected_model,omitempty"`
	Confidence       *float64 `json:"confidence,omitempty"`
	Summary          string   `json:"summary"`
	ArtifactType     string   `json:"artifact_type,omitempty"`
	ArtifactContent  string   `json:"artifact_content,omitempty"`
	Details          any      `json:"details,omitempty"`
	LatencyMs        int64    `json:"latency_ms"`
	FirstByteMs      int64    `json:"first_byte_ms"`
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
	QuotaUsed        int      `json:"quota_used,omitempty"`
	ErrorCode        string   `json:"error_code,omitempty"`
	ErrorMessage     string   `json:"error_message,omitempty"`
	CreatedAt        int64    `json:"created_at"`
}

// ToBoardResultDTO converts a stored ModelLabResult to a response DTO, stripping
// internal channel identifiers and raw error details for non-admin viewers.
func ToBoardResultDTO(r model.ModelLabResult, includeAdminFields bool) BoardResultDTO {
	var details any
	if r.DetailsJSON != "" {
		var parsed any
		if err := common.Unmarshal([]byte(r.DetailsJSON), &parsed); err == nil {
			details = parsed
		}
	}
	dto := BoardResultDTO{
		ID:               r.ID,
		RunID:            r.RunID,
		Mode:             r.Mode,
		Suite:            r.Suite,
		TargetPublicID:   r.TargetPublicID,
		DisplayName:      r.DisplayName,
		ModelName:        r.ModelName,
		ReasoningEffort:  r.ReasoningEffort,
		EndpointType:     r.EndpointType,
		GroupName:        r.GroupName,
		ProbeKey:         r.ProbeKey,
		Status:           r.Status,
		Score:            r.Score,
		Verdict:          r.Verdict,
		DetectedModel:    r.DetectedModel,
		Confidence:       r.Confidence,
		Summary:          r.Summary,
		ArtifactType:     r.ArtifactType,
		ArtifactContent:  string(r.ArtifactContent),
		Details:          details,
		LatencyMs:        r.LatencyMs,
		FirstByteMs:      r.FirstByteMs,
		PromptTokens:     r.PromptTokens,
		CompletionTokens: r.CompletionTokens,
		ErrorCode:        r.ErrorCode,
		CreatedAt:        r.CreatedAt,
	}
	if includeAdminFields {
		dto.ChannelID = r.ChannelID
		dto.QuotaUsed = r.QuotaUsed
		dto.ErrorMessage = r.ErrorMessage
	} else if r.Mode == model.ModelLabModeSelfTest {
		dto.QuotaUsed = r.QuotaUsed
		dto.ErrorMessage = r.ErrorMessage
	}
	return dto
}
