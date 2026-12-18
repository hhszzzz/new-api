package types

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAPIErrorProtocolConversionsKeepMessageAndStatus(t *testing.T) {
	apiErr := WithOpenAIError(OpenAIError{Message: "upstream", Type: "provider_error", Code: "provider_code"}, http.StatusTooManyRequests)
	apiErr.SetMessage("public message")

	assert.Equal(t, OpenAIError{Message: "public message", Type: "provider_error", Code: "provider_code"}, apiErr.ToOpenAIError())
	assert.Equal(t, ClaudeError{Type: "rate_limit_error", Message: "public message"}, apiErr.ToClaudeError())

	apiErr.RelayError = &OpenAIError{Message: "stale message", Type: "provider_error", Code: "provider_code"}
	assert.Equal(t, OpenAIError{Message: "public message", Type: "provider_error", Code: "provider_code"}, apiErr.ToOpenAIError())
}

func TestNewAPIErrorConstructorsHandleTypedNilWrappedError(t *testing.T) {
	var cause *NewAPIError

	var wrapped *NewAPIError
	require.NotPanics(t, func() {
		wrapped = NewError(cause, ErrorCodeBadResponse, ErrOptionWithStatusCode(http.StatusBadGateway))
	})
	require.NotNil(t, wrapped)
	assert.Equal(t, ErrorCodeBadResponse, wrapped.GetErrorCode())
	assert.Equal(t, http.StatusBadGateway, wrapped.StatusCode)

	require.NotPanics(t, func() {
		wrapped = NewOpenAIError(cause, ErrorCodeBadResponse, http.StatusBadGateway)
	})
	require.NotNil(t, wrapped)
	assert.Equal(t, http.StatusBadGateway, wrapped.StatusCode)
}
