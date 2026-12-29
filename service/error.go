package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
)

func MidjourneyErrorWrapper(code int, desc string) *taskdto.MidjourneyResponse {
	return &taskdto.MidjourneyResponse{
		Code:        code,
		Description: common.PublicErrorText(desc),
	}
}

func MidjourneyErrorWithStatusCodeWrapper(code int, desc string, statusCode int) *taskdto.MidjourneyResponseWithStatusCode {
	return &taskdto.MidjourneyResponseWithStatusCode{
		StatusCode: statusCode,
		Response:   *MidjourneyErrorWrapper(code, desc),
	}
}

//// OpenAIErrorWrapper wraps an error into an OpenAIErrorWithStatusCode
//func OpenAIErrorWrapper(err error, code string, statusCode int) *dto.OpenAIErrorWithStatusCode {
//	text := err.Error()
//	lowerText := strings.ToLower(text)
//	if !strings.HasPrefix(lowerText, "get file base64 from url") && !strings.HasPrefix(lowerText, "mime type is not supported") {
//		if strings.Contains(lowerText, "post") || strings.Contains(lowerText, "dial") || strings.Contains(lowerText, "http") {
//			common.SysLog(fmt.Sprintf("error: %s", text))
//			text = "请求上游地址失败"
//		}
//	}
//	openAIError := dto.OpenAIError{
//		Message: text,
//		Type:    "new_api_error",
//		Code:    code,
//	}
//	return &dto.OpenAIErrorWithStatusCode{
//		Error:      openAIError,
//		StatusCode: statusCode,
//	}
//}
//
//func OpenAIErrorWrapperLocal(err error, code string, statusCode int) *dto.OpenAIErrorWithStatusCode {
//	openaiErr := OpenAIErrorWrapper(err, code, statusCode)
//	openaiErr.LocalError = true
//	return openaiErr
//}

func ClaudeErrorWrapper(err error, code string, statusCode int) *dto.ClaudeErrorWithStatusCode {
	text := common.PublicError(err).Error()
	lowerText := strings.ToLower(text)
	if !strings.HasPrefix(lowerText, "get file base64 from url") {
		if strings.Contains(lowerText, "post") || strings.Contains(lowerText, "dial") || strings.Contains(lowerText, "http") {
			common.SysLog(common.LogText("error: %s", text))
			text = "request to the upstream address failed"
		}
	}
	claudeError := types.ClaudeError{
		Message: text,
		Type:    "new_api_error",
	}
	return &dto.ClaudeErrorWithStatusCode{
		Error:      claudeError,
		StatusCode: statusCode,
	}
}

func ClaudeErrorWrapperLocal(err error, code string, statusCode int) *dto.ClaudeErrorWithStatusCode {
	claudeErr := ClaudeErrorWrapper(err, code, statusCode)
	claudeErr.LocalError = true
	return claudeErr
}

func RelayErrorHandler(ctx context.Context, resp *http.Response, showBodyWhenFail bool) (newApiErr *hosttypes.NewAPIError) {
	newApiErr = hosttypes.InitOpenAIError(hosttypes.ErrorCodeBadResponseStatusCode, resp.StatusCode)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return
	}
	CloseResponseBodyGracefully(resp)
	var errResponse dto.GeneralErrorResponse
	responseBodyText := string(responseBody)
	protocolUnsupported := hosttypes.IsProtocolUnsupportedMessage(responseBodyText)
	protocolUnsupportedChecked := strings.TrimSpace(responseBodyText) != ""
	defer func() {
		if newApiErr == nil || !protocolUnsupportedChecked {
			return
		}
		if protocolUnsupported {
			newApiErr.MarkProtocolUnsupported()
		} else {
			newApiErr.MarkProtocolUnsupportedChecked()
		}
	}()
	responseBodyPreview := common.LocalLogPreview(responseBodyText)
	buildErrWithBody := func(message string) error {
		if message == "" {
			return fmt.Errorf("bad response status code %d, body: %s", resp.StatusCode, responseBodyText)
		}
		return fmt.Errorf("bad response status code %d, message: %s, body: %s", resp.StatusCode, message, responseBodyText)
	}

	decodeBody := responseBody
	if payload, ok := firstEventStreamJSONPayload(responseBody); ok {
		decodeBody = payload
	}
	err = common.Unmarshal(decodeBody, &errResponse)
	if err != nil {
		if resp.StatusCode == http.StatusNotFound && isBareProtocolNotFoundBody(responseBodyText) {
			protocolUnsupported = true
		}
		if showBodyWhenFail {
			newApiErr.Err = buildErrWithBody("")
		} else {
			logger.LogError(ctx, common.LogText("bad response status code %d, body: %s", resp.StatusCode, responseBodyPreview))
			newApiErr.Err = fmt.Errorf("bad response status code %d", resp.StatusCode)
		}
		return
	}

	if common.GetJsonType(errResponse.Error) == "object" {
		// General format error (OpenAI, Anthropic, Gemini, etc.)
		oaiError := errResponse.TryToOpenAIError()
		if oaiError != nil {
			newApiErr = hosttypes.WithOpenAIError(*oaiError, resp.StatusCode)
			if resp.StatusCode == http.StatusNotFound && isBareProtocolNotFoundBody(newApiErr.Error()) {
				protocolUnsupported = true
			}
			if showBodyWhenFail {
				newApiErr.Err = buildErrWithBody(newApiErr.Error())
			}
			return
		}
	}
	message := errResponse.ToMessage()
	if message == "" {
		// A structurally valid response can still contain credentials or private
		// provider details. Without an explicit message, keep the body out of the
		// returned error and persistent logs.
		logger.LogError(ctx, fmt.Sprintf("bad response status code %d with empty error message", resp.StatusCode))
		message = fmt.Sprintf("bad response status code %d", resp.StatusCode)
		return hosttypes.NewOpenAIError(errors.New(message), hosttypes.ErrorCodeBadResponseStatusCode, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusNotFound && isBareProtocolNotFoundBody(message) {
		protocolUnsupported = true
	}
	newApiErr = hosttypes.NewOpenAIError(errors.New(message), hosttypes.ErrorCodeBadResponseStatusCode, resp.StatusCode)
	if showBodyWhenFail {
		newApiErr.Err = buildErrWithBody(newApiErr.Error())
	}
	return
}

func isBareProtocolNotFoundBody(body string) bool {
	value := strings.ToLower(strings.TrimSpace(body))
	switch value {
	case "404", "not found", "404 not found", "404 page not found":
		return true
	}
	return strings.Contains(value, "<title>404 not found</title>") ||
		strings.Contains(value, "<h1>404 not found</h1>")
}

func firstEventStreamJSONPayload(body []byte) ([]byte, bool) {
	lines := bytes.Split(bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf}), []byte("\n"))
	dataLines := make([][]byte, 0, 1)
	for _, line := range lines {
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) == 0 {
			if len(dataLines) == 0 {
				continue
			}
			payload := bytes.TrimSpace(bytes.Join(dataLines, []byte("\n")))
			if len(payload) > 0 && !bytes.Equal(payload, []byte("[DONE]")) {
				var decoded any
				if common.Unmarshal(payload, &decoded) == nil {
					return payload, true
				}
			}
			dataLines = dataLines[:0]
			continue
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		value := line[len("data:"):]
		if len(value) > 0 && value[0] == ' ' {
			value = value[1:]
		}
		dataLines = append(dataLines, value)
	}
	if len(dataLines) == 0 {
		return nil, false
	}
	payload := bytes.TrimSpace(bytes.Join(dataLines, []byte("\n")))
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return nil, false
	}
	var decoded any
	if common.Unmarshal(payload, &decoded) != nil {
		return nil, false
	}
	return payload, true
}

func ResetStatusCode(newApiErr *hosttypes.NewAPIError, statusCodeMappingStr string) {
	if newApiErr == nil {
		return
	}
	if statusCodeMappingStr == "" || statusCodeMappingStr == "{}" {
		return
	}
	statusCodeMapping := make(map[string]any)
	err := common.Unmarshal([]byte(statusCodeMappingStr), &statusCodeMapping)
	if err != nil {
		return
	}
	if newApiErr.StatusCode == http.StatusOK {
		return
	}
	codeStr := strconv.Itoa(newApiErr.StatusCode)
	if value, ok := statusCodeMapping[codeStr]; ok {
		intCode, ok := parseStatusCodeMappingValue(value)
		if !ok {
			return
		}
		newApiErr.StatusCode = intCode
	}
}

func parseStatusCodeMappingValue(value any) (int, bool) {
	switch v := value.(type) {
	case string:
		if v == "" {
			return 0, false
		}
		statusCode, err := strconv.Atoi(v)
		if err != nil {
			return 0, false
		}
		return statusCode, true
	case float64:
		if v != math.Trunc(v) {
			return 0, false
		}
		return int(v), true
	case int:
		return v, true
	case json.Number:
		statusCode, err := strconv.Atoi(v.String())
		if err != nil {
			return 0, false
		}
		return statusCode, true
	default:
		return 0, false
	}
}

func TaskErrorWrapperLocal(err error, code string, statusCode int) *taskdto.TaskError {
	openaiErr := TaskErrorWrapper(err, code, statusCode)
	openaiErr.LocalError = true
	return openaiErr
}

// TaskErrorWrapper masks the upstream addresses of the task channel in network
// errors; see common.MaskSensitiveInfo.
func TaskErrorWrapper(err error, code string, statusCode int, upstreamURLs ...string) *taskdto.TaskError {
	text := common.PublicError(err).Error()
	lowerText := strings.ToLower(err.Error())
	if strings.Contains(lowerText, "post") || strings.Contains(lowerText, "dial") || strings.Contains(lowerText, "http") {
		common.SysLog(common.LogText("error: %s", common.MaskSensitiveInfo(err.Error(), upstreamURLs...)))
		//text = "请求上游地址失败"
		text = common.MaskSensitiveInfo(text, upstreamURLs...)
	}
	//避免暴露内部错误
	taskError := &taskdto.TaskError{
		Code:       code,
		Message:    text,
		StatusCode: statusCode,
		Error:      err,
	}

	return taskError
}

// TaskErrorFromAPIError 将 PreConsumeBilling 返回的 NewAPIError 转换为 TaskError。
func TaskErrorFromAPIError(apiErr *hosttypes.NewAPIError) *taskdto.TaskError {
	if apiErr == nil {
		return nil
	}
	cause := apiErr.Err
	if cause == nil {
		cause = errors.New(apiErr.Error())
	}
	code := string(apiErr.GetErrorCode())
	localError := RelayErrorSource(apiErr) == "local"
	if relayError, ok := apiErr.RelayError.(types.OpenAIError); ok {
		switch types.ErrorCode(strings.TrimSpace(relayError.Type)) {
		case types.ErrorCodePreConsumeTokenQuotaFailed, types.ErrorCodeInsufficientUserQuota,
			types.ErrorCodeQueryDataError, types.ErrorCodeUpdateDataError:
			code = strings.TrimSpace(relayError.Type)
			localError = true
		}
	}
	if localError && code != string(apiErr.GetErrorCode()) {
		options := make([]hosttypes.NewAPIErrorOptions, 0, 2)
		if hosttypes.IsSkipRetryError(apiErr) {
			options = append(options, hosttypes.ErrOptionWithSkipRetry())
		}
		if !hosttypes.IsRecordErrorLog(apiErr) {
			options = append(options, hosttypes.ErrOptionWithNoRecordErrorLog())
		}
		apiErr = hosttypes.NewErrorWithStatusCode(cause, hosttypes.ErrorCode(code), apiErr.StatusCode, options...)
	}
	return &taskdto.TaskError{
		Code:       code,
		Message:    common.PublicError(cause).Error(),
		StatusCode: apiErr.StatusCode,
		LocalError: localError,
		Error:      apiErr,
	}
}
