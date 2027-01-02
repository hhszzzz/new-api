package newapi

import (
	"errors"
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service/channelcompat"

	"github.com/gin-gonic/gin"
)

type Adaptor struct {
	openaiAdaptor openai.Adaptor
	claudeAdaptor claude.Adaptor
	geminiAdaptor gemini.Adaptor
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
	a.openaiAdaptor.Init(info)
	a.claudeAdaptor.Init(info)
	a.geminiAdaptor.Init(info)
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	if info.RelayMode == relayconstant.RelayModeAlphaSearch {
		return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, "/v1/alpha/search", info.ChannelType), nil
	}
	if info.RelayMode == relayconstant.RelayModeGemini ||
		(info.RelayFormat == types.RelayFormatGemini && info.RelayMode != relayconstant.RelayModeEmbeddings) {
		modelName := info.UpstreamModelName
		if modelName == "" {
			modelName = info.OriginModelName
		}
		encodedModel, ok := common.EncodeModelPath(modelName)
		if !ok {
			return "", errors.New("invalid upstream model name")
		}
		version := "v1beta"
		parsedAction := ""
		if parsedURL, err := url.Parse(info.RequestURLPath); err == nil {
			if parsedVersion, _, actionName, ok := common.ParseGeminiModelActionURL(parsedURL); ok {
				version = parsedVersion
				parsedAction = actionName
			} else if strings.HasPrefix(parsedURL.Path, "/v1/models/") {
				version = "v1"
			}
		}
		action := "generateContent"
		switch {
		case info.IsNativeGeminiEmbedding():
			if info.IsGeminiBatchEmbedding {
				action = "batchEmbedContents"
			} else {
				action = "embedContent"
			}
		case info.IsStream:
			action = "streamGenerateContent?alt=sse"
		case parsedAction == "embedContent", parsedAction == "batchEmbedContents":
			action = parsedAction
		case parsedAction == "streamGenerateContent":
			action = "streamGenerateContent?alt=sse"
		}
		requestPath := fmt.Sprintf("/%s/models/%s:%s", version, encodedModel, action)
		return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, requestPath, info.ChannelType), nil
	}
	return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, info.RequestURLPath, info.ChannelType), nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	req.Set("Authorization", "Bearer "+info.ApiKey)

	upstreamProtocol := channelcompat.Protocol("")
	if plan, ok := common.GetContextKeyType[channelcompat.ProtocolPlan](c, constant.ContextKeyProtocolPlan); ok {
		upstreamProtocol = plan.UpstreamProtocol
	}
	if upstreamProtocol == "" {
		switch info.RelayFormat {
		case types.RelayFormatClaude:
			upstreamProtocol = channelcompat.ProtocolMessages
		case types.RelayFormatGemini:
			upstreamProtocol = channelcompat.ProtocolGemini
		}
	}

	switch upstreamProtocol {
	case channelcompat.ProtocolMessages:
		req.Set("x-api-key", info.ApiKey)
		if req.Get("anthropic-version") == "" {
			anthropicVersion := c.Request.Header.Get("anthropic-version")
			if anthropicVersion == "" {
				anthropicVersion = "2023-06-01"
			}
			req.Set("anthropic-version", anthropicVersion)
		}
		claude.ApplyClaudeRequestHeaders(c, req, info)
	case channelcompat.ProtocolGemini:
		req.Set("x-goog-api-key", info.ApiKey)
	}
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return request, nil
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return a.claudeAdaptor.ConvertClaudeRequest(c, info, request)
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return a.geminiAdaptor.ConvertGeminiRequest(c, info, request)
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return a.openaiAdaptor.ConvertImageRequest(c, info, request)
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("endpoint not supported")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("endpoint not supported")
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*channel.TransportResult, error) {
	return channel.HTTPResult(channel.DoApiRequest(a, c, info, requestBody))
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage dto.UsageResult, err *hosttypes.NewAPIError) {
	if plan, ok := common.GetContextKeyType[channelcompat.ProtocolPlan](c, constant.ContextKeyProtocolPlan); ok {
		switch plan.UpstreamProtocol {
		case channelcompat.ProtocolChat, channelcompat.ProtocolResponses:
			return a.openaiAdaptor.DoResponse(c, resp, info)
		case channelcompat.ProtocolMessages:
			return a.claudeAdaptor.DoResponse(c, resp, info)
		case channelcompat.ProtocolGemini:
			return a.geminiAdaptor.DoResponse(c, resp, info)
		}
	}
	switch info.RelayFormat {
	case types.RelayFormatClaude:
		return a.claudeAdaptor.DoResponse(c, resp, info)
	case types.RelayFormatGemini:
		return a.geminiAdaptor.DoResponse(c, resp, info)
	default:
		return a.openaiAdaptor.DoResponse(c, resp, info)
	}
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}
