package aws

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	bedrockruntimeTypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/aws/smithy-go/auth/bearer"
)

// getAwsErrorStatusCode extracts HTTP status code from AWS SDK error
func getAwsErrorStatusCode(err error) int {
	// Check for HTTP response error which contains status code
	var httpErr interface{ HTTPStatusCode() int }
	if errors.As(err, &httpErr) {
		return httpErr.HTTPStatusCode()
	}
	// Default to 500 if we can't determine the status code
	return http.StatusInternalServerError
}

func newAwsInvokeContext(parent context.Context) (context.Context, context.CancelFunc) {
	if common.RelayTimeout <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, time.Duration(common.RelayTimeout)*time.Second)
}

func newAwsInvokeError(requestContext context.Context, err error, operation string) *types.NewAPIError {
	options := make([]types.NewAPIErrorOptions, 0, 1)
	if requestContext.Err() != nil {
		options = append(options, types.ErrOptionWithSkipRetry())
	}
	return types.NewOpenAIError(
		errors.Wrap(err, operation),
		types.ErrorCodeAwsInvokeError,
		getAwsErrorStatusCode(err),
		options...,
	)
}

func newAwsClient(c *gin.Context, info *relaycommon.RelayInfo) (*bedrockruntime.Client, error) {
	httpClient, err := service.GetHttpClientWithProxySettings(info.ChannelSetting.Proxy, info.ChannelSetting)
	if err != nil {
		return nil, fmt.Errorf("new proxy http client failed: %w", err)
	}

	var client *bedrockruntime.Client
	if info.ChannelOtherSettings.AwsKeyType == hostdto.AwsKeyTypeApiKey {
		apiKey, region, err := parseBedrockAPIKey(info.ApiKey)
		if err != nil {
			return nil, err
		}
		client = bedrockruntime.New(bedrockruntime.Options{
			Region:                  region,
			BearerAuthTokenProvider: bearer.StaticTokenProvider{Token: bearer.Token{Value: apiKey}},
			AuthSchemePreference:    []string{"httpBearerAuth"},
			HTTPClient:              httpClient,
		})
	} else {
		awsSecret := strings.SplitN(info.ApiKey, "|", 3)
		if len(awsSecret) != 3 || strings.TrimSpace(awsSecret[0]) == "" || strings.TrimSpace(awsSecret[1]) == "" || strings.TrimSpace(awsSecret[2]) == "" {
			return nil, errors.New("invalid aws secret key, should be in format of <access-key>|<secret-key>|<region>")
		}
		ak := strings.TrimSpace(awsSecret[0])
		sk := strings.TrimSpace(awsSecret[1])
		region := strings.TrimSpace(awsSecret[2])
		client = bedrockruntime.New(bedrockruntime.Options{
			Region:      region,
			Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(ak, sk, "")),
			HTTPClient:  httpClient,
		})
	}

	return client, nil
}

func doAwsClientRequest(c *gin.Context, info *relaycommon.RelayInfo, a *Adaptor, requestBody io.Reader) (any, error) {
	if err := prepareAwsRequest(c, info, a, requestBody); err != nil {
		return nil, err
	}
	return nil, nil
}

func prepareAwsRequest(c *gin.Context, info *relaycommon.RelayInfo, a *Adaptor, requestBody io.Reader) error {
	awsClient, err := newAwsClient(c, info)
	if err != nil {
		return hosttypes.NewError(err, hosttypes.ErrorCodeChannelAwsClientError)
	}
	a.AwsClient = awsClient
	awsModelID := resolveAwsModelID(info.UpstreamModelName, awsClient.Options().Region)
	requestHeader, err := buildAwsRequestHeader(c, info, a)
	if err != nil {
		return err
	}
	a.IsNova = isNovaModel(awsModelID)
	if a.IsNova {
		var novaRequest *NovaRequest
		if err := common.DecodeJson(requestBody, &novaRequest); err != nil {
			return hosttypes.NewError(errors.Wrap(err, "decode nova request fail"), hosttypes.ErrorCodeBadRequestBody)
		}
		body, err := common.Marshal(novaRequest)
		if err != nil {
			return hosttypes.NewError(errors.Wrap(err, "marshal nova request"), hosttypes.ErrorCodeBadResponseBody)
		}
		input := &bedrockruntime.InvokeModelInput{ModelId: aws.String(awsModelID), Accept: aws.String("application/json"), ContentType: aws.String("application/json"), Body: body}
		a.InvokeInput, a.AwsReq = input, input
		return nil
	}
	claudeRequest, err := formatRequest(requestBody, requestHeader)
	if err != nil {
		return hosttypes.NewError(errors.Wrap(err, "format aws request fail"), hosttypes.ErrorCodeBadRequestBody)
	}
	body, err := buildAwsRequestBody(c, info, claudeRequest)
	if err != nil {
		return hosttypes.NewError(errors.Wrap(err, "marshal aws request fail"), hosttypes.ErrorCodeBadRequestBody)
	}
	if info.IsStream {
		input := &bedrockruntime.InvokeModelWithResponseStreamInput{ModelId: aws.String(awsModelID), Accept: aws.String("application/json"), ContentType: aws.String("application/json"), Body: body}
		a.StreamInput, a.AwsReq = input, input
		return nil
	}
	input := &bedrockruntime.InvokeModelInput{ModelId: aws.String(awsModelID), Accept: aws.String("application/json"), ContentType: aws.String("application/json"), Body: body}
	a.InvokeInput, a.AwsReq = input, input
	return nil
}

func buildAwsRequestHeader(c *gin.Context, info *relaycommon.RelayInfo, adaptor *Adaptor) (http.Header, error) {
	requestHeader := http.Header{}
	if err := adaptor.SetupRequestHeader(c, &requestHeader, info); err != nil {
		return nil, err
	}
	request := &http.Request{Header: requestHeader}
	if err := channel.ApplyHeaderOverride(info, c, request); err != nil {
		return nil, err
	}
	return request.Header, nil
}

// buildAwsRequestBody prepares the payload for AWS requests, applying passthrough rules when enabled.
func buildAwsRequestBody(c *gin.Context, info *relaycommon.RelayInfo, awsClaudeReq any) ([]byte, error) {
	if info.ShouldPassThroughBody() {
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return nil, errors.Wrap(err, "get request body for pass-through fail")
		}
		body, err := storage.Bytes()
		if err != nil {
			return nil, errors.Wrap(err, "get request body bytes fail")
		}
		// Only model and stream are removed: the rest keeps the client's bytes
		// and key order. The Doc reads body in place and never changes it.
		if !ojson.ValidBytes(body) || !ojson.GetBytesNoCopy(body, "@this").IsObject() {
			return nil, errors.New("pass-through unmarshal request body fail: request body must be a JSON object")
		}
		data := ojson.NewDoc(body)
		for _, key := range []string{"model", "stream"} {
			if err := relaycommon.DeleteJSONMember(data, key); err != nil {
				return nil, errors.Wrap(err, "pass-through unmarshal request body fail")
			}
		}
		return data.Bytes(), nil
	}
	return common.Marshal(awsClaudeReq)
}

func getAwsRegionPrefix(awsRegionId string) string {
	parts := strings.Split(awsRegionId, "-")
	regionPrefix := ""
	if len(parts) > 0 {
		regionPrefix = parts[0]
	}
	return regionPrefix
}

func awsModelCanCrossRegion(awsModelId, awsRegionPrefix string) bool {
	regionSet, exists := awsModelCanCrossRegionMap[awsModelId]
	return exists && regionSet[awsRegionPrefix]
}

func awsModelCrossRegion(awsModelId, awsRegionPrefix string) string {
	modelPrefix, find := awsRegionCrossModelPrefixMap[awsRegionPrefix]
	if !find {
		return awsModelId
	}
	return modelPrefix + "." + awsModelId
}

func getAwsModelID(requestModel string) string {
	if awsModelIDName, ok := awsModelIDMap[requestModel]; ok {
		return awsModelIDName
	}
	return requestModel
}

func resolveAwsModelID(requestModel, region string) string {
	modelID := getAwsModelID(requestModel)
	regionPrefix := getAwsRegionPrefix(region)
	if awsModelCanCrossRegion(modelID, regionPrefix) {
		return awsModelCrossRegion(modelID, regionPrefix)
	}
	return modelID
}

func decodeNovaResponse(c *gin.Context, info *relaycommon.RelayInfo, body []byte) (*http.Response, *hosttypes.NewAPIError) {
	var novaResponse struct {
		Output struct {
			Message struct {
				Content []NovaContent `json:"content"`
			} `json:"message"`
		} `json:"output"`
		Usage struct {
			InputTokens           int `json:"inputTokens"`
			OutputTokens          int `json:"outputTokens"`
			TotalTokens           int `json:"totalTokens"`
			CacheReadInputTokens  int `json:"cacheReadInputTokenCount"`
			CacheWriteInputTokens int `json:"cacheWriteInputTokenCount"`
		} `json:"usage"`
		StopReason string `json:"stopReason"`
	}
	if err := common.Unmarshal(body, &novaResponse); err != nil {
		return nil, hosttypes.NewError(errors.Wrap(err, "unmarshal nova response"), hosttypes.ErrorCodeBadResponseBody)
	}
	if len(novaResponse.Output.Message.Content) == 0 {
		return nil, hosttypes.NewError(errors.New("nova response contains no content"), hosttypes.ErrorCodeBadResponseBody)
	}

	var content strings.Builder
	toolCalls := make([]dto.ToolCallResponse, 0)
	for _, block := range novaResponse.Output.Message.Content {
		content.WriteString(block.Text)
		if block.ToolUse == nil {
			continue
		}
		if strings.TrimSpace(block.ToolUse.ToolUseID) == "" || strings.TrimSpace(block.ToolUse.Name) == "" {
			return nil, hosttypes.NewError(errors.New("nova response contains a tool call without an id or name"), hosttypes.ErrorCodeBadResponseBody)
		}
		arguments, err := common.Marshal(block.ToolUse.Input)
		if err != nil {
			return nil, hosttypes.NewError(errors.Wrap(err, "marshal nova tool input"), hosttypes.ErrorCodeBadResponseBody)
		}
		if block.ToolUse.Input == nil {
			arguments = []byte("{}")
		}
		toolCalls = append(toolCalls, dto.ToolCallResponse{
			ID:   block.ToolUse.ToolUseID,
			Type: "function",
			Function: dto.FunctionResponse{
				Name:      block.ToolUse.Name,
				Arguments: string(arguments),
			},
		})
	}

	finishReason := "stop"
	switch strings.ToLower(strings.TrimSpace(novaResponse.StopReason)) {
	case "max_tokens":
		finishReason = "length"
	case "tool_use":
		finishReason = "tool_calls"
	case "content_filtered", "guardrail_intervened":
		finishReason = "content_filter"
	}
	if len(toolCalls) > 0 {
		finishReason = "tool_calls"
	}
	message := dto.Message{Role: "assistant"}
	if content.Len() > 0 {
		message.Content = content.String()
	}
	if len(toolCalls) > 0 {
		message.SetToolCalls(toolCalls)
	}
	response := dto.OpenAITextResponse{
		Id:      helper.GetResponseID(c),
		Object:  "chat.completion",
		Created: common.GetTimestamp(),
		Model:   info.PublicResponseModelName(),
		Choices: []dto.OpenAITextResponseChoice{{
			Index:        0,
			Message:      message,
			FinishReason: finishReason,
		}},
		Usage: dto.Usage{
			PromptTokens:     novaResponse.Usage.InputTokens,
			CompletionTokens: novaResponse.Usage.OutputTokens,
			TotalTokens:      novaResponse.Usage.TotalTokens,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:         novaResponse.Usage.CacheReadInputTokens,
				CachedCreationTokens: novaResponse.Usage.CacheWriteInputTokens,
			},
		},
	}
	responseBody, err := common.Marshal(response)
	if err != nil {
		return nil, hosttypes.NewError(errors.Wrap(err, "marshal nova chat response"), hosttypes.ErrorCodeBadResponseBody)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(responseBody)),
	}, nil
}

func awsHandler(c *gin.Context, info *relaycommon.RelayInfo, a *Adaptor) (*types.NewAPIError, *dto.Usage) {

	requestContext := c.Request.Context()
	ctx, cancel := newAwsInvokeContext(requestContext)
	defer cancel()

	awsResp, err := a.AwsClient.InvokeModel(ctx, a.AwsReq.(*bedrockruntime.InvokeModelInput))
	if err != nil {
		return newAwsInvokeError(requestContext, err, "InvokeModel"), nil
	}

	claudeInfo := &claude.ClaudeResponseInfo{
		ResponseId:   helper.GetResponseID(c),
		Created:      common.GetTimestamp(),
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}

	// 复制上游 Content-Type 到客户端响应头
	if awsResp.ContentType != nil && *awsResp.ContentType != "" {
		c.Writer.Header().Set("Content-Type", *awsResp.ContentType)
	}

	handlerErr := claude.HandleClaudeResponseData(c, info, claudeInfo, nil, awsResp.Body)
	if handlerErr != nil {
		return handlerErr, nil
	}
	return nil, claudeInfo.Usage
}

func awsStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, a *Adaptor) (*types.NewAPIError, *dto.Usage) {
	requestContext := c.Request.Context()
	ctx, cancel := newAwsInvokeContext(requestContext)
	defer cancel()

	awsResp, err := a.AwsClient.InvokeModelWithResponseStream(ctx, a.AwsReq.(*bedrockruntime.InvokeModelWithResponseStreamInput))
	if err != nil {
		return newAwsInvokeError(requestContext, err, "InvokeModelWithResponseStream"), nil
	}
	stream := awsResp.GetStream()
	defer stream.Close()

	// Bedrock uses the SDK event reader instead of StreamScannerHandler.
	// Keep the same per-attempt status for policy, logs and rate limiting.
	info.StreamStatus = relaycommon.NewStreamStatus()
	info.StreamStatus.RequireTerminal()
	helper.SetEventStreamHeaders(c)
	output := claude.NewStream(c, info)
	var streamErr *types.NewAPIError
	events := stream.Events()
streamLoop:
	for {
		select {
		case <-ctx.Done():
			break streamLoop
		case event, ok := <-events:
			if !ok {
				break streamLoop
			}
			if ctx.Err() != nil {
				break streamLoop
			}

			switch v := event.(type) {
			case *bedrockruntimeTypes.ResponseStreamMemberChunk:
				info.SetFirstResponseTime()
				streamErr = output.HandleData(c, info, string(v.Value.Bytes))
			case *bedrockruntimeTypes.UnknownUnionMember:
				fmt.Println(common.LogText("unknown tag: %v", v.Tag))
				streamErr = types.NewError(errors.New("unknown response type"), types.ErrorCodeInvalidRequest)
			default:
				fmt.Println(common.LogText("union is nil or unknown type"))
				streamErr = types.NewError(errors.New("nil or unknown response type"), types.ErrorCodeInvalidRequest)
			}
			if streamErr != nil {
				break streamLoop
			}
		}
	}

	switch {
	case requestContext.Err() != nil:
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, requestContext.Err())
	case streamErr != nil:
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonHandlerStop, streamErr)
	case ctx.Err() != nil:
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonTimeout, ctx.Err())
		streamErr = newAwsInvokeError(requestContext, ctx.Err(), "InvokeModelWithResponseStream")
	case stream.Err() != nil:
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonScannerErr, stream.Err())
		streamErr = newAwsInvokeError(requestContext, stream.Err(), "InvokeModelWithResponseStream")
	default:
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	}
	if streamErr != nil {
		info.StreamStatus.MarkFailed(string(streamErr.GetErrorCode()), string(streamErr.GetErrorType()), streamErr.StatusCode)
	}
	usage, streamErr := output.Finish(c, info, streamErr)
	return streamErr, usage
}

// Nova模型处理函数
func handleNovaRequest(c *gin.Context, info *relaycommon.RelayInfo, a *Adaptor) (*types.NewAPIError, *dto.Usage) {

	requestContext := c.Request.Context()
	ctx, cancel := newAwsInvokeContext(requestContext)
	defer cancel()

	awsResp, err := a.AwsClient.InvokeModel(ctx, a.AwsReq.(*bedrockruntime.InvokeModelInput))
	if err != nil {
		return newAwsInvokeError(requestContext, err, "InvokeModel"), nil
	}

	// 解析Nova响应
	var novaResp struct {
		Output struct {
			Message struct {
				Content []NovaContent `json:"content"`
			} `json:"message"`
		} `json:"output"`
		Usage struct {
			InputTokens  int `json:"inputTokens"`
			OutputTokens int `json:"outputTokens"`
			TotalTokens  int `json:"totalTokens"`
		} `json:"usage"`
	}

	if err := common.Unmarshal(awsResp.Body, &novaResp); err != nil {
		return types.NewError(errors.Wrap(err, "unmarshal nova response"), types.ErrorCodeBadResponseBody), nil
	}
	if len(novaResp.Output.Message.Content) == 0 {
		return types.NewError(errors.New("nova response contains no content"), types.ErrorCodeBadResponseBody), nil
	}

	// 构造OpenAI格式响应
	response := dto.OpenAITextResponse{
		Id:      helper.GetResponseID(c),
		Object:  "chat.completion",
		Created: common.GetTimestamp(),
		Model:   info.UpstreamModelName,
		Choices: []dto.OpenAITextResponseChoice{{
			Index: 0,
			Message: dto.Message{
				Role:    "assistant",
				Content: novaResp.Output.Message.Content[0].Text,
			},
			FinishReason: "stop",
		}},
		Usage: dto.Usage{
			PromptTokens:     novaResp.Usage.InputTokens,
			CompletionTokens: novaResp.Usage.OutputTokens,
			TotalTokens:      novaResp.Usage.TotalTokens,
		},
	}

	c.JSON(http.StatusOK, response)
	return nil, &response.Usage
}
