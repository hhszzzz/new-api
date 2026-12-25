package pluginkit

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/MoeForge/moego/regexp"
	"github.com/MoeForge/moejs"
	"github.com/tidwall/gjson"
)

// transformRequestBody carries the serialized request body and form flag of
// the stage hook call for utils.textFields, which reads it from the call
// context so no request data lives on a pooled runtime.
type transformRequestBody struct {
	body []byte
	form bool
}

type transformRequestBodyKey struct{}

func (c *runtimeCall) textFields(r *moejs.Realm) (moejs.Value, error) {
	if c.transform == nil {
		return moejs.Undefined(), fmt.Errorf("utils.textFields is available in request processing stage hooks only")
	}
	request, ok := c.ctx.Value(transformRequestBodyKey{}).(transformRequestBody)
	if !ok {
		return moejs.Undefined(), fmt.Errorf("utils.textFields is available in request processing stage hooks only")
	}
	fields := buildRequestTextFieldsFor(request.body, c.transform.Format, request.form)
	encoded, err := marshalJSON(fields)
	if err != nil {
		return moejs.Undefined(), err
	}
	return c.runtime.ParseJSONString(string(encoded))
}

// requestTextField is one piece of request content a stage hook may inspect
// or rewrite through utils.textFields:
//
//   - kind "text": a string value; path points at it.
//   - kind "number": a JSON number value; path points at it, read-only.
//   - kind "key": an object member name inside content JSON; path names its
//     object, read-only.
//   - kind "json": a string value holding serialized JSON (such as tool call
//     arguments or tool output). text is the source string; tokens lists its
//     decoded string values, object keys and number tokens with UTF-16 offsets
//     over text. unchecked is "invalid" or "too_deep" when the serialized JSON
//     could not be scanned.
type requestTextField struct {
	Path      string             `json:"path"`
	Kind      string             `json:"kind"`
	Text      string             `json:"text"`
	Tokens    []requestTextToken `json:"tokens,omitempty"`
	Unchecked string             `json:"unchecked,omitempty"`
}

type requestTextToken struct {
	Kind  string `json:"kind"` // "string", "key" or "number"
	Text  string `json:"text"`
	Start int    `json:"start"` // UTF-16 code units into the serialized source
	End   int    `json:"end"`
}

var (
	exactMediaPlaceholder = regexp.MustCompile(`^\[media:[0-9]{1,6}(?::[0-9a-f]{32})?\]$`)
	unicodeEscapePattern  = regexp.MustCompile(`\\u[0-9a-fA-F]{4}`)
)

var supportedTextFieldFormats = map[string]bool{
	"openai":                      true,
	"openai_responses":            true,
	"openai_responses_compaction": true,
	"claude":                      true,
	"gemini":                      true,
	"embedding":                   true,
	"rerank":                      true,
	"openai_image":                true,
	"openai_audio":                true,
	"openai_realtime":             true,
	"openai_alpha_search":         true,
	"deepseek_tools":              true,
	"task":                        true,
	"mj_proxy":                    true,
}

var textPartTypes = map[string]bool{"text": true, "input_text": true, "output_text": true}

var toolResultControlKeys = map[string]bool{
	"type": true, "id": true, "tool_use_id": true, "call_id": true, "role": true, "status": true,
}

const maxSerializedJSONDepth = 128

// buildRequestTextFields returns the canonical content fields of a request
// body in format. It returns an empty list for formats without a field model.
func buildRequestTextFields(body []byte, format string) []requestTextField {
	return buildRequestTextFieldsFor(body, format, false)
}

// buildRequestTextFieldsFor also handles form bodies, whose body is the JSON
// object of the form's text fields: every field except routing fields model
// and stream contributes its string values.
func buildRequestTextFieldsFor(body []byte, format string, form bool) []requestTextField {
	fields := []requestTextField{}
	if !supportedTextFieldFormats[format] || len(body) == 0 || !gjson.ValidBytes(body) {
		return fields
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return fields
	}
	collector := fieldCollector{fields: fields}
	if form {
		root.ForEach(func(key, value gjson.Result) bool {
			if key.Str != "model" && key.Str != "stream" {
				collector.addValue(keyPath("", key.Str), value, false)
			}
			return true
		})
		return collector.fields
	}
	collector.collectRequest(root)
	return collector.fields
}

type fieldCollector struct {
	fields []requestTextField
	depth  int
}

// enter bounds recursion over request content JSON. A value past the limit is
// reported unchecked so a hook can fail closed rather than miss content.
func (c *fieldCollector) enter(path string, value gjson.Result) bool {
	if c.depth >= maxSerializedJSONDepth {
		text := strings.TrimSpace(value.Raw)
		if text == "" {
			text = value.String()
		}
		c.fields = append(c.fields, requestTextField{Path: path, Kind: "json", Text: text, Unchecked: "too_deep"})
		return false
	}
	c.depth++
	return true
}

func (c *fieldCollector) leave() {
	c.depth--
}

func (c *fieldCollector) addText(path, text string) {
	if text == "" || exactMediaPlaceholder.MatchString(text) {
		return
	}
	c.fields = append(c.fields, requestTextField{Path: path, Kind: "text", Text: text})
}

func (c *fieldCollector) addNumber(path string, value gjson.Result) {
	text := strings.TrimSpace(value.Raw)
	if text == "" {
		text = value.String()
	}
	c.fields = append(c.fields, requestTextField{Path: path, Kind: "number", Text: text})
}

func (c *fieldCollector) addKey(path, key string) {
	if key == "" {
		return
	}
	c.fields = append(c.fields, requestTextField{Path: path, Kind: "key", Text: key})
}

func pointerSegment(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "~", "~0"), "/", "~1")
}

func indexPath(path string, index int) string {
	return path + "/" + strconv.Itoa(index)
}

func keyPath(path, key string) string {
	return path + "/" + pointerSegment(key)
}

// addValue records every string and number value (and, when includeKeys is
// true, every object member name) below value.
func (c *fieldCollector) addValue(path string, value gjson.Result, includeKeys bool) {
	if !c.enter(path, value) {
		return
	}
	defer c.leave()
	switch {
	case value.Type == gjson.String:
		c.addText(path, value.Str)
	case value.Type == gjson.Number:
		c.addNumber(path, value)
	case value.IsArray():
		for index, item := range value.Array() {
			c.addValue(indexPath(path, index), item, includeKeys)
		}
	case value.IsObject():
		value.ForEach(func(key, member gjson.Result) bool {
			if includeKeys {
				c.addKey(path, key.Str)
			}
			c.addValue(keyPath(path, key.Str), member, includeKeys)
			return true
		})
	}
}

// addJSONValue treats a tool argument or response field: a string may hold
// serialized JSON, an object or array is content JSON, and a number is a
// number value.
func (c *fieldCollector) addJSONValue(path string, value gjson.Result) {
	switch {
	case value.Type == gjson.String:
		c.addSerialized(path, value.Str)
	case value.Type == gjson.Number:
		c.addNumber(path, value)
	default:
		c.addValue(path, value, true)
	}
}

func (c *fieldCollector) addSerialized(path, source string) {
	trimmed := strings.TrimLeft(source, " \t\r\n")
	if trimmed == "" {
		return
	}
	switch trimmed[0] {
	case '{', '[', '"':
	default:
		c.addText(path, source)
		return
	}
	tokens, reason := scanSerializedJSON(source)
	if reason != "" {
		if reason == "invalid" && !unicodeEscapePattern.MatchString(source) {
			c.addText(path, source)
			return
		}
		c.fields = append(c.fields, requestTextField{Path: path, Kind: "json", Text: source, Unchecked: reason})
		return
	}
	c.fields = append(c.fields, requestTextField{Path: path, Kind: "json", Text: source, Tokens: tokens})
}

func (c *fieldCollector) collectToolResult(path string, value gjson.Result) {
	if !c.enter(path, value) {
		return
	}
	defer c.leave()
	switch {
	case value.Type == gjson.String:
		c.addText(path, value.Str)
	case value.Type == gjson.Number:
		c.addNumber(path, value)
	case value.IsArray():
		for index, item := range value.Array() {
			c.collectToolResult(indexPath(path, index), item)
		}
	case value.IsObject():
		value.ForEach(func(key, member gjson.Result) bool {
			if !toolResultControlKeys[key.Str] {
				c.collectToolResult(keyPath(path, key.Str), member)
			}
			return true
		})
	}
}

func (c *fieldCollector) collectContent(path string, content gjson.Result, inToolResult bool) {
	if !c.enter(path, content) {
		return
	}
	defer c.leave()
	if content.Type == gjson.String {
		c.addText(path, content.Str)
		return
	}
	if !content.IsArray() {
		return
	}
	for index, part := range content.Array() {
		partPath := indexPath(path, index)
		if part.Type == gjson.String {
			c.addText(partPath, part.Str)
			continue
		}
		if !part.IsObject() {
			continue
		}
		if thought := part.Get("thought"); thought.Type == gjson.True {
			continue
		}
		typeResult := part.Get("type")
		partType := ""
		if typeResult.Type == gjson.String {
			partType = typeResult.Str
		}
		if textResult := part.Get("text"); textResult.Type == gjson.String && (partType == "" || textPartTypes[partType]) {
			c.addText(partPath+"/text", textResult.Str)
			continue
		}
		switch {
		case partType == "tool_use":
			if name := part.Get("name"); name.Type == gjson.String {
				c.addText(partPath+"/name", name.Str)
			}
			if input := part.Get("input"); input.Exists() && input.Type != gjson.Null {
				c.addJSONValue(partPath+"/input", input)
			}
		case partType == "tool_result":
			c.collectContent(partPath+"/content", part.Get("content"), true)
		case partType == "document":
			source := part.Get("source")
			if source.IsObject() {
				switch source.Get("type").Str {
				case "text":
					if data := source.Get("data"); data.Type == gjson.String {
						c.addText(partPath+"/source/data", data.Str)
					}
				case "content":
					c.collectContent(partPath+"/source/content", source.Get("content"), inToolResult)
				}
			}
		case part.Get("functionCall").IsObject() || part.Get("function_call").IsObject():
			callKey := "functionCall"
			if !part.Get("functionCall").IsObject() {
				callKey = "function_call"
			}
			call := part.Get(callKey)
			if name := call.Get("name"); name.Type == gjson.String {
				c.addText(partPath+"/"+callKey+"/name", name.Str)
			}
			if args := call.Get("args"); args.Exists() && args.Type != gjson.Null {
				c.addJSONValue(partPath+"/"+callKey+"/args", args)
			}
		case part.Get("functionResponse").IsObject() || part.Get("function_response").IsObject():
			responseKey := "functionResponse"
			if !part.Get("functionResponse").IsObject() {
				responseKey = "function_response"
			}
			response := part.Get(responseKey)
			if name := response.Get("name"); name.Type == gjson.String {
				c.addText(partPath+"/"+responseKey+"/name", name.Str)
			}
			if body := response.Get("response"); body.Exists() && body.Type != gjson.Null {
				c.addValue(partPath+"/"+responseKey+"/response", body, false)
			}
		case part.Get("executableCode").IsObject():
			if code := part.Get("executableCode").Get("code"); code.Type == gjson.String {
				c.addText(partPath+"/executableCode/code", code.Str)
			}
		case part.Get("codeExecutionResult").IsObject():
			if output := part.Get("codeExecutionResult").Get("output"); output.Type == gjson.String {
				c.addText(partPath+"/codeExecutionResult/output", output.Str)
			}
		case inToolResult && partType != "image":
			c.collectToolResult(partPath, part)
		}
	}
}

func (c *fieldCollector) collectResponsesItem(path string, item gjson.Result) {
	if !c.enter(path, item) {
		return
	}
	defer c.leave()
	if item.Type == gjson.String {
		c.addText(path, item.Str)
		return
	}
	if !item.IsObject() {
		return
	}
	if name := item.Get("name"); name.Type == gjson.String {
		c.addText(path+"/name", name.Str)
	}
	if content := item.Get("content"); content.Exists() && content.Type != gjson.Null {
		c.collectContent(path+"/content", content, false)
		return
	}
	itemType := item.Get("type").Str
	switch {
	case itemType == "function_call":
		if arguments := item.Get("arguments"); arguments.Exists() && arguments.Type != gjson.Null {
			c.addJSONValue(path+"/arguments", arguments)
		}
	case itemType == "custom_tool_call":
		if input := item.Get("input"); input.Exists() && input.Type != gjson.Null {
			c.addJSONValue(path+"/input", input)
		}
	case itemType == "function_call_output" || itemType == "custom_tool_call_output" || itemType == "local_shell_call_output":
		output := item.Get("output")
		if output.Type == gjson.String {
			c.addSerialized(path+"/output", output.Str)
		} else if output.IsArray() {
			c.collectContent(path+"/output", output, false)
		} else if output.IsObject() {
			c.addValue(path+"/output", output, true)
		}
	case itemType == "reasoning":
		if summary := item.Get("summary"); summary.IsArray() {
			for index, entry := range summary.Array() {
				if entry.IsObject() {
					if text := entry.Get("text"); text.Type == gjson.String {
						c.addText(indexPath(path+"/summary", index)+"/text", text.Str)
					}
				}
			}
		}
	case itemType == "refusal":
		if refusal := item.Get("refusal"); refusal.Type == gjson.String {
			c.addText(path+"/refusal", refusal.Str)
		}
	case textPartTypes[itemType] || itemType == "":
		if text := item.Get("text"); text.Type == gjson.String {
			c.addText(path+"/text", text.Str)
		}
	}
}

func (c *fieldCollector) collectMessages(root gjson.Result) {
	messages := root.Get("messages")
	if !messages.IsArray() {
		return
	}
	for index, message := range messages.Array() {
		if !message.IsObject() {
			continue
		}
		base := indexPath("/messages", index)
		if content := message.Get("content"); content.Exists() && content.Type != gjson.Null {
			c.collectContent(base+"/content", content, false)
		}
		if name := message.Get("name"); name.Type == gjson.String {
			c.addText(base+"/name", name.Str)
		}
		if refusal := message.Get("refusal"); refusal.Type == gjson.String {
			c.addText(base+"/refusal", refusal.Str)
		}
		if call := message.Get("function_call"); call.IsObject() {
			if name := call.Get("name"); name.Type == gjson.String {
				c.addText(base+"/function_call/name", name.Str)
			}
			if arguments := call.Get("arguments"); arguments.Exists() && arguments.Type != gjson.Null {
				c.addJSONValue(base+"/function_call/arguments", arguments)
			}
		}
		if tools := message.Get("tools"); tools.Exists() && tools.Type != gjson.Null {
			c.addValue(base+"/tools", tools, true)
		}
		if toolChoice := message.Get("tool_choice"); toolChoice.Exists() && toolChoice.Type != gjson.Null {
			c.addValue(base+"/tool_choice", toolChoice, true)
		}
		calls := message.Get("tool_calls")
		if !calls.IsArray() {
			continue
		}
		for callIndex, call := range calls.Array() {
			if !call.IsObject() {
				continue
			}
			callPath := indexPath(base+"/tool_calls", callIndex)
			if custom := call.Get("custom"); custom.Exists() && custom.Type != gjson.Null {
				c.addValue(callPath+"/custom", custom, true)
				continue
			}
			if function := call.Get("function"); function.IsObject() {
				if name := function.Get("name"); name.Type == gjson.String {
					c.addText(callPath+"/function/name", name.Str)
				}
				if arguments := function.Get("arguments"); arguments.Exists() && arguments.Type != gjson.Null {
					c.addJSONValue(callPath+"/function/arguments", arguments)
				}
			}
		}
	}
}

func (c *fieldCollector) collectRequest(root gjson.Result) {
	c.collectMessages(root)

	if system := root.Get("system"); system.Exists() && system.Type != gjson.Null {
		c.collectContent("/system", system, false)
	}

	if instructions := root.Get("instructions"); instructions.Exists() && instructions.Type != gjson.Null {
		if instructions.IsArray() {
			for index, item := range instructions.Array() {
				c.collectResponsesItem(indexPath("/instructions", index), item)
			}
		} else {
			c.collectContent("/instructions", instructions, false)
		}
	}

	if prompt := root.Get("prompt"); prompt.Exists() && prompt.Type != gjson.Null {
		if prompt.IsObject() {
			c.addValue("/prompt", prompt, true)
		} else {
			c.collectContent("/prompt", prompt, false)
		}
	}

	if input := root.Get("input"); input.Exists() && input.Type != gjson.Null {
		switch {
		case input.Type == gjson.String:
			c.addText("/input", input.Str)
		case input.IsArray():
			for index, item := range input.Array() {
				c.collectResponsesItem(indexPath("/input", index), item)
			}
		case input.IsObject():
			if prompt := input.Get("prompt"); prompt.Exists() && prompt.Type != gjson.Null {
				c.collectContent("/input/prompt", prompt, false)
			}
			for _, name := range []string{"negative_prompt", "negativePrompt"} {
				if value := input.Get(name); value.Exists() && value.Type != gjson.Null {
					c.collectContent("/input/"+name, value, false)
				}
			}
			if messages := input.Get("messages"); messages.IsArray() {
				for index, message := range messages.Array() {
					if !message.IsObject() {
						continue
					}
					if content := message.Get("content"); content.Exists() && content.Type != gjson.Null {
						c.collectContent(indexPath("/input/messages", index)+"/content", content, false)
					}
				}
			}
		}
	}

	if contents := root.Get("contents"); contents.IsArray() {
		for index, content := range contents.Array() {
			if content.IsObject() {
				c.collectContent(indexPath("/contents", index)+"/parts", content.Get("parts"), false)
			}
		}
	}

	for _, name := range []string{"systemInstruction", "system_instruction"} {
		instruction := root.Get(name)
		if !instruction.Exists() || instruction.Type == gjson.Null {
			continue
		}
		if instruction.IsObject() {
			c.collectContent("/"+name+"/parts", instruction.Get("parts"), false)
		} else {
			c.collectContent("/"+name, instruction, false)
		}
	}

	if tools := root.Get("tools"); tools.Exists() && tools.Type != gjson.Null {
		c.addValue("/tools", tools, true)
	}
	if functions := root.Get("functions"); functions.Exists() && functions.Type != gjson.Null {
		c.addValue("/functions", functions, true)
	}
	if toolChoice := root.Get("tool_choice"); toolChoice.Exists() && toolChoice.Type != gjson.Null {
		c.addValue("/tool_choice", toolChoice, true)
	}
	if responseFormat := root.Get("response_format"); responseFormat.Exists() && responseFormat.Type != gjson.Null {
		c.addValue("/response_format", responseFormat, true)
	}
	if functionCall := root.Get("function_call"); functionCall.Exists() && functionCall.Type != gjson.Null {
		c.addValue("/function_call", functionCall, true)
	}
	if text := root.Get("text"); text.Exists() && text.Type != gjson.Null {
		c.addValue("/text", text, true)
	}
	if metadata := root.Get("metadata"); metadata.Exists() && metadata.Type != gjson.Null {
		c.addValue("/metadata", metadata, true)
	}

	if content := root.Get("content"); content.Exists() && content.Type != gjson.Null {
		if content.IsObject() && content.Get("parts").IsArray() {
			c.collectContent("/content/parts", content.Get("parts"), false)
		} else if content.IsArray() {
			c.collectContent("/content", content, false)
		}
	}

	if requests := root.Get("requests"); requests.IsArray() {
		for index, request := range requests.Array() {
			if !request.IsObject() {
				continue
			}
			content := request.Get("content")
			if content.IsObject() {
				c.collectContent(indexPath("/requests", index)+"/content/parts", content.Get("parts"), false)
			}
		}
	}

	if query := root.Get("query"); query.Exists() && query.Type != gjson.Null {
		if query.Type == gjson.String {
			c.addText("/query", query.Str)
		} else {
			c.addValue("/query", query, true)
		}
	}
	if oriQuestion := root.Get("ori_question"); oriQuestion.Type == gjson.String {
		c.addText("/ori_question", oriQuestion.Str)
	}
	if url := root.Get("url"); url.Exists() && url.Type != gjson.Null {
		if url.Type == gjson.String {
			c.addText("/url", url.Str)
		} else {
			c.addValue("/url", url, true)
		}
	}
	if refText := root.Get("ref_text"); refText.Exists() && refText.Type != gjson.Null {
		c.addValue("/ref_text", refText, true)
	}
	if documents := root.Get("documents"); documents.IsArray() {
		for index, document := range documents.Array() {
			c.addValue(indexPath("/documents", index), document, true)
		}
	}
	if commands := root.Get("commands"); commands.IsObject() {
		if searchQuery := commands.Get("search_query"); searchQuery.IsArray() {
			for index, entry := range searchQuery.Array() {
				c.addValue(indexPath("/commands/search_query", index), entry, false)
			}
		}
	}
	for _, name := range []string{"negative_prompt", "negativePrompt", "lyrics", "gpt_description_prompt"} {
		value := root.Get(name)
		if value.Exists() && value.Type != gjson.Null {
			c.collectContent("/"+name, value, false)
		}
	}
	if parameters := root.Get("parameters"); parameters.IsObject() {
		if negative := parameters.Get("negative_prompt"); negative.Exists() && negative.Type != gjson.Null {
			c.collectContent("/parameters/negative_prompt", negative, false)
		}
	}
	if instances := root.Get("instances"); instances.IsArray() {
		for index, instance := range instances.Array() {
			if !instance.IsObject() {
				continue
			}
			if prompt := instance.Get("prompt"); prompt.Exists() && prompt.Type != gjson.Null {
				c.collectContent(indexPath("/instances", index)+"/prompt", prompt, false)
			}
		}
	}
}

// utf16Indexer converts byte offsets in a string to UTF-16 code unit offsets,
// moving forward only. Token offsets are recorded in source order.
type utf16Indexer struct {
	source string
	pos    int
	units  int
}

func (u *utf16Indexer) at(bytePos int) int {
	if bytePos > len(u.source) {
		bytePos = len(u.source)
	}
	for u.pos < bytePos {
		character, size := utf8.DecodeRuneInString(u.source[u.pos:])
		if character > 0xFFFF {
			u.units += 2
		} else {
			u.units++
		}
		u.pos += size
	}
	return u.units
}

type serializedJSONScanner struct {
	source  string
	pos     int
	depth   int
	indexer utf16Indexer
	tokens  []requestTextToken
	failure string
}

// scanSerializedJSON tokenizes serialized JSON and reports the decoded string
// values, object member names and numbers with their positions. It preserves
// duplicate members, number spellings and all other source text because it
// never rewrites or re-encodes the source.
func scanSerializedJSON(source string) ([]requestTextToken, string) {
	scanner := &serializedJSONScanner{source: source, indexer: utf16Indexer{source: source}}
	scanner.skipWhitespace()
	if !scanner.parseValue(0) {
		return nil, scanner.failure
	}
	scanner.skipWhitespace()
	if scanner.pos != len(scanner.source) {
		return nil, "invalid"
	}
	return scanner.tokens, ""
}

func (s *serializedJSONScanner) fail(reason string) bool {
	if s.failure == "" {
		s.failure = reason
	}
	return false
}

func (s *serializedJSONScanner) skipWhitespace() {
	for s.pos < len(s.source) {
		switch s.source[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			return
		}
	}
}

func (s *serializedJSONScanner) parseValue(depth int) bool {
	if depth > maxSerializedJSONDepth {
		return s.fail("too_deep")
	}
	s.skipWhitespace()
	if s.pos >= len(s.source) {
		return s.fail("invalid")
	}
	switch s.source[s.pos] {
	case '"':
		return s.parseString(false)
	case '{':
		return s.parseObject(depth)
	case '[':
		return s.parseArray(depth)
	case 't':
		return s.parseLiteral("true")
	case 'f':
		return s.parseLiteral("false")
	case 'n':
		return s.parseLiteral("null")
	default:
		return s.parseNumber()
	}
}

func (s *serializedJSONScanner) parseLiteral(literal string) bool {
	if !strings.HasPrefix(s.source[s.pos:], literal) {
		return s.fail("invalid")
	}
	s.pos += len(literal)
	return true
}

func (s *serializedJSONScanner) parseString(isKey bool) bool {
	if s.pos >= len(s.source) || s.source[s.pos] != '"' {
		return s.fail("invalid")
	}
	start := s.pos
	s.pos++
	for s.pos < len(s.source) {
		character := s.source[s.pos]
		if character == '\\' {
			s.pos += 2
			continue
		}
		if character == '"' {
			s.pos++
			raw := s.source[start:s.pos]
			var decoded string
			if err := unmarshalJSONString(raw, &decoded); err != nil {
				return s.fail("invalid")
			}
			kind := "string"
			if isKey {
				kind = "key"
			}
			s.tokens = append(s.tokens, requestTextToken{
				Kind:  kind,
				Text:  decoded,
				Start: s.indexer.at(start),
				End:   s.indexer.at(s.pos),
			})
			return true
		}
		if character < 0x20 {
			return s.fail("invalid")
		}
		s.pos++
	}
	return s.fail("invalid")
}

func (s *serializedJSONScanner) parseNumber() bool {
	start := s.pos
	if s.pos < len(s.source) && s.source[s.pos] == '-' {
		s.pos++
	}
	if s.pos >= len(s.source) {
		return s.fail("invalid")
	}
	if s.source[s.pos] == '0' {
		s.pos++
	} else if s.source[s.pos] >= '1' && s.source[s.pos] <= '9' {
		for s.pos < len(s.source) && s.source[s.pos] >= '0' && s.source[s.pos] <= '9' {
			s.pos++
		}
	} else {
		return s.fail("invalid")
	}
	if s.pos < len(s.source) && s.source[s.pos] == '.' {
		s.pos++
		digits := s.pos
		for s.pos < len(s.source) && s.source[s.pos] >= '0' && s.source[s.pos] <= '9' {
			s.pos++
		}
		if digits == s.pos {
			return s.fail("invalid")
		}
	}
	if s.pos < len(s.source) && (s.source[s.pos] == 'e' || s.source[s.pos] == 'E') {
		s.pos++
		if s.pos < len(s.source) && (s.source[s.pos] == '+' || s.source[s.pos] == '-') {
			s.pos++
		}
		digits := s.pos
		for s.pos < len(s.source) && s.source[s.pos] >= '0' && s.source[s.pos] <= '9' {
			s.pos++
		}
		if digits == s.pos {
			return s.fail("invalid")
		}
	}
	s.tokens = append(s.tokens, requestTextToken{
		Kind:  "number",
		Text:  s.source[start:s.pos],
		Start: s.indexer.at(start),
		End:   s.indexer.at(s.pos),
	})
	return true
}

func (s *serializedJSONScanner) parseObject(depth int) bool {
	s.pos++ // {
	s.skipWhitespace()
	if s.pos < len(s.source) && s.source[s.pos] == '}' {
		s.pos++
		return true
	}
	for {
		s.skipWhitespace()
		if !s.parseString(true) {
			return false
		}
		s.skipWhitespace()
		if s.pos >= len(s.source) || s.source[s.pos] != ':' {
			return s.fail("invalid")
		}
		s.pos++
		if !s.parseValue(depth + 1) {
			return false
		}
		s.skipWhitespace()
		if s.pos >= len(s.source) {
			return s.fail("invalid")
		}
		switch s.source[s.pos] {
		case '}':
			s.pos++
			return true
		case ',':
			s.pos++
		default:
			return s.fail("invalid")
		}
	}
}

func (s *serializedJSONScanner) parseArray(depth int) bool {
	s.pos++ // [
	s.skipWhitespace()
	if s.pos < len(s.source) && s.source[s.pos] == ']' {
		s.pos++
		return true
	}
	for {
		if !s.parseValue(depth + 1) {
			return false
		}
		s.skipWhitespace()
		if s.pos >= len(s.source) {
			return s.fail("invalid")
		}
		switch s.source[s.pos] {
		case ']':
			s.pos++
			return true
		case ',':
			s.pos++
		default:
			return s.fail("invalid")
		}
	}
}
