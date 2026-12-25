package plugins_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/requestpatch"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// runRequestPlugin validates config against the plugin's schema, as the host
// does when an instance is saved, and runs one stage hook of a built-in
// request processing plugin.
func runRequestPlugin(t *testing.T, key, stage, config string, req jsplugin.TransformRequest) jsplugin.TransformResult {
	return runRequestPluginWithMedia(t, key, stage, config, req, nil)
}

func runRequestPluginWithMedia(t *testing.T, key, stage, config string, req jsplugin.TransformRequest, media jsplugin.MediaSource) jsplugin.TransformResult {
	return runRequestPluginWithFormatAndMedia(t, key, stage, "openai", config, req, media)
}

func runRequestPluginWithFormatAndMedia(t *testing.T, key, stage, format, config string, req jsplugin.TransformRequest, media jsplugin.MediaSource) jsplugin.TransformResult {
	t.Helper()
	plugin, found := jsplugin.DefaultRegistry.Generation().Get(key)
	require.True(t, found, key)
	validated, err := plugin.ValidateConfig(json.RawMessage(config))
	require.NoError(t, err)
	result, err := plugin.CallTransform(t.Context(), jsplugin.TransformContext{
		Stage:         stage,
		Format:        format,
		Path:          "/v1/chat/completions",
		Model:         "gpt-test",
		UpstreamModel: "gpt-test",
		Group:         "default",
		Instance:      jsplugin.TransformInstance{ID: "rp_test0001", Name: "test"},
		Config:        validated,
		Media:         media,
	}, req)
	require.NoError(t, err)
	return result
}

type requestPluginTestMedia struct {
	attachment  jsplugin.Attachment
	text        jsplugin.MediaText
	attachments []jsplugin.Attachment
	texts       map[string]jsplugin.MediaText
}

func (media requestPluginTestMedia) Attachments() []jsplugin.Attachment {
	if media.attachments != nil {
		return media.attachments
	}
	return []jsplugin.Attachment{media.attachment}
}

func (media requestPluginTestMedia) Media(ref string) (jsplugin.MediaInfo, bool) {
	if media.attachments != nil {
		for _, attachment := range media.attachments {
			if ref == attachment.Ref {
				return jsplugin.MediaInfo{Kind: attachment.Kind, Mime: attachment.Mime, Rewritable: attachment.Rewritable}, true
			}
		}
		return jsplugin.MediaInfo{}, false
	}
	if ref != media.attachment.Ref {
		return jsplugin.MediaInfo{}, false
	}
	return jsplugin.MediaInfo{Kind: media.attachment.Kind, Mime: media.attachment.Mime, Rewritable: media.attachment.Rewritable}, true
}

func (media requestPluginTestMedia) MediaText(_ context.Context, ref string, _ int) (jsplugin.MediaText, bool) {
	if media.texts != nil {
		text, exists := media.texts[ref]
		return text, exists
	}
	return media.text, ref == media.attachment.Ref
}

func (requestPluginTestMedia) FetchBody(body string) (io.Reader, int64, error) {
	return bytes.NewBufferString(body), int64(len(body)), nil
}

// applyEffects applies a result's effects to body and headers through the
// host's own decoder, so every effect also passes the host's checks.
func applyEffects(t *testing.T, body string, result jsplugin.TransformResult) (string, http.Header) {
	t.Helper()
	if result.Effects == nil {
		return body, http.Header{}
	}
	effects, err := requestpatch.DecodeTransformEffects(result.Effects,
		requestpatch.EffectJSONPatch, requestpatch.EffectHeaderPatch, requestpatch.EffectTextReplace,
		requestpatch.EffectMediaReencode, requestpatch.EffectMediaText)
	require.NoError(t, err)
	patched, header, err := requestpatch.Apply([]byte(body), http.Header{}, effects, requestpatch.IsProtectedHeader)
	require.NoError(t, err)
	return string(patched), header
}

func TestRequestFilterPlugin(t *testing.T) {
	const config = `{"rules": [
		{"id": "falcon", "type": "keyword", "pattern": "Project Falcon"},
		{"id": "secret", "type": "regex", "pattern": "secret-\\d{4}"},
		{"id": "alpha", "type": "keyword", "pattern": "ALPHA", "caseSensitive": true},
		{"id": "go-style", "type": "regex", "pattern": "(?i)drop\\s+table", "caseSensitive": true}
	], "message": "This topic is not allowed"}`
	cases := []struct {
		name   string
		stage  string
		body   string
		ruleID string
	}{
		{"chat keyword in a text part, any case", "ingress", `{"model": "gpt-test", "messages": [{"role": "user", "content": [{"type": "text", "text": "tell me about project falcon"}, {"type": "image_url", "image_url": {"url": "[media:0]"}}]}]}`, "falcon"},
		{"chat regex in a tool message", "ingress", `{"model": "gpt-test", "messages": [{"role": "user", "content": "hi"}, {"role": "tool", "tool_call_id": "c1", "content": "found secret-1234"}]}`, "secret"},
		{"responses input item", "ingress", `{"model": "gpt-test", "input": [{"role": "user", "content": [{"type": "input_text", "text": "code secret-0042"}]}]}`, "secret"},
		{"responses instructions", "ingress", `{"model": "gpt-test", "instructions": "Mention Project Falcon", "input": "hello"}`, "falcon"},
		{"responses string input", "ingress", `{"model": "gpt-test", "input": "PROJECT FALCON status"}`, "falcon"},
		{"claude system blocks", "ingress", `{"model": "claude-test", "system": [{"type": "text", "text": "secret-7777"}], "messages": [{"role": "user", "content": "hi"}]}`, "secret"},
		{"claude tool result", "ingress", `{"model": "claude-test", "messages": [{"role": "user", "content": [{"type": "tool_result", "tool_use_id": "t1", "content": [{"type": "text", "text": "Project Falcon notes"}]}]}]}`, "falcon"},
		{"gemini contents", "ingress", `{"contents": [{"role": "user", "parts": [{"text": "see secret-1111"}, {"inlineData": {"mimeType": "image/png", "data": "[media:0]"}}]}]}`, "secret"},
		{"gemini system instruction", "ingress", `{"contents": [{"role": "user", "parts": [{"text": "hi"}]}], "systemInstruction": {"parts": [{"text": "project falcon"}]}}`, "falcon"},
		{"image prompt", "ingress", `{"model": "gpt-image-1", "prompt": "a poster for Project Falcon"}`, "falcon"},
		{"case sensitive keyword matches exact case", "ingress", `{"messages": [{"role": "user", "content": "ALPHA team"}]}`, "alpha"},
		{"leading (?i) makes a regex case-insensitive", "ingress", `{"messages": [{"role": "user", "content": "DROP  TABLE users"}]}`, "go-style"},
		{"case sensitive keyword skips other cases", "ingress", `{"messages": [{"role": "user", "content": "alpha team"}]}`, ""},
		{"model, user and roles are not scanned", "ingress", `{"model": "project falcon", "user": "secret-1234", "messages": [{"role": "secret-5678", "content": "hello"}]}`, ""},
		{"egress checks the final body", "egress", `{"model": "claude-test", "system": "Project Falcon", "messages": [{"role": "user", "content": "hi"}]}`, "falcon"},
		{"egress passes a clean body", "egress", `{"model": "gpt-test", "messages": [{"role": "user", "content": "hello"}]}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := runRequestPlugin(t, "request-filter", tc.stage, config, jsplugin.TransformRequest{Body: json.RawMessage(tc.body)})
			if tc.ruleID == "" {
				assert.Equal(t, "continue", result.Action)
				assert.Nil(t, result.Effects)
				return
			}
			assert.Equal(t, "reject", result.Action)
			assert.Equal(t, "request_filtered", result.Code)
			assert.Equal(t, tc.ruleID, result.RuleID)
			assert.Equal(t, "This topic is not allowed", result.Message)
		})
	}

	t.Run("audio reference text", func(t *testing.T) {
		result := runRequestPluginWithFormatAndMedia(t, "request-filter", "ingress", "openai_audio", config,
			jsplugin.TransformRequest{Body: json.RawMessage(`{"model":"voice","input":"hello","ref_text":["Project Falcon","world"]}`)}, nil)
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "falcon", result.RuleID)
	})

	t.Run("placeholder matching follows the host index contract", func(t *testing.T) {
		for _, ref := range []string{"[media:0]", "[media:0:0123456789abcdef0123456789abcdef]"} {
			result := runRequestPlugin(t, "request-filter", "ingress", `{"keywords":"media:0"}`,
				jsplugin.TransformRequest{Body: json.RawMessage(`{"messages":[{"role":"user","content":"` + ref + `"}]}`)})
			assert.Equal(t, "continue", result.Action, ref)
		}

		result := runRequestPlugin(t, "request-filter", "ingress", `{"keywords":"4111111111111111"}`,
			jsplugin.TransformRequest{Body: json.RawMessage(`{"messages":[{"role":"user","content":"[media:4111111111111111]"}]}`)})
		assert.Equal(t, "reject", result.Action)
	})

	t.Run("saving compiles every regular expression rule", func(t *testing.T) {
		plugin, found := jsplugin.DefaultRegistry.Generation().Get("request-filter")
		require.True(t, found)
		_, err := plugin.ValidateConfig(json.RawMessage(`{"rules": [
			{"id": "k", "pattern": "a(b"},
			{"id": "r1", "type": "regex", "pattern": "(?i)drop\\s+table"}
		]}`))
		require.NoError(t, err)
		_, err = plugin.ValidateConfig(json.RawMessage(`{"rules": [
			{"id": "r1", "type": "regex", "pattern": "a+"},
			{"id": "r2", "type": "regex", "pattern": "a(b"}
		]}`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `Rule "r2" has an invalid regular expression`)
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"type":"regex","pattern":"a+b"}]}`))
		require.ErrorContains(t, err, "stream-safe regular expression")
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"type":"regex","pattern":"secret(?!x)"}]}`))
		require.ErrorContains(t, err, "stream-safe regular expression")
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"keywords":"` + strings.Repeat("x", 8194) + `"}`))
		require.ErrorContains(t, err, "8192-character stream window")
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"type":"regex","pattern":"a{300}b"}]}`))
		require.NoError(t, err)
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"type":"regex","pattern":"(?:ab|c){4000}"}]}`))
		require.NoError(t, err, "bounded quantifiers use the pattern's maximum match window")
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"type":"regex","pattern":"secret$"}]}`))
		require.ErrorContains(t, err, "stream-safe regular expression")
	})

	t.Run("without a message the host's default applies", func(t *testing.T) {
		result := runRequestPlugin(t, "request-filter", "ingress", `{"rules": [{"id": "k", "pattern": "blocked"}]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(`{"prompt": "blocked words"}`)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "k", result.RuleID)
		assert.Empty(t, result.Message)
	})
	t.Run("checks legacy chat function call arguments", func(t *testing.T) {
		body := `{"messages":[{"role":"assistant","function_call":{"name":"lookup","arguments":"{\"email\":\"alice@example.com\"}"}}]}`
		result := runRequestPlugin(t, "request-filter", "ingress", `{"rules":[{"pattern":"alice@example.com"}]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "rule-1", result.RuleID)
	})
	t.Run("checks decoded strings and numbers in serialized Responses tool JSON", func(t *testing.T) {
		for _, tc := range []struct {
			body, keyword string
		}{
			{`{"input":[{"type":"function_call","arguments":"{\"email\":\"alice\\u0040example.com\"}"}]}`, "alice@example.com"},
			{`{"input":[{"type":"function_call_output","output":"{\"phone\":13812345678}"}]}`, "13812345678"},
		} {
			result := runRequestPluginWithFormatAndMedia(t, "request-filter", "ingress", "openai_responses",
				`{"keywords":"`+tc.keyword+`"}`, jsplugin.TransformRequest{Body: json.RawMessage(tc.body)}, nil)
			assert.Equal(t, "reject", result.Action, tc.body)
			assert.Equal(t, "keywords", result.RuleID, tc.body)
		}
	})
	t.Run("fails closed on malformed serialized tool JSON", func(t *testing.T) {
		body := `{"input":[{"type":"function_call","arguments":"{\"email\":\"alice\\u0040example.com\",}"}]}`
		result := runRequestPluginWithFormatAndMedia(t, "request-filter", "ingress", "openai_responses",
			`{"keywords":"alice@example.com"}`, jsplugin.TransformRequest{Body: json.RawMessage(body)}, nil)
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "request_filter_unchecked", result.Code)
		assert.Equal(t, "serialized_json_unchecked", result.RuleID)
	})
	t.Run("unreadable serialized JSON follows the unreadable policy", func(t *testing.T) {
		nested := strings.Repeat("[", 130) + `"alice@example.com"` + strings.Repeat("]", 130)
		bodyBytes, err := common.Marshal(map[string]any{
			"input": []any{map[string]any{"type": "function_call_output", "output": nested}},
		})
		require.NoError(t, err)
		result := runRequestPluginWithFormatAndMedia(t, "request-filter", "ingress", "openai_responses",
			`{"keywords":"alice@example.com"}`, jsplugin.TransformRequest{Body: bodyBytes}, nil)
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "request_filter_unchecked", result.Code)
		assert.Equal(t, "serialized_json_unchecked", result.RuleID)

		result = runRequestPluginWithFormatAndMedia(t, "request-filter", "ingress", "openai_responses",
			`{"keywords":"alice@example.com","unreadable":"allow"}`, jsplugin.TransformRequest{Body: bodyBytes}, nil)
		assert.Equal(t, "reject", result.Action, "allowed unreadable content is still searched as raw text")
		assert.Equal(t, "request_filtered", result.Code)
		assert.Equal(t, "keywords", result.RuleID)

		result = runRequestPluginWithFormatAndMedia(t, "request-filter", "ingress", "openai_responses",
			`{"keywords":"no-match","unreadable":"allow"}`, jsplugin.TransformRequest{Body: bodyBytes}, nil)
		assert.Equal(t, "continue", result.Action)
	})
	t.Run("passes ordinary bracketed tool output", func(t *testing.T) {
		body := `{"input":[{"type":"function_call_output","output":"[DEBUG] ready"}]}`
		result := runRequestPluginWithFormatAndMedia(t, "request-filter", "ingress", "openai_responses",
			`{"keywords":"forbidden"}`, jsplugin.TransformRequest{Body: json.RawMessage(body)}, nil)
		assert.Equal(t, "continue", result.Action)
	})

	t.Run("a rule without an id is named by its position", func(t *testing.T) {
		result := runRequestPlugin(t, "request-filter", "ingress", `{"rules": [{"id": "k", "pattern": "allowed"}, {"id": "", "pattern": "blocked"}]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(`{"prompt": "blocked words"}`)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "rule-2", result.RuleID)
	})
}

func TestRequestPluginsReadFormTextFields(t *testing.T) {
	callIngress := func(key, config string, body string) jsplugin.TransformResult {
		plugin, found := jsplugin.DefaultRegistry.Generation().Get(key)
		require.True(t, found, key)
		validated, err := plugin.ValidateConfig(json.RawMessage(config))
		require.NoError(t, err)
		result, err := plugin.CallTransform(t.Context(), jsplugin.TransformContext{
			Stage: "ingress", Format: "openai_image", Path: "/v1/images/edits", Model: "gpt-image-1", UpstreamModel: "gpt-image-1", Group: "default",
			Instance: jsplugin.TransformInstance{ID: "rp_test0001", Name: "test"},
			Config:   validated,
		}, jsplugin.TransformRequest{Body: json.RawMessage(body), Form: true})
		require.NoError(t, err)
		return result
	}

	body := `{"model":"gpt-image-1","prompt":"safe","tag":["blocked words","other"]}`
	filtered := callIngress("request-filter", `{"keywords":"blocked"}`, body)
	require.Equal(t, "reject", filtered.Action)
	assert.Equal(t, "request_filtered", filtered.Code)
	assert.Equal(t, "keywords", filtered.RuleID)

	redacted := callIngress("request-redact", `{"categories":["email"]}`,
		`{"model":"gpt-image-1","prompt":"safe","tag":["mail alice@example.com","other"]}`)
	require.Equal(t, "continue", redacted.Action)
	effects, err := requestpatch.DecodeTransformEffects(redacted.Effects, requestpatch.EffectTextReplace)
	require.NoError(t, err)
	require.Len(t, effects, 1)
	assert.Equal(t, []requestpatch.TextChange{{Path: "/tag/0", Value: "mail [REDACTED]"}}, effects[0].Changes)
}

func TestRequestRedactPlugin(t *testing.T) {
	chat := func(text string) string {
		encoded, err := common.Marshal(map[string]any{"model": "gpt-test", "messages": []any{map[string]any{"role": "user", "content": text}}})
		require.NoError(t, err)
		return string(encoded)
	}
	cases := []struct {
		name       string
		categories string
		text       string
		redacted   string
		findings   []jsplugin.TransformFinding
	}{
		{
			name: "email", categories: `["email"]`,
			text:     "mail alice.smith+test@example.co.uk now",
			redacted: "mail [REDACTED] now",
			findings: []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: 1}},
		},
		{name: "not an email: asset names and bare hosts", categories: `["email"]`, text: "use icon@2x.png and user@localhost"},
		{
			name: "phone: mainland mobile, grouped, and E.164", categories: `["phone"]`,
			text:     "call 13812345678, 138 1234 5678 or +14155552671",
			redacted: "call [REDACTED], [REDACTED] or [REDACTED]",
			findings: []jsplugin.TransformFinding{{Rule: "phone", Category: "phone", Count: 3}},
		},
		{name: "not a phone: wrong prefix, sums and longer numbers", categories: `["phone"]`, text: "order 12812345678, 1+23456789, id 2024138123456789"},
		{
			name: "id card with a valid check code", categories: `["id_card"]`,
			text:     "身份证11010519491231002X，备用440306199003071232",
			redacted: "身份证[REDACTED]，备用[REDACTED]",
			findings: []jsplugin.TransformFinding{{Rule: "id_card", Category: "id_card", Count: 2}},
		},
		{name: "not an id card: bad check code", categories: `["id_card"]`, text: "身份证440306199003071233"},
		{
			name: "bank card passing Luhn, plain and grouped", categories: `["bank_card"]`,
			text:     "card 6222021234567890128 or 4111 1111 1111 1111",
			redacted: "card [REDACTED] or [REDACTED]",
			findings: []jsplugin.TransformFinding{{Rule: "bank_card", Category: "bank_card", Count: 2}},
		},
		{name: "not a bank card: Luhn fails or a timestamp", categories: `["bank_card"]`, text: "card 4111111111111112 at 1730000000000"},
		{
			name: "api keys and bearer tokens", categories: `["api_key"]`,
			text:     "key sk-proj-abc123DEF456ghi789JKL0 and Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOjF9.abc123",
			redacted: "key [REDACTED] and Authorization: Bearer [REDACTED]",
			findings: []jsplugin.TransformFinding{{Rule: "api_key", Category: "api_key", Count: 2}},
		},
		{name: "not an api key: prose", categories: `["api_key"]`, text: "sk-learn-is-a-python-library-name, Bearer of bad news"},
		{
			name: "ipv4", categories: `["ipv4"]`,
			text:     "server 192.168.1.20 is down",
			redacted: "server [REDACTED] is down",
			findings: []jsplugin.TransformFinding{{Rule: "ipv4", Category: "ipv4", Count: 1}},
		},
		{name: "not an ipv4: versions and loopback", categories: `["ipv4"]`, text: "version 1.2.3.4.5, v10.0.0.1, 127.0.0.1, 0.0.0.0"},
		{
			name: "an email is replaced whole before the phone rule", categories: `["email", "phone"]`,
			text:     "qq 13812345678@qq.com",
			redacted: "qq [REDACTED]",
			findings: []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: 1}},
		},
		{
			name: "custom rules with their own and the default replacement", categories: `[]`,
			text:     "EMP-123456 filed TICKET-42 and ticket-7",
			redacted: "[EMPLOYEE] filed [REDACTED] and [REDACTED]",
			findings: []jsplugin.TransformFinding{
				{Rule: "employee", Category: "custom", Count: 1},
				{Rule: "ticket", Category: "custom", Count: 2},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config := `{"categories": ` + tc.categories + `, "rules": [
				{"id": "employee", "pattern": "EMP-\\d{6}", "replacement": "[EMPLOYEE]"},
				{"id": "ticket", "pattern": "(?i)ticket-\\d+"}
			]}`
			body := chat(tc.text)
			result := runRequestPlugin(t, "request-redact", "ingress", config, jsplugin.TransformRequest{Body: json.RawMessage(body)})
			require.Equal(t, "continue", result.Action)
			assert.Equal(t, tc.findings, result.Findings)
			patched, _ := applyEffects(t, body, result)
			expected := tc.text
			if tc.redacted != "" {
				expected = tc.redacted
			}
			assert.JSONEq(t, chat(expected), patched)
		})
	}

	t.Run("replaces only text values, in every format", func(t *testing.T) {
		body := `{
			"model": "a@example.com",
			"system": [{"type": "text", "text": "owner a@example.com"}],
			"messages": [
				{"role": "user", "content": [
					{"type": "image_url", "image_url": {"url": "[media:0]"}},
					{"type": "tool_result", "tool_use_id": "t1", "content": "call 13812345678"}
				]}
			],
			"input": [{"role": "user", "content": [{"type": "input_text", "text": "b@example.com"}]}, {"type": "function_call_output", "call_id": "c1", "output": "c@example.com"}],
			"contents": [{"parts": [{"text": "d@example.com"}, {"inline_data": {"mime_type": "image/png", "data": "[media:1]"}}, {"executableCode": {"language": "PYTHON", "code": "f@example.com"}}, {"codeExecutionResult": {"output": "g@example.com"}}]}],
			"systemInstruction": {"parts": [{"text": "13812345678"}]}
		}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{}`, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, []jsplugin.TransformFinding{
			{Rule: "email", Category: "email", Count: 6},
			{Rule: "phone", Category: "phone", Count: 2},
		}, result.Findings)
		patched, _ := applyEffects(t, body, result)
		assert.JSONEq(t, `{
			"model": "a@example.com",
			"system": [{"type": "text", "text": "owner [REDACTED]"}],
			"messages": [
				{"role": "user", "content": [
					{"type": "image_url", "image_url": {"url": "[media:0]"}},
					{"type": "tool_result", "tool_use_id": "t1", "content": "call [REDACTED]"}
				]}
			],
			"input": [{"role": "user", "content": [{"type": "input_text", "text": "[REDACTED]"}]}, {"type": "function_call_output", "call_id": "c1", "output": "[REDACTED]"}],
			"contents": [{"parts": [{"text": "[REDACTED]"}, {"inline_data": {"mime_type": "image/png", "data": "[media:1]"}}, {"executableCode": {"language": "PYTHON", "code": "[REDACTED]"}}, {"codeExecutionResult": {"output": "[REDACTED]"}}]}],
			"systemInstruction": {"parts": [{"text": "[REDACTED]"}]}
		}`, patched)
	})

	t.Run("redacts rerank and search request fields", func(t *testing.T) {
		body := `{
				"query": "queryer@example.com",
				"documents": ["doc@example.com", {"text": "nested@example.com"}],
				"ori_question": "question@example.com",
				"url": "https://example.com/?contact=url@example.com",
			"commands": {"search_query": [{"q": "search@example.com", "recency": 1}]},
				"prompt": {"text": "prompt@example.com"},
				"metadata": {"contact": "metadata@example.com"},
				"tools": [{"function": {"description": "tool@example.com"}}]
			}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{}`, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: 9}}, result.Findings)
		patched, _ := applyEffects(t, body, result)
		assert.JSONEq(t, `{
				"query": "[REDACTED]",
				"documents": ["[REDACTED]", {"text": "[REDACTED]"}],
				"ori_question": "[REDACTED]",
				"url": "https://example.com/?contact=[REDACTED]",
				"commands": {"search_query": [{"q": "[REDACTED]", "recency": 1}]},
				"prompt": {"text": "[REDACTED]"},
				"metadata": {"contact": "[REDACTED]"},
				"tools": [{"function": {"description": "[REDACTED]"}}]
			}`, patched)
	})

	t.Run("redacts text in Gemini embedding requests", func(t *testing.T) {
		for _, tc := range []struct {
			name, body, path string
		}{
			{"single embedding", `{"content":{"parts":[{"text":"alice@example.com"}]}}`, "/v1beta/models/e:embedContent"},
			{"batch embedding", `{"requests":[{"model":"models/e","content":{"parts":[{"text":"alice@example.com"}]}}]}`, "/v1beta/models/e:batchEmbedContents"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				result := dryRunBuiltInAs(t, "request-redact", "gemini", tc.path, map[string]any{"categories": []string{"email"}}, tc.body)
				require.Nil(t, result.Rejected)
				textPath := "content.parts.0.text"
				if tc.name == "batch embedding" {
					textPath = "requests.0.content.parts.0.text"
				}
				assert.Equal(t, "[REDACTED]", gjson.GetBytes(result.Body, textPath).Str)
			})
		}
	})

	t.Run("redacts text in unknown Claude tool-result blocks", func(t *testing.T) {
		body := `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-1","content":[{"type":"search_result","title":"alice@example.com","content":"result"}]}]}]}`
		result := dryRunBuiltInAs(t, "request-redact", "claude", "/v1/messages", map[string]any{"categories": []string{"email"}}, body)
		require.Nil(t, result.Rejected)
		assert.Equal(t, "[REDACTED]", gjson.GetBytes(result.Body, "messages.0.content.0.content.0.title").Str)

		typeMatch := runRequestPlugin(t, "request-redact", "ingress", `{"categories":[],"rules":[{"pattern":"search_result"}]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "continue", typeMatch.Action, "protocol type labels are not text to redact")
		assert.JSONEq(t, `[]`, string(typeMatch.Effects))
	})

	t.Run("redacts audio reference text", func(t *testing.T) {
		body := `{"input":"hello","ref_text":"alice@example.com"}`
		result := dryRunBuiltInAs(t, "request-redact", "openai_audio", "/v1/audio/speech", map[string]any{"categories": []string{"email"}}, body)
		require.Nil(t, result.Rejected)
		assert.Equal(t, "[REDACTED]", gjson.GetBytes(result.Body, "ref_text").Str)
	})

	t.Run("redacts task negativePrompt alias", func(t *testing.T) {
		body := `{"input":{"negativePrompt":"negative@example.com"}}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: 1}}, result.Findings)
		patched, _ := applyEffects(t, body, result)
		assert.JSONEq(t, `{"input":{"negativePrompt":"[REDACTED]"}}`, patched)

		filter := `{"rules":[{"pattern":"deny this phrase"}]}`
		result = runRequestPlugin(t, "request-filter", "ingress", filter, jsplugin.TransformRequest{Body: json.RawMessage(`{"input":{"negativePrompt":"Deny this phrase"}}`)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "rule-1", result.RuleID)

	})

	t.Run("folds many redactions with escaped and prototype-sensitive keys", func(t *testing.T) {
		metadata := make(map[string]any, 514)
		for index := range 513 {
			metadata[fmt.Sprintf("contact/%03d~", index)] = "person@example.com"
		}
		metadata["__proto__"] = "prototype@example.com"
		bodyBytes, err := common.Marshal(map[string]any{"metadata": metadata})
		require.NoError(t, err)
		body := string(bodyBytes)
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`, jsplugin.TransformRequest{Body: json.RawMessage(bodyBytes)})
		require.Equal(t, "continue", result.Action)
		patched, _ := applyEffects(t, body, result)
		var values map[string]map[string]string
		require.NoError(t, common.Unmarshal([]byte(patched), &values))
		require.Len(t, values["metadata"], 514)
		for key, value := range values["metadata"] {
			assert.Equal(t, "[REDACTED]", value, key)
		}

		items := make([]any, 514)
		mediaRef := "[media:0:0123456789abcdef0123456789abcdef]"
		for index := range items {
			items[index] = map[string]any{"contact": "person@example.com"}
		}
		items[256] = mediaRef
		bodyWithMedia, err := common.Marshal(map[string]any{"metadata": map[string]any{"items": items}})
		require.NoError(t, err)
		media := requestPluginTestMedia{attachment: jsplugin.Attachment{Ref: mediaRef, Kind: "image", Mime: "image/png"}}
		result = runRequestPluginWithMedia(t, "request-redact", "ingress", `{"categories":["email"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(bodyWithMedia)}, media)
		require.Equal(t, "continue", result.Action)
		patched, _ = applyEffects(t, string(bodyWithMedia), result)
		var mediaValues struct {
			Metadata struct {
				Items []any `json:"items"`
			} `json:"metadata"`
		}
		require.NoError(t, common.Unmarshal([]byte(patched), &mediaValues))
		require.Len(t, mediaValues.Metadata.Items, len(items))
		assert.Equal(t, mediaRef, mediaValues.Metadata.Items[256], "folding preserves the opaque attachment reference")
		for index, item := range mediaValues.Metadata.Items {
			if index == 256 {
				continue
			}
			assert.Equal(t, map[string]any{"contact": "[REDACTED]"}, item, index)
		}
	})

	t.Run("redacts text in tool arguments and results", func(t *testing.T) {
		body := `{
				"model": "gpt-test",
				"messages": [{
					"content": [{"type": "tool_use", "input": {"email": "a@example.com"}}],
					"tool_calls": [{"function": {"arguments": "{\"email\":\"b@example.com\"}"}}]
				}],
				"input": [
					{"type": "function_call", "arguments": "{\"email\":\"c@example.com\"}"},
					{"type": "custom_tool_call_output", "output": "d@example.com"},
					{"type": "local_shell_call_output", "output": "{\"email\":\"e@example.com\"}"}
				],
				"contents": [{"parts": [
					{"functionCall": {"args": {"email": "d@example.com"}}},
					{"functionResponse": {"response": {"email": "e@example.com"}}}
				]}]
			}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{}`, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: 7}}, result.Findings)
		patched, _ := applyEffects(t, body, result)
		assert.JSONEq(t, `{
				"model": "gpt-test",
				"messages": [{
					"content": [{"type": "tool_use", "input": {"email": "[REDACTED]"}}],
					"tool_calls": [{"function": {"arguments": "{\"email\":\"[REDACTED]\"}"}}]
				}],
				"input": [
					{"type": "function_call", "arguments": "{\"email\":\"[REDACTED]\"}"},
					{"type": "custom_tool_call_output", "output": "[REDACTED]"},
					{"type": "local_shell_call_output", "output": "{\"email\":\"[REDACTED]\"}"}
				],
				"contents": [{"parts": [
					{"functionCall": {"args": {"email": "[REDACTED]"}}},
					{"functionResponse": {"response": {"email": "[REDACTED]"}}}
				]}]
			}`, patched)
	})

	t.Run("keeps JSON tool arguments valid with quoted replacements", func(t *testing.T) {
		body := `{"input": [{"type": "function_call", "arguments": "{\"email\":\"f@example.com\"}"}]}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories": ["email"], "replacement": "\"hidden\""}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		patched, _ := applyEffects(t, body, result)
		arguments := gjson.Get(patched, "input.0.arguments").Str
		var values map[string]string
		require.NoError(t, common.Unmarshal([]byte(arguments), &values))
		assert.Equal(t, `"hidden"`, values["email"])
	})

	t.Run("redacts serialized JSON without rounding numbers or merging duplicate keys", func(t *testing.T) {
		body := `{"input":[{"type":"function_call","arguments":"{\"large\":9007199254740993,\"email\":\"first@example.com\",\"email\":\"second@example.com\"}"}]}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		require.Equal(t, "continue", result.Action)
		arguments := gjson.GetBytes(result.Effects, "0.changes.0.value").Str
		assert.Equal(t, `{"large":9007199254740993,"email":"[REDACTED]","email":"[REDACTED]"}`, arguments)
		patched, _ := applyEffects(t, body, result)
		assert.Equal(t, `{"large":9007199254740993,"email":"[REDACTED]","email":"[REDACTED]"}`, gjson.Get(patched, "input.0.arguments").Str)
	})
	t.Run("fails closed on serialized tool JSON nested too deeply to inspect", func(t *testing.T) {
		nested := strings.Repeat("[", 130) + `"alice@example.com"` + strings.Repeat("]", 130)
		bodyBytes, err := common.Marshal(map[string]any{"input": []any{map[string]any{"type": "function_call_output", "output": nested}}})
		require.NoError(t, err)
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`, jsplugin.TransformRequest{Body: bodyBytes})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "sensitive_content", result.Code)
		assert.Equal(t, "serialized_json_unchecked", result.RuleID)
	})
	t.Run("fails closed on malformed serialized JSON with escaped sensitive text", func(t *testing.T) {
		body := `{"input":[{"type":"function_call_output","output":"{\"email\":\"alice\\u0040example.com\",}"}]}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "serialized_json_unchecked", result.RuleID)
	})
	t.Run("unreadable serialized JSON follows the unreadable policy", func(t *testing.T) {
		nested := strings.Repeat("[", 130) + `"alice@example.com"` + strings.Repeat("]", 130)
		bodyBytes, err := common.Marshal(map[string]any{
			"input": []any{map[string]any{"type": "function_call_output", "output": nested}},
		})
		require.NoError(t, err)
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`,
			jsplugin.TransformRequest{Body: bodyBytes})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "serialized_json_unchecked", result.RuleID)

		result = runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"],"unreadable":"allow"}`,
			jsplugin.TransformRequest{Body: bodyBytes})
		assert.Equal(t, "continue", result.Action)
		assert.JSONEq(t, `[]`, string(result.Effects))
	})
	t.Run("sensitive JSON keys and numbers follow the unrewritable policy", func(t *testing.T) {
		bodyBytes, err := common.Marshal(map[string]any{
			"input": []any{map[string]any{"type": "function_call_output", "output": `{"phone":13812345678}`}},
		})
		require.NoError(t, err)
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["phone"]}`,
			jsplugin.TransformRequest{Body: bodyBytes})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "phone", result.RuleID)

		result = runRequestPlugin(t, "request-redact", "ingress", `{"categories":["phone"],"unrewritable":"allow","verify":false}`,
			jsplugin.TransformRequest{Body: bodyBytes})
		require.Equal(t, "continue", result.Action)
		assert.JSONEq(t, `[]`, string(result.Effects))
		assert.Equal(t, []jsplugin.TransformFinding{{Rule: "phone", Category: "phone", Count: 1}}, result.Findings)
	})
	t.Run("a saved finalCheck off config keeps its old behavior", func(t *testing.T) {
		plugin, found := jsplugin.DefaultRegistry.Generation().Get("request-redact")
		require.True(t, found)
		legacy := json.RawMessage(`{"categories":["email"],"finalCheck":"off"}`)
		nested := strings.Repeat("[", 130) + `"alice@example.com"` + strings.Repeat("]", 130)
		bodyBytes, err := common.Marshal(map[string]any{
			"input": []any{map[string]any{"type": "function_call_output", "output": nested}},
		})
		require.NoError(t, err)
		result, err := plugin.CallTransform(t.Context(), jsplugin.TransformContext{
			Stage: "ingress", Format: "openai_responses", Path: "/v1/responses", Model: "gpt-test", UpstreamModel: "gpt-test", Group: "default",
			Instance: jsplugin.TransformInstance{ID: "rp_test0001", Name: "test"},
			Config:   legacy,
		}, jsplugin.TransformRequest{Body: bodyBytes})
		require.NoError(t, err)
		assert.Equal(t, "continue", result.Action)
		egress, err := plugin.CallTransform(t.Context(), jsplugin.TransformContext{
			Stage: "egress", Format: "openai", Path: "/v1/chat/completions", Model: "gpt-test", UpstreamModel: "gpt-test", Group: "default",
			Instance: jsplugin.TransformInstance{ID: "rp_test0001", Name: "test"},
			Config:   legacy,
		}, jsplugin.TransformRequest{Body: json.RawMessage(`{"messages":[{"role":"user","content":"call 13812345678"}]}`)})
		require.NoError(t, err)
		assert.Equal(t, "continue", egress.Action)
	})
	t.Run("treats ordinary bracketed tool output as text", func(t *testing.T) {
		body := `{"input":[{"type":"function_call_output","output":"[DEBUG] ready"}]}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{}`, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "continue", result.Action)
	})
	t.Run("fails closed on sensitive JSON keys and numeric values", func(t *testing.T) {
		for _, tc := range []struct {
			config, arguments, rule string
		}{
			{`{"categories":["email"]}`, `{"alice@example.com":"safe"}`, "email"},
			{`{"categories":["phone"]}`, `{"phone":13812345678}`, "phone"},
			{`{"categories":["bank_card"]}`, `{"card":4111111111111111}`, "bank_card"},
		} {
			bodyBytes, err := common.Marshal(map[string]any{"input": []any{map[string]any{"type": "function_call_output", "output": tc.arguments}}})
			require.NoError(t, err)
			result := runRequestPlugin(t, "request-redact", "ingress", tc.config, jsplugin.TransformRequest{Body: bodyBytes})
			assert.Equal(t, "reject", result.Action, tc.arguments)
			assert.Equal(t, tc.rule, result.RuleID, tc.arguments)
		}
	})
	t.Run("redacts legacy chat function call arguments", func(t *testing.T) {
		body := `{"messages":[{"role":"assistant","function_call":{"name":"lookup","arguments":"{\"email\":\"alice@example.com\"}"}}]}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		require.Equal(t, "continue", result.Action)
		patched, _ := applyEffects(t, body, result)
		assert.Equal(t, `{"email":"[REDACTED]"}`, gjson.Get(patched, "messages.0.function_call.arguments").Str)
	})
	t.Run("redacts replayed Responses reasoning and refusal text", func(t *testing.T) {
		body := `{"input":[{"type":"reasoning","summary":[{"type":"summary_text","text":"alice@example.com"}]},{"type":"refusal","refusal":"also alice@example.com"}]}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		require.Equal(t, "continue", result.Action)
		patched, _ := applyEffects(t, body, result)
		assert.Equal(t, "[REDACTED]", gjson.Get(patched, "input.0.summary.0.text").Str)
		assert.Equal(t, "also [REDACTED]", gjson.Get(patched, "input.1.refusal").Str)
	})

	t.Run("saving compiles every custom rule", func(t *testing.T) {
		plugin, found := jsplugin.DefaultRegistry.Generation().Get("request-redact")
		require.True(t, found)
		_, err := plugin.ValidateConfig(json.RawMessage(`{"rules": [{"id": "employee", "pattern": "(?i)emp-\\d{6}"}]}`))
		require.NoError(t, err)
		_, err = plugin.ValidateConfig(json.RawMessage(`{"rules": [{"id": "employee", "pattern": "EMP-\\d{6}"}, {"id": "r3", "pattern": "[unclosed"}]}`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `Rule "r3" has an invalid regular expression`)
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"pattern":"a+b"}]}`))
		require.ErrorContains(t, err, "stream-safe regular expression")
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"pattern":"a{300}b"}]}`))
		require.NoError(t, err)
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"pattern":"EMP-\\d{6}"}]}`))
		require.NoError(t, err)
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"pattern":"(?:ab|c){4000}"}]}`))
		require.NoError(t, err, "bounded quantifiers use the pattern's maximum match window")
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"rules":[{"pattern":"a{8193}"}]}`))
		require.ErrorContains(t, err, "8192-character stream window")
		_, err = plugin.ValidateConfig(json.RawMessage(`{"replacement":"[media:0]"}`))
		require.ErrorContains(t, err, "must not contain a media reference")
		_, err = plugin.ValidateConfig(json.RawMessage(`{"categories":[],"rules":[{"pattern":"x","replacement":"prefix [media:2:0123456789abcdef0123456789abcdef]"}]}`))
		require.ErrorContains(t, err, "must not contain a media reference")
	})

	t.Run("a custom rule without an id is named by its position", func(t *testing.T) {
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories": [], "rules": [{"pattern": "EMP-\\d{6}"}]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(chat("EMP-123456"))})
		assert.Equal(t, []jsplugin.TransformFinding{{Rule: "rule-1", Category: "custom", Count: 1}}, result.Findings)
	})

	t.Run("a clean request gets no effects", func(t *testing.T) {
		result := runRequestPlugin(t, "request-redact", "ingress", `{}`, jsplugin.TransformRequest{Body: json.RawMessage(chat("hello"))})
		assert.Equal(t, "continue", result.Action)
		assert.JSONEq(t, `[]`, string(result.Effects))
		assert.Empty(t, result.Findings)
	})

	t.Run("only valid host media references are skipped as inline media", func(t *testing.T) {
		plainRef := `[media:0]`
		collisionSafeRef := `[media:0:0123456789abcdef0123456789abcdef]`
		for _, ref := range []string{plainRef, collisionSafeRef} {
			result := runRequestPlugin(t, "request-redact", "ingress", `{"rules":[{"pattern":"media:0"}]}`,
				jsplugin.TransformRequest{Body: json.RawMessage(`{"messages":[{"role":"user","content":"` + ref + `"}]}`)})
			assert.Equal(t, "continue", result.Action, ref)
			assert.Empty(t, result.Findings, ref)
		}

		body := `{"messages":[{"role":"user","content":"[media:4111111111111111]"}]}`
		result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["bank_card"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "continue", result.Action)
		assert.Equal(t, []jsplugin.TransformFinding{{Rule: "bank_card", Category: "bank_card", Count: 1}}, result.Findings)
		patched, _ := applyEffects(t, body, result)
		assert.Equal(t, "[media:[REDACTED]]", gjson.Get(patched, "messages.0.content").Str)
	})

	egress := []struct {
		name   string
		config string
		text   string
		ruleID string
	}{
		{"sensitive text brought back is rejected", `{}`, "call [REDACTED] or 13812345678", "phone"},
		{"a custom rule is checked too", `{"rules": [{"id": "employee", "pattern": "EMP-\\d{6}"}]}`, "EMP-123456", "employee"},
		{"redacted text passes", `{}`, "call [REDACTED]", ""},
		{"the final check can be off", `{"verify": false}`, "call 13812345678", ""},
	}
	for _, tc := range egress {
		t.Run("egress: "+tc.name, func(t *testing.T) {
			result := runRequestPlugin(t, "request-redact", "egress", tc.config, jsplugin.TransformRequest{Body: json.RawMessage(chat(tc.text))})
			if tc.ruleID == "" {
				assert.Equal(t, "continue", result.Action)
				return
			}
			assert.Equal(t, "reject", result.Action)
			assert.Equal(t, "sensitive_content", result.Code)
			assert.Equal(t, tc.ruleID, result.RuleID)
		})
	}

	t.Run("egress checks values decoded from serialized tool JSON", func(t *testing.T) {
		body := `{"input":[{"type":"function_call_output","output":"{\"email\":\"alice\\u0040example.com\"}"}]}`
		result := runRequestPlugin(t, "request-redact", "egress", `{"categories":["email"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "sensitive_content", result.Code)
		assert.Equal(t, "email", result.RuleID)
	})
	t.Run("saving rejects replacements that match an active rule", func(t *testing.T) {
		plugin, found := jsplugin.DefaultRegistry.Generation().Get("request-redact")
		require.True(t, found)
		for _, tc := range []struct {
			name, config, message string
		}{
			{"default replacement", `{"categories":["email"],"replacement":"alice@example.com"}`, `Replacement text matches rule "email"`},
			{"rule replacement", `{"categories":["email"],"rules":[{"pattern":"safe","replacement":"alice@example.com"}]}`, `Replacement for rule "rule-1" matches rule "email"`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := plugin.ValidateConfig(json.RawMessage(tc.config))
				require.ErrorContains(t, err, tc.message)
			})
		}
	})
	t.Run("egress rejects a matching value that a rejected replacement left", func(t *testing.T) {
		body := `{"input":[{"type":"function_call_output","output":"{\"email\":\"alice@example.com\"}"}]}`
		result := runRequestPlugin(t, "request-redact", "egress", `{"categories":["email"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "email", result.RuleID)
	})
	t.Run("egress rejects numeric personal data in serialized tool output", func(t *testing.T) {
		body := `{"input":[{"type":"function_call_output","output":"{\"phone\":13812345678}"}]}`
		result := runRequestPlugin(t, "request-redact", "egress", `{"categories":["phone"]}`,
			jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "phone", result.RuleID)
	})
	t.Run("a sensitive replacement cannot turn a media reference into an invalid patch", func(t *testing.T) {
		for _, body := range []string{
			`{"messages":[{"role":"user","content":"mail alice@example.com [media:0]"}]}`,
			`{"input":[{"type":"function_call_output","output":"{\"email\":\"alice@example.com\",\"ref\":\"[media:0]\"}"}]}`,
		} {
			result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`,
				jsplugin.TransformRequest{Body: json.RawMessage(body)})
			assert.Equal(t, "reject", result.Action, body)
			assert.Equal(t, "sensitive_content", result.Code, body)

			result = runRequestPlugin(t, "request-redact", "ingress",
				`{"categories":["email"],"unreadable":"allow","unrewritable":"allow","verify":false}`,
				jsplugin.TransformRequest{Body: json.RawMessage(body)})
			assert.Equal(t, "continue", result.Action, body)
			assert.JSONEq(t, `[]`, string(result.Effects), body)
		}
	})
	t.Run("ingress rejects a match left after replacement even when the config was valid", func(t *testing.T) {
		// Neither replacement matches a rule on its own; adjacent replacements
		// form the text the earlier rule looks for.
		config := `{"categories":[],"rules":[{"id":"bb","pattern":"bb"},{"id":"a","pattern":"a","replacement":"b"}]}`
		result := runRequestPlugin(t, "request-redact", "ingress", config,
			jsplugin.TransformRequest{Body: json.RawMessage(`{"messages":[{"role":"user","content":"aa"}]}`)})
		assert.Equal(t, "reject", result.Action)
		assert.Equal(t, "sensitive_content", result.Code)
		assert.Equal(t, "bb", result.RuleID)
	})
}

func TestParamOverridePlugin(t *testing.T) {
	const body = `{"model": "gpt-test", "temperature": 1, "metadata": {"user": "u1"}, "messages": [
		{"role": "user", "content": [{"type": "text", "text": "what is this"}, {"type": "image_url", "image_url": {"url": "[media:0]"}}]}
	]}`

	t.Run("returns one param.override effect", func(t *testing.T) {
		result := runRequestPlugin(t, "param-override", "outbound", `{"override": {"top_p": 0.5}}`, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		require.Equal(t, "continue", result.Action)
		effects, err := requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectParamOverride)
		require.NoError(t, err)
		require.Len(t, effects, 1)
		assert.JSONEq(t, `{"top_p":0.5}`, string(effects[0].ParamOverride))
	})

	cases := []struct {
		name     string
		override string
		body     string
		header   map[string]string
	}{
		{
			name:     "set under a condition and delete",
			override: `{"operations": [{"path": "temperature", "mode": "set", "value": 0.2, "conditions": [{"path": "model", "mode": "prefix", "value": "gpt-"}]}, {"path": "metadata", "mode": "delete"}]}`,
			body:     `{"model": "gpt-test", "temperature": 0.2, "messages": [{"role": "user", "content": [{"type": "text", "text": "what is this"}, {"type": "image_url", "image_url": {"url": "[media:0]"}}]}]}`,
		},
		{
			name:     "a condition that does not hold changes nothing",
			override: `{"operations": [{"path": "temperature", "mode": "set", "value": 0.2, "conditions": [{"path": "model", "mode": "prefix", "value": "claude-"}]}]}`,
			body:     body,
		},
		{
			name:     "prepend a message beside an image",
			override: `{"operations": [{"path": "messages", "mode": "prepend", "value": [{"role": "system", "content": "Be brief"}]}]}`,
			body:     `{"model": "gpt-test", "temperature": 1, "metadata": {"user": "u1"}, "messages": [{"role": "system", "content": "Be brief"}, {"role": "user", "content": [{"type": "text", "text": "what is this"}, {"type": "image_url", "image_url": {"url": "[media:0]"}}]}]}`,
		},
		{
			name:     "legacy key-value shape",
			override: `{"top_p": 0.5}`,
			body:     `{"model": "gpt-test", "temperature": 1, "top_p": 0.5, "metadata": {"user": "u1"}, "messages": [{"role": "user", "content": [{"type": "text", "text": "what is this"}, {"type": "image_url", "image_url": {"url": "[media:0]"}}]}]}`,
		},
		{
			name:     "header change",
			override: `{"operations": [{"path": "X-Request-Source", "mode": "set_header", "value": "new-api"}]}`,
			body:     body,
			header:   map[string]string{"X-Request-Source": "new-api"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := dryRunBuiltInRaw(t, "param-override", "openai", "/v1/chat/completions", "gpt-test",
				`{"override": `+tc.override+`}`, body)
			require.Nil(t, result.Failed)
			require.Nil(t, result.Rejected)
			assert.JSONEq(t, tc.body, string(result.Body))
			if tc.header == nil {
				assert.Empty(t, result.Headers.Set)
			} else {
				assert.Equal(t, tc.header, result.Headers.Set)
			}
			assert.Empty(t, result.Headers.Remove)
		})
	}

	rejects := []struct {
		name     string
		override string
		code     string
		message  string
	}{
		{"return_error with its code", `{"operations": [{"mode": "return_error", "value": {"message": "Model not allowed", "code": "Model_Blocked"}}]}`, "model_blocked", "Model not allowed"},
		{"return_error with the default code", `{"operations": [{"mode": "return_error", "value": "Not allowed"}]}`, "invalid_request", "Not allowed"},
		{"a code the result cannot carry", `{"operations": [{"mode": "return_error", "value": {"message": "No", "code": "blocked by policy!"}}]}`, "param_override", "No"},
	}
	for _, tc := range rejects {
		t.Run(tc.name, func(t *testing.T) {
			result := dryRunBuiltInRaw(t, "param-override", "openai", "/v1/chat/completions", "gpt-test",
				`{"override": `+tc.override+`}`, body)
			require.Nil(t, result.Failed)
			require.NotNil(t, result.Rejected)
			assert.Equal(t, tc.code, result.Rejected.Code)
			assert.Equal(t, tc.message, result.Rejected.Message)
		})
	}

	t.Run("an empty override does nothing", func(t *testing.T) {
		result := runRequestPlugin(t, "param-override", "outbound", `{}`, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "continue", result.Action)
		assert.Nil(t, result.Effects)
	})
	t.Run("saving rejects an override that is not an object", func(t *testing.T) {
		plugin, found := jsplugin.DefaultRegistry.Generation().Get("param-override")
		require.True(t, found)
		_, err := plugin.ValidateConfig(json.RawMessage(`{"override":[]}`))
		require.Error(t, err)
	})
	t.Run("applies more than 512 changes without rewriting media", func(t *testing.T) {
		metadata := make(map[string]any, 600)
		operations := make([]any, 0, 600)
		for index := range 600 {
			key := fmt.Sprintf("field_%03d", index)
			metadata[key] = "before"
			operations = append(operations, map[string]any{
				"path":  "metadata." + key,
				"mode":  "set",
				"value": "after",
			})
		}
		bodyValue := map[string]any{
			"model":    "gpt-test",
			"metadata": metadata,
			"messages": []any{map[string]any{"role": "user", "content": []any{"[media:0]"}}},
		}
		bodyBytes, err := common.Marshal(bodyValue)
		require.NoError(t, err)
		overrideBytes, err := common.Marshal(map[string]any{"operations": operations})
		require.NoError(t, err)
		result := dryRunBuiltInRaw(t, "param-override", "openai", "/v1/chat/completions", "gpt-test",
			`{"override": `+string(overrideBytes)+`}`, string(bodyBytes))
		require.Nil(t, result.Failed)
		require.Nil(t, result.Rejected)
		assert.Equal(t, "before", gjson.GetBytes(bodyBytes, "metadata.field_000").Str)
		assert.Equal(t, "after", gjson.GetBytes(result.Body, "metadata.field_599").Str)
		assert.Equal(t, "[media:0]", gjson.GetBytes(result.Body, "messages.0.content.0").Str)
	})
	t.Run("preserves large integers while applying many changes", func(t *testing.T) {
		metadata := make(map[string]any, 602)
		operations := make([]any, 0, 600)
		metadata["large"] = json.Number("9007199254740993")
		for index := range 600 {
			key := fmt.Sprintf("field_%03d", index)
			metadata[key] = "before"
			operations = append(operations, map[string]any{"path": "metadata." + key, "mode": "set", "value": "after"})
		}
		bodyBytes, err := common.Marshal(map[string]any{"model": "gpt-test", "metadata": metadata})
		require.NoError(t, err)
		overrideBytes, err := common.Marshal(map[string]any{"operations": operations})
		require.NoError(t, err)
		result := dryRunBuiltInRaw(t, "param-override", "openai", "/v1/chat/completions", "gpt-test",
			`{"override": `+string(overrideBytes)+`}`, string(bodyBytes))
		require.Nil(t, result.Failed)
		require.Nil(t, result.Rejected)
		assert.Contains(t, string(result.Body), `"large":9007199254740993`)
		assert.Equal(t, "after", gjson.GetBytes(result.Body, "metadata.field_599").Str)
	})
	t.Run("bounds the combined header patch count", func(t *testing.T) {
		for _, count := range []int{64, 65} {
			operations := make([]any, count)
			for index := range operations {
				operations[index] = map[string]any{
					"path":  fmt.Sprintf("X-Plugin-Test-%02d", index),
					"mode":  "set_header",
					"value": "ok",
				}
			}
			overrideBytes, err := common.Marshal(map[string]any{"operations": operations})
			require.NoError(t, err)
			result := dryRunBuiltInRaw(t, "param-override", "openai", "/v1/chat/completions", "gpt-test",
				`{"override": `+string(overrideBytes)+`}`, `{"model":"gpt-test"}`)
			require.Nil(t, result.Failed)
			if count == 64 {
				require.Nil(t, result.Rejected)
				assert.Len(t, result.Headers.Set, 64)
				continue
			}
			require.NotNil(t, result.Rejected)
			assert.Equal(t, "param_override_too_many_headers", result.Rejected.Code)
		}
	})

	t.Run("rejects an override that injects a media placeholder", func(t *testing.T) {
		result := dryRunBuiltInRaw(t, "param-override", "openai", "/v1/chat/completions", "gpt-test",
			`{"override":{"image":"[media:0]"}}`, `{"model":"gpt-test"}`)
		require.Nil(t, result.Failed)
		require.NotNil(t, result.Rejected)
		assert.Equal(t, "param_override_media_reference", result.Rejected.Code)
	})
}

func TestAutoReasoningPlugin(t *testing.T) {
	const rules = `[
		{"minTools": 1, "effort": "high"},
		{"minTotalChars": 2000, "minMessages": 3, "effort": "medium"},
		{"images": "with", "effort": "low"},
		{"minLastUserChars": 500, "effort": "xhigh"}
	]`
	cases := []struct {
		name     string
		config   string
		summary  jsplugin.TransformSummary
		effort   string
		override bool
	}{
		{"the first matching rule wins", `{"rules": ` + rules + `}`, jsplugin.TransformSummary{ToolCount: 2, MessageCount: 5, TotalTextLength: 9000}, "high", false},
		{"every condition of a rule must hold", `{"rules": ` + rules + `}`, jsplugin.TransformSummary{MessageCount: 2, TotalTextLength: 9000, LastUserTextLength: 600}, "xhigh", false},
		{"a rule for images", `{"rules": ` + rules + `}`, jsplugin.TransformSummary{MessageCount: 1, HasImages: true}, "low", false},
		{"the default when no rule matches", `{"rules": ` + rules + `, "defaultEffort": "minimal"}`, jsplugin.TransformSummary{MessageCount: 1}, "minimal", false},
		{"no default leaves the request alone", `{"rules": ` + rules + `}`, jsplugin.TransformSummary{MessageCount: 1}, "", false},
		{"the request's own effort is kept", `{"rules": ` + rules + `}`, jsplugin.TransformSummary{ToolCount: 2, ReasoningEffort: "low"}, "", false},
		{"the request's own effort is replaced when asked", `{"rules": ` + rules + `, "overrideClient": true}`, jsplugin.TransformSummary{ToolCount: 2, ReasoningEffort: "low"}, "high", true},
		{"any image content leaves the rule open", `{"rules":[{"images":"any","effort":"low"}]}`, jsplugin.TransformSummary{HasImages: true}, "low", false},
		{"minimum does not replace client effort by itself", `{"minEffort":"high","rules":[{"effort":"low"}]}`, jsplugin.TransformSummary{ReasoningEffort: "low"}, "", false},
		{"the highest effort caps a rule", `{"rules": [{"effort": "max"}], "maxEffort": "high"}`, jsplugin.TransformSummary{}, "high", false},
		{"the lowest effort raises the default", `{"defaultEffort": "none", "minEffort": "low"}`, jsplugin.TransformSummary{}, "low", false},
		{"a rule can target requests without images", `{"rules":[{"images":"without","effort":"minimal"}]}`, jsplugin.TransformSummary{HasImages: false}, "minimal", false},
		{"a no-image rule skips requests with images", `{"rules":[{"images":"without","effort":"minimal"}]}`, jsplugin.TransformSummary{HasImages: true}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary := tc.summary
			result := runRequestPlugin(t, "auto-reasoning", "request", tc.config, jsplugin.TransformRequest{
				Body:    json.RawMessage(`{"model": "gpt-test", "messages": []}`),
				Summary: &summary,
			})
			require.Equal(t, "continue", result.Action)
			if tc.effort == "" {
				assert.Nil(t, result.Effects)
				return
			}
			effects, err := requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectReasoningSet)
			require.NoError(t, err)
			require.Len(t, effects, 1)
			assert.Equal(t, tc.effort, effects[0].Effort)
			assert.Equal(t, tc.override, effects[0].Override)
		})
	}

	t.Run("saved older image booleans still apply", func(t *testing.T) {
		plugin, found := jsplugin.DefaultRegistry.Generation().Get("auto-reasoning")
		require.True(t, found)
		summary := jsplugin.TransformSummary{HasImages: true}
		result, err := plugin.CallTransform(t.Context(), jsplugin.TransformContext{
			Stage: "request", Format: "openai", Path: "/v1/chat/completions", Model: "gpt-test", UpstreamModel: "gpt-test", Group: "default",
			Instance: jsplugin.TransformInstance{ID: "rp_test0001", Name: "test"},
			Config:   json.RawMessage(`{"rules":[{"hasImages":true,"effort":"low"}],"defaultEffort":""}`),
		}, jsplugin.TransformRequest{Body: json.RawMessage(`{}`), Summary: &summary})
		require.NoError(t, err)
		assert.Equal(t, "continue", result.Action)
		effects, err := requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectReasoningSet)
		require.NoError(t, err)
		require.Len(t, effects, 1)
		assert.Equal(t, "low", effects[0].Effort)

		noImages := jsplugin.TransformSummary{HasImages: false}
		result, err = plugin.CallTransform(t.Context(), jsplugin.TransformContext{
			Stage: "request", Format: "openai", Path: "/v1/chat/completions", Model: "gpt-test", UpstreamModel: "gpt-test", Group: "default",
			Instance: jsplugin.TransformInstance{ID: "rp_test0001", Name: "test"},
			Config:   json.RawMessage(`{"rules":[{"hasNoImages":true,"effort":"minimal"}],"defaultEffort":""}`),
		}, jsplugin.TransformRequest{Body: json.RawMessage(`{}`), Summary: &noImages})
		require.NoError(t, err)
		effects, err = requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectReasoningSet)
		require.NoError(t, err)
		require.Len(t, effects, 1)
		assert.Equal(t, "minimal", effects[0].Effort)

		summary = jsplugin.TransformSummary{HasImages: true}
		result, err = plugin.CallTransform(t.Context(), jsplugin.TransformContext{
			Stage: "request", Format: "openai", Path: "/v1/chat/completions", Model: "gpt-test", UpstreamModel: "gpt-test", Group: "default",
			Instance: jsplugin.TransformInstance{ID: "rp_test0001", Name: "test"},
			Config:   json.RawMessage(`{"rules":[{"hasNoImages":true,"effort":"minimal"}],"defaultEffort":""}`),
		}, jsplugin.TransformRequest{Body: json.RawMessage(`{}`), Summary: &summary})
		require.NoError(t, err)
		assert.Equal(t, "continue", result.Action)
		assert.Empty(t, result.Effects)
	})
}

func TestImageCompressPlugin(t *testing.T) {
	media := []jsplugin.TransformMedia{
		{Index: 0, Path: "/messages/0/content/1/image_url/url", MimeType: "image/png", Bytes: 600000, Width: 1000, Height: 1000},
		{Index: 1, Path: "/messages/0/content/2/image_url/url", MimeType: "image/jpeg", Bytes: 100000, Width: 4096, Height: 1000},
		{Index: 2, Path: "/messages/0/content/3/image_url/url", MimeType: "image/webp", Bytes: 100000, Width: 1024, Height: 768},
		{Index: 3, Path: "/messages/0/content/4/file/file_data", MimeType: "application/pdf", Bytes: 900000},
		{Index: 4, Path: "/messages/0/content/5/image_url/url", MimeType: "image/jpeg", Bytes: 900000, Width: 3000, Height: 2000},
		{Index: 5, Path: "/messages/0/content/6/image_url/url", MimeType: "image/gif", Bytes: 600000, Width: 800, Height: 600},
	}
	cases := []struct {
		name    string
		config  string
		effects []requestpatch.Effect
	}{
		{
			name:   "lossless by default: same-format PNG, no quality or resizing",
			config: `{}`,
			effects: []requestpatch.Effect{
				{Type: requestpatch.EffectMediaReencode, Media: 0, Format: "png"},
			},
		},
		{
			name:   "lossless qualifies PNG images by size only",
			config: `{"mode": "lossless", "minBytes": 50000, "maxSide": 512}`,
			effects: []requestpatch.Effect{
				{Type: requestpatch.EffectMediaReencode, Media: 0, Format: "png"},
			},
		},
		{
			name:   "lossy: large files and long sides",
			config: `{"mode": "lossy", "minBytes": 500000, "maxSide": 2048, "format": "jpeg", "quality": 80}`,
			effects: []requestpatch.Effect{
				{Type: requestpatch.EffectMediaReencode, Media: 0, Format: "jpeg", Quality: 80, MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 1, Format: "jpeg", Quality: 80, MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 4, Format: "jpeg", Quality: 80, MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 5, Format: "jpeg", Quality: 80, MaxSide: 2048},
			},
		},
		{
			name:   "lossy defaults",
			config: `{"mode": "lossy"}`,
			effects: []requestpatch.Effect{
				{Type: requestpatch.EffectMediaReencode, Media: 0, Format: "auto", Quality: 85, MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 1, Format: "auto", Quality: 85, MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 4, Format: "auto", Quality: 85, MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 5, Format: "auto", Quality: 85, MaxSide: 2048},
			},
		},
		{
			name:   "lossy PNG output omits JPEG quality",
			config: `{"mode":"lossy","format":"png","quality":70}`,
			effects: []requestpatch.Effect{
				{Type: requestpatch.EffectMediaReencode, Media: 0, Format: "png", MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 1, Format: "png", MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 4, Format: "png", MaxSide: 2048},
				{Type: requestpatch.EffectMediaReencode, Media: 5, Format: "png", MaxSide: 2048},
			},
		},
		{
			name:    "lossy with higher thresholds",
			config:  `{"mode": "lossy", "minBytes": 1000000, "maxSide": 4096}`,
			effects: []requestpatch.Effect{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := runRequestPlugin(t, "image-compress", "outbound", tc.config, jsplugin.TransformRequest{
				Body:  json.RawMessage(`{"model": "gpt-test", "messages": []}`),
				Media: media,
			})
			require.Equal(t, "continue", result.Action)
			effects, err := requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectMediaReencode)
			require.NoError(t, err)
			assert.Equal(t, tc.effects, effects)
		})
	}
}

func TestImageCompressEffectLimitAndThreshold(t *testing.T) {
	media := make([]jsplugin.TransformMedia, 34)
	for index := range media {
		media[index] = jsplugin.TransformMedia{Index: index, MimeType: "image/jpeg", Bytes: 100, Width: 2048, Height: 1024}
	}
	media[0].Bytes = 99
	result := runRequestPlugin(t, "image-compress", "outbound", `{"mode":"lossy","minBytes":100,"maxSide":2048}`,
		jsplugin.TransformRequest{Body: json.RawMessage(`{"model":"gpt-test"}`), Media: media})
	require.Equal(t, "continue", result.Action)
	effects, err := requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectMediaReencode)
	require.NoError(t, err)
	require.Len(t, effects, 32)
	assert.Equal(t, 1, effects[0].Media, "the image just below minBytes is skipped")
	assert.Equal(t, 32, effects[len(effects)-1].Media, "the 32-effect limit counts eligible images")
}

// runReplyHook validates config as the host does when an instance is saved
// and calls the reply hook of a built-in plugin on one output.
func runReplyHook(t *testing.T, key, config string, stream, final bool, text string) jsplugin.ReplyResult {
	return runReplyHookWithFormat(t, key, "openai", config, stream, final, text)
}

func runReplyHookWithFormat(t *testing.T, key, format, config string, stream, final bool, text string) jsplugin.ReplyResult {
	t.Helper()
	plugin, found := jsplugin.DefaultRegistry.Generation().Get(key)
	require.True(t, found, key)
	validated, err := plugin.ValidateConfig(json.RawMessage(config))
	require.NoError(t, err)
	ctx := jsplugin.WithFetcher(t.Context(), service.RequestPluginFetcher(plugin, validated))
	result, err := plugin.CallReply(ctx, jsplugin.TransformContext{
		Format:   format,
		Path:     "/v1/chat/completions",
		Model:    "gpt-test",
		Group:    "default",
		Instance: jsplugin.TransformInstance{ID: "rp_test0001", Name: "test"},
		Config:   validated,
	}, stream, []jsplugin.ReplyOutput{{Index: 0, Text: text, Final: final}})
	var transformErr *jsplugin.TransformError
	if errors.As(err, &transformErr) {
		require.NoError(t, err, transformErr.Thrown)
	}
	require.NoError(t, err)
	return result
}

// masked applies the masks of a result to text as the host does.
func masked(text string, result jsplugin.ReplyResult) string {
	units := []rune(text)
	var out strings.Builder
	position := 0
	masks := slices.SortedFunc(slices.Values(result.Masks), func(a, b jsplugin.ReplyMask) int { return a.Start - b.Start })
	for _, mask := range masks {
		// The texts here are plain ASCII and CJK: runes are UTF-16 units.
		out.WriteString(string(units[position:mask.Start]))
		out.WriteString("***")
		position = mask.End
	}
	out.WriteString(string(units[position:]))
	return out.String()
}

func TestRequestRedactReply(t *testing.T) {
	const text = "Mail jane.doe@example.com or call +14155550123, key Bearer abcdefghijklmnop0123456789 now."
	// Replies pass unless the instance asks for them, or when it has nothing
	// to mask.
	result := runReplyHook(t, "request-redact", `{}`, true, false, text)
	assert.Equal(t, jsplugin.ReplyResult{Action: "pass"}, result)
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": []}`, true, false, text)
	assert.Equal(t, jsplugin.ReplyResult{Action: "pass"}, result)

	result = runReplyHook(t, "request-redact", `{"replies": true}`, false, true, text)
	assert.Equal(t, 0, result.Hold)
	assert.Equal(t, "Mail *** or call ***, key Bearer *** now.", masked(text, result))
	var categories []string
	for _, mask := range result.Masks {
		categories = append(categories, mask.Category)
	}
	assert.ElementsMatch(t, []string{"email", "phone", "api_key"}, categories)
	result = runReplyHook(t, "request-redact", `{"replies": true}`, true, false, text)
	assert.Equal(t, 1024, result.Hold, "credential detection holds only the bounded stream window")

	// A stream holds back enough text for a match split across chunks.
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": ["email"], "rules": [{"pattern": "EMP-\\d{6}"}]}`, true, false, "id EMP-123")
	assert.Equal(t, 665, result.Hold)
	assert.Empty(t, result.Masks, "an incomplete custom expression stays held")
	continued := "id EMP-123456 "
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": ["email"], "rules": [{"pattern": "EMP-\\d{6}"}]}`, true, false, continued)
	assert.Equal(t, "id *** ", masked(continued, result))
	assert.Equal(t, "custom", result.Masks[0].Category)

	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": ["email"]}`, true, false, "id EMP-123456, mail alice@example.com")
	assert.Empty(t, result.Masks, "a valid-looking email at the chunk edge may continue in the next chunk")
	assert.Equal(t, 665, result.Hold)
	continued = "id EMP-123456, mail alice@example.com.internal "
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": ["email"]}`, true, false, continued)
	assert.Len(t, result.Masks, 1)
	assert.Equal(t, "id EMP-123456, mail *** ", masked(continued, result))

	longToken := "Bearer " + strings.Repeat("a1", 4096)
	result = runReplyHook(t, "request-redact", `{"replies": true}`, true, false, longToken)
	assert.Equal(t, "stop", result.Action, "an unbounded credential match must fail closed before the host releases its prefix")
	assert.Equal(t, "sensitive_output_too_long", result.Code)
	letterOnlyPrefix := "Bearer " + strings.Repeat("a", 1000)
	result = runReplyHook(t, "request-redact", `{"replies": true}`, true, false, letterOnlyPrefix)
	assert.Empty(t, result.Masks, "do not release a credential-shaped prefix before its random suffix is known")
	assert.Equal(t, 1024, result.Hold)
	completedToken := letterOnlyPrefix + "1 "
	result = runReplyHook(t, "request-redact", `{"replies": true}`, true, false, completedToken)
	assert.Equal(t, "Bearer *** ", masked(completedToken, result))
	result = runReplyHook(t, "request-redact", `{"replies": true}`, true, false, "Bearer "+strings.Repeat("a", 2000))
	assert.Equal(t, "stop", result.Action, "an overlong credential-shaped prefix must stop before it can outgrow the hold window")

	addresses := strings.Repeat("a@example.com ", 1025)
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": ["email"]}`, false, true, addresses)
	assert.Len(t, result.Masks, 1, "many matches are coalesced into one bounded host effect")
	assert.Equal(t, 0, result.Masks[0].Start)
	assert.Equal(t, len(addresses), result.Masks[0].End)
	assert.Empty(t, result.Masks[0].Category)
	assert.Equal(t, []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: 1025}}, result.Findings)
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": ["email"]}`, true, false, addresses)
	assert.Equal(t, "stop", result.Action, "an over-budget streamed reply is stopped before any unmasked prefix is released")
	assert.Equal(t, "sensitive_output_too_many_matches", result.Code)
	assert.Equal(t, []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: 1025}}, result.Findings)
}

func TestRequestFilterReply(t *testing.T) {
	const keywords = `{"rules": [{"id": "falcon", "pattern": "Project Falcon"}, {"pattern": "codename"}], "message": "Not here", "replies": true}`
	assert.Equal(t, jsplugin.ReplyResult{Action: "pass"}, runReplyHook(t, "request-filter", `{"rules": [{"pattern": "falcon"}]}`, true, false, "project falcon"))
	assert.Equal(t, jsplugin.ReplyResult{Action: "pass"}, runReplyHook(t, "request-filter", `{"rules": [], "replies": true}`, true, false, "project falcon"))

	result := runReplyHook(t, "request-filter", keywords, true, false, "The plan is PROJECT FALCON.")
	assert.Equal(t, jsplugin.ReplyResult{Action: "stop", Code: "request_filtered", Message: "Not here", Findings: []jsplugin.TransformFinding{{Rule: "falcon", Count: 1}}}, result)

	// Keywords and bounded regular expressions hold the full input window.
	result = runReplyHook(t, "request-filter", keywords, true, false, "nothing to see")
	assert.Equal(t, jsplugin.ReplyResult{Action: "continue", Hold: len("Project Falcon") - 1}, result)
	result = runReplyHook(t, "request-filter", `{"rules": [{"type": "regex", "pattern": "a{3}b"}], "replies": true}`, true, false, "nothing")
	assert.GreaterOrEqual(t, result.Hold, 3)
	result = runReplyHook(t, "request-filter", `{"rules": [{"type": "regex", "pattern": "a{300}b"}], "replies": true}`, true, false, "nothing")
	assert.GreaterOrEqual(t, result.Hold, 300)
	result = runReplyHook(t, "request-filter", `{"rules": [{"id": "r", "type": "regex", "pattern": "a{1,5}b"}], "replies": true}`, false, true, "xaaab")
	assert.Equal(t, "stop", result.Action)
	assert.Empty(t, result.Message)
	result = runReplyHook(t, "request-filter", `{"rules": [{"type": "regex", "pattern": "(?:ab|c){4000}"}], "replies": true}`, true, false, "nothing")
	assert.Equal(t, 8000, result.Hold)
	result = runReplyHook(t, "request-filter", `{"rules": [{"type": "regex", "pattern": "secret(?=.{500})"}], "replies": true}`, true, false, "nothing")
	assert.Equal(t, 506, result.Hold, "lookahead text must remain in the bounded stream window")
	result = runReplyHook(t, "request-filter", `{"rules": [{"type": "regex", "pattern": "secret(?= )"}], "replies": true}`, true, false, "secret")
	assert.Equal(t, "continue", result.Action, "a positive lookahead is not matched before its context arrives")
	assert.Equal(t, 7, result.Hold)
	result = runReplyHook(t, "request-filter", `{"rules": [{"type": "regex", "pattern": "secret(?= )"}], "replies": true}`, true, false, "secretx")
	assert.Equal(t, "continue", result.Action)
	result = runReplyHook(t, "request-filter", `{"rules": [{"type": "regex", "pattern": "secret(?= )"}], "replies": true}`, true, false, "secret  ")
	assert.Equal(t, "stop", result.Action, "the match is accepted when its input window is complete")
}

func TestRequestRedactUsesBoundedStreamWindows(t *testing.T) {
	result := runReplyHook(t, "request-redact", `{"replies": true, "categories": [], "rules": [{"pattern": "(?:ab|c){4000}"}]}`, true, false, "nothing")
	assert.Equal(t, 8000, result.Hold)
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": [], "rules": [{"pattern": "secret(?=.{500})"}]}`, true, false, "nothing")
	assert.Equal(t, 506, result.Hold, "lookahead text must remain in the held output")
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": [], "rules": [{"pattern": "secret(?= )"}]}`, true, false, "secret")
	assert.Empty(t, result.Masks, "a positive lookahead is not matched before its context arrives")
	assert.Equal(t, 7, result.Hold)
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": [], "rules": [{"pattern": "secret(?= )"}]}`, true, false, "secretx")
	assert.Empty(t, result.Masks)
	result = runReplyHook(t, "request-redact", `{"replies": true, "categories": [], "rules": [{"pattern": "secret(?= )"}]}`, true, false, "secret  ")
	assert.Len(t, result.Masks, 1, "the match is masked after its input window is complete")
	plugin, found := jsplugin.DefaultRegistry.Generation().Get("request-redact")
	require.True(t, found)
	_, err := plugin.ValidateConfig(json.RawMessage(`{"replies":true,"categories":[],"rules":[{"pattern":"secret$"}]}`))
	require.ErrorContains(t, err, "stream-safe regular expression")
	_, err = plugin.ValidateConfig(json.RawMessage(`{"replies":true,"categories":[],"rules":[{"pattern":"secret(?!x)"}]}`))
	require.ErrorContains(t, err, "stream-safe regular expression")
}

func TestRequestPluginsRecheckFinalDocumentAttachmentsAtEgress(t *testing.T) {
	media := requestPluginTestMedia{
		attachment: jsplugin.Attachment{Ref: "[media:0]", Kind: "document", Mime: "text/plain", Rewritable: true},
		text:       jsplugin.MediaText{Text: "outbound added forbidden@example.com"},
	}
	request := jsplugin.TransformRequest{Body: json.RawMessage(`{"model":"gpt-test","messages":[{"role":"user","content":"clean"}]}`)}

	filter := runRequestPluginWithMedia(t, "request-filter", "egress", `{"rules":[{"pattern":"forbidden"}]}`, request, media)
	assert.Equal(t, "reject", filter.Action)
	assert.Equal(t, "request_filtered", filter.Code)
	assert.Equal(t, "rule-1", filter.RuleID)

	redact := runRequestPluginWithMedia(t, "request-redact", "egress", `{}`, request, media)
	assert.Equal(t, "reject", redact.Action)
	assert.Equal(t, "sensitive_content", redact.Code)
	assert.Equal(t, "email", redact.RuleID)

	media.text = jsplugin.MediaText{Unchecked: "unreadable"}
	filter = runRequestPluginWithMedia(t, "request-filter", "egress", `{"rules":[{"pattern":"forbidden"}]}`, request, media)
	assert.Equal(t, "request_filter_unchecked", filter.Code)
	redact = runRequestPluginWithMedia(t, "request-redact", "egress", `{}`, request, media)
	assert.Equal(t, "attachment_unchecked", redact.RuleID)

	noRules := runRequestPluginWithMedia(t, "request-redact", "egress", `{"categories":[]}`, request, media)
	assert.Equal(t, "continue", noRules.Action, "disabled redaction rules do not reject attachments")
	noFilterRules := runRequestPluginWithMedia(t, "request-filter", "egress", `{}`, request, media)
	assert.Equal(t, "continue", noFilterRules.Action, "disabled filter rules do not reject attachments")
}

func TestRequestRedactHandlesOpaqueMediaRefsAndEffectLimits(t *testing.T) {
	request := jsplugin.TransformRequest{Body: json.RawMessage(`{"model":"gpt-test"}`)}
	media := requestPluginTestMedia{
		attachment: jsplugin.Attachment{
			Ref: "[media:0:0123456789abcdef0123456789abcdef]", Kind: "document", Mime: "text/plain", Rewritable: true,
		},
		text: jsplugin.MediaText{Text: "contact opaque@example.com"},
	}
	result := runRequestPluginWithMedia(t, "request-redact", "ingress", `{"categories":["email"]}`, request, media)
	require.Equal(t, "continue", result.Action)
	var effects []struct {
		Type  string `json:"type"`
		Media int    `json:"media"`
		Text  string `json:"text"`
	}
	require.NoError(t, common.Unmarshal(result.Effects, &effects))
	require.Len(t, effects, 1)
	assert.Equal(t, "media.text", effects[0].Type)
	assert.Zero(t, effects[0].Media, "opaque collision-safe refs retain their underlying media index")
	assert.Equal(t, "contact [REDACTED]", effects[0].Text)

	attachments := make([]jsplugin.Attachment, 33)
	texts := make(map[string]jsplugin.MediaText, len(attachments))
	for index := range attachments {
		ref := fmt.Sprintf("[media:%d]", index)
		attachments[index] = jsplugin.Attachment{Ref: ref, Kind: "document", Mime: "text/plain", Rewritable: true}
		texts[ref] = jsplugin.MediaText{Text: fmt.Sprintf("person%d@example.com", index)}
	}
	media = requestPluginTestMedia{attachments: attachments, texts: texts}
	result = runRequestPluginWithMedia(t, "request-redact", "ingress", `{"categories":["email"]}`, request, media)
	assert.Equal(t, "reject", result.Action, "the default final check refuses a request that exceeds the effect budget")
	assert.Equal(t, "sensitive_content", result.Code)
	assert.Equal(t, "email", result.RuleID)

	result = runRequestPluginWithMedia(t, "request-redact", "ingress", `{"categories":["email"],"unrewritable":"allow","verify":false}`, request, media)
	require.Equal(t, "continue", result.Action)
	require.NoError(t, common.Unmarshal(result.Effects, &effects))
	assert.Len(t, effects, 32, "the plugin stays within the host's maximum result size")
}

// A built-in whose reply option is off lets the reply pass in a dry run: the
// step shows continue and the text comes back unchanged.
func TestReplyOptionOffDryRun(t *testing.T) {
	reply := "Mail jane.doe@example.com now."
	for key, raw := range map[string]string{
		"request-redact": `{}`,
		"request-filter": `{"rules": [{"pattern": "jane"}]}`,
	} {
		t.Run(key, func(t *testing.T) {
			plugin, found := jsplugin.DefaultRegistry.Generation().Get(key)
			require.True(t, found)
			config, err := plugin.ValidateConfig(json.RawMessage(raw))
			require.NoError(t, err)
			result := requestplugin.DryRun(t.Context(), requestplugin.DryRunInput{Format: "openai", Model: "gpt", Group: "default",
				Body: []byte(`{"model":"gpt","messages":[{"role":"user","content":"hello"}]}`), Reply: &reply,
				Instance: &request_plugin_setting.Instance{ID: "try", Name: "Try", Plugin: key, Config: config}})
			require.Nil(t, result.Failed)
			assert.JSONEq(t, `{"text":"`+reply+`","stopped":null}`, string(result.Reply))
			index := slices.IndexFunc(result.Steps, func(step requestplugin.Step) bool { return step.Stage == requestplugin.StageReply })
			require.GreaterOrEqual(t, index, 0)
			assert.Equal(t, "continue", result.Steps[index].Action)
			assert.Zero(t, result.Steps[index].Effects)
			assert.False(t, slices.ContainsFunc(result.Record, func(entry relaycommon.RequestPluginRecord) bool { return entry.Stage == requestplugin.StageReply }))
		})
	}
}

func TestAutoReasoningDefaultRules(t *testing.T) {
	plugin, found := jsplugin.DefaultRegistry.Generation().Get("auto-reasoning")
	require.True(t, found)
	_, err := plugin.ValidateConfig(json.RawMessage(`{"minEffort":"high","maxEffort":"low"}`))
	require.ErrorContains(t, err, "Lowest effort must not exceed highest effort")
	_, err = plugin.ValidateConfig(json.RawMessage(`{"rules":[{"images":"both","effort":"high"}]}`))
	require.Error(t, err)
	config, err := plugin.ValidateConfig(nil)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"minTools":1,"effort":"high","images":"any"},{"minTotalChars":4000,"effort":"high","images":"any"}]`, gjson.GetBytes(config, "rules").Raw)
	assert.Equal(t, "", gjson.GetBytes(config, "defaultEffort").Str)
	for _, tc := range []struct {
		summary jsplugin.TransformSummary
		effort  string
	}{
		{jsplugin.TransformSummary{MessageCount: 4, ToolCount: 1}, "high"},
		{jsplugin.TransformSummary{MessageCount: 1, TotalTextLength: 4000}, "high"},
		{jsplugin.TransformSummary{MessageCount: 1, TotalTextLength: 3999}, ""},
	} {
		summary := tc.summary
		result := runRequestPlugin(t, "auto-reasoning", "request", `{}`, jsplugin.TransformRequest{Body: json.RawMessage(`{}`), Summary: &summary})
		if tc.effort == "" {
			assert.Nil(t, result.Effects)
			continue
		}
		effects, err := requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectReasoningSet)
		require.NoError(t, err)
		assert.Equal(t, tc.effort, effects[0].Effort)
	}
}

func TestBuiltInRequestPluginSamples(t *testing.T) {
	for _, key := range []string{"auto-reasoning", "image-compress", "param-override", "request-filter", "request-redact"} {
		t.Run(key, func(t *testing.T) {
			plugin, found := jsplugin.DefaultRegistry.Generation().Get(key)
			require.True(t, found)
			samples := plugin.Meta.Samples
			langs := map[string]int{}
			for _, sample := range samples {
				langs[sample.Lang]++
				assert.NotEmpty(t, sample.Name["en"])
				assert.NotEmpty(t, sample.Name["zh"])
				assert.Equal(t, "openai", sample.Format)
			}
			// One to three samples in each of English and Chinese.
			assert.Len(t, langs, 2)
			assert.GreaterOrEqual(t, langs["en"], 1)
			assert.LessOrEqual(t, langs["en"], 3)
			assert.Equal(t, langs["en"], langs["zh"])
		})
	}
	sample := func(key, lang string) jsplugin.Sample {
		plugin, _ := jsplugin.DefaultRegistry.Generation().Get(key)
		for _, sample := range plugin.Meta.Samples {
			if sample.Lang == lang {
				return sample
			}
		}
		t.Fatalf("%s has no %s sample", key, lang)
		return jsplugin.Sample{}
	}

	// The redaction samples carry an email and a phone number in the
	// request and in the reply.
	for _, lang := range []string{"en", "zh"} {
		redact := sample("request-redact", lang)
		result := runRequestPlugin(t, "request-redact", "ingress", `{}`, jsplugin.TransformRequest{Body: redact.Body})
		body, _ := applyEffects(t, string(redact.Body), result)
		assert.Equal(t, 2, strings.Count(gjson.Get(body, "messages.0.content").Str, "[REDACTED]"), lang)
		reply := runReplyHook(t, "request-redact", `{"replies": true}`, false, true, redact.Reply)
		assert.Len(t, reply.Masks, 2, lang)
	}
	// The filter samples hit the rule its schema shows as an example.
	for _, lang := range []string{"en", "zh"} {
		filter := sample("request-filter", lang)
		pattern := map[string]string{"en": "internal use only", "zh": "仅限内部使用"}[lang]
		result := runRequestPlugin(t, "request-filter", "ingress", `{"rules": [{"pattern": "`+pattern+`"}]}`, jsplugin.TransformRequest{Body: filter.Body})
		assert.Equal(t, "reject", result.Action, lang)
	}
	// The reasoning samples have a tool, so the default rules apply.
	assert.True(t, gjson.GetBytes(sample("auto-reasoning", "en").Body, "tools.0").Exists())
	assert.Equal(t, "[sample-image]", gjson.GetBytes(sample("image-compress", "zh").Body, "messages.0.content.1").Str)
	encoded, err := common.Marshal(sample("param-override", "en"))
	require.NoError(t, err)
	assert.False(t, gjson.GetBytes(encoded, "reply").Exists())
}

func TestRequestPluginsReadTaskSubmissions(t *testing.T) {
	// The built-ins read the prompts of task submissions where each vendor
	// puts them, negative prompts included, and leave a string content (a
	// Midjourney member) alone.
	body := `{
		"model": "veo",
		"prompt": "a@example.com walks",
		"negative_prompt": "b@example.com",
		"lyrics": "c@example.com",
		"input": {"prompt": "d@example.com", "negative_prompt": "e@example.com", "negativePrompt": "alias@example.com", "messages": [{"role": "user", "content": [{"type": "text", "text": "f@example.com"}]}]},
		"parameters": {"negative_prompt": "g@example.com"},
		"instances": [{"prompt": "h@example.com", "image": {"bytesBase64Encoded": "[media:0]"}}],
		"content": [{"type": "text", "text": "i@example.com --ratio 16:9"}, {"type": "image_url", "image_url": {"url": "[media:1]"}}],
		"customId": "j@example.com"
	}`
	result := runRequestPlugin(t, "request-redact", "ingress", `{"categories": ["email"]}`, jsplugin.TransformRequest{Body: json.RawMessage(body)})
	assert.Equal(t, []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: 10}}, result.Findings)
	patched, _ := applyEffects(t, body, result)
	assert.JSONEq(t, `{
		"model": "veo",
		"prompt": "[REDACTED] walks",
		"negative_prompt": "[REDACTED]",
		"lyrics": "[REDACTED]",
		"input": {"prompt": "[REDACTED]", "negative_prompt": "[REDACTED]", "negativePrompt": "[REDACTED]", "messages": [{"role": "user", "content": [{"type": "text", "text": "[REDACTED]"}]}]},
		"parameters": {"negative_prompt": "[REDACTED]"},
		"instances": [{"prompt": "[REDACTED]", "image": {"bytesBase64Encoded": "[media:0]"}}],
		"content": [{"type": "text", "text": "[REDACTED] --ratio 16:9"}, {"type": "image_url", "image_url": {"url": "[media:1]"}}],
		"customId": "j@example.com"
	}`, patched)
	mj := `{"prompt": "a cat", "content": "k@example.com"}`
	result = runRequestPlugin(t, "request-redact", "ingress", `{"categories": ["email"]}`, jsplugin.TransformRequest{Body: json.RawMessage(mj)})
	assert.Empty(t, result.Findings)

	filter := `{"rules": [{"id": "falcon", "pattern": "Project Falcon"}]}`
	for _, body := range []string{
		`{"negative_prompt": "project falcon"}`,
		`{"instances": [{"prompt": "Project Falcon at dawn"}]}`,
		`{"gpt_description_prompt": "a song about Project Falcon"}`,
		`{"input": {"messages": [{"role": "user", "content": "Project Falcon"}]}}`,
	} {
		result = runRequestPlugin(t, "request-filter", "ingress", filter, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		assert.Equal(t, "falcon", result.RuleID, body)
	}
	result = runRequestPlugin(t, "request-filter", "ingress", filter, jsplugin.TransformRequest{Body: json.RawMessage(`{"prompt": "a cat", "content": "Project Falcon"}`)})
	assert.Equal(t, "continue", result.Action)

	// On a form body every text field except the routing fields is read, and
	// the redactions are text.replace changes with string values.
	form := `{"model": "sora-2", "prompt": "mail a@example.com", "seconds": "8", "tag": ["b@example.com", "x"]}`
	result = runRequestPlugin(t, "request-redact", "ingress", `{"categories": ["email"]}`, jsplugin.TransformRequest{Body: json.RawMessage(form), Form: true})
	effects, err := requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectTextReplace)
	require.NoError(t, err)
	require.Len(t, effects, 1)
	assert.Equal(t, requestpatch.EffectTextReplace, effects[0].Type)
	assert.Equal(t, []requestpatch.TextChange{
		{Path: "/prompt", Value: "mail [REDACTED]"},
		{Path: "/tag/0", Value: "[REDACTED]"},
	}, effects[0].Changes)
	patched, _ = applyEffects(t, form, result)
	assert.JSONEq(t, `{"model": "sora-2", "prompt": "mail [REDACTED]", "seconds": "8", "tag": ["[REDACTED]", "x"]}`, patched)
}

// dryRunBuiltIn runs one instance of a built-in plugin through the host's
// dry run, attachments included.
func dryRunBuiltIn(t *testing.T, key string, config map[string]any, body string) requestplugin.DryRunResult {
	t.Helper()
	return dryRunBuiltInAs(t, key, "openai", "/v1/chat/completions", config, body)
}

// dryRunBuiltInAs is dryRunBuiltIn for a request of another format and path.
func dryRunBuiltInAs(t *testing.T, key, format, path string, config map[string]any, body string) requestplugin.DryRunResult {
	t.Helper()
	plugin, found := jsplugin.DefaultRegistry.Generation().Get(key)
	require.True(t, found, key)
	raw, err := common.Marshal(config)
	require.NoError(t, err)
	validated, err := plugin.ValidateConfig(raw)
	require.NoError(t, err)
	result := requestplugin.DryRun(t.Context(), requestplugin.DryRunInput{Format: format, Path: path, Model: "gpt", Group: "default",
		Body: []byte(body), Instance: &request_plugin_setting.Instance{ID: "try", Name: "Try", Plugin: key, Config: validated}})
	require.Nil(t, result.Failed)
	return result
}

// dryRunBuiltInRaw is dryRunBuiltInAs with the plugin config given as raw JSON,
// for configs whose numbers must not pass through a Go map.
func dryRunBuiltInRaw(t *testing.T, key, format, path, model, config, body string) requestplugin.DryRunResult {
	t.Helper()
	plugin, found := jsplugin.DefaultRegistry.Generation().Get(key)
	require.True(t, found, key)
	validated, err := plugin.ValidateConfig(json.RawMessage(config))
	require.NoError(t, err)
	return requestplugin.DryRun(t.Context(), requestplugin.DryRunInput{Format: format, Path: path, Model: model, Group: "default",
		Body: []byte(body), Instance: &request_plugin_setting.Instance{ID: "try", Name: "Try", Plugin: key, Config: validated}})
}

func TestRequestPluginsIgnoreUnknownFormats(t *testing.T) {
	body := `{"messages":[{"role":"user","content":"alice@example.com contains falcon"}]}`
	for _, tc := range []struct {
		plugin      string
		config      map[string]any
		replyConfig string
	}{
		{"request-filter", map[string]any{"keywords": "falcon"}, `{"replies":true,"keywords":"falcon"}`},
		{"request-redact", map[string]any{"categories": []string{"email"}}, `{"replies":true,"categories":["email"]}`},
	} {
		t.Run(tc.plugin, func(t *testing.T) {
			result := dryRunBuiltInAs(t, tc.plugin, "future_protocol", "/v2/messages", tc.config, body)
			assert.Nil(t, result.Rejected)
			assert.JSONEq(t, body, string(result.Body))
			reply := runReplyHookWithFormat(t, tc.plugin, "future_protocol", tc.replyConfig, true, false, body)
			assert.Equal(t, "pass", reply.Action)
		})
	}
}

func userContent(parts ...string) string {
	return `{"model":"gpt","messages":[{"role":"user","content":[{"type":"text","text":"Please read."},` + strings.Join(parts, ",") + `]}]}`
}

func fileAttachment(filename, mime string, data []byte) string {
	return `{"type":"file","file":{"filename":"` + filename + `","file_data":"data:` + mime + `;base64,` + base64.StdEncoding.EncodeToString(data) + `"}}`
}

const tinyImage = `{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}`

// onePagePDF is a PDF whose one page shows text in Helvetica.
func onePagePDF(text string) []byte {
	content := "BT /F1 12 Tf 72 712 Td (" + text + ") Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var pdf strings.Builder
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for index, object := range objects {
		offsets[index] = pdf.Len()
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", index+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return []byte(pdf.String())
}

// The keyword list matches in any letter case unless told otherwise, in the
// request text and in the text of its documents; images and files named by
// id are left alone.
func TestRequestFilterKeywords(t *testing.T) {
	config := map[string]any{"keywords": "Forbidden\n秘密"}
	result := dryRunBuiltIn(t, "request-filter", config, `{"model":"gpt","messages":[{"role":"user","content":"this is FORBIDDEN"}]}`)
	require.NotNil(t, result.Rejected)
	assert.Equal(t, "request_filtered", result.Rejected.Code)
	assert.Equal(t, "keywords", result.Steps[0].RuleID)
	assert.NotContains(t, result.Rejected.Message, "Forbidden")
	result = dryRunBuiltIn(t, "request-filter", map[string]any{"keywords": "Forbidden", "keywordsCaseSensitive": true}, `{"model":"gpt","messages":[{"role":"user","content":"this is FORBIDDEN"}]}`)
	assert.Nil(t, result.Rejected)

	for name, tc := range map[string]struct {
		part string
		mime string
	}{
		"text file":     {fileAttachment("a.txt", "text/plain", []byte("内部秘密")), "text/plain"},
		"PDF":           {fileAttachment("a.pdf", "application/pdf", onePagePDF("Forbidden plan")), "application/pdf"},
		"Claude text":   {`{"type":"document","source":{"type":"text","media_type":"text/plain","data":"top 秘密"}}`, ""},
		"after a match": {fileAttachment("a.txt", "text/plain", []byte("fine")), ""},
	} {
		t.Run(name, func(t *testing.T) {
			body := userContent(tc.part)
			if name == "after a match" {
				// The text matched first, so no attachment was read.
				body = strings.Replace(body, "Please read.", "Forbidden", 1)
			}
			result := dryRunBuiltIn(t, "request-filter", config, body)
			require.NotNil(t, result.Rejected)
			if tc.mime == "" {
				assert.Empty(t, result.Record[0].Attachments)
				return
			}
			assert.Equal(t, []relaycommon.RequestPluginAttachment{{Kind: "document", Mime: tc.mime, Status: "checked"}}, result.Record[0].Attachments)
		})
	}

	result = dryRunBuiltIn(t, "request-filter", config, userContent(fileAttachment("a.txt", "text/plain", []byte("fine")), tinyImage))
	assert.Nil(t, result.Rejected)
	assert.Equal(t, []relaycommon.RequestPluginAttachment{
		{Kind: "document", Mime: "text/plain", Status: "checked"},
		{Kind: "image", Mime: "image/png", Status: "unchecked"},
	}, result.Record[0].Attachments)

	result = dryRunBuiltIn(t, "request-filter", config, userContent(`{"type":"file","file":{"file_id":"file-1"}}`))
	require.NotNil(t, result.Rejected)
	assert.Equal(t, "request_filter_unchecked", result.Rejected.Code)
	assert.Equal(t, []relaycommon.RequestPluginAttachment{{Kind: "document", Status: "unchecked", Reason: "reference"}}, result.Record[0].Attachments)

	for name, attachment := range map[string]string{
		"truncated text": fileAttachment("long.txt", "text/plain", []byte(strings.Repeat("a", 128*1024+1)+" Forbidden")),
		"unreadable PDF": fileAttachment("broken.pdf", "application/pdf", []byte("not a PDF")),
	} {
		t.Run(name, func(t *testing.T) {
			result := dryRunBuiltIn(t, "request-filter", config, userContent(attachment))
			require.NotNil(t, result.Rejected)
			assert.Equal(t, "request_filter_unchecked", result.Rejected.Code)
			assert.Equal(t, "attachment_unchecked", result.Steps[0].RuleID)
		})
	}

	// Replies too, holding back the longest keyword.
	replies := `{"keywords": "Forbidden\nab", "replies": true}`
	assert.Equal(t, jsplugin.ReplyResult{Action: "stop", Code: "request_filtered", Findings: []jsplugin.TransformFinding{{Rule: "keywords", Count: 1}}},
		runReplyHook(t, "request-filter", replies, true, false, "this is forbidden"))
	assert.Equal(t, jsplugin.ReplyResult{Action: "continue", Hold: len("Forbidden") - 1}, runReplyHook(t, "request-filter", replies, true, false, "fine"))
}

// A migrated sensitive-word list checks the protocol's text inputs, including
// tool declarations and calls, embedding and rerank inputs, and search queries.
func TestRequestFilterLegacyCheckedText(t *testing.T) {
	const (
		chat           = "/v1/chat/completions"
		responses      = "/v1/responses"
		gemini         = "/v1beta/models/gemini:generateContent"
		alphaSearch    = "/v1/alpha/search"
		deepseekSearch = "/v1/tools/search"
	)
	user := `{"role":"user","content":"hi"}`
	cases := []struct {
		name, format, path, body string
	}{
		{"chat tool name", "openai", chat, `{"messages":[` + user + `],"tools":[{"type":"function","function":{"name":"falcon_lookup","parameters":{"type":"object"}}}]}`},
		{"chat tool description", "openai", chat, `{"messages":[` + user + `],"tools":[{"type":"function","function":{"name":"lookup","description":"Find Falcon files"}}]}`},
		{"chat tool parameter schema", "openai", chat, `{"messages":[` + user + `],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"q":{"type":"string","description":"a falcon id"}}}}}]}`},
		{"chat custom tool", "openai", chat, `{"messages":[` + user + `],"tools":[{"type":"custom","custom":{"name":"run","description":"falcon shell"}}]}`},
		{"chat tools declared on a message", "openai", chat, `{"messages":[{"role":"system","content":"s","tools":[{"type":"function","function":{"name":"falcon"}}]},` + user + `]}`},
		{"chat assistant tool call arguments", "openai", chat, `{"messages":[` + user + `,{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"falcon\"}"}}]}]}`},
		{"chat assistant tool call name", "openai", chat, `{"messages":[` + user + `,{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"falcon","arguments":"{}"}}]}]}`},
		{"chat assistant custom tool call", "openai", chat, `{"messages":[` + user + `,{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"custom","custom":{"name":"run","input":"cat falcon.txt"}}]}]}`},
		{"chat message name", "openai", chat, `{"messages":[{"role":"user","name":"falcon","content":"hi"}]}`},
		{"responses tools", "openai_responses", responses, `{"input":"hi","tools":[{"type":"function","name":"lookup","description":"falcon","parameters":{}}]}`},
		{"responses function call", "openai_responses", responses, `{"input":[{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{\"q\":\"falcon\"}"}]}`},
		{"responses custom tool call", "openai_responses", responses, `{"input":[{"type":"custom_tool_call","call_id":"c1","name":"run","input":"falcon"}]}`},
		{"responses custom tool output", "openai_responses", responses, `{"input":[{"type":"custom_tool_call_output","call_id":"c1","output":"falcon"}]}`},
		{"responses instructions as items", "openai_responses", responses, `{"input":"hi","instructions":[{"role":"developer","content":"falcon"}]}`},
		{"responses text format", "openai_responses", responses, `{"input":"hi","text":{"format":{"type":"json_schema","name":"out","schema":{"description":"falcon"}}}}`},
		{"responses metadata", "openai_responses", responses, `{"input":"hi","metadata":{"topic":"falcon"}}`},
		{"responses prompt template", "openai_responses", responses, `{"prompt":{"id":"pmpt_1","variables":{"topic":"falcon"}}}`},
		{"responses compaction input", "openai_responses_compaction", "/v1/responses/compact", `{"input":[{"type":"reasoning","summary":[{"type":"summary_text","text":"falcon"}]}]}`},
		{"responses reasoning replay", "openai_responses", responses, `{"input":[{"type":"reasoning","summary":[{"type":"summary_text","text":"falcon"}]}]}`},
		{"responses refusal replay", "openai_responses", responses, `{"input":[{"type":"refusal","refusal":"falcon"}]}`},
		{"claude tool use input", "claude", "/v1/messages", `{"messages":[` + user + `,{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"lookup","input":{"q":"falcon"}}]}]}`},
		{"claude tool use name", "claude", "/v1/messages", `{"messages":[` + user + `,{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"falcon","input":{}}]}]}`},
		{"claude tool result block", "claude", "/v1/messages", `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"search_result","source":"s","title":"falcon","content":[]}]}]}]}`},
		{"claude tools", "claude", "/v1/messages", `{"messages":[` + user + `],"tools":[{"name":"lookup","description":"x","input_schema":{"type":"object","properties":{"falcon":{"type":"string"}}}}]}`},
		{"gemini function call with full provider fields", "gemini", gemini, `{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"q":"falcon"}}}]}]}`},
		{"gemini function call", "gemini", gemini, `{"contents":[{"parts":[{"functionCall":{"args":"falcon"}}]}]}`},
		{"gemini function response with full provider fields", "gemini", gemini, `{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"lookup","response":{"result":"falcon"}}}]}]}`},
		{"gemini function response", "gemini", gemini, `{"contents":[{"parts":[{"functionResponse":{"response":{"result":"falcon"}}}]}]}`},
		{"gemini executable code", "gemini", gemini, `{"contents":[{"role":"user","parts":[{"executableCode":{"language":"PYTHON","code":"print('falcon')"}}]}]}`},
		{"gemini code execution output", "gemini", gemini, `{"contents":[{"role":"user","parts":[{"codeExecutionResult":{"outcome":"OUTCOME_OK","output":"falcon"}}]}]}`},
		{"gemini function declarations", "gemini", gemini, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"functionDeclarations":[{"name":"lookup","description":"falcon"}]}]}`},
		{"gemini embedding", "gemini", "/v1beta/models/e:embedContent", `{"content":{"parts":[{"text":"falcon"}]}}`},
		{"gemini batch embedding", "gemini", "/v1beta/models/e:batchEmbedContents", `{"requests":[{"model":"models/e","content":{"parts":[{"text":"falcon"}]}}]}`},
		{"rerank query", "rerank", "/v1/rerank", `{"query":"falcon","documents":["a"]}`},
		{"rerank document", "rerank", "/v1/rerank", `{"query":"q","documents":["a","falcon"]}`},
		{"rerank document object", "rerank", "/v1/rerank", `{"query":"q","documents":[{"text":"falcon"}]}`},
		{"codex web search", "openai_alpha_search", alphaSearch, `{"id":"req_1","commands":{"search_query":[{"q":"falcon"}]}}`},
		{"deepseek search", "deepseek_tools", deepseekSearch, `{"query":"falcon","count":2}`},
		{"deepseek original question", "deepseek_tools", deepseekSearch, `{"query":"harbor","ori_question":"falcon","count":2}`},
		{"deepseek fetched URL", "deepseek_tools", "/v1/tools/fetch", `{"url":"https://example.test/falcon"}`},
	}
	config := map[string]any{"keywords": "falcon"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.True(t, gjson.Valid(tc.body), "test body must be valid JSON")
			result := dryRunBuiltInAs(t, "request-filter", tc.format, tc.path, config, tc.body)
			require.NotNil(t, result.Rejected, tc.body)
			assert.Equal(t, "request_filtered", result.Rejected.Code)
			clean := strings.ReplaceAll(strings.ReplaceAll(tc.body, "falcon", "harbor"), "Falcon", "Harbor")
			assert.Nil(t, dryRunBuiltInAs(t, "request-filter", tc.format, tc.path, config, clean).Rejected, clean)
		})
	}

	// Structural field names are not user text. A rule that matches only the
	// name of a search field must not block an otherwise clean request.
	assert.Nil(t, dryRunBuiltInAs(t, "request-filter", "openai_alpha_search", alphaSearch,
		map[string]any{"keywords": "search_query"}, `{"commands":{"search_query":[{"q":"harbor"}]}}`).Rejected)
	assert.Nil(t, dryRunBuiltInAs(t, "request-filter", "deepseek_tools", deepseekSearch,
		map[string]any{"keywords": "query"}, `{"query":"harbor","count":2}`).Rejected)
	assert.Nil(t, dryRunBuiltInAs(t, "request-filter", "claude", "/v1/messages",
		map[string]any{"keywords": "search_result"}, `{"messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"search_result","title":"safe"}]}]}]}`).Rejected)

	// Ids and the model name were never checked.
	result := dryRunBuiltInAs(t, "request-filter", "openai", chat, config,
		`{"model":"falcon","messages":[`+user+`,{"role":"assistant","content":null,"tool_calls":[{"id":"falcon-1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},{"role":"tool","tool_call_id":"falcon-1","content":"ok"}]}`)
	assert.Nil(t, result.Rejected)
}

// A text file read whole takes the redacted text. A PDF that holds a match
// cannot be rewritten: with the check before sending on it rejects the
// request, off it goes as it is and the record says so.
func TestRequestRedactAttachments(t *testing.T) {
	text := fileAttachment("notes.txt", "text/plain", []byte("mail jane.doe@example.com"))
	longText := fileAttachment("long.txt", "text/plain", []byte(strings.Repeat("a", 128*1024+1)))
	pdf := fileAttachment("cv.pdf", "application/pdf", onePagePDF("mail jane.doe@example.com"))
	clean := fileAttachment("clean.pdf", "application/pdf", onePagePDF("nothing here"))

	result := dryRunBuiltIn(t, "request-redact", map[string]any{}, userContent(text, clean, tinyImage))
	require.Nil(t, result.Rejected)
	assert.Equal(t, "data:text/plain;base64,"+base64.StdEncoding.EncodeToString([]byte("mail [REDACTED]")), gjson.GetBytes(result.Body, "messages.0.content.1.file.file_data").Str)
	assert.Equal(t, gjson.Get(userContent(clean), "messages.0.content.1.file.file_data").Str, gjson.GetBytes(result.Body, "messages.0.content.2.file.file_data").Str)
	assert.Equal(t, []relaycommon.RequestPluginAttachment{
		{Kind: "document", Mime: "text/plain", Status: "checked", Rewritten: true},
		{Kind: "document", Mime: "application/pdf", Status: "checked"},
		{Kind: "image", Mime: "image/png", Status: "unchecked"},
	}, result.Record[0].Attachments)
	assert.Equal(t, []relaycommon.RequestPluginCount{{Category: "email", Count: 1}}, result.Record[0].Findings)

	result = dryRunBuiltIn(t, "request-redact", map[string]any{}, userContent(pdf))
	require.NotNil(t, result.Rejected)
	assert.Equal(t, "sensitive_content", result.Rejected.Code)
	assert.Equal(t, "email", result.Steps[0].RuleID)

	result = dryRunBuiltIn(t, "request-redact", map[string]any{}, userContent(longText))
	require.NotNil(t, result.Rejected)
	assert.Equal(t, "sensitive_content", result.Rejected.Code)
	assert.Equal(t, "attachment_truncated", result.Steps[0].RuleID)

	plugin, found := jsplugin.DefaultRegistry.Generation().Get("request-redact")
	require.True(t, found)
	_, err := plugin.ValidateConfig(json.RawMessage(`{"replacement":"jane.doe@example.com"}`))
	require.ErrorContains(t, err, `Replacement text matches rule "email"`)

	fileWithPlaceholder := fileAttachment("notes.txt", "text/plain", []byte("mail jane.doe@example.com [media:0]"))
	body := userContent(fileWithPlaceholder)
	result = dryRunBuiltIn(t, "request-redact", map[string]any{"verify": false}, body)
	require.Nil(t, result.Rejected)
	assert.JSONEq(t, body, string(result.Body), "a skipped media-reference replacement must not produce an invalid media.text effect")

	body = userContent(pdf)
	result = dryRunBuiltIn(t, "request-redact", map[string]any{"unrewritable": "allow", "verify": false}, body)
	require.Nil(t, result.Rejected)
	assert.JSONEq(t, body, string(result.Body))
	assert.Equal(t, []relaycommon.RequestPluginAttachment{{Kind: "document", Mime: "application/pdf", Status: "unchecked", Reason: "not_rewritable"}}, result.Record[0].Attachments)
}

func TestRequestRedactTextChangeLimit(t *testing.T) {
	const count = 4097
	var body strings.Builder
	body.WriteString(`{"messages":[`)
	for index := range count {
		if index > 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"role":"user","content":"mail user%d@example.com"}`, index)
	}
	body.WriteString(`]}`)
	result := runRequestPlugin(t, "request-redact", "ingress", `{"categories":["email"]}`,
		jsplugin.TransformRequest{Body: json.RawMessage(body.String())})
	assert.Equal(t, "reject", result.Action)
	assert.Equal(t, "sensitive_content", result.Code)
	assert.Equal(t, "email", result.RuleID)

	result = runRequestPlugin(t, "request-redact", "ingress",
		`{"categories":["email"],"unrewritable":"allow","verify":false}`,
		jsplugin.TransformRequest{Body: json.RawMessage(body.String())})
	require.Equal(t, "continue", result.Action)
	effects, err := requestpatch.DecodeTransformEffects(result.Effects, requestpatch.EffectTextReplace)
	require.NoError(t, err)
	require.Len(t, effects, 1)
	assert.Len(t, effects[0].Changes, 4096)
	assert.Equal(t, []jsplugin.TransformFinding{{Rule: "email", Category: "email", Count: count}}, result.Findings)
}

// More changed texts than the host takes json.patch operations still redact
// every one: text.replace writes the fields in place and the record lists the
// first changes with a count of the rest.
func TestRequestRedactManyChanges(t *testing.T) {
	const count = 600
	messages := func(withImage bool) (string, string) {
		var body, want strings.Builder
		body.WriteString(`{"model":"gpt","messages":[`)
		want.WriteString(`{"model":"gpt","messages":[`)
		if withImage {
			body.WriteString(`{"role":"user","content":[{"type":"text","text":"from boss@example.com"},` + tinyImage + `]},`)
			want.WriteString(`{"role":"user","content":[{"type":"text","text":"from [REDACTED]"},` + tinyImage + `]},`)
		}
		for i := range count {
			if i > 0 {
				body.WriteString(",")
				want.WriteString(",")
			}
			fmt.Fprintf(&body, `{"role":"user","content":"mail user%d@example.com"}`, i)
			want.WriteString(`{"role":"user","content":"mail [REDACTED]"}`)
			if i == count/2 && withImage {
				body.WriteString(`,{"role":"user","content":[` + tinyImage + `]}`)
				want.WriteString(`,{"role":"user","content":[` + tinyImage + `]}`)
			}
		}
		body.WriteString(`],"system":"admin@example.com"}`)
		want.WriteString(`],"system":"[REDACTED]"}`)
		return body.String(), want.String()
	}

	body, want := messages(false)
	result := dryRunBuiltIn(t, "request-redact", map[string]any{}, body)
	require.Nil(t, result.Rejected)
	assert.JSONEq(t, want, string(result.Body))
	assert.Equal(t, []relaycommon.RequestPluginCount{{Category: "email", Count: count + 1}}, result.Record[0].Findings)
	wantChanges := make([]string, 20)
	for index := range wantChanges {
		wantChanges[index] = fmt.Sprintf("replace messages[%d].content", index)
	}
	assert.Equal(t, wantChanges, changeSummaries(result.Record[0].Changes))
	assert.Equal(t, count+1-20, result.Record[0].MoreChanges, "only the first 20 changes are recorded")

	body, want = messages(true)
	result = dryRunBuiltIn(t, "request-redact", map[string]any{}, body)
	require.Nil(t, result.Rejected)
	assert.JSONEq(t, want, string(result.Body))
	assert.Equal(t, []relaycommon.RequestPluginCount{{Category: "email", Count: count + 2}}, result.Record[0].Findings)
}

// changeSummaries lists the op and path of each recorded change.
func changeSummaries(changes []relaycommon.RequestPluginChange) []string {
	summaries := make([]string, 0, len(changes))
	for _, change := range changes {
		summaries = append(summaries, change.Op+" "+change.Path)
	}
	return summaries
}
