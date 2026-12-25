package pluginkit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegexWindow(t *testing.T) {
	cases := []struct {
		pattern string
		window  int
		finite  bool
	}{
		{"", 0, true},
		{"abc", 3, true},
		{"a|bc", 2, true},
		{"(?:ab|c){3}", 6, true},
		{"(ab){2,4}c", 9, true},
		{"a?", 1, true},
		{"a{0}", 0, true},
		{"a{2,}b", regexWindowOverflow, false},
		{"a+b", regexWindowOverflow, false},
		{"a*b", regexWindowOverflow, false},
		{"(ab)*", regexWindowOverflow, false},
		{"a{8192}", 8192, true},
		{"a{8193}", regexWindowOverflow, true},
		{"a{300}b", 301, true},
		{"(?=abc)def", 6, true},
		{"(?!abc)def", regexWindowOverflow, false},
		{"(?<=ab)c", 3, true},
		{"(?<!ab)c", regexWindowOverflow, false},
		{"(?<name>ab)c", 3, true},
		{`\p{L}`, 2, true},
		{`\d{2}`, 2, true},
		{`\u{1F600}`, regexWindowOverflow, false},
		{"😀a", 3, true},
		{"[a-z]{2}", 2, true},
		{"[\\]a]{2}", 2, true},
		{"^abc$", regexWindowOverflow, false},
		{`\1`, regexWindowOverflow, false},
		{`\k<name>`, regexWindowOverflow, false},
		{"(ab", regexWindowOverflow, false},
		{"abc)", regexWindowOverflow, false},
		{strings.Repeat("(", 200) + "a" + strings.Repeat(")", 200), 1, true},
		{strings.Repeat("(", 300) + "a" + strings.Repeat(")", 300), regexWindowOverflow, false},
	}
	for _, tc := range cases {
		t.Run(tc.pattern, func(t *testing.T) {
			window, finite := RegexWindow(tc.pattern)
			assert.Equal(t, tc.finite, finite)
			assert.Equal(t, tc.window, window)
		})
	}
}

// utf16Slice cuts s at UTF-16 code unit offsets, as JavaScript string indices
// do.
func utf16Slice(t *testing.T, s string, start, end int) string {
	t.Helper()
	var out strings.Builder
	units := 0
	for _, character := range s {
		if units >= end {
			break
		}
		width := 1
		if character > 0xFFFF {
			width = 2
		}
		if units >= start && units+width <= end {
			out.WriteRune(character)
		} else if units < end && units+width > start {
			t.Fatalf("offsets %d..%d split character at %d", start, end, units)
		}
		units += width
	}
	require.Equal(t, end, units, "end offset past string")
	return out.String()
}

func findTextFields(fields []requestTextField, path string) []requestTextField {
	var found []requestTextField
	for _, field := range fields {
		if field.Path == path {
			found = append(found, field)
		}
	}
	return found
}

func fieldTexts(fields []requestTextField) []string {
	texts := make([]string, 0, len(fields))
	for _, field := range fields {
		texts = append(texts, field.Kind+":"+field.Path+"="+field.Text)
	}
	return texts
}

func TestRequestTextFieldsSerializedJSONTokens(t *testing.T) {
	source := `{"😀":"家","email":"alice@example.com","n":9007199254740993,"dup":1,"dup":2,"escaped":"lineA"}`
	require.True(t, json.Valid([]byte(source)))
	body, err := json.Marshal(map[string]any{
		"input": []any{map[string]any{"type": "function_call_output", "output": source}},
	})
	require.NoError(t, err)

	fields := buildRequestTextFields(body, "openai_responses")
	found := findTextFields(fields, "/input/0/output")
	require.Len(t, found, 1)
	field := found[0]
	assert.Equal(t, "json", field.Kind)
	assert.Equal(t, source, field.Text)
	assert.Empty(t, field.Unchecked)

	want := []struct {
		kind, text, raw string
	}{
		{"key", "😀", `"😀"`},
		{"string", "家", `"家"`},
		{"key", "email", `"email"`},
		{"string", "alice@example.com", `"alice@example.com"`},
		{"key", "n", `"n"`},
		{"number", "9007199254740993", `9007199254740993`},
		{"key", "dup", `"dup"`},
		{"number", "1", `1`},
		{"key", "dup", `"dup"`},
		{"number", "2", `2`},
		{"key", "escaped", `"escaped"`},
		{"string", "lineA", `"lineA"`},
	}
	require.Len(t, field.Tokens, len(want))
	for index, expected := range want {
		actual := field.Tokens[index]
		assert.Equal(t, expected.kind, actual.Kind, "token %d", index)
		assert.Equal(t, expected.text, actual.Text, "token %d", index)
		assert.Equal(t, expected.raw, utf16Slice(t, source, actual.Start, actual.End), "token %d offsets", index)
	}
}

func TestRequestTextFieldsUncheckedAndPlainStrings(t *testing.T) {
	marshalBody := func(output string) []byte {
		body, err := json.Marshal(map[string]any{
			"input": []any{map[string]any{"type": "function_call_output", "output": output}},
		})
		require.NoError(t, err)
		return body
	}
	t.Run("invalid JSON with unicode escapes is unchecked", func(t *testing.T) {
		source := `{"email":"alice\u0040example.com",}`
		fields := buildRequestTextFields(marshalBody(source), "openai_responses")
		found := findTextFields(fields, "/input/0/output")
		require.Len(t, found, 1)
		assert.Equal(t, "json", found[0].Kind)
		assert.Equal(t, "invalid", found[0].Unchecked)
		assert.Empty(t, found[0].Tokens)
	})
	t.Run("nested too deeply is unchecked", func(t *testing.T) {
		source := strings.Repeat("[", 130) + `"alice@example.com"` + strings.Repeat("]", 130)
		fields := buildRequestTextFields(marshalBody(source), "openai_responses")
		found := findTextFields(fields, "/input/0/output")
		require.Len(t, found, 1)
		assert.Equal(t, "json", found[0].Kind)
		assert.Equal(t, "too_deep", found[0].Unchecked)
	})
	t.Run("invalid plain text is a text field", func(t *testing.T) {
		fields := buildRequestTextFields(marshalBody("[DEBUG] ready"), "openai_responses")
		found := findTextFields(fields, "/input/0/output")
		require.Len(t, found, 1)
		assert.Equal(t, "text", found[0].Kind)
		assert.Equal(t, "[DEBUG] ready", found[0].Text)
	})
	t.Run("deep content JSON is unchecked", func(t *testing.T) {
		deep := strings.Repeat("[", 130) + `"alice@example.com"` + strings.Repeat("]", 130)
		body := `{"metadata":{"deep":` + deep + `}}`
		fields := buildRequestTextFields([]byte(body), "openai")
		require.NotEmpty(t, fields)
		var unchecked []requestTextField
		for _, field := range fields {
			if field.Unchecked == "too_deep" {
				unchecked = append(unchecked, field)
			}
		}
		require.Len(t, unchecked, 1)
		assert.Equal(t, "json", unchecked[0].Kind)
		assert.Contains(t, unchecked[0].Path, "/metadata/deep")
		assert.Contains(t, unchecked[0].Text, "alice@example.com")
	})
	t.Run("quoted JSON string is scanned as JSON", func(t *testing.T) {
		source := `"alice@example.com"`
		fields := buildRequestTextFields(marshalBody(source), "openai_responses")
		found := findTextFields(fields, "/input/0/output")
		require.Len(t, found, 1)
		assert.Equal(t, "json", found[0].Kind)
		require.Len(t, found[0].Tokens, 1)
		assert.Equal(t, requestTextToken{Kind: "string", Text: "alice@example.com", Start: 0, End: 19}, found[0].Tokens[0])
	})
}

func TestRequestTextFieldsProtocols(t *testing.T) {
	t.Run("openai messages, tools and metadata", func(t *testing.T) {
		body := `{"model":"gpt","messages":[
			{"role":"user","content":[{"type":"text","text":"hello"},{"type":"image_url","image_url":{"url":"[media:0]"}}]},
			{"role":"assistant","refusal":"no","name":"assistant name","tool_calls":[{"function":{"name":"lookup","arguments":"{\"email\":\"a@example.com\"}"}}]},
			{"role":"user","content":[{"type":"tool_use","name":"tool","input":{"query":"q","count":2}}]}
		],"tools":[{"type":"function","function":{"name":"f","description":"help"}}],
		"metadata":{"a/b~c":"value"},"tool_choice":"auto","query":"search"}`
		fields := buildRequestTextFields([]byte(body), "openai")
		texts := fieldTexts(fields)
		for _, want := range []string{
			"text:/messages/0/content/0/text=hello",
			"text:/messages/1/refusal=no",
			"text:/messages/1/name=assistant name",
			"text:/messages/1/tool_calls/0/function/name=lookup",
			"json:/messages/1/tool_calls/0/function/arguments={\"email\":\"a@example.com\"}",
			"text:/messages/2/content/0/name=tool",
			"text:/messages/2/content/0/input/query=q",
			"number:/messages/2/content/0/input/count=2",
			"key:/messages/2/content/0/input=query",
			"key:/messages/2/content/0/input=count",
			"text:/tools/0/function/name=f",
			"text:/tools/0/function/description=help",
			"key:/tools/0=type",
			"key:/tools/0=function",
			"text:/metadata/a~1b~0c=value",
			"text:/tool_choice=auto",
			"text:/query=search",
		} {
			assert.Contains(t, texts, want)
		}
		assert.NotContains(t, texts, "text:/model=gpt")
		assert.NotContains(t, strings.Join(texts, "\n"), "[media:0]")
	})

	t.Run("responses instructions, input, reasoning and refusal", func(t *testing.T) {
		body := `{"instructions":[{"role":"system","content":[{"type":"input_text","text":"rules"}]}],
			"input":[
				{"type":"message","role":"user","content":[{"type":"input_text","text":"question"}]},
				{"type":"function_call","name":"f","arguments":"{\"n\":13812345678}"},
				{"type":"custom_tool_call","input":"plain code"},
				{"type":"local_shell_call_output","output":{"stdout":"out","count":3}},
				{"type":"reasoning","summary":[{"type":"summary_text","text":"thought"}]},
				{"type":"refusal","refusal":"cannot"},
				{"type":"output_text","text":"direct"}
			]}`
		fields := buildRequestTextFields([]byte(body), "openai_responses")
		texts := fieldTexts(fields)
		for _, want := range []string{
			"text:/instructions/0/content/0/text=rules",
			"text:/input/0/content/0/text=question",
			"text:/input/1/name=f",
			"json:/input/1/arguments={\"n\":13812345678}",
			"text:/input/2/input=plain code",
			"text:/input/3/output/stdout=out",
			"number:/input/3/output/count=3",
			"text:/input/4/summary/0/text=thought",
			"text:/input/5/refusal=cannot",
			"text:/input/6/text=direct",
		} {
			assert.Contains(t, texts, want)
		}
	})

	t.Run("claude system, content and documents", func(t *testing.T) {
		body := `{"system":[{"type":"text","text":"be useful"}],
			"messages":[{"role":"user","content":[
				{"type":"text","text":"hi"},
				{"type":"document","source":{"type":"text","data":"doc text"}},
				{"type":"tool_use","name":"find","input":{"term":"x"}},
				{"type":"tool_result","tool_use_id":"t1","content":[{"type":"search_result","title":"match","content":"body"}]},
				{"type":"tool_result","tool_use_id":"t2","content":"result"}
			]}]}`
		fields := buildRequestTextFields([]byte(body), "claude")
		texts := fieldTexts(fields)
		for _, want := range []string{
			"text:/system/0/text=be useful",
			"text:/messages/0/content/0/text=hi",
			"text:/messages/0/content/1/source/data=doc text",
			"text:/messages/0/content/2/name=find",
			"text:/messages/0/content/2/input/term=x",
			"text:/messages/0/content/3/content/0/title=match",
			"text:/messages/0/content/3/content/0/content=body",
			"text:/messages/0/content/4/content=result",
		} {
			assert.Contains(t, texts, want)
		}
	})

	t.Run("gemini contents, instruction and function calls", func(t *testing.T) {
		body := `{"systemInstruction":{"parts":[{"text":"system"}]},
			"contents":[{"parts":[
				{"text":"hello"},
				{"thought":true,"text":"hidden"},
				{"functionCall":{"name":"f","args":{"q":"search"}}},
				{"functionResponse":{"name":"f","response":{"answer":"42","n":7}}},
				{"executableCode":{"language":"PYTHON","code":"print(1)"}},
				{"codeExecutionResult":{"output":"1"}},
				{"inline_data":{"mime_type":"image/png","data":"[media:1]"}}
			]}]}`
		fields := buildRequestTextFields([]byte(body), "gemini")
		texts := fieldTexts(fields)
		for _, want := range []string{
			"text:/systemInstruction/parts/0/text=system",
			"text:/contents/0/parts/0/text=hello",
			"text:/contents/0/parts/2/functionCall/name=f",
			"text:/contents/0/parts/2/functionCall/args/q=search",
			"text:/contents/0/parts/3/functionResponse/name=f",
			"text:/contents/0/parts/3/functionResponse/response/answer=42",
			"number:/contents/0/parts/3/functionResponse/response/n=7",
			"text:/contents/0/parts/4/executableCode/code=print(1)",
			"text:/contents/0/parts/5/codeExecutionResult/output=1",
		} {
			assert.Contains(t, texts, want)
		}
		assert.NotContains(t, strings.Join(texts, "\n"), "hidden")
		assert.NotContains(t, strings.Join(texts, "\n"), "[media:1]")
	})

	t.Run("task, embedding and search fields", func(t *testing.T) {
		task := `{"prompt":"top","input":{"prompt":"inner","negativePrompt":"neg","messages":[{"content":"msg"}]},
			"parameters":{"negative_prompt":"param neg"},"instances":[{"prompt":"instance"}],
			"lyrics":"la la","content":[{"text":"content text"}],"metadata":{"k":"v"}}`
		for _, want := range []string{
			"text:/prompt=top",
			"text:/input/prompt=inner",
			"text:/input/negativePrompt=neg",
			"text:/input/messages/0/content=msg",
			"text:/parameters/negative_prompt=param neg",
			"text:/instances/0/prompt=instance",
			"text:/lyrics=la la",
			"text:/content/0/text=content text",
			"text:/metadata/k=v",
		} {
			assert.Contains(t, fieldTexts(buildRequestTextFields([]byte(task), "task")), want)
		}

		embedding := `{"content":{"parts":[{"text":"one"}]},"requests":[{"content":{"parts":[{"text":"two"}]}}]}`
		texts := fieldTexts(buildRequestTextFields([]byte(embedding), "embedding"))
		assert.Contains(t, texts, "text:/content/parts/0/text=one")
		assert.Contains(t, texts, "text:/requests/0/content/parts/0/text=two")

		search := `{"query":"q","ori_question":"oq","url":"https://example.com/?a=b","ref_text":"ref",
			"documents":["doc",{"text":"nested"}],"commands":{"search_query":[{"q":"cmd","recency":1}]}}`
		texts = fieldTexts(buildRequestTextFields([]byte(search), "rerank"))
		for _, want := range []string{
			"text:/query=q",
			"text:/ori_question=oq",
			"text:/url=https://example.com/?a=b",
			"text:/ref_text=ref",
			"text:/documents/0=doc",
			"text:/documents/1/text=nested",
			"text:/commands/search_query/0/q=cmd",
			"number:/commands/search_query/0/recency=1",
		} {
			assert.Contains(t, texts, want)
		}
	})

	t.Run("form text fields", func(t *testing.T) {
		body := `{"model":"gpt-image-1","stream":"s","prompt":"draw it","tag":["one","two"],"n":1,"empty":""}`
		fields := buildRequestTextFieldsFor([]byte(body), "openai_image", true)
		texts := fieldTexts(fields)
		assert.Equal(t, []string{
			"text:/prompt=draw it",
			"text:/tag/0=one",
			"text:/tag/1=two",
			"number:/n=1",
		}, texts)
		assert.NotContains(t, texts, "text:/model=gpt-image-1")
		assert.NotContains(t, texts, "text:/stream=s")
	})

	t.Run("exact media placeholders and unsupported input are skipped", func(t *testing.T) {
		body := `{"messages":[{"role":"user","content":[{"type":"text","text":"[media:0]"},{"type":"text","text":"mail [media:0]"}]}]}`
		texts := fieldTexts(buildRequestTextFields([]byte(body), "openai"))
		assert.NotContains(t, texts, "text:/messages/0/content/0/text=[media:0]")
		assert.Contains(t, texts, "text:/messages/0/content/1/text=mail [media:0]")
		assert.Empty(t, buildRequestTextFields([]byte(body), "unknown"))
		assert.Empty(t, buildRequestTextFields([]byte("not json"), "openai"))
		assert.Empty(t, buildRequestTextFields([]byte(`[]`), "openai"))
	})
}

func TestTransformTextUtilities(t *testing.T) {
	plugin, err := CompilePlugin(`export const meta = {apiVersion: 1, key: "rp-text-utils", name: "Text utilities", version: "1.0.0", author: {name: "Test"},
configSchema: {type: "object", properties: {readFields: {type: "boolean", title: "Read fields"}}}};
export function validateConfig(config) {
	const window = utils.regexWindow("(?:ab|c){3}");
	if (window.window !== 6 || window.finite !== true) throw new Error("unexpected regex window");
	if (config.readFields === true) utils.textFields();
}
export function ingress(ctx, req) {
	const fields = utils.textFields();
	const window = utils.regexWindow("a{4}");
	return {action: "reject", code: "seen", message: JSON.stringify({count: fields.length, first: fields[0], window: window})};
}`, Options{})
	require.NoError(t, err)
	_, err = plugin.ValidateConfig(json.RawMessage(`{}`))
	require.NoError(t, err)
	_, err = plugin.ValidateConfig(json.RawMessage(`{"readFields":true}`))
	require.ErrorContains(t, err, "stage hooks only")

	tctx := TransformContext{Stage: "ingress", Format: "openai", Path: "/v1/chat/completions", Model: "gpt", Config: json.RawMessage(`{}`)}
	result, err := plugin.CallTransform(context.Background(), tctx, TransformRequest{Body: json.RawMessage(`{"input":"hello"}`)})
	require.NoError(t, err)
	require.Equal(t, "reject", result.Action)
	var seen struct {
		Count  int              `json:"count"`
		First  requestTextField `json:"first"`
		Window struct {
			Window int  `json:"window"`
			Finite bool `json:"finite"`
		} `json:"window"`
	}
	require.NoError(t, json.Unmarshal([]byte(result.Message), &seen))
	assert.Equal(t, 1, seen.Count)
	assert.Equal(t, requestTextField{Path: "/input", Kind: "text", Text: "hello"}, seen.First)
	assert.Equal(t, 4, seen.Window.Window)
	assert.True(t, seen.Window.Finite)
}
