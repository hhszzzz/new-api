package geminichat

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	sharedgemini "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/gemini"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

func UsageFromGeminiMetadata(metadata *dto.GeminiUsageMetadata, fallbackPromptTokens int) *dto.Usage {
	if metadata == nil {
		if fallbackPromptTokens <= 0 {
			return nil
		}
		usage := &dto.Usage{PromptTokens: fallbackPromptTokens}
		usage.PromptTokensDetails.TextTokens = fallbackPromptTokens
		return usage
	}

	promptTokens := metadata.PromptTokenCount + metadata.ToolUsePromptTokenCount
	if promptTokens <= 0 && fallbackPromptTokens > 0 {
		promptTokens = fallbackPromptTokens
	}

	usage := &dto.Usage{
		PromptTokens:     promptTokens,
		CompletionTokens: metadata.CandidatesTokenCount + metadata.ThoughtsTokenCount,
		TotalTokens:      metadata.TotalTokenCount,
		BillingUsage:     dto.CloneBillingUsage(metadata.BillingUsage),
	}
	if usage.BillingUsage == nil {
		usage.BillingUsage = dto.NewGeminiChatBillingUsage(metadata)
	}
	usage.CompletionTokenDetails.ReasoningTokens = metadata.ThoughtsTokenCount
	usage.PromptTokensDetails.CachedTokens = metadata.CachedContentTokenCount

	for _, detail := range metadata.PromptTokensDetails {
		if detail.Modality == "AUDIO" {
			usage.PromptTokensDetails.AudioTokens += detail.TokenCount
		} else if detail.Modality == "IMAGE" {
			usage.PromptTokensDetails.ImageTokens += detail.TokenCount
		} else if detail.Modality == "TEXT" {
			usage.PromptTokensDetails.TextTokens += detail.TokenCount
		}
	}
	for _, detail := range metadata.ToolUsePromptTokensDetails {
		if detail.Modality == "AUDIO" {
			usage.PromptTokensDetails.AudioTokens += detail.TokenCount
		} else if detail.Modality == "IMAGE" {
			usage.PromptTokensDetails.ImageTokens += detail.TokenCount
		} else if detail.Modality == "TEXT" {
			usage.PromptTokensDetails.TextTokens += detail.TokenCount
		}
	}
	for _, detail := range metadata.CandidatesTokensDetails {
		switch detail.Modality {
		case "IMAGE":
			usage.CompletionTokenDetails.ImageTokens += detail.TokenCount
		case "AUDIO":
			usage.CompletionTokenDetails.AudioTokens += detail.TokenCount
		case "TEXT":
			usage.CompletionTokenDetails.TextTokens += detail.TokenCount
		}
	}

	if usage.TotalTokens > 0 && usage.CompletionTokens <= 0 {
		usage.CompletionTokens = usage.TotalTokens - usage.PromptTokens
	}

	if usage.PromptTokens > 0 && usage.PromptTokensDetails.TextTokens == 0 &&
		usage.PromptTokensDetails.AudioTokens == 0 && usage.PromptTokensDetails.ImageTokens == 0 {
		usage.PromptTokensDetails.TextTokens = usage.PromptTokens
	}

	return usage
}

func ResponseGeminiChat2OpenAI(id string, created int64, response *dto.GeminiChatResponse) *dto.OpenAITextResponse {
	fullTextResponse := dto.OpenAITextResponse{
		Id:      id,
		Object:  "chat.completion",
		Created: created,
		Choices: make([]dto.OpenAITextResponseChoice, 0, len(response.Candidates)),
	}
	if blockReason := geminiPromptBlockReason(response); len(response.Candidates) == 0 && blockReason != "" {
		refusal := geminiPromptBlockText(blockReason)
		fullTextResponse.Choices = append(fullTextResponse.Choices, dto.OpenAITextResponseChoice{
			Index: 0,
			Message: dto.Message{
				Role:    "assistant",
				Content: "",
				Refusal: &refusal,
			},
			FinishReason: types.FinishReasonContentFilter,
		})
		return &fullTextResponse
	}
	for _, candidate := range response.Candidates {
		choice := dto.OpenAITextResponseChoice{
			Index: int(candidate.Index),
			Message: dto.Message{
				Role:    "assistant",
				Content: "",
			},
			FinishReason: types.FinishReasonStop,
		}
		hasToolCall := false
		allowToolFinish := candidate.FinishReason == nil
		textParts := make([]renderedGeminiPart, len(candidate.Content.Parts))
		if len(candidate.Content.Parts) > 0 {
			var content strings.Builder
			var reasoning strings.Builder
			var inlineGrow int
			for _, part := range candidate.Content.Parts {
				if part.InlineData != nil {
					inlineGrow += len(part.InlineData.MimeType) + len(part.InlineData.Data) + 32
				}
			}
			if inlineGrow > 0 {
				content.Grow(inlineGrow)
			}
			appended := 0
			reasoningParts := 0
			lastWasText := false
			writeSep := func(text bool) {
				if appended > 0 && !(text && lastWasText) {
					content.WriteByte('\n')
				}
				appended++
				lastWasText = text
			}
			var toolCalls []dto.ToolCallResponse
			for index, part := range candidate.Content.Parts {
				textParts[index].startByte = -1
				if part.InlineData != nil {
					if strings.HasPrefix(part.InlineData.MimeType, "image") {
						writeSep(false)
						content.WriteString("![image](data:")
						content.WriteString(part.InlineData.MimeType)
						content.WriteString(";base64,")
						content.WriteString(part.InlineData.Data)
						content.WriteByte(')')
					} else {
						writeSep(false)
						content.WriteString("[media](data:")
						content.WriteString(part.InlineData.MimeType)
						content.WriteString(";base64,")
						content.WriteString(part.InlineData.Data)
						content.WriteByte(')')
					}
				} else if part.FunctionCall != nil {
					choice.FinishReason = types.FinishReasonToolCalls
					if call := geminiResponseToolCall(&part, sharedgemini.SynthesizeToolCallID()); call != nil {
						toolCalls = append(toolCalls, *call)
					}
				} else if part.Thought {
					if part.Text != "" && part.Text != "\n" {
						if reasoningParts > 0 {
							reasoning.WriteByte('\n')
						}
						reasoningParts++
						reasoning.WriteString(part.Text)
					}
				} else {
					if part.ExecutableCode != nil {
						writeSep(false)
						content.WriteString("```")
						content.WriteString(part.ExecutableCode.Language)
						content.WriteByte('\n')
						content.WriteString(part.ExecutableCode.Code)
						content.WriteString("\n```")
					} else if part.CodeExecutionResult != nil {
						writeSep(false)
						content.WriteString("```output\n")
						content.WriteString(part.CodeExecutionResult.Output)
						content.WriteString("\n```")
					} else if part.Text != "" {
						writeSep(true)
						textParts[index] = renderedGeminiPart{text: part.Text, startByte: content.Len()}
						content.WriteString(part.Text)
					}
				}
			}
			if len(toolCalls) > 0 {
				choice.Message.SetToolCalls(toolCalls)
				hasToolCall = true
			}
			choice.Message.SetStringContent(content.String())
			if reasoning.Len() > 0 {
				reasoningText := reasoning.String()
				choice.Message.ReasoningContent = &reasoningText
			}
		}
		if candidate.FinishReason != nil {
			choice.FinishReason, allowToolFinish = geminiFinishReasonToChat(*candidate.FinishReason)
			if refusal := geminiRefusalText(*candidate.FinishReason); refusal != "" {
				choice.Message.Refusal = &refusal
			}
		}
		if hasToolCall && allowToolFinish {
			choice.FinishReason = types.FinishReasonToolCalls
		}
		choice.Message.Annotations = groundingAnnotationsToChat(candidate.GroundingMetadata, textParts, choice.Message.StringContent())

		fullTextResponse.Choices = append(fullTextResponse.Choices, choice)
	}
	return &fullTextResponse
}

func StreamResponseGeminiChat2OpenAI(geminiResponse *dto.GeminiChatResponse) (*dto.ChatCompletionsStreamResponse, bool) {
	if blockReason := geminiPromptBlockReason(geminiResponse); len(geminiResponse.Candidates) == 0 && blockReason != "" {
		refusal := geminiPromptBlockText(blockReason)
		finishReason := types.FinishReasonContentFilter
		return &dto.ChatCompletionsStreamResponse{
			Object: "chat.completion.chunk",
			Choices: []dto.ChatCompletionsStreamResponseChoice{
				{Index: 0, Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Refusal: &refusal}, FinishReason: &finishReason},
			},
		}, false
	}
	response, stopCandidateIndexes, _ := streamResponseGeminiChat2OpenAI(geminiResponse)
	return response, len(stopCandidateIndexes) > 0
}

func streamResponseGeminiChat2OpenAI(geminiResponse *dto.GeminiChatResponse) (*dto.ChatCompletionsStreamResponse, []int, [][]renderedGeminiPart) {
	choices := make([]dto.ChatCompletionsStreamResponseChoice, 0, len(geminiResponse.Candidates))
	contentParts := make([][]renderedGeminiPart, 0, len(geminiResponse.Candidates))
	stopCandidateIndexes := make([]int, 0, len(geminiResponse.Candidates))
	for _, candidate := range geminiResponse.Candidates {
		if candidate.FinishReason != nil && *candidate.FinishReason == "STOP" {
			stopCandidateIndexes = append(stopCandidateIndexes, int(candidate.Index))
			candidate.FinishReason = nil
		}
		choice := dto.ChatCompletionsStreamResponseChoice{
			Index: int(candidate.Index),
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{},
		}
		var content strings.Builder
		var reasoning strings.Builder
		var inlineGrow int
		for _, part := range candidate.Content.Parts {
			if part.InlineData != nil {
				inlineGrow += len(part.InlineData.MimeType) + len(part.InlineData.Data) + 32
			}
		}
		if inlineGrow > 0 {
			content.Grow(inlineGrow)
		}
		appended := 0
		reasoningParts := 0
		lastWasText := false
		writeSep := func(text bool) {
			if appended > 0 && !(text && lastWasText) {
				content.WriteByte('\n')
			}
			appended++
			lastWasText = text
		}
		isTools := false
		allowToolFinish := candidate.FinishReason == nil
		if candidate.FinishReason != nil {
			finishReason, allowed := geminiFinishReasonToChat(*candidate.FinishReason)
			allowToolFinish = allowed
			choice.FinishReason = &finishReason
			if refusal := geminiRefusalText(*candidate.FinishReason); refusal != "" {
				choice.Delta.Refusal = &refusal
			}
		}
		textParts := make([]renderedGeminiPart, len(candidate.Content.Parts))
		for index, part := range candidate.Content.Parts {
			textParts[index].startByte = -1
			if part.InlineData != nil {
				writeSep(false)
				if strings.HasPrefix(part.InlineData.MimeType, "image") {
					content.WriteString("![image](data:")
				} else {
					content.WriteString("[media](data:")
				}
				content.WriteString(part.InlineData.MimeType)
				content.WriteString(";base64,")
				content.WriteString(part.InlineData.Data)
				content.WriteByte(')')
			} else if part.FunctionCall != nil {
				isTools = true
				fallbackID := sharedgemini.SynthesizeToolCallID()
				if call := geminiResponseToolCall(&part, fallbackID); call != nil {
					call.SetIndex(len(choice.Delta.ToolCalls))
					choice.Delta.ToolCalls = append(choice.Delta.ToolCalls, *call)
				}
			} else if part.Thought {
				if part.Text != "" && part.Text != "\n" {
					if reasoningParts > 0 {
						reasoning.WriteByte('\n')
					}
					reasoningParts++
					reasoning.WriteString(part.Text)
				}
			} else {
				if part.ExecutableCode != nil {
					writeSep(false)
					content.WriteString("```")
					content.WriteString(part.ExecutableCode.Language)
					content.WriteByte('\n')
					content.WriteString(part.ExecutableCode.Code)
					content.WriteString("\n```\n")
				} else if part.CodeExecutionResult != nil {
					writeSep(false)
					content.WriteString("```output\n")
					content.WriteString(part.CodeExecutionResult.Output)
					content.WriteString("\n```\n")
				} else if part.Text != "" {
					writeSep(true)
					textParts[index] = renderedGeminiPart{
						text:          part.Text,
						emittedText:   part.Text,
						startByte:     content.Len(),
						partStartByte: 0,
					}
					content.WriteString(part.Text)
				}
			}
		}
		var emittedParts []renderedGeminiPart
		if reasoning.Len() > 0 {
			choice.Delta.SetReasoningContent(reasoning.String())
		}
		if content.Len() > 0 {
			choice.Delta.SetContentString(content.String())
			emittedParts = textParts
		}
		if isTools && allowToolFinish {
			choice.FinishReason = &types.FinishReasonToolCalls
		}
		choice.Delta.Annotations = groundingAnnotationsToChat(candidate.GroundingMetadata, textParts, content.String())
		choices = append(choices, choice)
		contentParts = append(contentParts, emittedParts)
	}

	response := dto.ChatCompletionsStreamResponse{
		Object:  "chat.completion.chunk",
		Choices: choices,
	}
	// Only attach usage the chunk actually reported. Do not fall back to a
	// local prompt estimate — converters treat this as first-frame truth.
	if metadata := geminiResponse.GetUsageMetadata(); dto.HasGeminiUsageMetadataTokens(metadata) {
		response.Usage = UsageFromGeminiMetadata(metadata, 0)
	}
	return &response, stopCandidateIndexes, contentParts
}

type GeminiToChatStreamState struct {
	id                     string
	created                int64
	latestUsage            *dto.Usage
	seenCandidateIndexes   map[int]struct{}
	finishEmittedByChoice  map[int]struct{}
	sawToolCallByCandidate map[int]bool
	// Gemini generateContent streams complete function calls. Keep their
	// occurrence indexes monotonic because chunk-local indexes restart at zero.
	nextToolIndexByCandidate map[int64]int
	toolIndexByCandidateID   map[int64]map[string]int
	partialToolByCandidate   map[int64]*geminiPartialToolCall
	groundingByCandidate     map[int64]*geminiGroundingStreamCandidate
	sentGroundingAnnotations map[string]struct{}
	toolCalls                map[int]map[int]*geminiStreamToolState
	content                  map[int]string
	reasoning                map[int]string
	refusals                 map[int]string
}

type geminiStreamToolState struct {
	id        string
	name      string
	arguments string
}

type geminiPartialToolCall struct {
	id        string
	name      string
	arguments map[string]interface{}
}

type geminiPartialArgPathSegment struct {
	member  string
	index   int
	isIndex bool
}

const maxGeminiPartialArgArrayIndex = 4095

func NewGeminiToChatStreamState(id string, created int64) *GeminiToChatStreamState {
	id = strings.TrimSpace(id)
	if id == "" {
		id = fmt.Sprintf("chatcmpl-%s", kitutil.GetUUID())
	}
	if created == 0 {
		created = kitutil.GetTimestamp()
	}
	return &GeminiToChatStreamState{
		id:                       id,
		created:                  created,
		seenCandidateIndexes:     make(map[int]struct{}),
		finishEmittedByChoice:    make(map[int]struct{}),
		sawToolCallByCandidate:   make(map[int]bool),
		toolCalls:                make(map[int]map[int]*geminiStreamToolState),
		content:                  make(map[int]string),
		reasoning:                make(map[int]string),
		refusals:                 make(map[int]string),
		nextToolIndexByCandidate: make(map[int64]int),
		toolIndexByCandidateID:   make(map[int64]map[string]int),
		partialToolByCandidate:   make(map[int64]*geminiPartialToolCall),
		groundingByCandidate:     make(map[int64]*geminiGroundingStreamCandidate),
		sentGroundingAnnotations: make(map[string]struct{}),
	}
}

func (s *GeminiToChatStreamState) ConvertChunk(geminiResponse *dto.GeminiChatResponse, model string, usage *dto.Usage) ([]*dto.ChatCompletionsStreamResponse, error) {
	if s == nil || geminiResponse == nil {
		return nil, nil
	}
	if s.groundingByCandidate == nil {
		s.groundingByCandidate = make(map[int64]*geminiGroundingStreamCandidate)
	}
	if s.sentGroundingAnnotations == nil {
		s.sentGroundingAnnotations = make(map[string]struct{})
	}
	if s.nextToolIndexByCandidate == nil {
		s.nextToolIndexByCandidate = make(map[int64]int)
	}
	if s.toolIndexByCandidateID == nil {
		s.toolIndexByCandidateID = make(map[int64]map[string]int)
	}
	if s.partialToolByCandidate == nil {
		s.partialToolByCandidate = make(map[int64]*geminiPartialToolCall)
	}
	var err error
	geminiResponse, err = s.preparePartialFunctionCalls(geminiResponse)
	if err != nil {
		return nil, err
	}
	nonStopFinishByCandidate := make(map[int]bool, len(geminiResponse.Candidates))
	for _, candidate := range geminiResponse.Candidates {
		if candidate.FinishReason != nil && *candidate.FinishReason != "" && *candidate.FinishReason != "STOP" {
			nonStopFinishByCandidate[int(candidate.Index)] = true
		}
	}
	var (
		response             *dto.ChatCompletionsStreamResponse
		stopCandidateIndexes []int
		contentParts         [][]renderedGeminiPart
	)
	if blockReason := geminiPromptBlockReason(geminiResponse); len(geminiResponse.Candidates) == 0 && blockReason != "" {
		response, _ = StreamResponseGeminiChat2OpenAI(geminiResponse)
	} else {
		response, stopCandidateIndexes, contentParts = streamResponseGeminiChat2OpenAI(geminiResponse)
	}
	if response == nil {
		return nil, nil
	}
	response.Id = s.id
	response.Created = s.created
	response.Model = model
	response.Usage = usage
	s.stabilizeToolCallIDs(geminiResponse, response)
	contentPrefixByChoice := s.stabilizeTextDeltas(response)
	for index := range geminiResponse.Candidates {
		if index >= len(response.Choices) {
			break
		}
		candidate := &geminiResponse.Candidates[index]
		choice := &response.Choices[index]
		for toolIndex := range choice.Delta.ToolCalls {
			callID := strings.TrimSpace(choice.Delta.ToolCalls[toolIndex].ID)
			indexesByID := s.toolIndexByCandidateID[candidate.Index]
			if indexesByID == nil {
				indexesByID = make(map[string]int)
				s.toolIndexByCandidateID[candidate.Index] = indexesByID
			}
			stableIndex, exists := indexesByID[callID]
			if callID == "" || !exists {
				stableIndex = s.nextToolIndexByCandidate[candidate.Index]
				s.nextToolIndexByCandidate[candidate.Index] = stableIndex + 1
				if callID != "" {
					indexesByID[callID] = stableIndex
				}
			}
			choice.Delta.ToolCalls[toolIndex].SetIndex(stableIndex)
		}
		grounding := s.groundingByCandidate[candidate.Index]
		if grounding == nil {
			grounding = newGeminiGroundingStreamCandidate()
			s.groundingByCandidate[candidate.Index] = grounding
		}
		parts := contentParts[index]
		clipRenderedGeminiParts(parts, contentPrefixByChoice[response.Choices[index].Index])
		grounding.appendContent(candidate.Content, parts, response.Choices[index].Delta.GetContentString())
		response.Choices[index].Delta.Annotations = grounding.groundingAnnotations(
			candidate.GroundingMetadata,
			candidate.Index,
			s.sentGroundingAnnotations,
		)
	}

	for index := range response.Choices {
		choice := &response.Choices[index]
		candidateIndex := choice.Index
		s.seenCandidateIndexes[candidateIndex] = struct{}{}
		if len(choice.Delta.ToolCalls) > 0 {
			s.sawToolCallByCandidate[candidateIndex] = true
		}
		if choice.FinishReason != nil && *choice.FinishReason == types.FinishReasonToolCalls && !nonStopFinishByCandidate[candidateIndex] {
			choice.FinishReason = nil
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			s.finishEmittedByChoice[candidateIndex] = struct{}{}
		}
	}
	if usage != nil {
		s.latestUsage = dto.MergeUsageNonZero(s.latestUsage, usage)
	}

	stopIndexesToFinish := make([]int, 0, len(stopCandidateIndexes))
	seenStopIndexes := make(map[int]struct{}, len(stopCandidateIndexes))
	for _, candidateIndex := range stopCandidateIndexes {
		if _, exists := seenStopIndexes[candidateIndex]; exists {
			continue
		}
		seenStopIndexes[candidateIndex] = struct{}{}
		if _, finished := s.finishEmittedByChoice[candidateIndex]; !finished {
			stopIndexesToFinish = append(stopIndexesToFinish, candidateIndex)
		}
	}

	responses := []*dto.ChatCompletionsStreamResponse{response}
	if len(stopIndexesToFinish) > 0 {
		responses = append(responses, s.terminalChunk(model, stopIndexesToFinish))
	}
	return responses, nil
}

func (s *GeminiToChatStreamState) Finalize(model string) ([]*dto.ChatCompletionsStreamResponse, error) {
	if s == nil {
		return nil, nil
	}
	if len(s.partialToolByCandidate) > 0 {
		candidateIndexes := make([]int64, 0, len(s.partialToolByCandidate))
		for candidateIndex := range s.partialToolByCandidate {
			candidateIndexes = append(candidateIndexes, candidateIndex)
		}
		sort.Slice(candidateIndexes, func(i, j int) bool {
			return candidateIndexes[i] < candidateIndexes[j]
		})
		candidateIndex := candidateIndexes[0]
		partial := s.partialToolByCandidate[candidateIndex]
		return nil, fmt.Errorf("Gemini stream ended with an incomplete function call for candidate %d (id %q, name %q)", candidateIndex, partial.id, partial.name)
	}
	finishIndexes := s.pendingFinishCandidateIndexes()
	if len(finishIndexes) == 0 {
		return nil, nil
	}
	return []*dto.ChatCompletionsStreamResponse{s.terminalChunk(model, finishIndexes)}, nil
}

func (s *GeminiToChatStreamState) pendingFinishCandidateIndexes() []int {
	if s == nil {
		return nil
	}
	indexes := make([]int, 0, len(s.seenCandidateIndexes))
	for index := range s.seenCandidateIndexes {
		if _, finished := s.finishEmittedByChoice[index]; !finished {
			indexes = append(indexes, index)
		}
	}
	if len(indexes) == 0 && len(s.seenCandidateIndexes) == 0 {
		return []int{0}
	}
	sort.Ints(indexes)
	return indexes
}

func (s *GeminiToChatStreamState) Usage() *dto.Usage {
	if s == nil {
		return nil
	}
	return s.latestUsage
}

func (s *GeminiToChatStreamState) preparePartialFunctionCalls(response *dto.GeminiChatResponse) (*dto.GeminiChatResponse, error) {
	prepared := *response
	prepared.Candidates = append([]dto.GeminiChatCandidate(nil), response.Candidates...)
	for candidateIndex := range prepared.Candidates {
		candidate := &prepared.Candidates[candidateIndex]
		parts := make([]dto.GeminiPart, 0, len(candidate.Content.Parts))
		for _, part := range candidate.Content.Parts {
			call := part.FunctionCall
			if call == nil || (s.partialToolByCandidate[candidate.Index] == nil && call.WillContinue == nil && len(call.PartialArgs) == 0) {
				parts = append(parts, part)
				continue
			}
			completed, ready, err := s.appendPartialFunctionCall(candidate.Index, call)
			if err != nil {
				return nil, fmt.Errorf("reconstruct Gemini streamed function arguments: %w", err)
			}
			if ready {
				part.FunctionCall = completed
				parts = append(parts, part)
			}
		}
		candidate.Content.Parts = parts
	}
	return &prepared, nil
}

func (s *GeminiToChatStreamState) appendPartialFunctionCall(candidateIndex int64, call *dto.FunctionCall) (*dto.FunctionCall, bool, error) {
	current := s.partialToolByCandidate[candidateIndex]
	if current == nil {
		current = &geminiPartialToolCall{arguments: make(map[string]interface{})}
		s.partialToolByCandidate[candidateIndex] = current
	}
	if id := strings.TrimSpace(call.ID); id != "" {
		if current.id != "" && current.id != id {
			return nil, false, fmt.Errorf("candidate %d function call changed id from %q to %q", candidateIndex, current.id, id)
		}
		current.id = id
	}
	if name := strings.TrimSpace(call.FunctionName); name != "" {
		if current.name != "" && current.name != name {
			return nil, false, fmt.Errorf("candidate %d function call changed name from %q to %q", candidateIndex, current.name, name)
		}
		current.name = name
	}
	for _, partial := range call.PartialArgs {
		path, err := parseGeminiPartialArgPath(partial.JSONPath)
		if err != nil {
			return nil, false, err
		}
		value, present := geminiPartialArgValue(partial)
		if !present {
			continue
		}
		updated, err := setGeminiPartialArgValue(current.arguments, path, value, partial.StringValue != nil)
		if err != nil {
			return nil, false, fmt.Errorf("set partial argument %q: %w", partial.JSONPath, err)
		}
		arguments, ok := updated.(map[string]interface{})
		if !ok {
			return nil, false, fmt.Errorf("partial argument path %q replaced the arguments object", partial.JSONPath)
		}
		current.arguments = arguments
	}
	if call.WillContinue != nil && *call.WillContinue {
		return nil, false, nil
	}
	if current.name == "" {
		return nil, false, fmt.Errorf("candidate %d completed a partial function call without a name", candidateIndex)
	}
	completed := &dto.FunctionCall{ID: current.id, FunctionName: current.name, Arguments: current.arguments}
	delete(s.partialToolByCandidate, candidateIndex)
	return completed, true, nil
}

func parseGeminiPartialArgPath(jsonPath string) ([]geminiPartialArgPathSegment, error) {
	path := strings.TrimSpace(jsonPath)
	if path == "" || path[0] != '$' {
		return nil, fmt.Errorf("unsupported Gemini partial argument path %q", jsonPath)
	}
	segments := make([]geminiPartialArgPathSegment, 0)
	for offset := 1; offset < len(path); {
		switch path[offset] {
		case '.':
			offset++
			start := offset
			for offset < len(path) && path[offset] != '.' && path[offset] != '[' {
				offset++
			}
			if start == offset {
				return nil, fmt.Errorf("empty member in Gemini partial argument path %q", jsonPath)
			}
			member := path[start:offset]
			if strings.ContainsAny(member, "]*?") {
				return nil, fmt.Errorf("unsupported member %q in Gemini partial argument path", member)
			}
			segments = append(segments, geminiPartialArgPathSegment{member: member})
		case '[':
			offset++
			if offset >= len(path) {
				return nil, fmt.Errorf("unterminated selector in Gemini partial argument path %q", jsonPath)
			}
			if path[offset] == '\'' || path[offset] == '"' {
				member, next, err := parseGeminiPartialArgMember(path, offset)
				if err != nil {
					return nil, fmt.Errorf("invalid Gemini partial argument path %q: %w", jsonPath, err)
				}
				offset = next
				if offset >= len(path) || path[offset] != ']' {
					return nil, fmt.Errorf("unterminated member selector in Gemini partial argument path %q", jsonPath)
				}
				offset++
				segments = append(segments, geminiPartialArgPathSegment{member: member})
				continue
			}
			start := offset
			for offset < len(path) && path[offset] >= '0' && path[offset] <= '9' {
				offset++
			}
			if start == offset || offset >= len(path) || path[offset] != ']' {
				return nil, fmt.Errorf("unsupported selector in Gemini partial argument path %q", jsonPath)
			}
			index, err := strconv.Atoi(path[start:offset])
			if err != nil {
				return nil, fmt.Errorf("invalid array index in Gemini partial argument path %q: %w", jsonPath, err)
			}
			if index > maxGeminiPartialArgArrayIndex {
				return nil, fmt.Errorf("array index %d exceeds Gemini partial argument materialization limit %d", index, maxGeminiPartialArgArrayIndex)
			}
			offset++
			segments = append(segments, geminiPartialArgPathSegment{index: index, isIndex: true})
		default:
			return nil, fmt.Errorf("unsupported selector at offset %d in Gemini partial argument path %q", offset, jsonPath)
		}
	}
	if len(segments) == 0 {
		return nil, fmt.Errorf("Gemini partial argument path %q targets the arguments root", jsonPath)
	}
	return segments, nil
}

func geminiPartialArgValue(partial dto.GeminiPartialArg) (any, bool) {
	switch {
	case partial.StringValue != nil:
		return *partial.StringValue, true
	case partial.NumberValue != nil:
		return *partial.NumberValue, true
	case partial.BoolValue != nil:
		return *partial.BoolValue, true
	case partial.NullValue != nil:
		return nil, true
	default:
		return nil, false
	}
}

func parseGeminiPartialArgMember(path string, offset int) (string, int, error) {
	quote := path[offset]
	start := offset
	offset++
	for offset < len(path) {
		if path[offset] == '\\' {
			offset += 2
			continue
		}
		if path[offset] == quote {
			raw := path[start : offset+1]
			if quote == '\'' {
				raw = `"` + strings.ReplaceAll(strings.ReplaceAll(raw[1:len(raw)-1], `"`, `\"`), `\'`, `'`) + `"`
			}
			var member string
			if err := kitutil.Unmarshal([]byte(raw), &member); err != nil {
				return "", 0, err
			}
			return member, offset + 1, nil
		}
		offset++
	}
	return "", 0, fmt.Errorf("unterminated quoted member")
}

func setGeminiPartialArgValue(current any, path []geminiPartialArgPathSegment, value any, appendString bool) (any, error) {
	if len(path) == 0 {
		if appendString {
			if existing, ok := current.(string); ok {
				return existing + value.(string), nil
			}
		}
		return value, nil
	}
	segment := path[0]
	if segment.isIndex {
		var array []interface{}
		switch typed := current.(type) {
		case nil:
			array = make([]interface{}, segment.index+1)
		case []interface{}:
			array = typed
			if len(array) <= segment.index {
				array = append(array, make([]interface{}, segment.index-len(array)+1)...)
			}
		default:
			return nil, fmt.Errorf("array index %d traverses %T", segment.index, current)
		}
		updated, err := setGeminiPartialArgValue(array[segment.index], path[1:], value, appendString)
		if err != nil {
			return nil, err
		}
		array[segment.index] = updated
		return array, nil
	}

	var object map[string]interface{}
	switch typed := current.(type) {
	case nil:
		object = make(map[string]interface{})
	case map[string]interface{}:
		object = typed
	default:
		return nil, fmt.Errorf("member %q traverses %T", segment.member, current)
	}
	updated, err := setGeminiPartialArgValue(object[segment.member], path[1:], value, appendString)
	if err != nil {
		return nil, err
	}
	object[segment.member] = updated
	return object, nil
}

func (s *GeminiToChatStreamState) terminalChunk(model string, candidateIndexes []int) *dto.ChatCompletionsStreamResponse {
	choices := make([]dto.ChatCompletionsStreamResponseChoice, 0, len(candidateIndexes))
	for _, candidateIndex := range candidateIndexes {
		finishReason := types.FinishReasonStop
		if s.sawToolCallByCandidate[candidateIndex] {
			finishReason = types.FinishReasonToolCalls
		}
		s.finishEmittedByChoice[candidateIndex] = struct{}{}
		choices = append(choices, dto.ChatCompletionsStreamResponseChoice{
			Index:        candidateIndex,
			Delta:        dto.ChatCompletionsStreamResponseChoiceDelta{},
			FinishReason: &finishReason,
		})
	}
	return &dto.ChatCompletionsStreamResponse{
		Id:      s.id,
		Object:  "chat.completion.chunk",
		Created: s.created,
		Model:   model,
		Choices: choices,
		Usage:   s.latestUsage,
	}
}

func (s *GeminiToChatStreamState) stabilizeToolCallIDs(geminiResponse *dto.GeminiChatResponse, response *dto.ChatCompletionsStreamResponse) {
	if s == nil || geminiResponse == nil || response == nil {
		return
	}
	candidates := make(map[int64]dto.GeminiChatCandidate, len(geminiResponse.Candidates))
	for _, candidate := range geminiResponse.Candidates {
		candidates[candidate.Index] = candidate
	}
	for choiceIndex := range response.Choices {
		choice := &response.Choices[choiceIndex]
		candidate := candidates[int64(choice.Index)]
		upstreamIDs := make([]string, 0, len(choice.Delta.ToolCalls))
		for _, part := range candidate.Content.Parts {
			if part.FunctionCall != nil {
				upstreamIDs = append(upstreamIDs, strings.TrimSpace(part.FunctionCall.ID))
			}
		}
		toolsBySlot := s.toolCalls[choice.Index]
		if toolsBySlot == nil {
			toolsBySlot = make(map[int]*geminiStreamToolState)
			s.toolCalls[choice.Index] = toolsBySlot
		}
		for toolPosition := range choice.Delta.ToolCalls {
			tool := &choice.Delta.ToolCalls[toolPosition]
			slot := toolPosition
			if tool.Index != nil && *tool.Index >= 0 {
				slot = *tool.Index
			}
			upstreamID := ""
			if toolPosition < len(upstreamIDs) {
				upstreamID = upstreamIDs[toolPosition]
			}
			toolState := toolsBySlot[slot]
			if toolState == nil || (upstreamID != "" && toolState.id != upstreamID) || (upstreamID == "" && tool.Function.Name != "" && tool.Function.Name != toolState.name) {
				stableID := upstreamID
				if stableID == "" {
					stableID = sharedgemini.SynthesizeToolCallID()
				}
				toolState = &geminiStreamToolState{
					id:        stableID,
					name:      tool.Function.Name,
					arguments: tool.Function.Arguments,
				}
				toolsBySlot[slot] = toolState
			} else {
				if tool.Function.Name == toolState.name {
					tool.Function.Name = ""
				} else if tool.Function.Name != "" {
					toolState.name = tool.Function.Name
				}
				if tool.Function.Arguments == toolState.arguments {
					tool.Function.Arguments = ""
				} else if strings.HasPrefix(tool.Function.Arguments, toolState.arguments) {
					delta := strings.TrimPrefix(tool.Function.Arguments, toolState.arguments)
					toolState.arguments = tool.Function.Arguments
					tool.Function.Arguments = delta
				} else if tool.Function.Arguments != "" {
					toolState.arguments = tool.Function.Arguments
				}
			}
			tool.ID = toolState.id
			tool.SetIndex(slot)
		}
	}
}

func (s *GeminiToChatStreamState) stabilizeTextDeltas(response *dto.ChatCompletionsStreamResponse) map[int]int {
	if s == nil || response == nil {
		return nil
	}
	prefixByChoice := make(map[int]int, len(response.Choices))
	for index := range response.Choices {
		choice := &response.Choices[index]
		choiceIndex := choice.Index

		if content := choice.Delta.GetContentString(); content != "" {
			if strings.HasPrefix(content, s.content[choiceIndex]) {
				prefixByChoice[choiceIndex] = len(s.content[choiceIndex])
			}
			delta, accumulated := GeminiStreamDelta(s.content[choiceIndex], content)
			s.content[choiceIndex] = accumulated
			if delta == "" {
				choice.Delta.Content = nil
			} else {
				choice.Delta.SetContentString(delta)
			}
		}

		if reasoning := choice.Delta.GetReasoningContent(); reasoning != "" {
			delta, accumulated := GeminiStreamDelta(s.reasoning[choiceIndex], reasoning)
			s.reasoning[choiceIndex] = accumulated
			if delta == "" {
				choice.Delta.ReasoningContent = nil
				choice.Delta.Reasoning = nil
				choice.Delta.ReasoningDetails = nil
			} else {
				choice.Delta.SetReasoningContent(delta)
			}
		}

		if refusal := choice.Delta.GetRefusalContent(); refusal != "" {
			delta, accumulated := GeminiStreamDelta(s.refusals[choiceIndex], refusal)
			s.refusals[choiceIndex] = accumulated
			if delta == "" {
				choice.Delta.Refusal = nil
			} else {
				choice.Delta.Refusal = &delta
			}
		}
	}
	return prefixByChoice
}

func clipRenderedGeminiParts(parts []renderedGeminiPart, prefixLength int) {
	for index := range parts {
		part := &parts[index]
		if part.startByte < 0 {
			continue
		}
		partEnd := part.startByte + len(part.text)
		if partEnd <= prefixLength {
			part.startByte = -1
			part.emittedText = ""
			continue
		}
		emittedStart := max(part.startByte, prefixLength)
		part.partStartByte = emittedStart - part.startByte
		part.emittedText = part.text[part.partStartByte:]
		part.startByte = emittedStart - prefixLength
	}
}

// GeminiStreamDelta follows CC Switch's Gemini stream handling: chunks are
// treated as cumulative snapshots when the incoming text extends everything
// accumulated so far, and as incremental deltas otherwise.
func GeminiStreamDelta(accumulated string, current string) (string, string) {
	if strings.HasPrefix(current, accumulated) {
		return strings.TrimPrefix(current, accumulated), current
	}
	return current, accumulated + current
}

func geminiResponseToolCall(item *dto.GeminiPart, fallbackID string) *dto.ToolCallResponse {
	argsBytes, err := kitutil.Marshal(item.FunctionCall.Arguments)
	if err != nil {
		return nil
	}
	callID := strings.TrimSpace(item.FunctionCall.ID)
	if callID == "" {
		callID = fallbackID
	}
	return &dto.ToolCallResponse{
		ID:   callID,
		Type: "function",
		Function: dto.FunctionResponse{
			Arguments: string(argsBytes),
			Name:      item.FunctionCall.FunctionName,
		},
	}
}

func geminiFinishReasonToChat(reason string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(reason)) {
	case "", "STOP":
		return types.FinishReasonStop, true
	case "MAX_TOKENS":
		return types.FinishReasonLength, false
	default:
		return types.FinishReasonContentFilter, false
	}
}

func geminiRefusalText(reason string) string {
	switch normalized := strings.ToUpper(strings.TrimSpace(reason)); normalized {
	case "", "STOP", "MAX_TOKENS":
		return ""
	case "SAFETY":
		return "Gemini blocked the response for safety reasons."
	case "RECITATION":
		return "Gemini blocked the response because of recitation concerns."
	case "BLOCKLIST":
		return "Gemini blocked the response because it matched a blocklist."
	case "PROHIBITED_CONTENT":
		return "Gemini blocked the response because it contained prohibited content."
	case "SPII":
		return "Gemini blocked the response because it may contain sensitive personal information."
	case "OTHER":
		return "Gemini blocked the response for an unspecified reason."
	default:
		return fmt.Sprintf("Gemini ended the response with finish reason %s.", normalized)
	}
}

func geminiPromptBlockReason(response *dto.GeminiChatResponse) string {
	if response == nil || response.PromptFeedback == nil || response.PromptFeedback.BlockReason == nil {
		return ""
	}
	return strings.TrimSpace(*response.PromptFeedback.BlockReason)
}

func geminiPromptBlockText(reason string) string {
	return fmt.Sprintf("Request blocked by Gemini safety filters: %s", strings.TrimSpace(reason))
}
