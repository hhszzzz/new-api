package types

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	kittypes "github.com/QuantumNous/new-api/relaykit/types"
)

type OpenAIError = kittypes.OpenAIError
type ClaudeError = kittypes.ClaudeError

type ErrorType = kittypes.ErrorType

const (
	ErrorTypeNewAPIError     ErrorType = "new_api_error"
	ErrorTypeOpenAIError     ErrorType = "openai_error"
	ErrorTypeClaudeError     ErrorType = "claude_error"
	ErrorTypeMidjourneyError ErrorType = "midjourney_error"
	ErrorTypeGeminiError     ErrorType = "gemini_error"
	ErrorTypeRerankError     ErrorType = "rerank_error"
	ErrorTypeUpstreamError   ErrorType = "upstream_error"
)

type ErrorCode = kittypes.ErrorCode

const (
	ErrorCodeInvalidRequest         ErrorCode = "invalid_request"
	ErrorCodeSensitiveWordsDetected ErrorCode = "sensitive_words_detected"
	ErrorCodeRequestRejected        ErrorCode = "request_rejected"
	ErrorCodeRequestPluginFailed    ErrorCode = "request_plugin_failed"
	ErrorCodeResponseRejected       ErrorCode = "response_rejected"
	ErrorCodePromptBlocked          ErrorCode = "prompt_blocked"
	ErrorCodeViolationFeeGrokCSAM   ErrorCode = "violation_fee.grok.csam"
	ErrorCodeSiteClosed             ErrorCode = "site_closed"
	ErrorCodeRateLimitExceeded      ErrorCode = "rate_limit_exceeded"

	// new api error
	ErrorCodeCountTokenFailed   ErrorCode = "count_token_failed"
	ErrorCodeModelPriceError    ErrorCode = "model_price_error"
	ErrorCodeInvalidApiType     ErrorCode = "invalid_api_type"
	ErrorCodeJsonMarshalFailed  ErrorCode = "json_marshal_failed"
	ErrorCodeDoRequestFailed    ErrorCode = "do_request_failed"
	ErrorCodeGetChannelFailed   ErrorCode = "get_channel_failed"
	ErrorCodeGenRelayInfoFailed ErrorCode = "gen_relay_info_failed"

	// channel error
	ErrorCodeChannelNoAvailableKey        ErrorCode = "channel:no_available_key"
	ErrorCodeChannelParamOverrideInvalid  ErrorCode = "channel:param_override_invalid"
	ErrorCodeChannelHeaderOverrideInvalid ErrorCode = "channel:header_override_invalid"
	ErrorCodeChannelModelMappedError      ErrorCode = "channel:model_mapped_error"
	ErrorCodeChannelAwsClientError        ErrorCode = "channel:aws_client_error"
	ErrorCodeChannelInvalidKey            ErrorCode = "channel:invalid_key"
	ErrorCodeChannelResponseTimeExceeded  ErrorCode = "channel:response_time_exceeded"

	// client request error
	ErrorCodeReadRequestBodyFailed ErrorCode = "read_request_body_failed"
	ErrorCodeConvertRequestFailed  ErrorCode = "convert_request_failed"
	ErrorCodeAccessDenied          ErrorCode = "access_denied"
	ErrorCodeClientDisconnected    ErrorCode = "client_disconnected"

	// request error
	ErrorCodeBadRequestBody ErrorCode = "bad_request_body"
	// 内部拦截标记码，必须保持唯一：上游透传的错误可能携带同名 code（如 OpenAI 的
	// context_length_exceeded），不能与网关自身的拦截识别混淆。OpenAI/Responses
	// 报文里对客户端可见的 code 由 relay_context_limit.go 单独渲染。
	ErrorCodeContextLimitExceeded ErrorCode = "context_limit_exceeded"

	// response error
	ErrorCodeReadResponseBodyFailed ErrorCode = "read_response_body_failed"
	ErrorCodeBadResponseStatusCode  ErrorCode = "bad_response_status_code"
	ErrorCodeBadResponse            ErrorCode = "bad_response"
	ErrorCodeBadResponseBody        ErrorCode = "bad_response_body"
	ErrorCodeEmptyResponse          ErrorCode = "empty_response"
	ErrorCodeAwsInvokeError         ErrorCode = "aws_invoke_error"
	ErrorCodeModelNotFound          ErrorCode = "model_not_found"
	ErrorCodeProbeRequestBlocked    ErrorCode = "probe_request_blocked"
	ErrorCodePromptAuditUnavailable ErrorCode = "prompt_audit_unavailable"
	ErrorCodeOutputAuditUnavailable ErrorCode = "output_audit_unavailable"

	// sql error
	ErrorCodeQueryDataError  ErrorCode = "query_data_error"
	ErrorCodeUpdateDataError ErrorCode = "update_data_error"

	// quota error
	ErrorCodeInsufficientUserQuota      ErrorCode = "insufficient_user_quota"
	ErrorCodePreConsumeTokenQuotaFailed ErrorCode = "pre_consume_token_quota_failed"
)

type NewAPIError struct {
	Err                        error
	RelayError                 any
	skipRetry                  bool
	protocolUnsupported        bool
	protocolUnsupportedChecked bool
	recordErrorLog             *bool
	errorType                  ErrorType
	errorCode                  ErrorCode
	StatusCode                 int
	Metadata                   json.RawMessage
	upstreamURLs               []string
	clientDetail               *OpenAIError
}

func (e *NewAPIError) MarkProtocolUnsupported() {
	if e != nil {
		e.protocolUnsupported = true
		e.protocolUnsupportedChecked = true
	}
}

// MarkProtocolUnsupportedChecked records that an upstream body was inspected
// and contained no endpoint/protocol evidence. This prevents a non-empty 404
// such as "model not found" from being mistaken for a bare missing endpoint.
func (e *NewAPIError) MarkProtocolUnsupportedChecked() {
	if e != nil {
		e.protocolUnsupportedChecked = true
	}
}

func (e *NewAPIError) HasProtocolUnsupportedEvidence() bool {
	return e != nil && e.protocolUnsupported
}

func (e *NewAPIError) ProtocolUnsupportedChecked() bool {
	return e != nil && e.protocolUnsupportedChecked
}

func IsProtocolUnsupportedMessage(message string) bool {
	message = strings.ToLower(strings.TrimSpace(message))
	if message == "" {
		return false
	}
	for _, marker := range []string{
		"unsupported endpoint",
		"unsupported_endpoint",
		"endpoint not supported",
		"endpoint_not_supported",
		"unknown endpoint",
		"unknown_endpoint",
		"unrecognized endpoint",
		"endpoint not found",
		"endpoint_not_found",
		"route not found",
		"route_not_found",
		"unknown route",
		"unknown_route",
		"no route for",
		"method not allowed",
		"method_not_allowed",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}

	wireAPIs := []string{
		"/v1/responses",
		"/responses",
		"responses api",
		"/v1/messages",
		"/messages",
		"messages api",
		"/v1/chat/completions",
		"/chat/completions",
		"chat completions",
		"/v1beta/models",
		":generatecontent",
		":streamgeneratecontent",
		"models.generatecontent",
		"gemini api",
	}
	for _, wireAPI := range wireAPIs {
		for _, suffix := range []string{
			" is not supported",
			" isn't supported",
			" is unsupported",
			" was not found",
			" is not found",
			" does not exist",
			" is unavailable",
			" is not available",
		} {
			if strings.Contains(message, wireAPI+suffix) {
				return true
			}
		}
		for _, prefix := range []string{
			"does not support ",
			"does not support the ",
			"doesn't support ",
			"doesn't support the ",
			"not support ",
			"not support the ",
			"protocol not supported: ",
			"unsupported protocol: ",
		} {
			if strings.Contains(message, prefix+wireAPI) {
				return true
			}
		}
	}
	return false
}

// Unwrap enables errors.Is / errors.As to work with NewAPIError by exposing the underlying error.
func (e *NewAPIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *NewAPIError) GetErrorCode() ErrorCode {
	if e == nil {
		return ""
	}
	return e.errorCode
}

func (e *NewAPIError) GetErrorType() ErrorType {
	if e == nil {
		return ""
	}
	return e.errorType
}

func (e *NewAPIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		// fallback message when underlying error is missing
		return string(e.errorCode)
	}
	return e.Err.Error()
}

func (e *NewAPIError) ErrorWithStatusCode() string {
	if e == nil {
		return ""
	}
	msg := e.Error()
	if e.StatusCode == 0 {
		return msg
	}
	if msg == "" {
		return fmt.Sprintf("status_code=%d", e.StatusCode)
	}
	return fmt.Sprintf("status_code=%d, %s", e.StatusCode, msg)
}

func (e *NewAPIError) MaskSensitiveError() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return string(e.errorCode)
	}
	return e.publicErrorMessage(e.Err.Error(), e.upstreamURLs...)
}

func (e *NewAPIError) publicErrorMessage(message string, upstreamURLs ...string) string {
	if kitutil.IsNetworkError(e.Err) || kitutil.PublicErrorText(message) != message {
		return kitutil.NetworkErrorMessage
	}
	if e.errorCode == ErrorCodeCountTokenFailed {
		return message
	}
	return kitutil.MaskSensitiveInfo(message, upstreamURLs...)
}

func (e *NewAPIError) MaskSensitiveErrorWithStatusCode() string {
	if e == nil {
		return ""
	}
	msg := e.MaskSensitiveError()
	if e.StatusCode == 0 {
		return msg
	}
	if msg == "" {
		return fmt.Sprintf("status_code=%d", e.StatusCode)
	}
	return fmt.Sprintf("status_code=%d, %s", e.StatusCode, msg)
}

func (e *NewAPIError) SetMessage(message string) {
	e.Err = errors.New(message)
	switch relayError := e.RelayError.(type) {
	case OpenAIError:
		relayError.Message = message
		e.RelayError = relayError
	case *OpenAIError:
		if relayError != nil {
			relayError.Message = message
		}
	case ClaudeError:
		relayError.Message = message
		e.RelayError = relayError
	case *ClaudeError:
		if relayError != nil {
			relayError.Message = message
		}
	}
}

// ForClient selects the provider detail recorded by relaykit after internal
// retry, billing, and channel policy decisions have used the gateway error.
func (e *NewAPIError) ForClient() *NewAPIError {
	if e == nil || e.clientDetail == nil {
		return e
	}
	clientError := WithOpenAIError(*e.clientDetail, e.StatusCode)
	clientError.clientDetail = e.clientDetail
	clientError.upstreamURLs = slices.Clone(e.upstreamURLs)
	clientError.Metadata = append(json.RawMessage(nil), e.Metadata...)
	clientError.skipRetry = e.skipRetry
	clientError.protocolUnsupported = e.protocolUnsupported
	clientError.protocolUnsupportedChecked = e.protocolUnsupportedChecked
	clientError.recordErrorLog = e.recordErrorLog
	return clientError
}

func (e *NewAPIError) ToOpenAIError(upstreamURLs ...string) OpenAIError {
	upstreamURLs = append(slices.Clone(e.upstreamURLs), upstreamURLs...)
	var result OpenAIError
	switch e.errorType {
	case ErrorTypeOpenAIError:
		if openAIError, ok := e.RelayError.(OpenAIError); ok {
			result = openAIError
		} else if openAIError, ok := e.RelayError.(*OpenAIError); ok && openAIError != nil {
			result = *openAIError
		}
	case ErrorTypeClaudeError:
		if claudeError, ok := e.RelayError.(ClaudeError); ok {
			result = OpenAIError{
				Message: e.Error(),
				Type:    claudeError.Type,
				Param:   "",
				Code:    e.errorCode,
			}
		} else if claudeError, ok := e.RelayError.(*ClaudeError); ok && claudeError != nil {
			result = OpenAIError{
				Message: e.Error(),
				Type:    claudeError.Type,
				Param:   "",
				Code:    e.errorCode,
			}
		}
	default:
		result = OpenAIError{
			Message: e.Error(),
			Type:    string(e.errorType),
			Param:   "",
			Code:    e.errorCode,
		}
	}
	// RelayError may retain the provider's original message. The public error
	// always follows Err, which is redacted by the relay controller when a
	// user-specific model route is active.
	if e.Err != nil {
		result.Message = e.Error()
	}
	result.Message = e.publicErrorMessage(result.Message, upstreamURLs...)
	if result.Message == "" {
		result.Message = string(e.errorType)
	}
	return result
}

func (e *NewAPIError) ToClaudeError(upstreamURLs ...string) ClaudeError {
	upstreamURLs = append(slices.Clone(e.upstreamURLs), upstreamURLs...)
	var result ClaudeError
	switch e.errorType {
	case ErrorTypeOpenAIError:
		result = ClaudeError{Message: e.Error(), Type: kittypes.ClaudeErrorTypeForStatus(e.StatusCode)}
		if e.clientDetail != nil {
			if e.clientDetail.Code != nil && fmt.Sprint(e.clientDetail.Code) != "" {
				result.Type = fmt.Sprint(e.clientDetail.Code)
			} else if e.clientDetail.Type != "" {
				result.Type = e.clientDetail.Type
			}
		}
	case ErrorTypeClaudeError:
		if claudeError, ok := e.RelayError.(ClaudeError); ok {
			result = claudeError
		} else if claudeError, ok := e.RelayError.(*ClaudeError); ok && claudeError != nil {
			result = *claudeError
		}
	default:
		result = ClaudeError{
			Message: e.Error(),
			Type:    kittypes.ClaudeErrorTypeForStatus(e.StatusCode),
		}
	}
	if e.Err != nil {
		result.Message = e.Error()
	}
	result.Message = e.publicErrorMessage(result.Message, upstreamURLs...)
	if result.Message == "" {
		result.Message = string(e.errorType)
	}
	if result.Type == "" {
		result.Type = kittypes.ClaudeErrorTypeForStatus(e.StatusCode)
	}
	return result
}

type NewAPIErrorOptions func(*NewAPIError)

// FromRelayKitError adapts the independent protocol module's error envelope
// to the host error type used by channel routing, retry and billing.
func FromRelayKitError(err *kittypes.NewAPIError) *NewAPIError {
	if err == nil {
		return nil
	}
	options := make([]NewAPIErrorOptions, 0, 2)
	if kittypes.IsSkipRetryError(err) {
		options = append(options, ErrOptionWithSkipRetry())
	}
	if !kittypes.IsRecordErrorLog(err) {
		options = append(options, ErrOptionWithNoRecordErrorLog())
	}
	statusCode := err.StatusCode
	if statusCode == 0 {
		statusCode = http.StatusInternalServerError
	}
	var hostErr *NewAPIError
	switch relayErr := err.RelayError.(type) {
	case kittypes.OpenAIError:
		hostErr = WithOpenAIError(relayErr, statusCode, options...)
	case kittypes.ClaudeError:
		hostErr = WithClaudeError(relayErr, statusCode, options...)
	default:
		cause := err.Err
		if cause == nil {
			cause = errors.New(err.Error())
		}
		errorCode := err.GetErrorCode()
		if errorCode == "" {
			errorCode = ErrorCodeBadResponse
		}
		hostErr = NewErrorWithStatusCode(cause, errorCode, statusCode, options...)
	}
	if len(err.Metadata) > 0 {
		hostErr.Metadata = append(json.RawMessage(nil), err.Metadata...)
	}
	if clientErr := err.ForClient(); clientErr != err {
		if detail, ok := clientErr.RelayError.(kittypes.OpenAIError); ok {
			hostErr.clientDetail = &detail
		}
	}
	return hostErr
}

func NewError(err error, errorCode ErrorCode, ops ...NewAPIErrorOptions) *NewAPIError {
	var newErr *NewAPIError
	// 保留深层传递的 new err
	if errors.As(err, &newErr) && newErr != nil {
		for _, op := range ops {
			op(newErr)
		}
		return newErr
	}
	e := &NewAPIError{
		Err:        err,
		RelayError: nil,
		errorType:  ErrorTypeNewAPIError,
		StatusCode: http.StatusInternalServerError,
		errorCode:  errorCode,
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func NewOpenAIError(err error, errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	var newErr *NewAPIError
	// 保留深层传递的 new err
	if errors.As(err, &newErr) && newErr != nil {
		if newErr.RelayError == nil {
			openaiError := OpenAIError{
				Message: newErr.Error(),
				Type:    string(errorCode),
				Code:    errorCode,
			}
			newErr.RelayError = openaiError
		}
		for _, op := range ops {
			op(newErr)
		}
		return newErr
	}
	openaiError := OpenAIError{
		Message: err.Error(),
		Type:    string(errorCode),
		Code:    errorCode,
	}
	return WithOpenAIError(openaiError, statusCode, ops...)
}

func InitOpenAIError(errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	openaiError := OpenAIError{
		Type: string(errorCode),
		Code: errorCode,
	}
	return WithOpenAIError(openaiError, statusCode, ops...)
}

func NewErrorWithStatusCode(err error, errorCode ErrorCode, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	e := &NewAPIError{
		Err: err,
		RelayError: OpenAIError{
			Message: err.Error(),
			Type:    string(errorCode),
		},
		errorType:  ErrorTypeNewAPIError,
		StatusCode: statusCode,
		errorCode:  errorCode,
	}
	for _, op := range ops {
		op(e)
	}

	return e
}

func WithOpenAIError(openAIError OpenAIError, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	code, ok := openAIError.Code.(string)
	if !ok {
		if openAIError.Code != nil {
			code = fmt.Sprintf("%v", openAIError.Code)
		} else {
			code = "unknown_error"
		}
	}
	if openAIError.Type == "" {
		openAIError.Type = "upstream_error"
	}
	e := &NewAPIError{
		RelayError: openAIError,
		errorType:  ErrorTypeOpenAIError,
		StatusCode: statusCode,
		Err:        errors.New(openAIError.Message),
		errorCode:  ErrorCode(code),
	}
	// OpenRouter
	if len(openAIError.Metadata) > 0 {
		openAIError.Message = fmt.Sprintf("%s (%s)", openAIError.Message, openAIError.Metadata)
		e.Metadata = openAIError.Metadata
		e.RelayError = openAIError
		e.Err = errors.New(openAIError.Message)
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func WithClaudeError(claudeError ClaudeError, statusCode int, ops ...NewAPIErrorOptions) *NewAPIError {
	if claudeError.Type == "" {
		claudeError.Type = "upstream_error"
	}
	e := &NewAPIError{
		RelayError: claudeError,
		errorType:  ErrorTypeClaudeError,
		StatusCode: statusCode,
		Err:        errors.New(claudeError.Message),
		errorCode:  ErrorCode(claudeError.Type),
	}
	for _, op := range ops {
		op(e)
	}
	return e
}

func IsChannelError(err *NewAPIError) bool {
	if err == nil {
		return false
	}
	return strings.HasPrefix(string(err.errorCode), "channel:")
}

func IsSkipRetryError(err *NewAPIError) bool {
	if err == nil {
		return false
	}

	return err.skipRetry
}

func ErrOptionWithSkipRetry() NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.skipRetry = true
	}
}

// ErrOptionWithUpstreamURLs retains the configured addresses for public error masking.
func ErrOptionWithUpstreamURLs(addresses ...string) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.upstreamURLs = append([]string(nil), addresses...)
	}
}

func ErrOptionWithNoRecordErrorLog() NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.recordErrorLog = kitutil.GetPointer(false)
	}
}

func ErrOptionWithStatusCode(statusCode int) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.StatusCode = statusCode
	}
}

// ErrOptionWithErrorCode 覆盖内部错误码，使拦截识别码与上报给客户端的协议
// 错误码解耦（例如 OpenAI 侧 code=context_length_exceeded 由 RelayError 渲染）。
func ErrOptionWithErrorCode(errorCode ErrorCode) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		e.errorCode = errorCode
	}
}

func ErrOptionWithHideErrMsg(replaceStr string) NewAPIErrorOptions {
	return func(e *NewAPIError) {
		if kitutil.Debug.Load() {
			log.Printf("ErrOptionWithHideErrMsg: %s, origin error: %v\n", replaceStr, e.Err)
		}
		e.Err = errors.New(replaceStr)
	}
}

func IsRecordErrorLog(e *NewAPIError) bool {
	if e == nil {
		return false
	}
	if e.recordErrorLog == nil {
		// default to true if not set
		return true
	}
	return *e.recordErrorLog
}
