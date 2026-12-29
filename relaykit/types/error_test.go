package types

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorMaskingExemptionRequiresLocalTokenCountError(t *testing.T) {
	const upstreamURL = "https://private-upstream.example"
	const message = "upstream overloaded at https://private-upstream.example/v1/responses"
	cases := []struct {
		name       string
		err        *NewAPIError
		wantMasked bool
	}{
		{"local token count", NewError(errors.New(message), ErrorCodeCountTokenFailed), false},
		{"local OpenAI token count", NewOpenAIError(errors.New(message), ErrorCodeCountTokenFailed, http.StatusInternalServerError), false},
		{"wrapped local token count", NewOpenAIError(NewError(errors.New(message), ErrorCodeCountTokenFailed), ErrorCodeBadResponse, http.StatusInternalServerError), false},
		{"other local error", NewError(errors.New(message), ErrorCodeBadResponse), true},
		{"upstream OpenAI code", WithOpenAIError(OpenAIError{Code: string(ErrorCodeCountTokenFailed), Type: "new_api_error", Message: message}, http.StatusInternalServerError), true},
		{"upstream Claude type", WithClaudeError(ClaudeError{Type: string(ErrorCodeCountTokenFailed), Message: message}, http.StatusInternalServerError), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.NotNil(t, tc.err)
			messages := []string{
				tc.err.MaskSensitiveError(upstreamURL),
				tc.err.ToOpenAIError(upstreamURL).Message,
				tc.err.ToClaudeError(upstreamURL).Message,
			}
			for _, got := range messages {
				assert.Contains(t, got, "upstream overloaded")
				if tc.wantMasked {
					assert.NotContains(t, got, "private-upstream.example")
				} else {
					assert.Equal(t, message, got)
				}
			}
			if tc.name == "upstream OpenAI code" {
				assert.Equal(t, "count_token_failed", tc.err.ToOpenAIError(upstreamURL).Code)
			}
		})
	}
}

func TestChannelErrorClassificationRequiresLocalConstruction(t *testing.T) {
	const code = ErrorCodeChannelNoAvailableKey
	cases := []struct {
		name           string
		err            *NewAPIError
		local          bool
		wantClaudeType string
	}{
		{name: "local", err: NewError(errors.New("no key"), code, ErrOptionWithSkipRetry()), local: true},
		{name: "local OpenAI", err: NewOpenAIError(errors.New("no key"), code, http.StatusInternalServerError), local: true},
		{name: "local initialized OpenAI", err: InitOpenAIError(code, http.StatusInternalServerError), local: true},
		{name: "local with status", err: NewErrorWithStatusCode(errors.New("no key"), code, http.StatusInternalServerError), local: true},
		{name: "upstream OpenAI", err: WithOpenAIError(OpenAIError{Code: string(code), Message: "no key"}, http.StatusInternalServerError), wantClaudeType: "api_error"},
		{name: "upstream Claude", err: WithClaudeError(ClaudeError{Type: string(code), Message: "no key"}, http.StatusInternalServerError), wantClaudeType: string(code)},
		{name: "wrapped upstream", err: NewError(WithOpenAIError(OpenAIError{Code: string(code), Message: "no key"}, http.StatusInternalServerError), code), wantClaudeType: "api_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.NotNil(t, tc.err)
			assert.Equal(t, tc.local, IsChannelError(tc.err))
			if !tc.local {
				assert.Equal(t, tc.wantClaudeType, tc.err.ToClaudeError().Type)
			}
		})
	}
}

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
