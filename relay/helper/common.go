package helper

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/output"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const responsesLastSequenceNumberKey = "responses_last_sequence_number"

const streamWriteMutexKey = "stream_write_mutex"

func clientRejectsSSEComments(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	path := strings.ToLower(c.Request.URL.Path)
	if !strings.Contains(path, "/v1beta/models/") || !strings.HasSuffix(path, ":streamgeneratecontent") {
		return false
	}

	for _, clientHint := range []string{c.GetHeader("User-Agent"), c.GetHeader("X-Goog-Api-Client")} {
		hint := strings.ToLower(clientHint)
		if strings.Contains(hint, "google-genai-sdk/") &&
			(strings.Contains(hint, "gl-go/") || strings.Contains(hint, "gl-python/")) {
			return true
		}
	}
	return false
}

type streamKeepAliveWriter struct {
	gin.ResponseWriter
	mutex       sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	pingContext *gin.Context
}

func (writer *streamKeepAliveWriter) stop() {
	writer.cancel()
	<-writer.done
}

func (writer *streamKeepAliveWriter) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}

func (writer *streamKeepAliveWriter) Write(data []byte) (int, error) {
	writer.stop()
	return writer.ResponseWriter.Write(data)
}

func (writer *streamKeepAliveWriter) WriteString(data string) (int, error) {
	writer.stop()
	return writer.ResponseWriter.WriteString(data)
}

func (writer *streamKeepAliveWriter) WriteHeader(status int) {
	writer.stop()
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *streamKeepAliveWriter) WriteHeaderNow() {
	writer.stop()
	writer.ResponseWriter.WriteHeaderNow()
}

func (writer *streamKeepAliveWriter) Flush() {
	writer.stop()
	writer.ResponseWriter.Flush()
}

func (writer *streamKeepAliveWriter) Status() int {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.ResponseWriter.Status()
}

func (writer *streamKeepAliveWriter) Size() int {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.ResponseWriter.Size()
}

func (writer *streamKeepAliveWriter) Written() bool {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.ResponseWriter.Written()
}

func (writer *streamKeepAliveWriter) ping() error {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	ExtendWriteDeadline(writer.pingContext)
	SetEventStreamHeaders(writer.pingContext)
	return PingData(writer.pingContext)
}

// StartStreamKeepAlive covers request preparation and retries. StreamScannerHandler
// takes over pinging once the upstream response is ready.
func StartStreamKeepAlive(c *gin.Context, interval time.Duration) func() {
	if previous := keepAliveWriter(c); previous != nil {
		select {
		case <-previous.done:
			if c.Writer == gin.ResponseWriter(previous) {
				c.Writer = previous.ResponseWriter
			}
		default:
			return func() {}
		}
	}
	if requestContextDone(c) {
		return func() {}
	}
	if interval <= 0 {
		interval = DefaultPingInterval
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 120*time.Minute)
	pingContext := c.Copy()
	pingContext.Writer = c.Writer
	writer := &streamKeepAliveWriter{ResponseWriter: c.Writer, cancel: cancel, done: make(chan struct{}), pingContext: pingContext}
	c.Writer = writer
	go writer.keepAlive(ctx, interval)
	return writer.stop
}

// keepAliveWriter 返回 c.Writer 链上的请求保活，包括被其他 writer（如请求插件的回复检查）包裹的情况。
func keepAliveWriter(c *gin.Context) *streamKeepAliveWriter {
	var writer http.ResponseWriter = c.Writer
	for writer != nil {
		if keepAlive, ok := writer.(*streamKeepAliveWriter); ok {
			return keepAlive
		}
		unwrapper, ok := writer.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}
		writer = unwrapper.Unwrap()
	}
	return nil
}

func (writer *streamKeepAliveWriter) keepAlive(ctx context.Context, interval time.Duration) {
	defer close(writer.done)
	defer writer.cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.LogDebug(writer.pingContext, "SSE ping goroutine panic recovered: %v", recovered)
		}
	}()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			if err := writer.ping(); err != nil {
				logger.LogError(writer.pingContext, "SSE ping failed: "+err.Error())
				return
			}
		}
	}
}

func EnsureStreamWriteMutex(c *gin.Context) {
	if c == nil {
		return
	}
	if _, exists := c.Get(streamWriteMutexKey); !exists {
		c.Set(streamWriteMutexKey, &sync.Mutex{})
	}
}

func withStreamWriteLock(c *gin.Context, write func() error) error {
	EnsureStreamWriteMutex(c)
	value, _ := c.Get(streamWriteMutexKey)
	mutex, _ := value.(*sync.Mutex)
	if mutex == nil {
		ExtendWriteDeadline(c)
		return write()
	}
	mutex.Lock()
	defer mutex.Unlock()
	ExtendWriteDeadline(c)
	return write()
}

func FlushWriter(c *gin.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("flush panic recovered: %v", r)
		}
	}()

	if c == nil || c.Writer == nil {
		return nil
	}

	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	if err := http.NewResponseController(c.Writer).Flush(); err != nil {
		return fmt.Errorf("flush stream response: %w", err)
	}
	// Gin's response writer can hide FlushError from an underlying transport.
	// Walk the wrapper chain after flushing so a client write failure reaches
	// the stream status and retry handling.
	var writer http.ResponseWriter = c.Writer
	for {
		if flusher, ok := writer.(interface{ FlushError() error }); ok {
			return flusher.FlushError()
		}
		unwrapper, ok := writer.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			break
		}
		writer = unwrapper.Unwrap()
	}
	return nil
}

func renderStreamEvent(c *gin.Context, data string) error {
	if c == nil || c.Writer == nil {
		return errors.New("context or writer is nil")
	}
	return (common.CustomEvent{Data: data}).Render(c.Writer)
}

func writeProtocolEvent(c *gin.Context, event string, data []byte) error {
	message := output.Message{Event: event, Data: data}
	if sink, ok := c.Writer.(output.Sink); ok {
		return sink.WriteMessage(message)
	}
	if err := (output.SSE{Writer: c.Writer}).WriteMessage(message); err != nil {
		return err
	}
	return FlushWriter(c)
}

func requestContextDone(c *gin.Context) bool {
	return c != nil && c.Request != nil && c.Request.Context().Err() != nil
}

func SetEventStreamHeaders(c *gin.Context) {
	// 检查是否已经设置过头部
	if _, exists := c.Get("event_stream_headers_set"); exists {
		return
	}

	// 设置标志，表示头部已经设置过
	c.Set("event_stream_headers_set", true)

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("Transfer-Encoding", "chunked")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	if rebinder, ok := c.Writer.(interface {
		WrappedWriter() gin.ResponseWriter
		SetResponseWriter(gin.ResponseWriter)
	}); ok {
		underlying := rebinder.WrappedWriter()
		if _, alreadyWrapped := underlying.(*streamResponseWriter); !alreadyWrapped {
			rebinder.SetResponseWriter(&streamResponseWriter{ResponseWriter: underlying})
		}
		return
	}
	if sink, ok := c.Writer.(output.Sink); ok {
		c.Writer = &streamResponseSinkWriter{
			streamResponseWriter: &streamResponseWriter{ResponseWriter: c.Writer},
			sink:                 sink,
		}
		return
	}
	c.Writer = &streamResponseWriter{ResponseWriter: c.Writer}
}

func ClaudeData(c *gin.Context, resp dto.ClaudeResponse) error {
	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	jsonData, err := common.Marshal(resp)
	if err != nil {
		return fmt.Errorf("error marshalling Claude stream response: %w", err)
	}
	if err := service.PaceUserStreamPayload(c, jsonData); err != nil {
		return err
	}
	return withStreamWriteLock(c, func() error {
		return writeProtocolEvent(c, resp.Type, jsonData)
	})
}

func ClaudeChunkData(c *gin.Context, resp dto.ClaudeResponse, data string) error {
	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	if err := service.PaceUserStreamPayload(c, []byte(data)); err != nil {
		return err
	}
	return withStreamWriteLock(c, func() error {
		return writeProtocolEvent(c, resp.Type, []byte(data))
	})
}

func ResponseChunkData(c *gin.Context, resp dto.ResponsesStreamResponse, data string) error {
	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	sequenceNumber := resp.SequenceNumber
	if sequenceNumber == nil {
		var envelope struct {
			SequenceNumber *int `json:"sequence_number"`
		}
		if common.UnmarshalJsonStr(data, &envelope) == nil {
			sequenceNumber = envelope.SequenceNumber
		}
	}
	if sequenceNumber != nil {
		c.Set(responsesLastSequenceNumberKey, *sequenceNumber)
	}

	if err := service.PaceUserStreamPayload(c, []byte(data)); err != nil {
		return err
	}
	return withStreamWriteLock(c, func() error {
		return writeProtocolEvent(c, resp.Type, []byte(data))
	})
}

func ResponsesErrorData(c *gin.Context, openAIError types.OpenAIError) error {
	sequenceNumber := 0
	if previous, ok := c.Get(responsesLastSequenceNumberKey); ok {
		if value, ok := previous.(int); ok {
			sequenceNumber = value + 1
		}
	}
	code := openAIError.Code
	if code == nil {
		code = "server_error"
	}
	var param any
	if openAIError.Param != "" {
		param = openAIError.Param
	}
	payload := dto.ResponsesErrorEvent{
		Type:           "error",
		Code:           code,
		Message:        openAIError.Message,
		Param:          param,
		SequenceNumber: sequenceNumber,
	}
	data, err := common.Marshal(payload)
	if err != nil {
		return err
	}
	return ResponseChunkData(c, dto.ResponsesStreamResponse{Type: payload.Type, SequenceNumber: &sequenceNumber}, string(data))
}

// ResponsesFailedData 以 Responses 协议的流内失败事件（response.failed）承载错误。
// 客户端（Codex）从 response.error.code 识别失败类型：context_length_exceeded
// 会被判定为上下文超限并触发下一轮的本地压缩，裸 error 事件则不会。
func ResponsesFailedData(c *gin.Context, responseID string, openAIError types.OpenAIError) error {
	sequenceNumber := 0
	if previous, ok := c.Get(responsesLastSequenceNumberKey); ok {
		if value, ok := previous.(int); ok {
			sequenceNumber = value + 1
		}
	}
	payload := dto.ResponsesFailedEvent{
		Type:           "response.failed",
		SequenceNumber: sequenceNumber,
		Response: &dto.ResponsesFailedResponse{
			ID:     responseID,
			Object: "response",
			Status: "failed",
			Error:  openAIError,
		},
	}
	data, err := common.Marshal(payload)
	if err != nil {
		return err
	}
	return ResponseChunkData(c, dto.ResponsesStreamResponse{Type: payload.Type, SequenceNumber: &sequenceNumber}, string(data))
}

func StringData(c *gin.Context, str string) error {
	if c == nil || c.Writer == nil {
		return errors.New("context or writer is nil")
	}

	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	if err := service.PaceUserStreamPayload(c, []byte(str)); err != nil {
		return err
	}
	return withStreamWriteLock(c, func() error {
		return writeProtocolEvent(c, "", []byte(str))
	})
}

func PingData(c *gin.Context) error {
	if c == nil || c.Writer == nil {
		return errors.New("context or writer is nil")
	}
	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}
	// A protocol sink may be JSON, WebSocket, or an already-framed response
	// writer. It must opt in before raw SSE comment heartbeats reach it.
	if !output.SupportsSSECommentPing(c.Writer) {
		return nil
	}
	// The current Google GenAI Go parser treats non-data SSE frames as errors,
	// and its Python parser attempts to decode unknown lines as JSON. Avoid
	// comment heartbeats that would terminate either client's stream.
	if clientRejectsSSEComments(c) {
		return nil
	}
	return withStreamWriteLock(c, func() error {
		if _, err := c.Writer.Write([]byte(": PING\n\n")); err != nil {
			return fmt.Errorf("write ping data failed: %w", err)
		}
		return FlushWriter(c)
	})
}

func ObjectData(c *gin.Context, object any) error {
	if object == nil {
		return errors.New("object is nil")
	}
	jsonData, err := common.Marshal(object)
	if err != nil {
		return fmt.Errorf("error marshalling object: %w", err)
	}
	return StringData(c, string(jsonData))
}

func Done(c *gin.Context) error {
	return StringData(c, "[DONE]")
}

// StreamErrorData ends a stream whose response has already started with an
// error event in the client's protocol, and records the failure on the
// response stream status.
func StreamErrorData(c *gin.Context, format types.RelayFormat, apiError *types.NewAPIError) {
	status, _ := common.GetContextKeyType[*relaycommon.StreamStatus](c, constant.ContextKeyResponseStreamStatus)
	if status == nil {
		status = relaycommon.NewStreamStatus()
		common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
	}
	// An adaptor can return an error for a refund after it has already sent
	// response.failed. Appending a Chat error and [DONE] corrupts that stream.
	if format == types.RelayFormatOpenAIResponses && status.ResponseFailed() {
		return
	}
	status.MarkFailed(string(apiError.GetErrorCode()), string(apiError.GetErrorType()), apiError.StatusCode)
	StreamErrorEvent(c, format, apiError)
	if format != types.RelayFormatClaude && format != types.RelayFormatGemini {
		_ = Done(c)
	}
}

// StreamErrorEvent writes only the error frame. The caller owns stream termination.
func StreamErrorEvent(c *gin.Context, format types.RelayFormat, apiError *types.NewAPIError) {
	upstreamURLs := common.UpstreamAddresses(c)
	if format == types.RelayFormatClaude {
		_ = ClaudeData(c, dto.ClaudeResponse{Type: "error", Error: apiError.ToClaudeError(upstreamURLs...)})
		return
	}
	if format == types.RelayFormatGemini {
		openAIError := apiError.ToOpenAIError(upstreamURLs...)
		_ = ObjectData(c, gin.H{"error": gin.H{
			"code":    apiError.StatusCode,
			"type":    openAIError.Type,
			"message": openAIError.Message,
		}})
		return
	}
	_ = ObjectData(c, gin.H{"error": apiError.ToOpenAIError(upstreamURLs...)})
}

func WssString(c *gin.Context, ws *websocket.Conn, str string) error {
	if ws == nil {
		logger.LogError(c, common.LogText("websocket connection is nil"))
		return errors.New("websocket connection is nil")
	}
	//common.LogInfo(c, fmt.Sprintf("sending message: %s", str))
	return ws.WriteMessage(1, []byte(str))
}

func WssObject(c *gin.Context, ws *websocket.Conn, object any) error {
	jsonData, err := common.Marshal(object)
	if err != nil {
		return fmt.Errorf("error marshalling object: %w", err)
	}
	if ws == nil {
		logger.LogError(c, common.LogText("websocket connection is nil"))
		return errors.New("websocket connection is nil")
	}
	//common.LogInfo(c, fmt.Sprintf("sending message: %s", jsonData))
	return ws.WriteMessage(1, jsonData)
}

func WssError(c *gin.Context, ws *websocket.Conn, openaiError types.OpenAIError) {
	if ws == nil {
		return
	}
	errorObj := &dto.RealtimeEvent{
		Type:    "error",
		EventId: GetLocalRealtimeID(c),
		Error:   &openaiError,
	}
	_ = WssObject(c, ws, errorObj)
}

func GetResponseID(c *gin.Context) string {
	logID := c.GetString(common.RequestIdKey)
	return fmt.Sprintf("chatcmpl-%s", logID)
}

func GetLocalRealtimeID(c *gin.Context) string {
	logID := c.GetString(common.RequestIdKey)
	return fmt.Sprintf("evt_%s", logID)
}

func GenerateStartEmptyResponse(id string, createAt int64, model string, systemFingerprint *string) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: systemFingerprint,
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Role:    "assistant",
					Content: common.GetPointer(""),
				},
			},
		},
	}
}

func GenerateStopResponse(id string, createAt int64, model string, finishReason string) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: nil,
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				FinishReason: &finishReason,
			},
		},
	}
}

func GenerateFinalUsageResponse(id string, createAt int64, model string, usage dto.Usage) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: nil,
		Choices:           make([]dto.ChatCompletionsStreamResponseChoice, 0),
		Usage:             &usage,
	}
}
