package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateTextOtherInfoStoresModelRoutingInAdminInfo(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	now := time.Now()
	relayInfo := &relaycommon.RelayInfo{
		StartTime:         now,
		FirstResponseTime: now,
		OriginModelName:   "requested-model",
		ParamOverrideAudit: []string{
			"set model = upstream-model",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			IsModelMapped:     true,
			UpstreamModelName: "upstream-model",
		},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, 0, 1)

	assert.NotContains(t, other.Snapshot(), "is_model_mapped")
	assert.NotContains(t, other.Snapshot(), "upstream_model_name")
	assert.NotContains(t, other.Snapshot(), "po")
	adminInfo, ok := other.Snapshot()["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, true, adminInfo["is_model_mapped"])
	assert.Equal(t, "upstream-model", adminInfo["upstream_model_name"])
	assert.Equal(t, true, adminInfo["model_routing_checked"])
	assert.Equal(t, []string{"set model = upstream-model"}, adminInfo["po"])

	serialized := common.MapToJsonStr(other.Snapshot())
	require.NotEmpty(t, serialized)
	parsed, err := common.StrToMap(serialized)
	require.NoError(t, err)
	assert.NotContains(t, parsed, "po")
	parsedAdminInfo, ok := parsed["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, []interface{}{"set model = upstream-model"}, parsedAdminInfo["po"])
}

func TestGenerateTextOtherInfoStoresDifyWorkflowOnlyInAdminInfo(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	now := time.Now()
	relayInfo := &relaycommon.RelayInfo{
		StartTime:          now,
		FirstResponseTime:  now,
		DifyWorkflowRunID:  "run-123",
		DifyWorkflowStatus: "succeeded",
		ChannelMeta:        &relaycommon.ChannelMeta{},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, 0, 1)

	assert.NotContains(t, other.Snapshot(), "dify_workflow_run_id")
	assert.NotContains(t, other.Snapshot(), "dify_workflow_status")
	adminInfo, ok := other.Snapshot()["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "run-123", adminInfo["dify_workflow_run_id"])
	assert.Equal(t, "succeeded", adminInfo["dify_workflow_status"])
}

func TestGenerateTextOtherInfoOmitsClaudeReportedVersionAlias(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	now := time.Now()
	relayInfo := &relaycommon.RelayInfo{
		StartTime:         now,
		FirstResponseTime: now,
		OriginModelName:   "claude-opus-4-8",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "claude-opus-4.8",
		},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, 0, 1)

	adminInfo, ok := other.Snapshot()["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, true, adminInfo["model_routing_checked"])
	assert.NotContains(t, adminInfo, "is_model_mapped")
	assert.NotContains(t, adminInfo, "upstream_model_name")
}

func TestGenerateTextOtherInfoRecordsMillisecondDuration(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	start := time.Now().Add(-1250 * time.Millisecond)
	relayInfo := &relaycommon.RelayInfo{
		StartTime:         start,
		FirstResponseTime: start.Add(250 * time.Millisecond),
		ChannelMeta:       &relaycommon.ChannelMeta{},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, 0, 1)

	durationMs, ok := other.Snapshot()["duration_ms"].(int64)
	require.True(t, ok)
	assert.GreaterOrEqual(t, durationMs, int64(1250))
}

func TestGenerateTextOtherInfoRecordsPersistentReasoningAsMode(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	relayInfo := &relaycommon.RelayInfo{
		Request: &dto.OpenAIResponsesRequest{
			Model: "gpt-6.3-astra",
			Reasoning: &dto.Reasoning{
				Experimental: []byte(`{"persistent":{"deadline":"24h"}}`),
			},
		},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, 0, 1)

	assert.Equal(t, "persistent", other.Snapshot()["reasoning_mode"])
	assert.NotContains(t, other.Snapshot(), "reasoning_effort")
}

func TestGenerateTextOtherInfoRecordsCodexPersistentWireAliasAsMode(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	relayInfo := &relaycommon.RelayInfo{
		Request: &dto.OpenAIResponsesRequest{
			Model:     "gpt-6.3-astra",
			Reasoning: &dto.Reasoning{Effort: "disabled"},
		},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, 0, 1)

	assert.Equal(t, "persistent", other.Snapshot()["reasoning_mode"])
	assert.NotContains(t, other.Snapshot(), "reasoning_effort")
}

func TestGenerateTextOtherInfoRecordsStreamTerminalDiagnostics(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	now := time.Now()
	streamStatus := relaycommon.NewStreamStatus()
	streamStatus.MarkResponseCommitted()
	streamStatus.MarkSemanticOutput()
	streamStatus.MarkUsageComplete()
	streamStatus.MarkClientGone(context.Canceled)
	streamStatus.SetDrainResult(relaycommon.StreamDrainCompleted)
	relayInfo := &relaycommon.RelayInfo{
		IsStream:          true,
		StartTime:         now,
		FirstResponseTime: now,
		StreamStatus:      streamStatus,
		ChannelMeta:       &relaycommon.ChannelMeta{},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, 0, 1)

	streamInfo, ok := other.Snapshot()["stream_status"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "error", streamInfo["status"])
	assert.Equal(t, "client_gone", streamInfo["end_reason"])
	assert.Equal(t, false, streamInfo["terminal_delivered"])
	assert.Equal(t, true, streamInfo["client_gone"])
	assert.Equal(t, true, streamInfo["response_committed"])
	assert.Equal(t, true, streamInfo["usage_complete"])
	assert.Equal(t, true, streamInfo["semantic_output_seen"])
	assert.Equal(t, "completed", streamInfo["drain_result"])
}

func TestAppendModelRoutingAdminInfoPreservesExistingAdminFields(t *testing.T) {
	other := model.NewLogOther()
	other.SetAdmin("quota_saturation", map[string]interface{}{"kind": "overflow"})

	AppendModelRoutingAdminInfo(other, true, "upstream-model")

	adminInfo, ok := other.Snapshot()["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Contains(t, adminInfo, "quota_saturation")
	assert.Equal(t, true, adminInfo["model_routing_checked"])
	assert.Equal(t, true, adminInfo["is_model_mapped"])
	assert.Equal(t, "upstream-model", adminInfo["upstream_model_name"])
}

func TestAppendModelRoutingAdminInfoRecordsCompletedUnroutedCheck(t *testing.T) {
	other := model.NewLogOther()

	AppendModelRoutingAdminInfo(other, false, "requested-model")

	adminInfo, ok := other.Snapshot()["admin_info"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, true, adminInfo["model_routing_checked"])
	assert.NotContains(t, adminInfo, "is_model_mapped")
	assert.NotContains(t, adminInfo, "upstream_model_name")
}
