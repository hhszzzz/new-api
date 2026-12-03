package gemini

import (
	"context"
	"errors"
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/protocolstate"
	"github.com/gin-gonic/gin"
)

func buildUsageFromGeminiMetadata(metadata *dto.GeminiUsageMetadata, fallbackPromptTokens int) dto.Usage {
	usage := relayconvert.UsageFromGeminiMetadata(metadata, fallbackPromptTokens)
	if usage == nil {
		return dto.Usage{}
	}
	return *usage
}

func attachEstimatedGeminiBillingUsage(usage *dto.Usage) *dto.Usage {
	if usage != nil && usage.BillingUsage == nil {
		usage.BillingUsage = dto.NewEstimatedGeminiChatBillingUsage(usage)
	}
	return usage
}

// patchGeminiZeroCompletionUsage estimates completion tokens locally when upstream
// usageMetadata was billable but reported zero completion tokens even though output
// content was actually received. Typical case: the client aborts a stream before the
// final chunk that carries candidatesTokenCount, leaving prompt-only metadata; without
// this patch the output side would settle at zero quota.
func patchGeminiZeroCompletionUsage(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage, responseText string, inlineOutput geminiInlineOutput) {
	if usage == nil || usage.CompletionTokens > 0 {
		return
	}
	inlineTokens, _, _, _ := inlineOutput.estimate()
	if responseText == "" && inlineTokens == 0 {
		return
	}
	estimated := service.ResponseText2Usage(c, responseText, info.UpstreamModelName, usage.PromptTokens)
	usage.CompletionTokens = estimated.CompletionTokens
	usedInline := inlineOutput.addEstimatedCompletion(usage, info)
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	// Settlement prefers BillingUsage, so fill the missing completion in the
	// original upstream dialect without discarding cache or modality details.
	if usage.BillingUsage != nil {
		usage.BillingUsage = dto.CloneBillingUsageWithEstimatedCompletion(usage.BillingUsage, usage.CompletionTokens)
		if usedInline && usage.BillingUsage.GeminiUsageMetadata != nil {
			// Settlement sums modality entries, so replace any stale inline output
			// details with the local estimate while preserving other categories.
			metadata := usage.BillingUsage.GeminiUsageMetadata
			metadata.CandidatesTokensDetails = slices.DeleteFunc(metadata.CandidatesTokensDetails, func(detail dto.GeminiPromptTokensDetails) bool {
				modality := strings.ToUpper(strings.TrimSpace(detail.Modality))
				return modality == "AUDIO" || modality == "IMAGE"
			})
			if imageTokens := usage.CompletionTokenDetails.ImageTokens; imageTokens > 0 {
				metadata.CandidatesTokensDetails = append(metadata.CandidatesTokensDetails, dto.GeminiPromptTokensDetails{Modality: "IMAGE", TokenCount: imageTokens})
			}
			if audioTokens := usage.CompletionTokenDetails.AudioTokens; audioTokens > 0 {
				metadata.CandidatesTokensDetails = append(metadata.CandidatesTokensDetails, dto.GeminiPromptTokensDetails{Modality: "AUDIO", TokenCount: audioTokens})
			}
		}
	} else {
		usage.BillingUsage = dto.NewEstimatedGeminiChatBillingUsage(usage)
	}
}

func geminiResponseUsageText(response *dto.GeminiChatResponse) string {
	if response == nil {
		return ""
	}
	var text strings.Builder
	for _, candidate := range response.Candidates {
		for _, part := range candidate.Content.Parts {
			if part.Text != "" {
				text.WriteString(part.Text)
			}
			// Function calls are most of an agent turn's output.
			if part.FunctionCall != nil {
				text.WriteString(part.FunctionCall.FunctionName)
				args, _ := common.Marshal(part.FunctionCall.Arguments)
				text.Write(args)
			}
		}
	}
	return text.String()
}

// geminiGroundingCounter accumulates Google Search grounding across one
// upstream response (every stream frame and candidate). Gemini 3 bills each
// unique non-empty search query ("we ignore the empty web search queries when
// counting unique queries", ai.google.dev/gemini-api/docs/google-search);
// Gemini 2.5 and older bill once per grounded prompt, counted here when the
// response carries any search query. Both quantities are recorded and the
// tool price table decides which one costs money for a model. Image-search
// queries count like web-search queries; Google documents no separate rule.
// Google documents no response field holding the billed count, so the unique
// query set is the best available evidence, not a guaranteed match.
type geminiGroundingCounter struct {
	queries map[string]struct{}
}

func (g *geminiGroundingCounter) observe(response *dto.GeminiChatResponse) {
	for _, candidate := range response.Candidates {
		metadata := candidate.GroundingMetadata
		if metadata == nil {
			continue
		}
		for _, query := range slices.Concat(metadata.WebSearchQueries, metadata.ImageSearchQueries) {
			query = strings.TrimSpace(query)
			if query == "" {
				continue
			}
			if g.queries == nil {
				g.queries = make(map[string]struct{})
			}
			g.queries[query] = struct{}{}
		}
	}
}

func (g *geminiGroundingCounter) commit(info *relaycommon.RelayInfo) {
	if len(g.queries) == 0 {
		return
	}
	info.SetBillableToolCount(dto.BuildInToolGoogleSearch, len(g.queries))
	info.SetBillableToolCount(relaycommon.GoogleSearchGroundedPromptTool, 1)
}

func countGeminiBillableFunctionCalls(info *relaycommon.RelayInfo, response *dto.GeminiChatResponse) {
	if info == nil || response == nil {
		return
	}
	for _, candidate := range response.Candidates {
		for _, part := range candidate.Content.Parts {
			if part.FunctionCall == nil {
				continue
			}
			if part.FunctionCall.WillContinue != nil && *part.FunctionCall.WillContinue {
				continue
			}
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, part.FunctionCall.FunctionName)
		}
	}
}

func buildUsageFromGeminiResponse(c *gin.Context, info *relaycommon.RelayInfo, response *dto.GeminiChatResponse) dto.Usage {
	metadata := response.GetUsageMetadata()
	if dto.HasGeminiUsageMetadataTokens(metadata) {
		usage := buildUsageFromGeminiMetadata(metadata, info.GetEstimatePromptTokens())
		if usage.CompletionTokens == 0 {
			var inlineOutput geminiInlineOutput
			inlineOutput.observe(response)
			patchGeminiZeroCompletionUsage(c, info, &usage, geminiResponseUsageText(response), inlineOutput)
		}
		return usage
	}
	var inlineOutput geminiInlineOutput
	inlineOutput.observe(response)
	usage := service.ResponseText2Usage(c, geminiResponseUsageText(response), info.UpstreamModelName, info.GetEstimatePromptTokens())
	if inlineOutput.addEstimatedCompletion(usage, info) {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}
	attachEstimatedGeminiBillingUsage(usage)
	return *usage
}

const (
	// geminiInlineImageCompletionTokens is the completion estimate for one
	// inline image when upstream reports no completion tokens.
	geminiInlineImageCompletionTokens = 1400
	// geminiAudioTokensPerSecond is Gemini's audio token rate: "Audio tokens
	// correspond to 25 tokens per second of audio"
	// (ai.google.dev/gemini-api/docs/pricing).
	geminiAudioTokensPerSecond = 25
)

// geminiInlineOutput estimates the completion tokens of inline media when
// upstream usageMetadata does not report them. Each non-empty image/* part
// counts geminiInlineImageCompletionTokens. PCM audio (audio/l16 or audio/pcm
// with a rate, as Gemini TTS returns) counts geminiAudioTokensPerSecond, with
// its length taken from the 16-bit sample count. Other audio has no measurable
// length here and other media is not image output, so both add nothing.
type geminiInlineOutput struct {
	images int
	audio  time.Duration
}

func (o *geminiInlineOutput) observe(response *dto.GeminiChatResponse) {
	if response == nil {
		return
	}
	for _, candidate := range response.Candidates {
		for _, part := range candidate.Content.Parts {
			if part.InlineData == nil {
				continue
			}
			mediaType, params, err := mime.ParseMediaType(part.InlineData.MimeType)
			if err != nil {
				continue
			}
			if strings.HasPrefix(mediaType, "image/") {
				if strings.TrimSpace(part.InlineData.Data) != "" {
					o.images++
				}
				continue
			}
			o.audio += geminiPCMDuration(mediaType, params, part.InlineData.Data)
		}
	}
}

func (o geminiInlineOutput) audioTokens() float64 {
	if o.audio <= 0 {
		return 0
	}
	secs := int64(o.audio / time.Second)
	rem := int64(o.audio % time.Second)
	remTokens := (rem*geminiAudioTokensPerSecond + int64(time.Second) - 1) / int64(time.Second)
	return float64(secs)*geminiAudioTokensPerSecond + float64(remTokens)
}

func (o geminiInlineOutput) estimate() (completionTokens int, imageTokens int, audioTokens int, clamp *common.QuotaClamp) {
	imageEstimate := float64(o.images) * geminiInlineImageCompletionTokens
	audioEstimate := o.audioTokens()
	completionTokens, clamp = common.QuotaFromFloatChecked(imageEstimate + audioEstimate)
	imageTokens, imageClamp := common.QuotaFromFloatChecked(min(imageEstimate, float64(completionTokens)))
	audioTokens, audioClamp := common.QuotaFromFloatChecked(min(audioEstimate, float64(max(completionTokens-imageTokens, 0))))
	if clamp == nil {
		clamp = imageClamp
	}
	if clamp == nil {
		clamp = audioClamp
	}
	return completionTokens, imageTokens, audioTokens, clamp
}

// addEstimatedCompletion adds inline media tokens to a local text estimate,
// then records the image and audio portions for modality-specific billing.
func (o geminiInlineOutput) addEstimatedCompletion(usage *dto.Usage, info *relaycommon.RelayInfo) bool {
	if usage == nil {
		return false
	}
	mediaTokens, imageTokens, audioTokens, clamp := o.estimate()
	if info != nil && info.QuotaClamp == nil {
		info.QuotaClamp = clamp
	}
	if mediaTokens == 0 {
		return false
	}
	baseCompletionTokens := max(usage.CompletionTokens, 0)
	completionTokens, totalClamp := common.QuotaFromFloatChecked(float64(baseCompletionTokens) + float64(mediaTokens))
	if info != nil && info.QuotaClamp == nil {
		info.QuotaClamp = totalClamp
	}
	appliedMediaTokens := max(completionTokens-baseCompletionTokens, 0)
	imageTokens = min(imageTokens, appliedMediaTokens)
	audioTokens = min(audioTokens, max(appliedMediaTokens-imageTokens, 0))
	usage.CompletionTokens = completionTokens
	usage.CompletionTokenDetails.ImageTokens = imageTokens
	usage.CompletionTokenDetails.AudioTokens = audioTokens
	return true
}

// geminiPCMDuration returns the length of base64 16-bit PCM audio, or 0 when
// the mediaType is not PCM, its rate or channel count is implausible, or the
// data is not valid base64 holding whole 16-bit samples.
func geminiPCMDuration(mediaType string, params map[string]string, data string) time.Duration {
	if mediaType != "audio/l16" && mediaType != "audio/pcm" {
		return 0
	}
	rate, err := strconv.Atoi(params["rate"])
	if err != nil || rate < 8000 || rate > 192000 {
		return 0
	}
	channels := 1
	if value, ok := params["channels"]; ok {
		channels, err = strconv.Atoi(value)
		if err != nil || channels < 1 || channels > 8 {
			return 0
		}
	}
	decodedLen, err := base64.StdEncoding.ValidateString(data)
	if err != nil || decodedLen == 0 {
		return 0
	}
	pcmBytes := int64(decodedLen)
	bytesPerSecond := int64(rate * channels * 2)
	if pcmBytes%int64(channels*2) != 0 {
		return 0
	}
	return time.Duration(pcmBytes/bytesPerSecond)*time.Second +
		time.Duration(pcmBytes%bytesPerSecond)*time.Second/time.Duration(bytesPerSecond)
}

func geminiPromptBlockReason(response *dto.GeminiChatResponse) string {
	if response == nil || response.PromptFeedback == nil || response.PromptFeedback.BlockReason == nil {
		return ""
	}
	return strings.TrimSpace(*response.PromptFeedback.BlockReason)
}

func responseGeminiChat2OpenAI(c *gin.Context, response *dto.GeminiChatResponse) *dto.OpenAITextResponse {
	return relayconvert.ResponseGeminiChat2OpenAI(helper.GetResponseID(c), common.GetTimestamp(), response)
}

func handleStream(c *gin.Context, info *relaycommon.RelayInfo, resp *dto.ChatCompletionsStreamResponse) error {
	streamData, err := common.Marshal(resp)
	if err != nil {
		return fmt.Errorf("failed to marshal stream response: %w", err)
	}
	err = openai.HandleStreamFormat(c, info, string(streamData))
	if err != nil {
		return fmt.Errorf("failed to handle stream format: %w", err)
	}
	return nil
}

func handleFinalStream(c *gin.Context, info *relaycommon.RelayInfo, resp *dto.ChatCompletionsStreamResponse) error {
	streamData, err := common.Marshal(resp)
	if err != nil {
		return fmt.Errorf("failed to marshal stream response: %w", err)
	}
	return openai.HandleFinalResponse(c, info, string(streamData), resp.Id, resp.Created, resp.Model, resp.GetSystemFingerprint(), resp.Usage, false)
}

func geminiStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response, callback func(data string, geminiResponse *dto.GeminiChatResponse) bool) (*dto.Usage, *hosttypes.NewAPIError) {
	var usage = &dto.Usage{}
	var inlineOutput geminiInlineOutput
	var hasBillableUsageMetadata bool
	var streamErr *hosttypes.NewAPIError
	var accumulatedUsageMetadata *dto.GeminiUsageMetadata
	var grounding geminiGroundingCounter
	responseText := strings.Builder{}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var errorEnvelope dto.GeneralErrorResponse
		if err := common.UnmarshalJsonStr(data, &errorEnvelope); err == nil {
			if message := strings.TrimSpace(errorEnvelope.ToMessage()); message != "" {
				statusCode := resp.StatusCode
				if statusCode < http.StatusBadRequest {
					statusCode = http.StatusBadGateway
				}
				if upstreamError := errorEnvelope.TryToOpenAIError(); upstreamError != nil {
					streamErr = hosttypes.WithOpenAIError(*upstreamError, statusCode)
				} else {
					streamErr = hosttypes.NewOpenAIError(
						fmt.Errorf("Gemini stream error: %s", message),
						hosttypes.ErrorCodeBadResponse,
						statusCode,
					)
				}
				info.StreamStatus.MarkTerminalFailure(streamErr)
				service.MarkProtocolUnsupportedStreamError(streamErr)
				sr.Stop(streamErr)
				return
			}
		}

		var geminiResponse dto.GeminiChatResponse
		if err := common.UnmarshalJsonStr(data, &geminiResponse); err != nil {
			streamErr = hosttypes.NewOpenAIError(
				fmt.Errorf("failed to unmarshal Gemini stream response: %w", err),
				hosttypes.ErrorCodeBadResponseBody,
				http.StatusBadGateway,
			)
			sr.Stop(streamErr)
			return
		}

		if blockReason := geminiPromptBlockReason(&geminiResponse); len(geminiResponse.Candidates) == 0 && blockReason != "" {
			info.PerformanceBusinessRejection = true
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, fmt.Sprintf("gemini_block_reason=%s", blockReason))
		}
		info.ObserveResponseModel(ojson.Get(data, "modelVersion").Str)
		for _, candidate := range geminiResponse.Candidates {
			if candidate.FinishReason == nil || *candidate.FinishReason == "" || *candidate.FinishReason == "FINISH_REASON_UNSPECIFIED" {
				continue
			}
			switch *candidate.FinishReason {
			case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT", "IMAGE_RECITATION":
				info.PerformanceBusinessRejection = true
			}
			info.StreamStatus.MarkCompleted()
		}

		// Commit on every frame so a client abort keeps the queries seen so far.
		grounding.observe(&geminiResponse)
		grounding.commit(info)
		countGeminiBillableFunctionCalls(info, &geminiResponse)

		// Count inline image and audio output for a missing upstream usage
		// estimate, while retaining semantic output status for stream health.
		inlineOutput.observe(&geminiResponse)
		for _, candidate := range geminiResponse.Candidates {
			for _, part := range candidate.Content.Parts {
				if part.InlineData != nil && part.InlineData.MimeType != "" {
					info.StreamStatus.MarkSemanticOutput()
				}
				if part.Text != "" {
					info.StreamStatus.MarkSemanticOutput()
				}
				if part.FunctionCall != nil || part.ExecutableCode != nil || part.CodeExecutionResult != nil {
					info.StreamStatus.MarkSemanticOutput()
				}
			}
		}
		responseText.WriteString(geminiResponseUsageText(&geminiResponse))

		// 更新使用量统计
		if metadata := geminiResponse.GetUsageMetadata(); dto.HasGeminiUsageMetadataTokens(metadata) {
			info.StreamStatus.MarkUsageComplete()
			accumulatedUsageMetadata = dto.MergeGeminiUsageMetadataNonZero(accumulatedUsageMetadata, metadata)
			mappedUsage := buildUsageFromGeminiMetadata(accumulatedUsageMetadata, info.GetEstimatePromptTokens())
			*usage = mappedUsage
			hasBillableUsageMetadata = true
		}

		if !callback(data, &geminiResponse) {
			if isGeminiDownstreamStop(c, info) {
				sr.Stop(nil)
				return
			}
			streamErr = hosttypes.NewOpenAIError(errors.New("Gemini stream callback stopped"), hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
			sr.Stop(streamErr)
		}
	})
	if streamErr != nil {
		return usage, streamErr
	}
	if info.StreamStatus != nil && !info.StreamStatus.IsNormalEnd() {
		_, err := info.StreamStatus.EndState()
		if err == nil {
			err = fmt.Errorf("Gemini stream ended abnormally: %s", info.StreamStatus.Summary())
		}
		return usage, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponse, http.StatusBadGateway)
	}
	info.StreamStatus.RequireTerminal()

	if !hasBillableUsageMetadata {
		if info.ReceivedResponseCount > 0 {
			usage = service.ResponseText2Usage(c, responseText.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		} else {
			usage = &dto.Usage{}
		}
		if inlineOutput.addEstimatedCompletion(usage, info) {
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
			common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
		}
		attachEstimatedGeminiBillingUsage(usage)
	} else {
		patchGeminiZeroCompletionUsage(c, info, usage, responseText.String(), inlineOutput)
	}

	if streamErr != nil {
		return usage, streamErr
	}
	if info.StreamStatus != nil && !info.StreamStatus.IsNormalEnd() {
		logger.LogWarn(c, common.LogText("Gemini stream ended unexpectedly: %s", info.StreamStatus.Summary()))
	}

	return usage, nil
}

func isGeminiDownstreamStop(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
		return true
	}
	return info != nil && info.StreamStatus != nil &&
		info.StreamStatus.Snapshot().EndReason == relaycommon.StreamEndReasonClientGone
}

func GeminiChatStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	id := helper.GetResponseID(c)
	createAt := common.GetTimestamp()
	streamTarget := types.RelayFormatOpenAI
	if info.RelayFormat == types.RelayFormatClaude {
		streamTarget = types.RelayFormatClaude
	}
	streamState, stateErr := info.ConversionSession().StreamState(types.RelayFormatGemini, streamTarget, relayconvert.ResponseStreamOptions{
		ID:      id,
		Model:   info.PublicResponseModelName(),
		Created: createAt,
	})
	if stateErr != nil {
		return nil, hosttypes.NewOpenAIError(stateErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	var conversionError *hosttypes.NewAPIError
	upstreamCompleted := false

	usage, err := geminiStreamHandler(c, info, resp, func(data string, geminiResponse *dto.GeminiChatResponse) bool {
		if geminiPromptBlockReason(geminiResponse) != "" {
			upstreamCompleted = true
			info.StreamStatus.MarkTerminalSuccess()
		}
		for _, candidate := range geminiResponse.Candidates {
			if candidate.FinishReason != nil && strings.TrimSpace(*candidate.FinishReason) != "" {
				upstreamCompleted = true
				info.StreamStatus.MarkTerminalSuccess()
				break
			}
		}
		results, convertErr := service.ConvertStreamResponseChunk(c, info, streamState, geminiResponse)
		if convertErr != nil {
			conversionError = hosttypes.NewOpenAIError(convertErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
		for _, result := range results {
			if streamTarget == types.RelayFormatClaude {
				response, ok := result.Value.(*dto.ClaudeResponse)
				if !ok {
					conversionError = hosttypes.NewOpenAIError(fmt.Errorf("expected Claude Messages stream event, got %T", result.Value), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
					return false
				}
				if streamErr := helper.ClaudeData(c, *response); streamErr != nil {
					conversionError = hosttypes.NewOpenAIError(streamErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
					return false
				}
				info.SendResponseCount++
				continue
			}

			response, ok := result.Value.(*dto.ChatCompletionsStreamResponse)
			if !ok {
				conversionError = hosttypes.NewOpenAIError(fmt.Errorf("expected Chat Completions stream chunk, got %T", result.Value), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
			response.Model = info.PublicResponseModelName()

			logger.LogDebug(c, "info.SendResponseCount = %d", info.SendResponseCount)
			if info.SendResponseCount == 0 {
				emptyResponse := helper.GenerateStartEmptyResponse(id, createAt, info.PublicResponseModelName(), nil)
				emptyResponse.Usage = response.Usage
				if response.IsToolCall() {
					if len(emptyResponse.Choices) > 0 && len(response.Choices) > 0 {
						toolCalls := response.Choices[0].Delta.ToolCalls
						copiedToolCalls := make([]dto.ToolCallResponse, len(toolCalls))
						for idx := range toolCalls {
							copiedToolCalls[idx] = toolCalls[idx]
							copiedToolCalls[idx].Function.Arguments = ""
						}
						emptyResponse.Choices[0].Delta.ToolCalls = copiedToolCalls
					}
					if streamErr := handleStream(c, info, emptyResponse); streamErr != nil {
						info.StreamStatus.MarkWriteError(streamErr)
						conversionError = hosttypes.NewOpenAIError(streamErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
						return false
					}
					response.ClearToolCalls()
				} else if streamErr := handleStream(c, info, emptyResponse); streamErr != nil {
					info.StreamStatus.MarkWriteError(streamErr)
					conversionError = hosttypes.NewOpenAIError(streamErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
					return false
				}
			}

			if streamErr := handleStream(c, info, response); streamErr != nil {
				info.StreamStatus.MarkWriteError(streamErr)
				conversionError = hosttypes.NewOpenAIError(streamErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
				return false
			}
		}
		return true
	})

	if err != nil {
		return usage, err
	}
	if conversionError != nil {
		return usage, conversionError
	}
	if !upstreamCompleted {
		terminalErr := fmt.Errorf("Gemini stream ended without a terminal finish reason")
		info.StreamStatus.MarkTerminalFailure(terminalErr)
		return usage, hosttypes.NewOpenAIError(
			terminalErr,
			hosttypes.ErrorCodeBadResponse,
			http.StatusBadGateway,
		)
	}
	if usage != nil {
		streamState.SetUsage(usage)
	}
	finalResults, finalizeErr := service.FinalizeStreamResponse(c, info, streamState)
	if finalizeErr != nil {
		return usage, hosttypes.NewOpenAIError(finalizeErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	for _, result := range finalResults {
		if streamTarget == types.RelayFormatClaude {
			response, ok := result.Value.(*dto.ClaudeResponse)
			if !ok {
				return usage, hosttypes.NewOpenAIError(fmt.Errorf("expected Claude Messages stream event, got %T", result.Value), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			}
			if streamErr := helper.ClaudeData(c, *response); streamErr != nil {
				info.StreamStatus.MarkWriteError(streamErr)
				return usage, hosttypes.NewOpenAIError(streamErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
			}
			info.SendResponseCount++
			continue
		}

		response, ok := result.Value.(*dto.ChatCompletionsStreamResponse)
		if !ok {
			return usage, hosttypes.NewOpenAIError(fmt.Errorf("expected Chat Completions stream chunk, got %T", result.Value), hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
		response.Model = info.PublicResponseModelName()
		if streamErr := handleStream(c, info, response); streamErr != nil {
			info.StreamStatus.MarkWriteError(streamErr)
			return usage, hosttypes.NewOpenAIError(streamErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
		}
	}
	if streamTarget == types.RelayFormatClaude {
		info.StreamStatus.MarkTerminalDelivered()
		protocolstate.MarkStreamCompleted(c)
		return usage, nil
	}

	response := helper.GenerateFinalUsageResponse(id, createAt, info.PublicResponseModelName(), *usage)
	handleErr := handleFinalStream(c, info, response)
	if handleErr != nil {
		info.StreamStatus.MarkWriteError(handleErr)
		common.SysLog("send final response failed: " + handleErr.Error())
		return usage, hosttypes.NewOpenAIError(handleErr, hosttypes.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	info.StreamStatus.MarkTerminalDelivered()
	protocolstate.MarkStreamCompleted(c)
	return usage, nil
}

func GeminiChatHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	service.CloseResponseBodyGracefully(resp)
	logger.LogDebug(c, "Gemini response body: %s", responseBody)
	var geminiResponse dto.GeminiChatResponse
	err = common.Unmarshal(responseBody, &geminiResponse)
	if err != nil {
		return nil, hosttypes.NewOpenAIError(err, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	info.ObserveResponseModel(ojson.GetBytes(responseBody, "modelVersion").Str)
	var grounding geminiGroundingCounter
	grounding.observe(&geminiResponse)
	grounding.commit(info)
	countGeminiBillableFunctionCalls(info, &geminiResponse)
	blockReason := geminiPromptBlockReason(&geminiResponse)
	if blockReason != "" {
		common.SetContextKey(c, constant.ContextKeyAdminRejectReason, fmt.Sprintf("gemini_block_reason=%s", blockReason))
	}
	if len(geminiResponse.Candidates) == 0 && blockReason == "" {
		usage := buildUsageFromGeminiResponse(c, info, &geminiResponse)

		common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "gemini_empty_candidates")
		newAPIError := hosttypes.NewOpenAIError(
			errors.New("empty response from Gemini API"),
			hosttypes.ErrorCodeEmptyResponse,
			http.StatusInternalServerError,
		)

		service.ResetStatusCode(newAPIError, c.GetString("status_code_mapping"))

		switch info.RelayFormat {
		case types.RelayFormatClaude:
			claudeError := newAPIError.ToClaudeError()
			claudeError.Message = common.MaskSensitiveInfo(claudeError.Message, common.UpstreamAddresses(c)...)
			c.JSON(newAPIError.StatusCode, gin.H{
				"type":  "error",
				"error": claudeError,
			})
		default:
			oaiError := newAPIError.ToOpenAIError()
			oaiError.Message = common.MaskSensitiveInfo(oaiError.Message, common.UpstreamAddresses(c)...)
			c.JSON(newAPIError.StatusCode, gin.H{
				"error": oaiError,
			})
		}
		return &usage, nil
	}
	usage := buildUsageFromGeminiResponse(c, info, &geminiResponse)

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		fullTextResponse := responseGeminiChat2OpenAI(c, &geminiResponse)
		fullTextResponse.Model = info.PublicResponseModelName()
		fullTextResponse.Usage = usage
		responseBody, err = common.Marshal(fullTextResponse)
		if err != nil {
			return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
		}
	case types.RelayFormatClaude:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatClaude, &geminiResponse)
		if err != nil {
			return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
		}
		claudeResponse, ok := convertResult.Value.(*dto.ClaudeResponse)
		if !ok {
			return nil, hosttypes.NewError(fmt.Errorf("expected Claude Messages response, got %T", convertResult.Value), hosttypes.ErrorCodeBadResponseBody)
		}
		claudeResponse.Usage = relayconvert.ClaudeUsageFromOpenAIUsage(&usage)
		claudeRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
		}
		responseBody = claudeRespStr
	case types.RelayFormatGemini:
		break
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)

	return &usage, nil
}

func GeminiEmbeddingHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, hosttypes.NewOpenAIError(readErr, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	var geminiResponse dto.GeminiBatchEmbeddingResponse
	if jsonErr := common.Unmarshal(responseBody, &geminiResponse); jsonErr != nil {
		return nil, hosttypes.NewOpenAIError(jsonErr, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	// convert to openai format response
	openAIResponse := dto.OpenAIEmbeddingResponse{
		Object: "list",
		Data:   make([]dto.OpenAIEmbeddingResponseItem, 0, len(geminiResponse.Embeddings)),
		Model:  info.PublicResponseModelName(),
	}

	for i, embedding := range geminiResponse.Embeddings {
		openAIResponse.Data = append(openAIResponse.Data, dto.OpenAIEmbeddingResponseItem{
			Object:    "embedding",
			Embedding: embedding.Values,
			Index:     i,
		})
	}

	// calculate usage
	// https://ai.google.dev/gemini-api/docs/pricing?hl=zh-cn#text-embedding-004
	// Google has not yet clarified how embedding models will be billed
	// refer to openai billing method to use input tokens billing
	// https://platform.openai.com/docs/guides/embeddings#what-are-embeddings
	var usage *dto.Usage
	if upstream := geminiResponse.UsageMetadata.GeminiUsageMetadata(); upstream != nil {
		upstreamUsage := buildUsageFromGeminiMetadata(upstream, info.GetEstimatePromptTokens())
		usage = &upstreamUsage
	} else {
		usage = service.ResponseText2Usage(c, "", info.UpstreamModelName, info.GetEstimatePromptTokens())
	}
	openAIResponse.Usage = *usage

	jsonResponse, jsonErr := common.Marshal(openAIResponse)
	if jsonErr != nil {
		return nil, hosttypes.NewOpenAIError(jsonErr, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	service.IOCopyBytesGracefully(c, resp, jsonResponse)
	return usage, nil
}

func GeminiImageHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	responseBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, hosttypes.NewOpenAIError(readErr, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	_ = resp.Body.Close()

	var geminiResponse dto.GeminiImageResponse
	if jsonErr := common.Unmarshal(responseBody, &geminiResponse); jsonErr != nil {
		return nil, hosttypes.NewOpenAIError(jsonErr, hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	if len(geminiResponse.Predictions) == 0 {
		return nil, hosttypes.NewOpenAIError(errors.New("no images generated"), hosttypes.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	// convert to openai format response
	openAIResponse := dto.ImageResponse{
		Created: common.GetTimestamp(),
		Data:    make([]dto.ImageData, 0, len(geminiResponse.Predictions)),
	}

	for _, prediction := range geminiResponse.Predictions {
		if prediction.RaiFilteredReason != "" {
			continue // skip filtered image
		}
		openAIResponse.Data = append(openAIResponse.Data, dto.ImageData{
			B64Json: prediction.BytesBase64Encoded,
		})
	}

	jsonResponse, jsonErr := common.Marshal(openAIResponse)
	if jsonErr != nil {
		return nil, hosttypes.NewError(jsonErr, hosttypes.ErrorCodeBadResponseBody)
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(resp.StatusCode)
	_, _ = c.Writer.Write(jsonResponse)

	// https://github.com/google-gemini/cookbook/blob/719a27d752aac33f39de18a8d3cb42a70874917e/quickstarts/Counting_Tokens.ipynb
	// each image has fixed 258 tokens
	const imageTokens = 258
	generatedImages := len(openAIResponse.Data)

	usage := &dto.Usage{
		PromptTokens:     imageTokens * generatedImages, // each generated image has fixed 258 tokens
		CompletionTokens: 0,                             // image generation does not calculate completion tokens
		TotalTokens:      imageTokens * generatedImages,
	}

	return usage, nil
}

type GeminiModelsResponse struct {
	Models        []dto.GeminiModel `json:"models"`
	NextPageToken string            `json:"nextPageToken"`
}

func FetchGeminiModels(baseURL, apiKey string, setting hostdto.ChannelSettings) ([]string, error) {
	client, err := service.GetHttpClientWithProxySettings(setting.Proxy, setting)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP client: %v", err)
	}

	allModels := make([]string, 0)
	nextPageToken := ""
	maxPages := 100 // Safety limit to prevent infinite loops

	for range maxPages {
		url := fmt.Sprintf("%s/v1beta/models", baseURL)
		if nextPageToken != "" {
			url = fmt.Sprintf("%s?pageToken=%s", url, nextPageToken)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		request, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("failed to create request: %v", err)
		}

		request.Header.Set("x-goog-api-key", apiKey)

		response, err := client.Do(request)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("request failed: %v", err)
		}

		if response.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			cancel()
			return nil, fmt.Errorf("server returned error %d: %s", response.StatusCode, string(body))
		}

		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		cancel()
		if err != nil {
			return nil, fmt.Errorf("failed to read response: %v", err)
		}

		var modelsResponse GeminiModelsResponse
		if err = common.Unmarshal(body, &modelsResponse); err != nil {
			return nil, fmt.Errorf("failed to parse response: %v", err)
		}

		for _, model := range modelsResponse.Models {
			modelNameValue, ok := model.Name.(string)
			if !ok {
				continue
			}
			modelName := strings.TrimPrefix(modelNameValue, "models/")
			allModels = append(allModels, modelName)
		}

		nextPageToken = modelsResponse.NextPageToken
		if nextPageToken == "" {
			break
		}
	}

	return allModels, nil
}
