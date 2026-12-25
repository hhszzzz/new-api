package requestmedia

import (
	"strconv"
	"strings"
)

// pdfLexer reads PDF tokens from data.
type pdfLexer struct {
	data []byte
	pos  int
}

// pdfToken is one token. kind: 0 at the end, 'i' integer, 'r' real, 'n' name,
// 's' string, 'k' keyword, '[' and ']', '{' and '}' for << and >>, 'a' an
// array read by array, '!' a byte that starts no token.
type pdfToken struct {
	kind  byte
	text  []byte
	value int64
	items []pdfToken
}

func (t pdfToken) number() float64 {
	switch t.kind {
	case 'i':
		return float64(t.value)
	case 'r':
		number, _ := strconv.ParseFloat(string(t.text), 64)
		return number
	}
	return 0
}

func isPDFSpace(char byte) bool {
	return char == 0 || char == '\t' || char == '\n' || char == '\f' || char == '\r' || char == ' '
}

func isPDFDelimiter(char byte) bool {
	return strings.IndexByte("()<>[]{}/%", char) >= 0
}

func (l *pdfLexer) next() pdfToken {
	for l.pos < len(l.data) {
		if char := l.data[l.pos]; isPDFSpace(char) {
			l.pos++
		} else if char == '%' {
			for l.pos < len(l.data) && l.data[l.pos] != '\n' && l.data[l.pos] != '\r' {
				l.pos++
			}
		} else {
			break
		}
	}
	if l.pos >= len(l.data) {
		return pdfToken{}
	}
	switch char := l.data[l.pos]; char {
	case '[', ']':
		l.pos++
		return pdfToken{kind: char}
	case '<':
		if l.pos+1 < len(l.data) && l.data[l.pos+1] == '<' {
			l.pos += 2
			return pdfToken{kind: '{'}
		}
		return l.hexString()
	case '>':
		if l.pos+1 < len(l.data) && l.data[l.pos+1] == '>' {
			l.pos += 2
			return pdfToken{kind: '}'}
		}
		l.pos++
		return pdfToken{kind: '!'}
	case '(':
		return l.literalString()
	case '/':
		return l.name()
	case ')', '{', '}':
		l.pos++
		return pdfToken{kind: '!'}
	}
	start := l.pos
	for l.pos < len(l.data) && !isPDFSpace(l.data[l.pos]) && !isPDFDelimiter(l.data[l.pos]) {
		l.pos++
	}
	word := l.data[start:l.pos]
	if value, err := strconv.ParseInt(string(word), 10, 64); err == nil {
		return pdfToken{kind: 'i', value: value}
	}
	if _, err := strconv.ParseFloat(string(word), 64); err == nil && strings.Trim(string(word), "+-.0123456789") == "" {
		return pdfToken{kind: 'r', text: word}
	}
	return pdfToken{kind: 'k', text: word}
}

func (l *pdfLexer) name() pdfToken {
	l.pos++
	var name []byte
	for l.pos < len(l.data) && !isPDFSpace(l.data[l.pos]) && !isPDFDelimiter(l.data[l.pos]) {
		char := l.data[l.pos]
		if char == '#' && l.pos+2 < len(l.data) {
			if value, err := strconv.ParseUint(string(l.data[l.pos+1:l.pos+3]), 16, 8); err == nil {
				name = append(name, byte(value))
				l.pos += 3
				continue
			}
		}
		name = append(name, char)
		l.pos++
	}
	return pdfToken{kind: 'n', text: name}
}

func (l *pdfLexer) hexString() pdfToken {
	l.pos++
	var text []byte
	half := -1
	for l.pos < len(l.data) {
		char := l.data[l.pos]
		l.pos++
		if char == '>' {
			if half >= 0 {
				text = append(text, byte(half<<4))
			}
			return pdfToken{kind: 's', text: text}
		}
		digit := -1
		switch {
		case '0' <= char && char <= '9':
			digit = int(char - '0')
		case 'a' <= char && char <= 'f':
			digit = int(char-'a') + 10
		case 'A' <= char && char <= 'F':
			digit = int(char-'A') + 10
		case isPDFSpace(char):
			continue
		default:
			return pdfToken{kind: '!'}
		}
		if half < 0 {
			half = digit
		} else {
			text = append(text, byte(half<<4|digit))
			half = -1
		}
	}
	return pdfToken{kind: '!'}
}

func (l *pdfLexer) literalString() pdfToken {
	l.pos++
	var text []byte
	depth := 1
	for l.pos < len(l.data) {
		char := l.data[l.pos]
		l.pos++
		switch char {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return pdfToken{kind: 's', text: text}
			}
		case '\\':
			if l.pos >= len(l.data) {
				return pdfToken{kind: '!'}
			}
			escaped := l.data[l.pos]
			l.pos++
			switch escaped {
			case 'n':
				char = '\n'
			case 'r':
				char = '\r'
			case 't':
				char = '\t'
			case 'b':
				char = '\b'
			case 'f':
				char = '\f'
			case '\r':
				if l.pos < len(l.data) && l.data[l.pos] == '\n' {
					l.pos++
				}
				continue
			case '\n':
				continue
			default:
				if '0' <= escaped && escaped <= '7' {
					value := int(escaped - '0')
					for digits := 1; digits < 3 && l.pos < len(l.data) && '0' <= l.data[l.pos] && l.data[l.pos] <= '7'; digits++ {
						value = value<<3 | int(l.data[l.pos]-'0')
						l.pos++
					}
					char = byte(value)
				} else {
					char = escaped
				}
			}
		}
		text = append(text, char)
	}
	return pdfToken{kind: '!'}
}

// array reads the tokens up to the matching ']' as one 'a' token: strings
// and numbers kept, at most maxPDFArrayItems, nested arrays skipped.
func (l *pdfLexer) array() pdfToken {
	array := pdfToken{kind: 'a'}
	for depth := 1; ; {
		token := l.next()
		switch token.kind {
		case 0:
			return array
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				return array
			}
		case 's', 'i', 'r':
			if depth == 1 && len(array.items) < maxPDFArrayItems {
				array.items = append(array.items, token)
			}
		}
	}
}

func (l *pdfLexer) skipDict() {
	for depth := 1; depth > 0; {
		switch l.next().kind {
		case 0:
			return
		case '{':
			depth++
		case '}':
			depth--
		}
	}
}

// skipInlineImage moves past an inline image: its parameters, ID, the image
// data and EI.
func (l *pdfLexer) skipInlineImage() {
	for {
		token := l.next()
		if token.kind == 0 {
			return
		}
		if token.kind == 'k' && string(token.text) == "ID" {
			break
		}
	}
	for l.pos+2 <= len(l.data) {
		if l.data[l.pos] == 'E' && l.data[l.pos+1] == 'I' && isPDFSpace(l.data[max(l.pos-1, 0)]) &&
			(l.pos+2 == len(l.data) || isPDFSpace(l.data[l.pos+2])) {
			l.pos += 2
			return
		}
		l.pos++
	}
	l.pos = len(l.data)
}
