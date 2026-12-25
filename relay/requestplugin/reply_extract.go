package requestplugin

import (
	"fmt"
	"slices"
	"strings"

	relaytypes "github.com/QuantumNous/new-api/relaykit/types"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type replyField struct {
	output  *replyOutput
	path    string
	text    string
	present bool
	// upTo is the output's received count once this text was added.
	upTo int
}

// answerFields reads the answer texts of a non-stream body in format. It
// returns false when the host cannot read the answer.
func (r *replyCheck) answerFields(format relaytypes.RelayFormat, body []byte) ([]replyField, bool) {
	answer := gjson.ParseBytes(body)
	if !answer.IsObject() {
		return nil, false
	}
	var fields []replyField
	readable := true
	switch format {
	case relaytypes.RelayFormatOpenAI:
		choices := answer.Get("choices")
		if !choices.IsArray() {
			return nil, false
		}
		for j, choice := range choices.Array() {
			content := choice.Get("message.content")
			switch content.Type {
			case gjson.String:
				fields = append(fields, replyField{output: r.output(choiceIndex(choice, j)), path: fmt.Sprintf("choices.%d.message.content", j), text: content.Str, present: true})
			case gjson.Null:
			default:
				// Content parts the host does not read.
				readable = readable && !content.Exists()
			}
		}
	case relaytypes.RelayFormatOpenAIResponses:
		items := answer.Get("output")
		if !items.IsArray() {
			return nil, false
		}
		for i, item := range items.Array() {
			if item.Get("type").Str != "message" {
				continue
			}
			for k, part := range item.Get("content").Array() {
				if text := part.Get("text"); part.Get("type").Str == "output_text" && text.Type == gjson.String {
					fields = append(fields, replyField{output: r.part(i, k), path: fmt.Sprintf("output.%d.content.%d.text", i, k), text: text.Str, present: true})
				}
			}
		}
	case relaytypes.RelayFormatClaude:
		blocks := answer.Get("content")
		if !blocks.IsArray() {
			return nil, false
		}
		for k, block := range blocks.Array() {
			if text := block.Get("text"); block.Get("type").Str == "text" && text.Type == gjson.String {
				fields = append(fields, replyField{output: r.output(k), path: fmt.Sprintf("content.%d.text", k), text: text.Str, present: true})
			}
		}
	case relaytypes.RelayFormatGemini:
		for j, candidate := range answer.Get("candidates").Array() {
			fields = append(fields, geminiFields(r, candidate, j)...)
		}
	default:
		return nil, false
	}
	return fields, readable
}

func choiceIndex(choice gjson.Result, position int) int {
	if index := choice.Get("index"); index.Type == gjson.Number {
		return int(index.Int())
	}
	return position
}

// geminiFields are the text parts of a candidate, thoughts left out; one
// output per candidate.
func geminiFields(r *replyCheck, candidate gjson.Result, position int) []replyField {
	var fields []replyField
	output := r.output(choiceIndex(candidate, position))
	for p, part := range candidate.Get("content.parts").Array() {
		if text := part.Get("text"); text.Type == gjson.String && !part.Get("thought").Bool() {
			fields = append(fields, replyField{output: output, path: fmt.Sprintf("candidates.%d.content.parts.%d.text", position, p), text: text.Str, present: true})
		}
	}
	return fields
}

// whole checks a non-stream answer: one call per instance with every output
// final. It returns the answer to send, nil when an instance stopped it; an
// answer the host cannot read is returned as it is and recorded as
// unchecked.
func (r *replyCheck) whole(format relaytypes.RelayFormat, body []byte) []byte {
	if !gjson.ValidBytes(body) {
		r.markUnchecked()
		return body
	}
	fields, readable := r.answerFields(format, body)
	if !readable {
		r.markUnchecked()
		return body
	}
	if len(fields) == 0 {
		return body
	}
	var batch []*replyOutput
	for _, field := range fields {
		if field.output.ended {
			// A later text part of the output starts here.
			field.output.marks = append(field.output.marks, len(field.output.pending))
		}
		r.add(field.output, field.text)
		if !field.output.ended {
			field.output.ended = true
			batch = append(batch, field.output)
		}
	}
	if !r.run(batch) {
		return nil
	}
	return fillFields(body, fields)
}

// fillFields writes each output's released text into its fields. Text that
// passed unchanged leaves them as they are. A whole answer splits it at the
// output's part marks, so each part keeps its own text; otherwise the first
// field takes it and the others are emptied.
func fillFields(body []byte, fields []replyField) []byte {
	for index, first := range fields {
		output := first.output
		if slices.ContainsFunc(fields[:index], func(field replyField) bool { return field.output == output }) {
			continue
		}
		var own []replyField
		var original strings.Builder
		for _, field := range fields[index:] {
			if field.output == output {
				own = append(own, field)
				original.WriteString(field.text)
			}
		}
		value := output.out
		output.out = ""
		output.released.WriteString(value)
		texts := make([]string, len(own))
		switch {
		case value == original.String():
			for i, field := range own {
				texts[i] = field.text
			}
		case len(own) > 1 && len(output.marks) == len(own)-1:
			from := 0
			for i, mark := range output.marks {
				mark = min(max(mark, from), len(value))
				texts[i], from = value[from:mark], mark
			}
			texts[len(own)-1] = value[from:]
		default:
			texts[0] = value
		}
		for i, field := range own {
			if texts[i] == field.text && field.present || texts[i] == "" && !field.present {
				continue
			}
			if next, err := sjson.SetBytes(body, field.path, texts[i]); err == nil {
				body = next
			}
		}
	}
	return body
}

// Modes of a replyWriter.
