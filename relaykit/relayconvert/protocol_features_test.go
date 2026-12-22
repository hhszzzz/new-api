package relayconvert

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnalyzeConversionFeaturesMessagesContextManagement(t *testing.T) {
	features := RequestFeatureSet{HasContextManagement: true}

	// The "safe" policy keeps best-effort directives required: only lossy
	// conversion may drop context_management.
	reason, losses := AnalyzeConversionFeatures(ProtocolMessages, ProtocolChat, features, true, false)
	assert.Equal(t, "context_management requires its native Messages upstream", reason)
	assert.Empty(t, losses)

	reason, losses = AnalyzeConversionFeatures(ProtocolMessages, ProtocolChat, features, true, true)
	assert.Empty(t, reason)
	assert.Equal(t, []string{"context_management"}, losses)

	// Messages edits are evaluated by the gateway, including Responses routes.
	for _, target := range []Protocol{ProtocolResponses, ProtocolGemini} {
		reason, losses = AnalyzeConversionFeatures(ProtocolMessages, target, features, true, true)
		assert.Empty(t, reason)
		assert.Equal(t, []string{"context_management"}, losses)
	}
}

func TestClaudeCodeDeferredToolsMaterializeInChat(t *testing.T) {
	body := []byte(`{
		"model":"deepseek-v4.1-flash-1214",
		"max_tokens":64,
		"tools":[
			{"name":"mcp__git__status","input_schema":{"type":"object"},"defer_loading":true},
			{"name":"mcp__git__old_status","input_schema":{"type":"object"},"defer_loading":true}
		],
		"messages":[
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_search","name":"ToolSearch","input":{"query":"git status"}}]},
			{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"toolu_search","content":[
					{"type":"tool_reference","tool_name":"mcp__git__status"},
					{"type":"tool_reference","tool_name":"mcp__git__old_status"},
					{"type":"tool_search_tool_result","content":"Search completed"}
				]},
				{"type":"text","text":"Use the discovered tool."}
			]},
			{"role":"system","content":[
				{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"mcp__git__log","description":"Read git history","input_schema":{"type":"object","properties":{"path":{"type":"string"}}}}}},
				{"type":"tool_removal","tool":{"type":"tool_reference","name":"mcp__git__old_status"}}
			]}
		]
	}`)

	features, err := ExtractRequestFeatureSet(ProtocolMessages, body)
	require.NoError(t, err)

	plans, err := PlanConversions(
		ProtocolMessages,
		OperationGenerate,
		TransportHTTP,
		[]Protocol{ProtocolChat},
		features,
		"safe",
	)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	assert.Empty(t, plans[0].Losses)

	var request dto.ClaudeRequest
	require.NoError(t, kitutil.Unmarshal(body, &request))
	require.Len(t, request.GetTools(), 2)
	converted, err := ClaudeMessagesRequestToOpenAIChat(request, nil)
	require.NoError(t, err)
	require.Len(t, converted.Tools, 2)
	assert.Equal(t, []string{"mcp__git__status", "mcp__git__log"}, []string{converted.Tools[0].Function.Name, converted.Tools[1].Function.Name})
	assert.Equal(t, "Read git history", converted.Tools[1].Function.Description)
	assert.JSONEq(t, `{"type":"object","properties":{"path":{"type":"string"}}}`, string(converted.Tools[1].Function.Parameters))
	require.Len(t, converted.Messages, 3)
	toolResult := converted.Messages[1].StringContent()
	assert.Contains(t, toolResult, `"type":"tool_reference"`)
	assert.Contains(t, toolResult, `"tool_name":"mcp__git__status"`)
	userContent := converted.Messages[2].ParseContent()
	require.Len(t, userContent, 1)
	assert.Equal(t, "Use the discovered tool.", userContent[0].Text)

	hostedToolBody := []byte(`{
		"model":"claude-test",
		"messages":[{"role":"system","content":[
			{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"type":"bash_20250124","name":"bash"}}}
		]}]
	}`)
	hostedFeatures, err := ExtractRequestFeatureSet(ProtocolMessages, hostedToolBody)
	require.NoError(t, err)
	_, err = PlanConversions(ProtocolMessages, OperationGenerate, TransportHTTP, []Protocol{ProtocolChat}, hostedFeatures, "safe")
	require.ErrorContains(t, err, "server tool")
}
