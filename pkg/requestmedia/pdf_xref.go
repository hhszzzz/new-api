package requestmedia

import (
	"bytes"
	"errors"
	"time"
)

func (c *pdfCheck) run() error {
	const tailLength = 100
	if len(c.data) < tailLength || !bytes.HasPrefix(c.data, []byte("%PDF-1.")) {
		return errPDFSyntax
	}
	tail := bytes.TrimRight(c.data[len(c.data)-tailLength:], "\r\n\t ")
	if !bytes.HasSuffix(tail, []byte("%%EOF")) {
		return errPDFSyntax
	}
	line := lastLine(tail, "startxref")
	if line < 0 {
		return errPDFSyntax
	}
	lexer := pdfLexer{data: c.data, pos: len(c.data) - tailLength + line + len("startxref")}
	start := lexer.next()
	if start.kind != 'i' {
		return errPDFSyntax
	}
	offset, visited := start.value, map[int64]bool{}
	for sections := 0; ; sections++ {
		if offset < 0 || offset >= int64(len(c.data)) || visited[offset] || sections == maxPDFXrefSections {
			return errPDFSyntax
		}
		visited[offset] = true
		trailer, err := c.section(offset)
		if err != nil {
			return err
		}
		if _, encrypted := trailer["Encrypt"]; encrypted {
			return errPDFSyntax
		}
		previous, ok := trailer["Prev"]
		if !ok {
			break
		}
		if offset, ok = previous.(int64); !ok {
			return errPDFSyntax
		}
	}
	streams := map[int64]bool{}
	var pending []int64
	count := 0
	for number, entry := range c.entries {
		if count++; count%64 == 0 && time.Now().After(c.deadline) {
			return errPDFTime
		}
		if !entry.inStream {
			if err := c.object(number, entry.offset); err != nil {
				return err
			}
		} else if !streams[entry.stream] {
			streams[entry.stream] = true
			pending = append(pending, entry.stream)
		}
	}
	// The library reads an object missing from an object stream out of the
	// stream that one extends.
	for len(pending) > 0 {
		if time.Now().After(c.deadline) {
			return errPDFTime
		}
		number := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		extends, err := c.objectStream(number)
		if err != nil {
			return err
		}
		if extends >= 0 && !streams[extends] {
			streams[extends] = true
			pending = append(pending, extends)
		}
	}
	return nil
}

// lastLine mirrors the library's search for the final startxref line.
func lastLine(data []byte, word string) int {
	end := len(data)
	for {
		index := bytes.LastIndex(data[:end], []byte(word))
		if index <= 0 || index+len(word) >= len(data) {
			return -1
		}
		before, after := data[index-1], data[index+len(word)]
		if (before == '\n' || before == '\r') && (after == '\n' || after == '\r') {
			return index
		}
		end = index
	}
}

// section reads the cross-reference table or stream at offset into the
// table and returns its trailer dictionary.
func (c *pdfCheck) section(offset int64) (map[string]any, error) {
	lexer := pdfLexer{data: c.data, pos: int(offset)}
	token := lexer.next()
	if token.kind == 'k' && string(token.text) == "xref" {
		for {
			token = lexer.next()
			if token.kind == 'k' && string(token.text) == "trailer" {
				break
			}
			count := lexer.next()
			if token.kind != 'i' || count.kind != 'i' || token.value < 0 || count.value < 0 || token.value+count.value > maxPDFObjects {
				return nil, errPDFLimit
			}
			for index := int64(0); index < count.value; index++ {
				position, generation, kind := lexer.next(), lexer.next(), lexer.next()
				if position.kind != 'i' || generation.kind != 'i' || kind.kind != 'k' {
					return nil, errPDFSyntax
				}
				// The library fills an entry from the newest in-use row that
				// gives it an offset; a free row leaves it to older sections.
				if number := token.value + index; string(kind.text) == "n" && c.entries[number].offset == 0 {
					c.entries[number] = pdfEntry{offset: position.value}
				}
			}
		}
		values := maxPDFObjectValues
		trailer, err := lexer.value(&values, 0)
		if dictionary, ok := trailer.(map[string]any); ok && err == nil {
			return dictionary, nil
		}
		return nil, errors.Join(errPDFSyntax, err)
	}
	if token.kind != 'i' {
		return nil, errPDFSyntax
	}
	header, data, err := c.stream(&lexer, directValue)
	if err != nil {
		return nil, err
	}
	if header == nil || header["Type"] != pdfName("XRef") {
		return nil, errPDFSyntax
	}
	size, ok := header["Size"].(int64)
	if !ok || size < 0 || size > maxPDFObjects {
		return nil, errPDFLimit
	}
	index := []any{int64(0), size}
	if declared, ok := header["Index"].([]any); ok {
		index = declared
	}
	widths, _ := header["W"].([]any)
	if len(widths) != 3 || len(index)%2 != 0 {
		return nil, errPDFSyntax
	}
	var width [3]int
	rowLength := 0
	for position, item := range widths {
		value, ok := item.(int64)
		if !ok || value < 0 || value > 8 {
			return nil, errPDFLimit
		}
		width[position] = int(value)
		rowLength += int(value)
	}
	entries := int64(0)
	for position := 0; position < len(index); position += 2 {
		first, firstOK := index[position].(int64)
		count, countOK := index[position+1].(int64)
		if !firstOK || !countOK || first < 0 || count < 0 || first+count > maxPDFObjects {
			return nil, errPDFLimit
		}
		entries += count
	}
	if entries > maxPDFObjects {
		return nil, errPDFLimit
	}
	// Behind the PNG predictor every row of columns bytes takes one more.
	rows, err := c.decode(header, data, 2*int(entries)*rowLength+maxPDFColumns+1, directValue)
	if err != nil {
		return nil, err
	}
	for position := 0; position < len(index); position += 2 {
		first, count := index[position].(int64), index[position+1].(int64)
		for entry := int64(0); entry < count; entry++ {
			if len(rows) < rowLength {
				return header, nil
			}
			row := rows[:rowLength]
			rows = rows[rowLength:]
			kind := int64(1)
			if width[0] > 0 {
				kind = fieldValue(row[:width[0]])
			}
			second := fieldValue(row[width[0] : width[0]+width[1]])
			third := fieldValue(row[width[0]+width[1]:])
			// The library keeps the newest row of an object, except that a
			// row of an unknown type, or one that reads as object 0 with
			// generation 0, leaves the entry to older sections.
			number := first + entry
			if c.entries[number].fixed {
				continue
			}
			switch kind {
			case 0:
				c.entries[number] = pdfEntry{fixed: true}
			case 1:
				c.entries[number] = pdfEntry{offset: second, fixed: number != 0 || uint16(third) != 0}
			case 2:
				c.entries[number] = pdfEntry{stream: int64(uint32(second)), inStream: true, fixed: number != 0}
			}
		}
	}
	return header, nil
}

func fieldValue(field []byte) int64 {
	value := int64(0)
	for _, b := range field {
		value = value<<8 | int64(b)
	}
	return value
}
