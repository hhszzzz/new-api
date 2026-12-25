package requestmedia

import (
	"bytes"
	"strings"
	"unicode/utf16"

	"github.com/ledongthuc/pdf"
)

// font returns the text decoder of a font: its ToUnicode map read here, or
// the library's encoder for a font without one. The library's own ToUnicode
// reader sizes its tables from counts in the file, so it is never used.
func (e *pdfExtractor) font(resources pdf.Value, name string) (decode func(string) string) {
	decode = latin1Text
	defer func() {
		if recover() != nil {
			decode = latin1Text
		}
	}()
	font := resources.Key("Font").Key(name)
	// Building a decoder can take a while without a read of the file, which
	// is where the deadline is otherwise met.
	if font.Kind() != pdf.Dict || e.source.late() {
		return latin1Text
	}
	if toUnicode := font.Key("ToUnicode"); toUnicode.Kind() == pdf.Stream {
		if data, ok := e.readStream(toUnicode, maxPDFCMapBytes+1); ok && len(data) <= maxPDFCMapBytes {
			if cmap := parseToUnicode(data, e.source); cmap != nil {
				return cmap.decode
			}
		}
		return latin1Text
	}
	encoding := font.Key("Encoding")
	if encoding.Kind() == pdf.Dict && encoding.Key("Differences").Len() > maxPDFDifferences {
		return latin1Text
	}
	encoder := (&pdf.Font{V: font}).Encoder()
	if encoding.Kind() == pdf.Name && encoding.Name() == "UniGB-UCS2-H" {
		return func(raw string) string { return cleanPDFText(encoder.Decode(raw)) }
	}
	// The other encoders map one byte at a time; a table spares a walk of
	// the Differences array per byte.
	var table [256]string
	for code := range table {
		table[code] = cleanPDFText(encoder.Decode(string([]byte{byte(code)})))
	}
	return func(raw string) string {
		var text strings.Builder
		for index := 0; index < len(raw); index++ {
			text.WriteString(table[raw[index]])
		}
		return text.String()
	}
}

// toUnicodeMap is a font's ToUnicode CMap: the byte lengths of its codes
// and the text of each code.
type toUnicodeMap struct {
	spaces [4][][2]string
	codes  map[string]string
	// fallback is the code length when no code space range matches.
	fallback int
	// expanded counts the codes the ranges have walked, written or not.
	expanded int
	// source holds the deadline decoding stops at.
	source *pdfSource
}

// parseToUnicode reads the code space ranges, at most maxPDFCodespaceRanges,
// and the bfchar and bfrange entries of a ToUnicode CMap. Ranges walk at most
// maxPDFCMapCodes codes in all.
func parseToUnicode(data []byte, source *pdfSource) *toUnicodeMap {
	lexer := pdfLexer{data: data}
	cmap := &toUnicodeMap{codes: map[string]string{}, source: source}
	var pending []pdfToken
	section, ranges := "", 0
	for {
		token := lexer.next()
		switch token.kind {
		case 0:
			if len(cmap.codes) == 0 {
				return nil
			}
			for length := 1; length <= 4 && cmap.fallback == 0; length++ {
				if len(cmap.spaces[length-1]) > 0 {
					cmap.fallback = length
				}
			}
			if cmap.fallback == 0 {
				for code := range cmap.codes {
					cmap.fallback = max(cmap.fallback, len(code))
				}
			}
			return cmap
		case '[':
			token = lexer.array()
		case 'k':
			switch keyword := string(token.text); keyword {
			case "begincodespacerange", "beginbfchar", "beginbfrange":
				section, pending = keyword, pending[:0]
			case "endcodespacerange":
				for index := 0; index+1 < len(pending) && ranges < maxPDFCodespaceRanges; index += 2 {
					low, high := string(pending[index].text), string(pending[index+1].text)
					if len(low) >= 1 && len(low) <= 4 && len(low) == len(high) {
						cmap.spaces[len(low)-1] = append(cmap.spaces[len(low)-1], [2]string{low, high})
						ranges++
					}
				}
				section = ""
			case "endbfchar":
				for index := 0; index+1 < len(pending); index += 2 {
					if len(cmap.codes) < maxPDFCMapCodes && pending[index].kind == 's' && pending[index+1].kind == 's' {
						cmap.codes[string(pending[index].text)] = utf16Text(pending[index+1].text)
					}
				}
				section = ""
			case "endbfrange":
				for index := 0; index+2 < len(pending); index += 3 {
					cmap.addRange(pending[index], pending[index+1], pending[index+2])
				}
				section = ""
			}
			continue
		}
		if section != "" && len(pending) < 3*maxPDFCMapCodes {
			pending = append(pending, token)
		}
	}
}

func (m *toUnicodeMap) addRange(low, high, target pdfToken) {
	if low.kind != 's' || high.kind != 's' || len(low.text) != len(high.text) || len(low.text) < 1 || len(low.text) > 4 {
		return
	}
	first, last := codeValue(low.text), codeValue(high.text)
	for offset := uint32(0); first+offset <= last && m.expanded < maxPDFCMapCodes && len(m.codes) < maxPDFCMapCodes; offset++ {
		m.expanded++
		code := codeBytes(first+offset, len(low.text))
		switch {
		case target.kind == 's' && len(target.text) >= 2:
			units := bytes.Clone(target.text)
			carry := offset
			for index := len(units) - 1; index >= 0 && carry > 0; index-- {
				value := uint32(units[index]) + carry
				units[index] = byte(value)
				carry = value >> 8
			}
			m.codes[code] = utf16Text(units)
		case target.kind == 'a' && int(offset) < len(target.items) && target.items[offset].kind == 's':
			m.codes[code] = utf16Text(target.items[offset].text)
		}
		if first+offset == last {
			break
		}
	}
}

func codeValue(code []byte) uint32 {
	value := uint32(0)
	for _, b := range code {
		value = value<<8 | uint32(b)
	}
	return value
}

func codeBytes(value uint32, length int) string {
	code := make([]byte, length)
	for index := length - 1; index >= 0; index-- {
		code[index] = byte(value)
		value >>= 8
	}
	return string(code)
}

func utf16Text(data []byte) string {
	units := make([]uint16, 0, len(data)/2)
	for index := 0; index+1 < len(data); index += 2 {
		units = append(units, uint16(data[index])<<8|uint16(data[index+1]))
	}
	return cleanPDFText(string(utf16.Decode(units)))
}

// decode maps the codes of raw to text: each code is as long as the code
// space range it falls in. Past the deadline it stops and marks the source
// expired.
func (m *toUnicodeMap) decode(raw string) string {
	var text strings.Builder
	for count := 1; len(raw) > 0; count++ {
		if count%4096 == 0 && m.source.late() {
			break
		}
		length := 0
		for candidate := 1; candidate <= 4 && candidate <= len(raw) && length == 0; candidate++ {
			for _, space := range m.spaces[candidate-1] {
				if code := raw[:candidate]; space[0] <= code && code <= space[1] {
					length = candidate
					break
				}
			}
		}
		if length == 0 {
			length = min(max(m.fallback, 1), len(raw))
		}
		text.WriteString(m.codes[raw[:length]])
		raw = raw[length:]
	}
	return text.String()
}
