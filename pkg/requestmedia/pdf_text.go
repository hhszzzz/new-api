package requestmedia

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// readContent reads the text of contents, a content stream or an array of
// them, with the fonts and forms of resources.
func (e *pdfExtractor) readContent(contents, resources pdf.Value, depth int) {
	parts := []pdf.Value{contents}
	if contents.Kind() == pdf.Array {
		parts = parts[:0]
		for index := 0; index < contents.Len(); index++ {
			parts = append(parts, contents.Index(index))
		}
	}
	limit := min(maxPDFContentBytes, e.contentLeft)
	var data []byte
	for _, part := range parts {
		if part.Kind() != pdf.Stream || len(data) > limit {
			continue
		}
		read, ok := e.readStream(part, limit+1-len(data))
		if !ok {
			continue
		}
		data = append(append(data, read...), '\n')
	}
	if len(data) > limit {
		data, e.cut = data[:limit], true
	}
	e.contentLeft -= len(data)
	e.interpret(data, resources, depth)
}

// interpret reads the text operators of a content stream.
func (e *pdfExtractor) interpret(data []byte, resources pdf.Value, depth int) {
	lexer := pdfLexer{data: data}
	fonts := map[string]func(string) string{}
	decode := latin1Text
	var operands []pdfToken
	for count := 0; !e.done(); count++ {
		if count%4096 == 0 && e.source.late() {
			return
		}
		token := lexer.next()
		switch token.kind {
		case 0:
			return
		case '[':
			token = lexer.array()
		case '{':
			lexer.skipDict()
			token = pdfToken{kind: '{'}
		case 'k':
			operator := string(token.text)
			last := pdfToken{}
			if len(operands) > 0 {
				last = operands[len(operands)-1]
			}
			switch operator {
			case "BT", "T*":
				e.sink.newline()
			case "Td", "TD":
				if len(operands) >= 2 && operands[len(operands)-1].number() != 0 {
					e.sink.newline()
				}
			case "Tf":
				if len(operands) >= 2 && operands[len(operands)-2].kind == 'n' {
					name := string(operands[len(operands)-2].text)
					if fonts[name] == nil {
						fonts[name] = e.font(resources, name)
					}
					decode = fonts[name]
				}
			case "Tj":
				if last.kind == 's' {
					e.sink.write(decode(string(last.text)))
				}
			case "'", "\"":
				e.sink.newline()
				if last.kind == 's' {
					e.sink.write(decode(string(last.text)))
				}
			case "TJ":
				for _, item := range last.items {
					if item.kind == 's' {
						e.sink.write(decode(string(item.text)))
					} else if item.number() <= -250 {
						e.sink.write(" ")
					}
				}
			case "Do":
				if last.kind == 'n' && depth < maxPDFFormDepth {
					e.readForm(resources, string(last.text), depth)
				}
			case "BI":
				lexer.skipInlineImage()
			}
			operands = operands[:0]
			continue
		}
		if len(operands) == maxPDFOperands {
			operands = append(operands[:0], operands[1:]...)
		}
		operands = append(operands, token)
	}
}

func (e *pdfExtractor) readForm(resources pdf.Value, name string, depth int) {
	defer func() {
		if recover() != nil {
			e.failed = true
		}
	}()
	form := resources.Key("XObject").Key(name)
	if form.Kind() != pdf.Stream || form.Key("Subtype").Name() != "Form" {
		return
	}
	formResources := form.Key("Resources")
	if formResources.Kind() != pdf.Dict {
		formResources = resources
	}
	e.readContent(form, formResources, depth+1)
}

func latin1Text(raw string) string {
	runes := make([]rune, 0, len(raw))
	for index := 0; index < len(raw); index++ {
		runes = append(runes, rune(raw[index]))
	}
	return cleanPDFText(string(runes))
}

// cleanPDFText keeps valid, printable text and line breaks.
func cleanPDFText(text string) string {
	if !strings.ContainsFunc(text, func(char rune) bool {
		return char == utf8.RuneError || unicode.IsControl(char) && char != '\n' && char != '\t'
	}) {
		return text
	}
	return strings.Map(func(char rune) rune {
		if char == utf8.RuneError || unicode.IsControl(char) && char != '\n' && char != '\t' {
			return -1
		}
		return char
	}, strings.ToValidUTF8(text, ""))
}
