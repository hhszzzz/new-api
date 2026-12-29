package gemini

import (
	"bytes"
	"context"
	"fmt"
	hostdto "github.com/QuantumNous/new-api/dto"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaymode "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/channelcompat"
	"github.com/QuantumNous/new-api/service/protocolstate"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamResponseGeminiChat2OpenAIAttachesUsageMetadata(t *testing.T) {
	t.Parallel()

	withUsage, isStop := relayconvert.StreamResponseGeminiChat2OpenAI(&dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hello"}},
			},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:     3868,
			CandidatesTokenCount: 0,
			TotalTokenCount:      3868,
		},
	})
	require.False(t, isStop)
	require.NotNil(t, withUsage)
	require.NotNil(t, withUsage.Usage)
	require.Equal(t, 3868, withUsage.Usage.PromptTokens)
	require.Equal(t, 3868, withUsage.Usage.TotalTokens)
	require.NotNil(t, withUsage.Usage.BillingUsage)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, withUsage.Usage.BillingUsage.Source)
	require.Equal(t, dto.BillingUsageSemanticGemini, withUsage.Usage.BillingUsage.Semantic)
	require.NotNil(t, withUsage.Usage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, 3868, withUsage.Usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	require.False(t, withUsage.Usage.BillingUsage.Estimated)

	withoutUsage, _ := relayconvert.StreamResponseGeminiChat2OpenAI(&dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hello"}},
			},
		}},
	})
	require.NotNil(t, withoutUsage)
	require.Nil(t, withoutUsage.Usage)
}

func TestGeminiChatStreamHandlerClaudeFirstFrameUsesUpstreamUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatClaude,
		OriginModelName: "gemini-2.5-flash",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-2.5-flash",
		},
		ClaudeConvertInfo: &relaycommon.ClaudeConvertInfo{
			LastMessagesType: relaycommon.LastMessageTypeNone,
		},
	}
	info.SetEstimatePromptTokens(4994)

	finishReason := "STOP"
	chunkData, err := common.Marshal(dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hello"}},
			},
			FinishReason: &finishReason,
		}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount: 3868,
			TotalTokenCount:  3868,
		},
	})
	require.NoError(t, err)
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader([]byte("data: " + string(chunkData) + "\n" + "data: [DONE]\n"))),
	}

	usage, newAPIError := GeminiChatStreamHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 3868, usage.PromptTokens)

	var startUsage, deltaUsage *dto.ClaudeUsage
	for line := range strings.SplitSeq(recorder.Body.String(), "\n") {
		payload, ok := strings.CutPrefix(strings.TrimSpace(line), "data: ")
		if !ok {
			continue
		}
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(payload, &event); err != nil {
			continue
		}
		switch event.Type {
		case "message_start":
			if event.Message != nil {
				startUsage = event.Message.Usage
			}
		case "message_delta":
			deltaUsage = event.Usage
		}
	}

	require.NotNil(t, startUsage)
	require.Equal(t, 3868, startUsage.InputTokens)
	require.NotNil(t, startUsage.BillingUsage)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, startUsage.BillingUsage.Source)
	require.Equal(t, dto.BillingUsageSemanticGemini, startUsage.BillingUsage.Semantic)
	require.NotNil(t, startUsage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, 3868, startUsage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	require.False(t, startUsage.BillingUsage.Estimated)

	require.NotNil(t, deltaUsage)
	require.Equal(t, 3868, deltaUsage.InputTokens)
	require.NotNil(t, deltaUsage.BillingUsage)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, deltaUsage.BillingUsage.Source)
	require.Equal(t, dto.BillingUsageSemanticGemini, deltaUsage.BillingUsage.Semantic)
	require.NotNil(t, deltaUsage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, 3868, deltaUsage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
}

func TestGeminiChatHandlerCompletionTokensExcludeToolUsePromptTokens(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatGemini,
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "ok"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        151,
			ToolUsePromptTokenCount: 18329,
			CandidatesTokenCount:    1089,
			ThoughtsTokenCount:      1120,
			TotalTokenCount:         20689,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiChatHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 18480, usage.PromptTokens)
	require.Equal(t, 2209, usage.CompletionTokens)
	require.Equal(t, 20689, usage.TotalTokens)
	require.Equal(t, 1120, usage.CompletionTokenDetails.ReasoningTokens)
}

func TestGeminiMessagesHandlerUsesCCSwitchVisiblePartSemantics(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set(common.RequestIdKey, "gemini-messages-visible-parts")

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatClaude,
		OriginModelName: "public-model",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-test",
		},
	}
	stop := "STOP"
	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				FinishReason: &stop,
				Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{
					{Thought: true, Text: "private chain of thought"},
					{Text: "answer"},
					{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "aGVsbG8="}},
				}},
			},
			{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "second candidate"}}}},
		},
		UsageMetadata:    dto.GeminiUsageMetadata{PromptTokenCount: 2, CandidatesTokenCount: 1, TotalTokenCount: 3},
		HasUsageMetadata: true,
	}
	body, err := common.Marshal(payload)
	require.NoError(t, err)

	usage, apiError := GeminiChatHandler(c, info, &http.Response{Body: io.NopCloser(bytes.NewReader(body))})
	require.Nil(t, apiError)
	require.NotNil(t, usage)
	var response dto.ClaudeResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Len(t, response.Content, 2)
	assert.Equal(t, "text", response.Content[0].Type)
	assert.Equal(t, "answer", response.Content[0].GetText())
	assert.Equal(t, "image", response.Content[1].Type)
	require.NotNil(t, response.Content[1].Source)
	assert.Equal(t, "aGVsbG8=", response.Content[1].Source.Data)
	assert.NotContains(t, recorder.Body.String(), "private chain of thought")
	assert.NotContains(t, recorder.Body.String(), "second candidate")
}

func TestGeminiStreamHandlerCompletionTokensExcludeToolUsePromptTokens(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}

	chunk := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "partial"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        151,
			ToolUsePromptTokenCount: 18329,
			CandidatesTokenCount:    1089,
			ThoughtsTokenCount:      1120,
			TotalTokenCount:         20689,
		},
	}

	chunkData, err := common.Marshal(chunk)
	require.NoError(t, err)

	streamBody := []byte("data: " + string(chunkData) + "\n" + "data: [DONE]\n")
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(streamBody)),
	}

	usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 18480, usage.PromptTokens)
	require.Equal(t, 2209, usage.CompletionTokens)
	require.Equal(t, 20689, usage.TotalTokens)
	require.Equal(t, 1120, usage.CompletionTokenDetails.ReasoningTokens)
}

func TestGeminiProtocolBridgeStreamReturnsInitialUnsupportedErrorWithoutWriting(t *testing.T) {
	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	tests := []struct {
		name        string
		path        string
		relayFormat types.RelayFormat
		handler     func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *hosttypes.NewAPIError)
	}{
		{
			name:        "responses entry",
			path:        "/v1/responses",
			relayFormat: types.RelayFormatOpenAIResponses,
			handler:     GeminiResponsesStreamHandler,
		},
		{
			name:        "messages entry",
			path:        "/v1/messages",
			relayFormat: types.RelayFormatClaude,
			handler: func(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
				return GeminiChatStreamHandler(c, info, resp)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, test.path, nil)
			c.Set(common.RequestIdKey, "gemini-protocol-unsupported-test")

			info := &relaycommon.RelayInfo{
				IsStream:        true,
				DisablePing:     true,
				RelayFormat:     test.relayFormat,
				OriginModelName: "public-model",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gemini-test",
				},
			}
			response := &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body: io.NopCloser(strings.NewReader(
					"data: {\"error\":{\"message\":\"unsupported endpoint /v1beta/models/gemini-test:streamGenerateContent\"}}\n\n",
				)),
			}

			_, apiError := test.handler(c, info, response)

			require.NotNil(t, apiError)
			require.True(t, apiError.HasProtocolUnsupportedEvidence())
			require.Contains(t, apiError.Error(), "unsupported endpoint")
			require.False(t, c.Writer.Written())
			require.Empty(t, recorder.Body.String())
		})
	}
}

func TestGeminiResponsesStreamDoesNotHideUnsupportedErrorAfterOutput(t *testing.T) {
	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(common.RequestIdKey, "gemini-protocol-partial-test")

	info := &relaycommon.RelayInfo{
		IsStream:        true,
		DisablePing:     true,
		RelayFormat:     types.RelayFormatOpenAIResponses,
		OriginModelName: "public-model",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-test",
		},
	}
	chunk := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "partial"}},
			},
		}},
	}
	chunkData, err := common.Marshal(chunk)
	require.NoError(t, err)
	streamBody := "data: " + string(chunkData) + "\n\n" +
		"data: {\"error\":{\"message\":\"unsupported endpoint /v1beta/models/gemini-test:streamGenerateContent\"}}\n\n"

	_, apiError := GeminiResponsesStreamHandler(c, info, &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(streamBody)),
	})

	require.NotNil(t, apiError)
	require.True(t, apiError.HasProtocolUnsupportedEvidence())
	require.True(t, c.Writer.Written())
	require.Contains(t, recorder.Body.String(), "partial")
}

func TestGeminiStreamHandlerReturnsMalformedChunkError(t *testing.T) {
	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info := &relaycommon.RelayInfo{
		DisablePing: true,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
	}

	_, apiError := geminiStreamHandler(c, info, &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("data: {not-json}\n\n")),
	}, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})

	require.NotNil(t, apiError)
	require.Contains(t, apiError.Error(), "failed to unmarshal Gemini stream response")
	require.Equal(t, types.ErrorCodeBadResponseBody, apiError.GetErrorCode())
}

func TestGeminiTextGenerationHandlerPromptTokensIncludeToolUsePromptTokens(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-flash-preview:generateContent", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "ok"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        151,
			ToolUsePromptTokenCount: 18329,
			CandidatesTokenCount:    1089,
			ThoughtsTokenCount:      1120,
			TotalTokenCount:         20689,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiTextGenerationHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 18480, usage.PromptTokens)
	require.Equal(t, 2209, usage.CompletionTokens)
	require.Equal(t, 20689, usage.TotalTokens)
	require.Equal(t, 1120, usage.CompletionTokenDetails.ReasoningTokens)
}

func TestGeminiChatHandlerUsesEstimatedPromptTokensWhenUsagePromptMissing(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatGemini,
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "ok"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        0,
			ToolUsePromptTokenCount: 0,
			CandidatesTokenCount:    90,
			ThoughtsTokenCount:      10,
			TotalTokenCount:         110,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiChatHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.Equal(t, 100, usage.CompletionTokens)
	require.Equal(t, 110, usage.TotalTokens)
}

func TestGeminiStreamHandlerUsesEstimatedPromptTokensWhenUsagePromptMissing(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	chunk := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "partial"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        0,
			ToolUsePromptTokenCount: 0,
			CandidatesTokenCount:    90,
			ThoughtsTokenCount:      10,
			TotalTokenCount:         110,
		},
	}

	chunkData, err := common.Marshal(chunk)
	require.NoError(t, err)

	streamBody := []byte("data: " + string(chunkData) + "\n" + "data: [DONE]\n")
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(streamBody)),
	}

	usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.Equal(t, 100, usage.CompletionTokens)
	require.Equal(t, 110, usage.TotalTokens)
}

func TestGeminiTextGenerationHandlerUsesEstimatedPromptTokensWhenUsagePromptMissing(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-flash-preview:generateContent", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "ok"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        0,
			ToolUsePromptTokenCount: 0,
			CandidatesTokenCount:    90,
			ThoughtsTokenCount:      10,
			TotalTokenCount:         110,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiTextGenerationHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.Equal(t, 100, usage.CompletionTokens)
	require.Equal(t, 110, usage.TotalTokens)
}

func TestGeminiChatHandlerMissingUsageMetadataBuildsEstimatedBillingUsage(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatGemini,
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	body := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}`)
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiChatHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.NotNil(t, usage.BillingUsage)
	require.True(t, usage.BillingUsage.Estimated)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, usage.BillingUsage.Source)
	require.Equal(t, dto.BillingUsageSemanticGemini, usage.BillingUsage.Semantic)
	require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, usage.PromptTokens, usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	require.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
	require.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestGeminiStreamHandlerPromptOnlyUsageMetadataEstimatesCompletionTokens(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	for _, tc := range []struct {
		name      string
		part      dto.GeminiPart
		usageText string
	}{
		{"text", dto.GeminiPart{Text: "partial streamed answer before disconnect"}, "partial streamed answer before disconnect"},
		// An agent turn that only calls a tool still produced output tokens.
		{"function call", dto.GeminiPart{FunctionCall: &dto.FunctionCall{FunctionName: "read_file", Arguments: map[string]any{"path": "main.go"}}}, `read_file{"path":"main.go"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

			info := &relaycommon.RelayInfo{
				OriginModelName: "gemini-3-flash-preview",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gemini-3-flash-preview",
				},
			}
			info.SetEstimatePromptTokens(20)

			// Simulates a client aborting the stream before the final chunk: output was
			// streamed but the last observed usageMetadata only carries prompt tokens.
			chunk := dto.GeminiChatResponse{
				Candidates: []dto.GeminiChatCandidate{
					{
						Content: dto.GeminiChatContent{
							Role:  "model",
							Parts: []dto.GeminiPart{tc.part},
						},
					},
				},
				UsageMetadata: dto.GeminiUsageMetadata{
					PromptTokenCount: 151,
					TotalTokenCount:  151,
				},
			}

			chunkData, err := common.Marshal(chunk)
			require.NoError(t, err)

			streamBody := []byte("data: " + string(chunkData) + "\n" + "data: [DONE]\n")
			resp := &http.Response{
				Body: io.NopCloser(bytes.NewReader(streamBody)),
			}

			usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
				return true
			})
			require.Nil(t, newAPIError)
			require.NotNil(t, usage)
			require.Equal(t, 151, usage.PromptTokens)
			require.Equal(t, tokenkit.Estimate("gemini-3-flash-preview", tc.usageText), usage.CompletionTokens)
			require.Greater(t, usage.CompletionTokens, 0)
			require.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
			require.NotNil(t, usage.BillingUsage)
			require.True(t, usage.BillingUsage.Estimated)
			require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
			require.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
			require.True(t, info.StreamStatus.Snapshot().SemanticOutput)
		})
	}
}

func TestGeminiChatStreamHandlerRejectsTruncatedStream(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, "gemini-chat-truncated-test")

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		IsStream:        true,
		DisablePing:     true,
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "gemini-test",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-test",
		},
	}
	chunk := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "partial"}},
			},
		}},
	}
	chunkData, err := common.Marshal(chunk)
	require.NoError(t, err)
	streamBody := strings.Join([]string{
		"data: " + string(chunkData),
		"",
		"data: [DONE]",
		"",
	}, "\n")

	usage, apiError := GeminiChatStreamHandler(c, info, &http.Response{
		Body: io.NopCloser(strings.NewReader(streamBody)),
	})

	require.NotNil(t, usage)
	require.NotNil(t, apiError)
	require.Contains(t, apiError.Error(), "terminal finish reason")
	require.Contains(t, recorder.Body.String(), `"content":"partial"`)
	require.NotContains(t, recorder.Body.String(), `"finish_reason":"stop"`)
}

func TestGeminiMessagesStreamMarksProtocolAttemptComplete(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set(common.RequestIdKey, "gemini-messages-complete-test")
	common.SetContextKey(c, constant.ContextKeyProtocolPlan, channelcompat.ProtocolPlan{
		RequestProtocol:  channelcompat.ProtocolMessages,
		UpstreamProtocol: channelcompat.ProtocolGemini,
		Status:           channelcompat.StatusConvertible,
		SelectionMode:    hostdto.ProtocolSelectionModeAuto,
		Features:         channelcompat.RequestFeatureSet{Stream: true},
	})

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		IsStream:        true,
		DisablePing:     true,
		RelayFormat:     types.RelayFormatClaude,
		OriginModelName: "public-model",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-test",
		},
	}
	stop := "STOP"
	chunks := []dto.GeminiChatResponse{
		{
			Candidates: []dto.GeminiChatCandidate{{
				Content: dto.GeminiChatContent{Role: "model", Parts: []dto.GeminiPart{
					{Thought: true, Text: "private chain of thought"},
					{Text: "hello"},
				}},
			}},
		},
		{
			Candidates:       []dto.GeminiChatCandidate{{FinishReason: &stop}},
			UsageMetadata:    dto.GeminiUsageMetadata{PromptTokenCount: 2, CandidatesTokenCount: 1, TotalTokenCount: 3},
			HasUsageMetadata: true,
		},
	}
	streamLines := make([]string, 0, len(chunks)+2)
	for _, chunk := range chunks {
		data, err := common.Marshal(chunk)
		require.NoError(t, err)
		streamLines = append(streamLines, "data: "+string(data), "")
	}
	streamLines = append(streamLines, "data: [DONE]", "")

	usage, apiError := GeminiChatStreamHandler(c, info, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(strings.Join(streamLines, "\n"))),
	})

	require.Nil(t, apiError)
	require.NotNil(t, usage)
	assert.True(t, protocolstate.AttemptCompleted(c))
	assert.Contains(t, recorder.Body.String(), `"type":"message_stop"`)
	assert.NotContains(t, recorder.Body.String(), "private chain of thought")
	assert.NotContains(t, recorder.Body.String(), "thinking_delta")
}

func TestGeminiChatHandlerPromptOnlyUsageMetadataEstimatesCompletionTokens(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatGemini,
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "answer text without candidate token count"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount: 151,
			TotalTokenCount:  151,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiChatHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 151, usage.PromptTokens)
	require.Greater(t, usage.CompletionTokens, 0)
	require.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
	require.NotNil(t, usage.BillingUsage)
	require.True(t, usage.BillingUsage.Estimated)
}

func TestGeminiStreamHandlerEmptyUsageMetadataBuildsEstimatedBillingUsage(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	streamBody := []byte("data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"partial\"}]}}],\"usageMetadata\":{}}\n" + "data: [DONE]\n")
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(streamBody)),
	}

	usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.NotNil(t, usage.BillingUsage)
	require.True(t, usage.BillingUsage.Estimated)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, usage.BillingUsage.Source)
	require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, usage.PromptTokens, usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	require.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
	require.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestGeminiNativeResponseRedactsRoutedModelVersion(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-public:generateContent", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName:      "gemini-public",
		UserModelRouteId:     7,
		RouteTargetModelName: "provider-gemini-private",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "provider-gemini-private",
		},
	}
	responseBody := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"provider-gemini-private remains content"}]}}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2},"modelVersion":"provider-gemini-private"}`)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(responseBody)),
	}

	usage, newAPIError := GeminiTextGenerationHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Contains(t, recorder.Body.String(), `"modelVersion":"gemini-public"`)
	require.Contains(t, recorder.Body.String(), `"text":"provider-gemini-private remains content"`)
	require.NotContains(t, recorder.Body.String(), `"modelVersion":"provider-gemini-private"`)
}

func TestGeminiNativeStreamRedactsRoutedModelVersion(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-public:streamGenerateContent", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		OriginModelName:      "gemini-public",
		UserModelRouteId:     7,
		RouteTargetModelName: "provider-gemini-private",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "provider-gemini-private",
		},
	}
	streamBody := []byte("data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"provider-gemini-private remains content\"}]}}],\"usageMetadata\":{\"promptTokenCount\":1,\"candidatesTokenCount\":1,\"totalTokenCount\":2},\"modelVersion\":\"provider-gemini-private\"}\n\ndata: [DONE]\n\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(streamBody)),
	}

	usage, newAPIError := GeminiTextGenerationStreamHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Contains(t, recorder.Body.String(), `"modelVersion":"gemini-public"`)
	require.Contains(t, recorder.Body.String(), `"text":"provider-gemini-private remains content"`)
	require.NotContains(t, recorder.Body.String(), `"modelVersion":"provider-gemini-private"`)
}

// geminiInlineFrame is one stream frame carrying a single inlineData part.
func geminiInlineFrame(mimeType, data string) string {
	return `{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"` + mimeType + `","data":"` + data + `"}}]},"index":0}],"modelVersion":"gemini-3.8-flash-lite-tts"}`
}

// pcm100ms is 4800 bytes of base64 PCM: 100 ms of 16-bit mono audio at 24 kHz.
var pcm100ms = strings.Repeat("A", 6400)

// Without billable usageMetadata, inline output is estimated from the payload:
// 1400 tokens per image, and 25 tokens per second of PCM audio (the Gemini TTS
// rate) with the length taken from the PCM byte count. Audio whose length
// cannot be measured, and non-image media, add nothing. A relay that answered
// a text request with audio/l16 chunks must not bill each chunk as an image.
func TestGeminiStreamHandlerWithoutUsageMetadataEstimatesInlineOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	l16Chunk := geminiInlineFrame("audio/l16; rate=24000; channels=1", pcm100ms)
	for _, tc := range []struct {
		name                 string
		frames               []string
		wantCompletionTokens int
		wantAudioTokens      int
	}{
		{
			// 0.3 s of audio: ceil(0.3 * 25) = 8.
			name: "pcm audio chunks",
			frames: []string{
				l16Chunk,
				l16Chunk,
				l16Chunk,
			},
			wantCompletionTokens: 8,
			wantAudioTokens:      8,
		},
		{
			// 1 s of audio in the Gemini API's own mimeType form.
			name:                 "pcm audio with codec parameter",
			frames:               []string{geminiInlineFrame("audio/L16;codec=pcm;rate=24000", strings.Repeat(pcm100ms, 10))},
			wantCompletionTokens: 25,
			wantAudioTokens:      25,
		},
		{
			name:                 "audio without a measurable length",
			frames:               []string{geminiInlineFrame("audio/mpeg", pcm100ms), geminiInlineFrame("audio/l16; rate=1", pcm100ms)},
			wantCompletionTokens: 0,
		},
		{
			// One byte is not a whole 16-bit sample.
			name:                 "pcm audio with a partial sample",
			frames:               []string{geminiInlineFrame("audio/l16; rate=24000; channels=1", "AA==")},
			wantCompletionTokens: 0,
		},
		{
			// Invalid base64 is not audio, so its length bills nothing.
			name:                 "pcm audio with invalid base64",
			frames:               []string{geminiInlineFrame("audio/l16; rate=24000; channels=1", strings.Repeat("A!", 3200))},
			wantCompletionTokens: 0,
		},
		{
			name:                 "image chunks",
			frames:               []string{geminiInlineFrame("image/png", "iVBORw0KGgo="), geminiInlineFrame("image/png", "iVBORw0KGgo=")},
			wantCompletionTokens: 2 * 1400,
		},
		{
			// MIME types are case-insensitive (RFC 2045).
			name:                 "uppercase image mimeType",
			frames:               []string{geminiInlineFrame("IMAGE/PNG", "iVBORw0KGgo=")},
			wantCompletionTokens: 1400,
		},
		{
			// Payload-less image parts bill nothing.
			name:                 "image chunk without payload",
			frames:               []string{geminiInlineFrame("image/png", "")},
			wantCompletionTokens: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

			info := &relaycommon.RelayInfo{
				OriginModelName: "gemini-3.8-flash",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gemini-3.8-flash",
				},
			}
			info.SetEstimatePromptTokens(20)

			var streamBody strings.Builder
			for _, frame := range tc.frames {
				streamBody.WriteString("data: " + frame + "\n\n")
			}
			resp := &http.Response{
				Body: io.NopCloser(strings.NewReader(streamBody.String())),
			}

			usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
				return true
			})
			require.Nil(t, newAPIError)
			require.NotNil(t, usage)
			assert.Equal(t, tc.wantCompletionTokens, usage.CompletionTokens)
			assert.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
			require.NotNil(t, usage.BillingUsage)
			require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
			assert.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
			// Tiered expressions price ao from the settled audio output detail.
			settled, ok := usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			assert.Equal(t, tc.wantAudioTokens, settled.CompletionTokenDetails.AudioTokens)
		})
	}
}

// When upstream reports no completion tokens, with prompt-only usageMetadata or
// none at all, the stream and non-stream paths apply the same inline output
// estimate.
func TestGeminiHandlersWithoutCompletionUsageEstimateInlineOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	audioPart := dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "audio/l16; rate=24000; channels=1", Data: pcm100ms}}
	imagePart := dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "iVBORw0KGgo="}}
	textPart := dto.GeminiPart{Text: "spoken output"}
	textTokens := tokenkit.Estimate("gemini-3.8-flash", textPart.Text)

	for _, tc := range []struct {
		name                 string
		parts                []dto.GeminiPart
		wantCompletionTokens int
		wantAudioTokens      int
		wantImageTokens      int
	}{
		{"audio", []dto.GeminiPart{audioPart, audioPart, audioPart}, 8, 8, 0},
		{"image", []dto.GeminiPart{imagePart, imagePart}, 2 * 1400, 0, 2 * 1400},
		{"audio with text uses text estimate only", []dto.GeminiPart{textPart, audioPart, audioPart, audioPart}, textTokens, 0, 0},
		{"image with text uses text estimate only", []dto.GeminiPart{textPart, imagePart}, textTokens, 0, 0},
	} {
		for _, metadata := range []struct {
			name                 string
			usageMetadata        dto.GeminiUsageMetadata
			wantPromptTokens     int
			overrideCompletion   int
			hasUpstreamUsageComp bool
		}{
			{"prompt-only usage", dto.GeminiUsageMetadata{PromptTokenCount: 151, TotalTokenCount: 151}, 151, 0, false},
			{"no usage", dto.GeminiUsageMetadata{}, 20, 0, false},
			{"upstream completion usage", dto.GeminiUsageMetadata{PromptTokenCount: 151, CandidatesTokenCount: 42, TotalTokenCount: 193}, 151, 42, true},
		} {
			payload := dto.GeminiChatResponse{
				Candidates: []dto.GeminiChatCandidate{
					{Content: dto.GeminiChatContent{Role: "model", Parts: tc.parts}},
				},
				UsageMetadata: metadata.usageMetadata,
			}
			body, err := common.Marshal(payload)
			require.NoError(t, err)

			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/stream=%t", tc.name, metadata.name, stream), func(t *testing.T) {
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

					info := &relaycommon.RelayInfo{
						RelayFormat:     types.RelayFormatGemini,
						OriginModelName: "gemini-3.8-flash",
						ChannelMeta: &relaycommon.ChannelMeta{
							UpstreamModelName: "gemini-3.8-flash",
						},
					}
					info.SetEstimatePromptTokens(20)

					var usage *dto.Usage
					var newAPIError *types.NewAPIError
					if stream {
						resp := &http.Response{
							Body: io.NopCloser(strings.NewReader("data: " + string(body) + "\n\n" + "data: [DONE]\n\n")),
						}
						usage, newAPIError = geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
							return true
						})
					} else {
						resp := &http.Response{
							Body: io.NopCloser(bytes.NewReader(body)),
						}
						usage, newAPIError = GeminiChatHandler(c, info, resp)
					}
					require.Nil(t, newAPIError)
					require.NotNil(t, usage)
					wantCompletion := tc.wantCompletionTokens
					wantAudio := tc.wantAudioTokens
					wantImage := tc.wantImageTokens
					if metadata.hasUpstreamUsageComp {
						wantCompletion = metadata.overrideCompletion
						wantAudio = 0
						wantImage = 0
					}
					assert.Equal(t, metadata.wantPromptTokens, usage.PromptTokens)
					assert.Equal(t, wantCompletion, usage.CompletionTokens)
					assert.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
					require.NotNil(t, usage.BillingUsage)
					require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
					assert.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
					settled, ok := usage.BillingUsage.CanonicalUsage()
					require.True(t, ok)
					assert.Equal(t, wantAudio, settled.CompletionTokenDetails.AudioTokens)
					assert.Equal(t, wantImage, settled.CompletionTokenDetails.ImageTokens)
				})
			}
		}
	}
}

// Prompt-only modality details are replaced with inline estimates only when
// text estimation is zero; otherwise upstream details remain untouched.
func TestGeminiChatHandlerPromptOnlyUsageUsesInlineEstimateOnlyWithoutText(t *testing.T) {
	gin.SetMode(gin.TestMode)

	audioPart := dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "audio/l16; rate=24000; channels=1", Data: pcm100ms}}
	imagePart := dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "iVBORw0KGgo="}}
	textPart := dto.GeminiPart{Text: "spoken output"}
	textTokens := tokenkit.Estimate("gemini-3.8-flash", textPart.Text)

	for _, tc := range []struct {
		name                  string
		parts                 []dto.GeminiPart
		wantCompletionTokens  int
		wantAudioTokens       int
		wantImageTokens       int
		inputCandidateDetails []dto.GeminiPromptTokensDetails
		wantCandidateDetails  []dto.GeminiPromptTokensDetails
	}{
		{
			"audio estimate replaces stale media details",
			[]dto.GeminiPart{audioPart, audioPart, audioPart}, 8, 8, 0,
			[]dto.GeminiPromptTokensDetails{{Modality: "audio", TokenCount: 5}, {Modality: "image", TokenCount: 9}},
			[]dto.GeminiPromptTokensDetails{{Modality: "AUDIO", TokenCount: 8}},
		},
		{
			"image estimate replaces stale media details",
			[]dto.GeminiPart{imagePart}, 1400, 0, 1400,
			[]dto.GeminiPromptTokensDetails{{Modality: "audio", TokenCount: 5}, {Modality: "image", TokenCount: 9}},
			[]dto.GeminiPromptTokensDetails{{Modality: "IMAGE", TokenCount: 1400}},
		},
		{
			"text estimate preserves upstream modality details",
			[]dto.GeminiPart{textPart, audioPart, imagePart}, textTokens, 5, 9,
			[]dto.GeminiPromptTokensDetails{{Modality: "AUDIO", TokenCount: 5}, {Modality: "IMAGE", TokenCount: 9}},
			[]dto.GeminiPromptTokensDetails{{Modality: "AUDIO", TokenCount: 5}, {Modality: "IMAGE", TokenCount: 9}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

			info := &relaycommon.RelayInfo{
				RelayFormat:     types.RelayFormatGemini,
				OriginModelName: "gemini-3.8-flash",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gemini-3.8-flash",
				},
			}

			payload := dto.GeminiChatResponse{
				Candidates: []dto.GeminiChatCandidate{
					{Content: dto.GeminiChatContent{Role: "model", Parts: tc.parts}},
				},
				UsageMetadata: dto.GeminiUsageMetadata{
					PromptTokenCount:        151,
					TotalTokenCount:         151,
					CandidatesTokensDetails: tc.inputCandidateDetails,
				},
			}
			body, err := common.Marshal(payload)
			require.NoError(t, err)

			usage, newAPIError := GeminiChatHandler(c, info, &http.Response{Body: io.NopCloser(bytes.NewReader(body))})
			require.Nil(t, newAPIError)
			require.NotNil(t, usage)
			assert.Equal(t, tc.wantCompletionTokens, usage.CompletionTokens)
			assert.Equal(t, tc.wantAudioTokens, usage.CompletionTokenDetails.AudioTokens)
			assert.Equal(t, tc.wantImageTokens, usage.CompletionTokenDetails.ImageTokens)
			require.NotNil(t, usage.BillingUsage)
			settled, ok := usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			assert.Equal(t, tc.wantCompletionTokens, settled.CompletionTokens)
			assert.Equal(t, tc.wantAudioTokens, settled.CompletionTokenDetails.AudioTokens)
			assert.Equal(t, tc.wantImageTokens, settled.CompletionTokenDetails.ImageTokens)
			assert.Equal(t, tc.wantCandidateDetails, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokensDetails)
		})
	}
}

func TestGeminiInlineOutputEstimateRecordsQuotaClamp(t *testing.T) {
	usage := &dto.Usage{}
	info := &relaycommon.RelayInfo{}
	inlineOutput := geminiInlineOutput{images: common.MaxQuota}

	require.True(t, inlineOutput.fillZeroCompletion(usage, info))
	assert.Equal(t, common.MaxQuota, usage.CompletionTokens)
	assert.Equal(t, common.MaxQuota, usage.CompletionTokenDetails.ImageTokens)
	require.NotNil(t, info.QuotaClamp)
	assert.Equal(t, common.QuotaClampOverflow, info.QuotaClamp.Kind)
}

func TestGeminiInlineOutputEstimateDoesNotAddToTextCompletion(t *testing.T) {
	usage := &dto.Usage{CompletionTokens: 17}
	info := &relaycommon.RelayInfo{}
	inlineOutput := geminiInlineOutput{images: 1, audio: 100 * time.Millisecond}

	assert.False(t, inlineOutput.fillZeroCompletion(usage, info))
	assert.Equal(t, 17, usage.CompletionTokens)
	assert.Zero(t, usage.CompletionTokenDetails.ImageTokens)
	assert.Zero(t, usage.CompletionTokenDetails.AudioTokens)
	assert.Nil(t, info.QuotaClamp)
}

// Google Search grounding records the unique trimmed non-empty queries
// (webSearchQueries and imageSearchQueries of every candidate, across every
// stream frame) under google_search and one grounded prompt when any query
// exists; the tool price table decides which of the two a model pays for.
func TestGeminiHandlersCountGroundingQueries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})
	const text = `"content":{"role":"model","parts":[{"text":"ok"}]}`
	grounded := func(queries int) map[string]int {
		return map[string]int{dto.BuildInToolGoogleSearch: queries, relaycommon.GoogleSearchGroundedPromptTool: 1}
	}

	tests := []struct {
		name   string
		stream bool
		frames []string
		want   map[string]int
	}{
		{
			name:   "native non-stream",
			frames: []string{`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["Shanghai weather today","current weather in Shanghai"],"groundingChunks":[{"web":{"uri":"https://a.example"}}]}}]}`},
			want:   grounded(2),
		},
		{
			name:   "duplicates, whitespace and empty queries",
			frames: []string{`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["go release",""," go release ","   ","tokyo"]}}]}`},
			want:   grounded(2),
		},
		{
			name:   "union across candidates",
			frames: []string{`{"candidates":[{"index":0,` + text + `,"groundingMetadata":{"webSearchQueries":["q1","q2"]}},{"index":1,` + text + `,"groundingMetadata":{"webSearchQueries":["q2","q3"]}}]}`},
			want:   grounded(3),
		},
		{
			name:   "image queries count like web queries",
			frames: []string{`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["cat breeds","orange cat"],"imageSearchQueries":["orange tabby cat photo","orange cat"]}}]}`},
			want:   grounded(3),
		},
		{
			name:   "only empty queries",
			frames: []string{`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["","  "],"imageSearchQueries":[""]}}]}`},
			want:   map[string]int{},
		},
		{
			name:   "no grounding metadata",
			frames: []string{`{"candidates":[{` + text + `,"finishReason":"STOP"}]}`},
			want:   map[string]int{},
		},
		{
			name:   "stream union across frames",
			stream: true,
			frames: []string{
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q1"]}}]}`,
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q2","q1 "]}}]}`,
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q3"]}}]}`,
			},
			want: grounded(3),
		},
		{
			name:   "stream repeats are not added up",
			stream: true,
			frames: []string{
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q1","q2"]}}]}`,
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q1","q2"]}}]}`,
			},
			want: grounded(2),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3.7-flash:generateContent", nil)
			info := &relaycommon.RelayInfo{
				OriginModelName: "gemini-3.7-flash",
				ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gemini-3.7-flash"},
			}
			var apiErr *hosttypes.NewAPIError
			if tt.stream {
				body := "data: " + strings.Join(tt.frames, "\ndata: ") + "\ndata: [DONE]\n"
				_, relayErr := geminiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(body))}, func(string, *dto.GeminiChatResponse) bool {
					return true
				})
				apiErr = hosttypes.FromRelayKitError(relayErr)
			} else {
				_, apiErr = GeminiTextGenerationHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(tt.frames[0]))})
			}
			require.Nil(t, apiErr)
			counts := map[string]int{}
			if info.ResponsesUsageInfo != nil {
				for name, tool := range info.ResponsesUsageInfo.BuiltInTools {
					counts[name] = tool.CallCount
				}
			}
			assert.Equal(t, tt.want, counts)
		})
	}
}

type geminiStreamCancelOnClose struct {
	io.Reader
	cancel context.CancelFunc
}

func (s geminiStreamCancelOnClose) Close() error {
	s.cancel()
	return nil
}

func TestNativeImageQuotaAtSettlement(t *testing.T) {
	previous := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previous })

	const image = `{"inlineData":{"mimeType":"image/png","data":"aQ=="}}`
	const draft = `{"thought":true,"inlineData":{"mimeType":"image/jpeg","data":"YQ=="}}`
	const empty = `{"inlineData":{"mimeType":"image/png","data":" "}}`
	const pattern = `{"candidates":[{"content":{"parts":[%s]}}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":8,"totalTokenCount":10}}`
	const expr = `tier("render", fixed(0.01)) * image_count`
	frame := fmt.Sprintf(pattern, image)
	mixed := fmt.Sprintf(pattern, strings.Join([]string{image, draft, empty, image, image}, ","))
	const end = "data: {\"candidates\":[{\"finishReason\":\"STOP\"}]}\n\n"
	single := "data: " + frame + "\n\n"
	for _, tc := range []struct {
		name     string
		body     string
		reserved int
		want     int
	}{
		{"metadata does not hide rendered images", mixed, 1, 15000},
		{"only drafts and placeholders", fmt.Sprintf(pattern, draft+","+empty), 2, 10000},
		{"untrusted excess", fmt.Sprintf(pattern, strings.Repeat(image+",", dto.MaxImageN)+image), 2, 10000},
		{"no token metadata", geminiInlineFrame("image/jpeg", "Zg=="), 3, 5000},
		{"complete stream", single + single + end, 3, 10000},
		{"done marker", single + "data: [DONE]\n\n", 2, 5000},
		{"cut short", single, 2, 10000},
		{"cut after additional output", single + single, 1, 10000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/test:generateContent", nil)
			info := &relaycommon.RelayInfo{
				RelayMode: relaymode.RelayModeGemini, IsStream: strings.HasPrefix(tc.body, "data:"),
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
				TieredBillingSnapshot: &billingexpr.BillingSnapshot{
					BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
					QuotaPerUnit: 500000, GroupRatio: 1, EstimatedImageCount: new(tc.reserved),
				},
			}
			_, apiErr := new(Adaptor).DoResponse(c, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}, info)
			require.Nil(t, apiErr)
			ok, cost, result := service.TryTieredSettle(info, billingexpr.TokenParams{})
			require.True(t, ok)
			require.NotNil(t, result)
			assert.Equal(t, tc.want, cost)
			assert.Equal(t, tc.reserved, info.RequestedImageCount())
			assert.Contains(t, w.Body.String(), "inlineData")
		})
	}

	for _, tc := range []struct {
		name     string
		first    string
		reserved int
		want     int
	}{
		{"disconnect keeps reservation after buffered DONE", frame, 3, 15000},
		{"disconnect charges additional images already seen", mixed, 1, 15000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1beta/models/test:streamGenerateContent", nil)
			info := &relaycommon.RelayInfo{
				RelayMode: relaymode.RelayModeGemini, IsStream: true,
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
				TieredBillingSnapshot: &billingexpr.BillingSnapshot{
					BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
					QuotaPerUnit: 500000, GroupRatio: 1, EstimatedImageCount: new(tc.reserved),
				},
			}
			body := "data: " + tc.first + "\n\n" + single + single + "data: [DONE]\n\n"
			resp := &http.Response{Body: geminiStreamCancelOnClose{strings.NewReader(body), cancel}}
			_, apiErr := geminiStreamHandler(c, info, resp, func(string, *dto.GeminiChatResponse) bool {
				// Stall the first write until the scanner has buffered the rest and closed the upstream.
				<-ctx.Done()
				return false
			})
			require.Nil(t, apiErr)
			ok, cost, _ := service.TryTieredSettle(info, billingexpr.TokenParams{})
			require.True(t, ok)
			assert.Equal(t, tc.want, cost)
		})
	}

	t.Run("flat price stays per request", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/test:generateContent", nil)
		info := &relaycommon.RelayInfo{RelayMode: relaymode.RelayModeGemini, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"}}
		info.PriceData.UsePrice = true
		_, err := GeminiTextGenerationHandler(c, info, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(mixed))})
		require.Nil(t, err)
		assert.NotContains(t, info.PriceData.OtherRatios(), "n")
	})
	t.Run("conversion can discard image candidates", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		info := newGeminiResponsesRelayInfo(false)
		info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", EstimatedImageCount: new(1)}
		_, err := GeminiResponsesHandler(c, info, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(mixed))})
		require.Nil(t, err)
		assert.Nil(t, info.BillingImageCount)
	})
}
