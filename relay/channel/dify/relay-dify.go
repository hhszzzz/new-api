package dify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
)

const (
	difyHeartbeatInterval = 15 * time.Second
	difyStopTimeout       = 5 * time.Second
)

var difyStreamDrainTimeout = helper.DefaultStreamDrainTimeout

func uploadDifyFile(c *gin.Context, info *relaycommon.RelayInfo, user string, media dto.MediaContent) *DifyFile {
	uploadUrl := fmt.Sprintf("%s/v1/files/upload", info.ChannelBaseUrl)
	switch media.Type {
	case dto.ContentTypeImageURL:
		// Decode base64 data
		imageMedia := media.GetImageMedia()
		base64Data := imageMedia.Url
		// Remove base64 prefix if exists (e.g., "data:image/jpeg;base64,")
		if idx := strings.Index(base64Data, ","); idx != -1 {
			base64Data = base64Data[idx+1:]
		}

		// Decode base64 string
		decodedData, err := base64.StdEncoding.DecodeString(base64Data)
		if err != nil {
			common.SysLog(common.LogText("failed to decode base64: %s", err.Error()))
			return nil
		}

		// Create temporary file
		tempFile, err := os.CreateTemp("", "dify-upload-*")
		if err != nil {
			common.SysLog(common.LogText("failed to create temp file: %s", err.Error()))
			return nil
		}
		defer tempFile.Close()
		defer os.Remove(tempFile.Name())

		// Write decoded data to temp file
		if _, err := tempFile.Write(decodedData); err != nil {
			common.SysLog(common.LogText("failed to write to temp file: %s", err.Error()))
			return nil
		}

		// Create multipart form
		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)

		// Add user field
		if err := writer.WriteField("user", user); err != nil {
			common.SysLog(common.LogText("failed to add user field: %s", err.Error()))
			return nil
		}

		// Create form file with proper mime type
		mimeType := imageMedia.MimeType
		if mimeType == "" {
			mimeType = "image/jpeg" // default mime type
		}

		// Create form file
		part, err := writer.CreateFormFile("file", fmt.Sprintf("image.%s", strings.TrimPrefix(mimeType, "image/")))
		if err != nil {
			common.SysLog(common.LogText("failed to create form file: %s", err.Error()))
			return nil
		}

		// Copy file content to form
		if _, err = io.Copy(part, bytes.NewReader(decodedData)); err != nil {
			common.SysLog(common.LogText("failed to copy file content: %s", err.Error()))
			return nil
		}
		writer.Close()

		// Create HTTP request
		req, err := http.NewRequest("POST", uploadUrl, body)
		if err != nil {
			common.SysLog(common.LogText("failed to create request: %s", err.Error()))
			return nil
		}

		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", info.ApiKey))

		// Send request
		client := service.GetHttpClient()
		resp, err := client.Do(req)
		if err != nil {
			common.SysLog(common.LogText("failed to send request: %s", err.Error()))
			return nil
		}
		defer resp.Body.Close()

		// Parse response
		var result struct {
			Id string `json:"id"`
		}
		if err := common.DecodeJson(resp.Body, &result); err != nil {
			common.SysLog("failed to decode response: " + err.Error())
			return nil
		}

		return &DifyFile{
			UploadFileId: result.Id,
			Type:         "image",
			TransferMode: "local_file",
		}
	}
	return nil
}

func requestOpenAI2Dify(c *gin.Context, info *relaycommon.RelayInfo, request dto.GeneralOpenAIRequest) *DifyChatRequest {
	difyReq := DifyChatRequest{
		Inputs:           make(map[string]interface{}),
		AutoGenerateName: false,
	}

	user := request.User
	if len(user) == 0 {
		user = json.RawMessage(helper.GetResponseID(c))
	}
	var stringUser string
	err := common.Unmarshal(user, &stringUser)
	if err != nil {
		common.SysLog(common.LogText("failed to unmarshal user: %s", err.Error()))
		stringUser = helper.GetResponseID(c)
	}
	difyReq.User = stringUser
	info.DifyUser = stringUser

	files := make([]DifyFile, 0)
	var content strings.Builder
	for _, message := range request.Messages {
		if message.Role == "system" {
			content.WriteString("SYSTEM: \n" + message.StringContent() + "\n")
		} else if message.Role == "assistant" {
			content.WriteString("ASSISTANT: \n" + message.StringContent() + "\n")
		} else {
			parseContent := message.ParseContent()
			for _, mediaContent := range parseContent {
				switch mediaContent.Type {
				case dto.ContentTypeText:
					content.WriteString("USER: \n" + mediaContent.Text + "\n")
				case dto.ContentTypeImageURL:
					media := mediaContent.GetImageMedia()
					var file *DifyFile
					if media.IsRemoteImage() {
						// 修复 #2083: 远程图片分支此前未初始化 file，
						// 导致 file.Type = ... 触发 nil pointer dereference
						// 而 panic（500: "invalid memory address or nil pointer dereference"）。
						file = &DifyFile{
							Type:         media.MimeType,
							TransferMode: "remote_url",
							URL:          media.Url,
						}
					} else {
						file = uploadDifyFile(c, info, difyReq.User, mediaContent)
					}
					if file != nil {
						files = append(files, *file)
					}
				}
			}
		}
	}
	difyReq.Query = content.String()
	difyReq.Files = files
	mode := "blocking"
	if lo.FromPtrOr(request.Stream, false) {
		mode = "streaming"
	}
	difyReq.ResponseMode = mode
	return &difyReq
}

func streamResponseDify2OpenAI(difyResponse DifyChunkChatCompletionResponse) *dto.ChatCompletionsStreamResponse {
	response := dto.ChatCompletionsStreamResponse{
		Object:  "chat.completion.chunk",
		Created: common.GetTimestamp(),
		Model:   "dify",
	}
	var choice dto.ChatCompletionsStreamResponseChoice
	if strings.HasPrefix(difyResponse.Event, "workflow_") {
		if constant.DifyDebug {
			text := "Workflow: " + difyResponse.Data.WorkflowId
			if difyResponse.Event == "workflow_finished" {
				text += " " + difyResponse.Data.Status
			}
			choice.Delta.SetReasoningContent(text + "\n")
		}
	} else if strings.HasPrefix(difyResponse.Event, "node_") {
		if constant.DifyDebug {
			text := "Node: " + difyResponse.Data.NodeType
			if difyResponse.Event == "node_finished" {
				text += " " + difyResponse.Data.Status
			}
			choice.Delta.SetReasoningContent(text + "\n")
		}
	} else if difyResponse.Event == "message" || difyResponse.Event == "agent_message" {
		if difyResponse.Answer == "<details style=\"color:gray;background-color: #f8f8f8;padding: 8px;border-radius: 4px;\" open> <summary> Thinking... </summary>\n" {
			difyResponse.Answer = "<think>"
		} else if difyResponse.Answer == "</details>" {
			difyResponse.Answer = "</think>"
		}

		choice.Delta.SetContentString(difyResponse.Answer)
	}
	response.Choices = append(response.Choices, choice)
	return &response
}

func difyRequiresSuccessfulWorkflow(info *relaycommon.RelayInfo) bool {
	return info != nil && info.ChannelMeta != nil && info.ChannelOtherSettings.DifyRequireSuccessfulWorkflow
}

func newDifyResponseError(code hosttypes.ErrorCode, message string) *hosttypes.NewAPIError {
	return hosttypes.NewOpenAIError(errors.New(message), code, http.StatusBadGateway)
}

func stopDifyTask(info *relaycommon.RelayInfo) error {
	if info == nil || info.ChannelMeta == nil {
		return errors.New("missing Dify channel metadata")
	}
	if info.DifyTaskID == "" {
		return errors.New("missing Dify task ID")
	}
	if info.DifyUser == "" {
		return errors.New("missing Dify user")
	}

	body, err := common.Marshal(struct {
		User string `json:"user"`
	}{User: info.DifyUser})
	if err != nil {
		return fmt.Errorf("marshal Dify stop request: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), difyStopTimeout)
	defer cancel()
	stopURL := strings.TrimRight(info.ChannelBaseUrl, "/") + "/v1/chat-messages/" + url.PathEscape(info.DifyTaskID) + "/stop"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, stopURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Dify stop request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+info.ApiKey)
	req.Header.Set("Content-Type", "application/json")

	client, err := service.GetHttpClientWithProxySettings(info.ChannelSetting.Proxy, info.ChannelSetting)
	if err != nil {
		return fmt.Errorf("create Dify stop client: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("send Dify stop request: %w", err)
	}
	defer service.CloseResponseBodyGracefully(resp)
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("Dify stop request returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func difyErrorStatus(status any) bool {
	switch value := status.(type) {
	case nil:
		return false
	case float64:
		return value < 200 || value >= 300
	case string:
		normalized := strings.ToLower(strings.TrimSpace(value))
		if normalized == "" || normalized == "ok" || normalized == "success" || normalized == "succeeded" {
			return false
		}
		if statusCode, err := strconv.Atoi(normalized); err == nil {
			return statusCode < 200 || statusCode >= 300
		}
		return true
	default:
		return true
	}
}

func difyStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	var responseText strings.Builder
	usage := &dto.Usage{}
	var nodeToken int
	var streamErr *hosttypes.NewAPIError
	var messageEndSeen bool
	var workflowFinishedSeen bool
	var workflowTotalTokens int
	strictWorkflow := difyRequiresSuccessfulWorkflow(info)
	helper.SetEventStreamHeaders(c)
	helper.StreamScannerHandlerWithOptions(c, resp, info, helper.StreamScannerOptions{
		PingInterval: difyHeartbeatInterval,
		DrainTimeout: difyStreamDrainTimeout,
		OnClientGone: func() {
			if info.DifyTaskID == "" {
				logger.LogWarn(c, "cannot stop Dify task after client disconnect: task_id was not received")
				return
			}
			if err := stopDifyTask(info); err != nil {
				logger.LogWarn(c, fmt.Sprintf("failed to stop Dify task %s after client disconnect: %v", info.DifyTaskID, err))
				return
			}
			logger.LogInfo(c, fmt.Sprintf("stopped Dify task %s after client disconnect", info.DifyTaskID))
		},
	}, func(data string, sr *helper.StreamResult) {
		var difyResponse DifyChunkChatCompletionResponse
		if err := common.UnmarshalJsonStr(data, &difyResponse); err != nil {
			common.SysLog(common.LogText("error unmarshalling stream response: %s", err.Error()))
			streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, "invalid Dify stream event")
			info.StreamStatus.MarkTerminalFailure(streamErr)
			sr.Stop(streamErr)
			return
		}
		info.Generation.HasOutput = info.Generation.HasOutput || difyResponse.Answer != "" ||
			service.UsageHasOutputTokens(&difyResponse.MetaData.Usage)
		if difyResponse.TaskId != "" {
			info.DifyTaskID = difyResponse.TaskId
		}
		if difyResponse.WorkflowRunId != "" {
			info.DifyWorkflowRunID = difyResponse.WorkflowRunId
		} else if strings.HasPrefix(difyResponse.Event, "workflow_") && difyResponse.Data.Id != "" {
			info.DifyWorkflowRunID = difyResponse.Data.Id
		}
		switch difyResponse.Event {
		case "workflow_finished":
			workflowFinishedSeen = true
			workflowTotalTokens = difyResponse.Data.TotalTokens
			info.DifyWorkflowStatus = strings.ToLower(strings.TrimSpace(difyResponse.Data.Status))
			if info.DifyWorkflowStatus != "succeeded" {
				streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, fmt.Sprintf("Dify workflow finished with status %q", info.DifyWorkflowStatus))
				info.StreamStatus.MarkTerminalFailure(streamErr)
				sr.Stop(streamErr)
				return
			}
			info.StreamStatus.MarkCompleted()
			if strictWorkflow && messageEndSeen {
				sr.Done()
			}
		case "message_end":
			usage = &difyResponse.MetaData.Usage
			messageEndSeen = true
			info.StreamStatus.MarkCompleted()
			if usage.TotalTokens > 0 {
				info.StreamStatus.MarkUsageComplete()
			}
			if !strictWorkflow || workflowFinishedSeen {
				sr.Done()
			}
			return
		case "error":
			if info.DifyWorkflowStatus == "" {
				info.DifyWorkflowStatus = "error"
			}
			message := strings.TrimSpace(difyResponse.Message)
			if message == "" {
				message = strings.TrimSpace(difyResponse.Data.Error)
			}
			if message == "" {
				message = "Dify returned an error event"
			}
			streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, message)
			info.StreamStatus.MarkTerminalFailure(streamErr)
			sr.Stop(streamErr)
			return
		}
		openaiResponse := *streamResponseDify2OpenAI(difyResponse)
		if len(openaiResponse.Choices) != 0 {
			content := openaiResponse.Choices[0].Delta.GetContentString()
			responseText.WriteString(content)
			if content != "" || openaiResponse.Choices[0].Delta.ReasoningContent != nil {
				info.StreamStatus.MarkSemanticOutput()
			}
			if openaiResponse.Choices[0].Delta.ReasoningContent != nil {
				nodeToken += 1
			}
		}
		if err := helper.ObjectData(c, openaiResponse); err != nil {
			common.SysLog(err.Error())
			streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, "failed to write Dify stream response")
			info.StreamStatus.MarkWriteError(err)
			sr.Stop(err)
		}
	})
	info.StreamStatus.RequireTerminal()
	if info.StreamStatus != nil && info.StreamStatus.IsClientGone() && !info.StreamStatus.HasTerminalDelivered() {
		_, endErr := info.StreamStatus.EndState()
		if endErr == nil {
			endErr = context.Canceled
		}
		// 客户端主动断开不是渠道故障：跳过重试、不记用户错误日志，
		// 避免污染渠道健康度或触发自动禁用。499 即 nginx 的 client closed request。
		return nil, hosttypes.NewOpenAIError(
			fmt.Errorf("client disconnected before Dify stream completed: %w", endErr),
			hosttypes.ErrorCodeClientDisconnected,
			499,
			hosttypes.ErrOptionWithSkipRetry(),
			hosttypes.ErrOptionWithNoRecordErrorLog(),
		)
	}
	if streamErr != nil {
		if info.ChannelSetting.NoChargeEmptyFailure && !info.StreamStatus.Snapshot().SemanticOutput && !info.Generation.HasOutput {
			info.StreamStatus.MarkTerminalFailure(streamErr)
			if err := helper.Done(c); err != nil {
				info.StreamStatus.MarkWriteError(err)
				return nil, newDifyResponseError(hosttypes.ErrorCodeBadResponse, "failed to finish Dify stream response")
			}
			info.StreamStatus.MarkTerminalDelivered()
			return usage, nil
		}
		return nil, streamErr
	}
	if !messageEndSeen {
		streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, "Dify stream ended without message_end")
		info.StreamStatus.MarkTerminalFailure(streamErr)
		return nil, streamErr
	}
	if info.StreamStatus == nil || !info.StreamStatus.IsNormalEnd() || info.StreamStatus.HasErrors() {
		streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, "Dify stream terminated abnormally")
		if info.StreamStatus != nil {
			info.StreamStatus.MarkTerminalFailure(streamErr)
		}
		return nil, streamErr
	}
	if strictWorkflow && !workflowFinishedSeen {
		streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, "Dify stream ended without workflow_finished")
		info.StreamStatus.MarkTerminalFailure(streamErr)
		return nil, streamErr
	}
	if strings.TrimSpace(responseText.String()) == "" {
		if messageEndSeen && !strictWorkflow {
			usage = service.ResponseText2Usage(c, "", info.UpstreamModelName, info.GetEstimatePromptTokens())
			info.StreamStatus.MarkTerminalSuccess()
			if err := helper.Done(c); err != nil {
				info.StreamStatus.MarkWriteError(err)
				return nil, newDifyResponseError(hosttypes.ErrorCodeBadResponse, "failed to finish Dify stream response")
			}
			info.StreamStatus.MarkTerminalDelivered()
			return usage, nil
		}
		streamErr = newDifyResponseError(hosttypes.ErrorCodeEmptyResponse, "Dify workflow returned an empty response")
		info.StreamStatus.MarkTerminalFailure(streamErr)
		return nil, streamErr
	}
	if usage.TotalTokens <= 0 || strictWorkflow && workflowTotalTokens <= 0 {
		streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, "Dify stream returned zero token usage")
		info.StreamStatus.MarkTerminalFailure(streamErr)
		return nil, streamErr
	}
	info.StreamStatus.MarkTerminalSuccess()
	if err := helper.Done(c); err != nil {
		info.StreamStatus.MarkWriteError(err)
		streamErr = newDifyResponseError(hosttypes.ErrorCodeBadResponse, "failed to finish Dify stream response")
		return nil, streamErr
	}
	info.StreamStatus.MarkTerminalDelivered()
	if usage.TotalTokens == 0 {
		usage = service.ResponseText2Usage(c, responseText.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
	}
	usage.CompletionTokens += nodeToken
	return usage, nil
}

func difyHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *hosttypes.NewAPIError) {
	var difyResponse DifyChatCompletionResponse
	responseBody, err := io.ReadAll(resp.Body)

	if err != nil {
		return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
	}
	service.CloseResponseBodyGracefully(resp)
	err = common.Unmarshal(responseBody, &difyResponse)
	if err != nil {
		return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
	}
	if strings.EqualFold(difyResponse.Event, "error") || difyResponse.Code != "" || difyErrorStatus(difyResponse.Status) ||
		(difyResponse.Message != "" && difyResponse.ConversationId == "" && difyResponse.Answer == "") {
		message := strings.TrimSpace(difyResponse.Message)
		if message == "" {
			message = "Dify returned an error response"
		}
		return nil, newDifyResponseError(hosttypes.ErrorCodeBadResponse, message)
	}
	if difyRequiresSuccessfulWorkflow(info) {
		if strings.TrimSpace(difyResponse.Answer) == "" {
			return nil, newDifyResponseError(hosttypes.ErrorCodeEmptyResponse, "Dify workflow returned an empty response")
		}
		if difyResponse.MetaData.Usage.TotalTokens <= 0 {
			return nil, newDifyResponseError(hosttypes.ErrorCodeBadResponse, "Dify workflow returned zero token usage")
		}
	}
	// Workflow data can have other shapes. Observing status must not make
	// an otherwise valid message fail to decode.
	info.Generation.JSONUnfinished = ojson.GetBytes(responseBody, "event").Str == "error" ||
		ojson.GetBytes(responseBody, "data.status").Str == "failed"
	info.Generation.HasOutput = difyResponse.Answer != ""
	fullTextResponse := dto.OpenAITextResponse{
		Id:      difyResponse.ConversationId,
		Object:  "chat.completion",
		Created: common.GetTimestamp(),
		Usage:   difyResponse.MetaData.Usage,
	}
	choice := dto.OpenAITextResponseChoice{
		Index: 0,
		Message: dto.Message{
			Role:    "assistant",
			Content: difyResponse.Answer,
		},
		FinishReason: "stop",
	}
	fullTextResponse.Choices = append(fullTextResponse.Choices, choice)
	jsonResponse, err := common.Marshal(fullTextResponse)
	if err != nil {
		return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
	}
	if err := service.IOCopyBytesGracefully(c, resp, jsonResponse); err != nil {
		return nil, hosttypes.NewError(err, hosttypes.ErrorCodeBadResponseBody)
	}
	return &difyResponse.MetaData.Usage, nil
}
