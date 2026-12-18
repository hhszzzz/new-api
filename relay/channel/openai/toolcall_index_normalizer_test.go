package openai

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// faultyParallelReadStream mirrors production channel 273: two parallel Read
// calls share tool-call index 0 because the upstream keys calls by function
// name, and the second call's arguments arrive without an id or a name. A third
// call follows at index 1. Clients that concatenate fragments by index see
// `{"file_path":"/repo/AGENTS.md"}{"file_path":"/repo/web/AGENTS.md"}` and fail
// to parse it.
const faultyParallelReadStream = `data: {"id":"chatcmpl_faulty","object":"chat.completion.chunk","created":1710000000,"model":"provider-chat-model","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}
data: {"id":"chatcmpl_faulty","object":"chat.completion.chunk","created":1710000000,"model":"provider-chat-model","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_read_primary","type":"function","function":{"name":"Read","arguments":""}}]},"finish_reason":null}]}
data: {"id":"chatcmpl_faulty","object":"chat.completion.chunk","created":1710000000,"model":"provider-chat-model","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"file_path\":\"/repo/AGENTS.md\"}"}}]},"finish_reason":null}]}
data: {"id":"chatcmpl_faulty","object":"chat.completion.chunk","created":1710000000,"model":"provider-chat-model","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"file_path\":\"/repo/web/AGENTS.md\"}"}}]},"finish_reason":null}]}
data: {"id":"chatcmpl_faulty","object":"chat.completion.chunk","created":1710000000,"model":"provider-chat-model","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_grep_primary","type":"function","function":{"name":"Grep","arguments":"{\"pattern\":\"tool_calls\"}"}}]},"finish_reason":null}]}
data: {"id":"chatcmpl_faulty","object":"chat.completion.chunk","created":1710000000,"model":"provider-chat-model","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}
data: {"id":"chatcmpl_faulty","object":"chat.completion.chunk","created":1710000000,"model":"provider-chat-model","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}
data: [DONE]

`

func TestToolCallIndexNormalizerRepairsReusedToolCallIndex(t *testing.T) {
	normalizer := &toolCallIndexNormalizer{}
	payloads := faultyToolCallPayloads(t)
	rewritten := make([]dto.ChatCompletionsStreamResponse, len(payloads))
	for i, raw := range payloads {
		require.NoError(t, common.UnmarshalJsonStr(normalizer.rewriteStreamChunk(raw), &rewritten[i]))
	}

	first := rewritten[1].Choices[0].Delta.ToolCalls[0]
	require.NotNil(t, first.Index)
	assert.Equal(t, 0, *first.Index)
	assert.Equal(t, "call_read_primary", first.ID)

	firstArguments := rewritten[2].Choices[0].Delta.ToolCalls[0]
	require.NotNil(t, firstArguments.Index)
	assert.Equal(t, 0, *firstArguments.Index)
	assert.Equal(t, `{"file_path":"/repo/AGENTS.md"}`, firstArguments.Function.Arguments)

	second := rewritten[3].Choices[0].Delta.ToolCalls[0]
	require.NotNil(t, second.Index)
	assert.Equal(t, 1, *second.Index, "the reused slot must move to a fresh logical index")
	assert.True(t, strings.HasPrefix(second.ID, "call_"), "the split call needs a synthesized id, got %q", second.ID)
	assert.NotEqual(t, "call_read_primary", second.ID)
	assert.Equal(t, "function", second.Type)
	assert.Equal(t, "Read", second.Function.Name, "the split call inherits the reused slot's function name")
	assert.Equal(t, `{"file_path":"/repo/web/AGENTS.md"}`, second.Function.Arguments)

	third := rewritten[4].Choices[0].Delta.ToolCalls[0]
	require.NotNil(t, third.Index)
	assert.Equal(t, 2, *third.Index, "later calls must not collide with the split call")
	assert.Equal(t, "call_grep_primary", third.ID)
	assert.Equal(t, "Grep", third.Function.Name)
}

func TestToolCallIndexNormalizerKeepsSplitCallFragmentsTogether(t *testing.T) {
	normalizer := &toolCallIndexNormalizer{}
	frames := []string{
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"Read","arguments":"{}"}}]},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"file_path\":"}}]},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"/repo/C.md\"}"}}]},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"file_path\":\"/repo/D.md\"}"}}]},"finish_reason":null}]}`,
	}
	indexes := make([]int, len(frames))
	for i, raw := range frames {
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(normalizer.rewriteStreamChunk(raw), &chunk))
		require.NotNil(t, chunk.Choices[0].Delta.ToolCalls[0].Index)
		indexes[i] = *chunk.Choices[0].Delta.ToolCalls[0].Index
	}
	assert.Equal(t, []int{0, 1, 1, 2}, indexes)
}

func TestToolCallIndexNormalizerInheritsNameForNewIdInReusedSlot(t *testing.T) {
	normalizer := &toolCallIndexNormalizer{}
	frames := []string{
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_first","type":"function","function":{"name":"Read","arguments":"{\"file_path\":\"/repo/A.md\"}"}}]},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_second","function":{"arguments":"{\"file_path\":\"/repo/B.md\"}"}}]},"finish_reason":null}]}`,
	}
	var second dto.ToolCallResponse
	for i, raw := range frames {
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(normalizer.rewriteStreamChunk(raw), &chunk))
		if i == len(frames)-1 {
			second = chunk.Choices[0].Delta.ToolCalls[0]
		}
	}
	require.NotNil(t, second.Index)
	assert.Equal(t, 1, *second.Index)
	assert.Equal(t, "call_second", second.ID, "an explicit upstream id is preserved")
	assert.Equal(t, "Read", second.Function.Name, "the new call inherits the slot's function name")
	assert.Equal(t, `{"file_path":"/repo/B.md"}`, second.Function.Arguments)
}

func TestToolCallIndexNormalizerLeavesWellFormedChunksUntouched(t *testing.T) {
	normalizer := &toolCallIndexNormalizer{}
	frames := []string{
		`{"id":"chatcmpl_clean","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"lookup","arguments":"{\"q\":1}"}}]},"finish_reason":null}]}`,
		`{"id":"chatcmpl_clean","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"fetch","arguments":"{\"u\":2}"}}]},"finish_reason":null}]}`,
		`{"id":"chatcmpl_clean","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"plain text"},"finish_reason":"stop"}]}`,
	}
	for _, raw := range frames {
		assert.Equal(t, raw, normalizer.rewriteStreamChunk(raw), "well-formed chunks must pass through byte-identical")
	}
}

// TestChatUpstreamRepairsDuplicateToolCallIndexForMessagesClient covers the
// Claude Code path: each parallel Read call must become its own tool_use block
// with a single valid JSON input.
func TestChatUpstreamRepairsDuplicateToolCallIndexForMessagesClient(t *testing.T) {
	withOpenAIProtocolStreamTestMode(t)
	c, recorder, resp, info := newResponsesChatTestContext(t, faultyParallelReadStream, true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	info.RelayMode = relayconstant.RelayModeChatCompletions
	info.RelayFormat = types.RelayFormatClaude
	info.OriginModelName = "claude-public"
	info.ChannelMeta.UpstreamModelName = "provider-chat-model"
	info.ClaudeConvertInfo = &relaycommon.ClaudeConvertInfo{LastMessagesType: relaycommon.LastMessageTypeNone}

	usage, apiErr := OaiStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 18, usage.TotalTokens)

	toolUses, stopReason := collectClaudeToolUses(t, recorder.Body.String())
	require.Len(t, toolUses, 3)
	assert.Equal(t, []string{"Read", "Read", "Grep"}, []string{toolUses[0].name, toolUses[1].name, toolUses[2].name})
	assert.Equal(t, "call_read_primary", toolUses[0].id)
	assert.True(t, strings.HasPrefix(toolUses[1].id, "call_"), "split call id %q must be synthesized", toolUses[1].id)
	assert.NotEqual(t, toolUses[0].id, toolUses[1].id)
	assert.Equal(t, "call_grep_primary", toolUses[2].id)
	assert.Equal(t, 0, toolUses[0].blockIndex)
	assert.Equal(t, 1, toolUses[1].blockIndex)
	assert.Equal(t, 2, toolUses[2].blockIndex)
	assert.Equal(t, map[string]any{"file_path": "/repo/AGENTS.md"}, toolUses[0].input)
	assert.Equal(t, map[string]any{"file_path": "/repo/web/AGENTS.md"}, toolUses[1].input)
	assert.Equal(t, map[string]any{"pattern": "tool_calls"}, toolUses[2].input)
	assert.Equal(t, "tool_use", stopReason)
}

// TestChatUpstreamRepairsDuplicateToolCallIndexForResponsesClient covers the
// Codex path: the Responses converter rejects a chat index that changes id
// after streaming started, so the repaired stream must yield three independent
// function_call items.
func TestChatUpstreamRepairsDuplicateToolCallIndexForResponsesClient(t *testing.T) {
	withOpenAIProtocolStreamTestMode(t)
	c, recorder, resp, info := newResponsesChatTestContext(t, faultyParallelReadStream, true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info.RelayFormat = types.RelayFormatOpenAIResponses
	info.OriginModelName = "gpt-public"
	info.ChannelMeta.UpstreamModelName = "provider-chat-model"

	usage, apiErr := OaiChatToResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 18, usage.TotalTokens)

	calls := collectResponsesFunctionCalls(t, recorder.Body.String())
	require.Len(t, calls, 3)
	assert.Equal(t, []string{"Read", "Read", "Grep"}, []string{calls[0].name, calls[1].name, calls[2].name})
	assert.Equal(t, "call_read_primary", calls[0].callID)
	assert.NotEmpty(t, calls[1].callID)
	assert.NotEqual(t, calls[0].callID, calls[1].callID)
	assert.Equal(t, "call_grep_primary", calls[2].callID)
	assert.Equal(t, map[string]any{"file_path": "/repo/AGENTS.md"}, calls[0].input)
	assert.Equal(t, map[string]any{"file_path": "/repo/web/AGENTS.md"}, calls[1].input)
	assert.Equal(t, map[string]any{"pattern": "tool_calls"}, calls[2].input)
}

// faultyToolCallPayloads extracts the JSON payloads of the fault fixture.
func faultyToolCallPayloads(t *testing.T) []string {
	t.Helper()
	var payloads []string
	for line := range strings.SplitSeq(faultyParallelReadStream, "\n") {
		if strings.HasPrefix(line, "data: {") {
			payloads = append(payloads, strings.TrimPrefix(line, "data: "))
		}
	}
	require.NotEmpty(t, payloads)
	return payloads
}

type sseFrame struct {
	event string
	data  string
}

// parseEventFrames splits an SSE body into event/data frames.
func parseEventFrames(body string) []sseFrame {
	var frames []sseFrame
	for frame := range strings.SplitSeq(body, "\n\n") {
		var parsed sseFrame
		for line := range strings.SplitSeq(frame, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				parsed.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				parsed.data = strings.TrimPrefix(line, "data: ")
			}
		}
		if parsed.event != "" && parsed.data != "" {
			frames = append(frames, parsed)
		}
	}
	return frames
}

// decodeJSONObject requires raw to be one complete JSON object.
func decodeJSONObject(t *testing.T, raw string) map[string]any {
	t.Helper()
	var value map[string]any
	require.NoErrorf(t, common.UnmarshalJsonStr(raw, &value), "tool arguments %q must be a single JSON object", raw)
	return value
}

type claudeToolUse struct {
	blockIndex int
	id         string
	name       string
	input      map[string]any
}

type claudeStreamPayload struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	ContentBlock struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
}

// collectClaudeToolUses reassembles tool_use blocks from an Anthropic SSE body.
func collectClaudeToolUses(t *testing.T, body string) ([]claudeToolUse, string) {
	t.Helper()
	var (
		toolUses   []claudeToolUse
		arguments  = make(map[int]*strings.Builder)
		stopReason string
	)
	for _, frame := range parseEventFrames(body) {
		var payload claudeStreamPayload
		require.NoError(t, common.UnmarshalJsonStr(frame.data, &payload))
		switch payload.Type {
		case "content_block_start":
			if payload.ContentBlock.Type != "tool_use" {
				continue
			}
			toolUses = append(toolUses, claudeToolUse{
				blockIndex: payload.Index,
				id:         payload.ContentBlock.ID,
				name:       payload.ContentBlock.Name,
			})
		case "content_block_delta":
			if payload.Delta.Type != "input_json_delta" {
				continue
			}
			builder := arguments[payload.Index]
			if builder == nil {
				builder = &strings.Builder{}
				arguments[payload.Index] = builder
			}
			builder.WriteString(payload.Delta.PartialJSON)
		case "message_delta":
			stopReason = payload.Delta.StopReason
		}
	}
	for i := range toolUses {
		builder := arguments[toolUses[i].blockIndex]
		require.NotNilf(t, builder, "tool_use block %d (%s) streamed no input_json_delta", toolUses[i].blockIndex, toolUses[i].name)
		toolUses[i].input = decodeJSONObject(t, builder.String())
	}
	return toolUses, stopReason
}

type responsesFunctionCall struct {
	callID string
	name   string
	input  map[string]any
}

type responsesStreamPayload struct {
	Type   string `json:"type"`
	ItemID string `json:"item_id"`
	Delta  string `json:"delta"`
	Item   struct {
		Type   string `json:"type"`
		ID     string `json:"id"`
		CallID string `json:"call_id"`
		Name   string `json:"name"`
	} `json:"item"`
}

// collectResponsesFunctionCalls reassembles function_call items and their
// arguments from a Responses SSE body.
func collectResponsesFunctionCalls(t *testing.T, body string) []responsesFunctionCall {
	t.Helper()
	var (
		calls     []responsesFunctionCall
		order     = make(map[string]int)
		arguments = make(map[string]*strings.Builder)
	)
	for _, frame := range parseEventFrames(body) {
		var payload responsesStreamPayload
		require.NoError(t, common.UnmarshalJsonStr(frame.data, &payload))
		switch payload.Type {
		case "response.output_item.added":
			if payload.Item.Type != "function_call" {
				continue
			}
			order[payload.Item.ID] = len(calls)
			calls = append(calls, responsesFunctionCall{callID: payload.Item.CallID, name: payload.Item.Name})
		case "response.function_call_arguments.delta":
			if _, ok := order[payload.ItemID]; !ok {
				continue
			}
			builder := arguments[payload.ItemID]
			if builder == nil {
				builder = &strings.Builder{}
				arguments[payload.ItemID] = builder
			}
			builder.WriteString(payload.Delta)
		}
	}
	for itemID, index := range order {
		builder := arguments[itemID]
		require.NotNilf(t, builder, "function call %q streamed no argument delta", calls[index].name)
		calls[index].input = decodeJSONObject(t, builder.String())
	}
	return calls
}
