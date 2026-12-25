package requestmedia

import (
	"errors"
	"time"
)

// value reads one object; values counts down the values an object may hold.
func (l *pdfLexer) value(values *int, depth int) (any, error) {
	if *values--; *values < 0 {
		return nil, errPDFLimit
	}
	if depth > maxPDFDepth {
		return nil, errPDFLimit
	}
	token := l.next()
	switch token.kind {
	case 'i':
		mark := l.pos
		if generation := l.next(); generation.kind == 'i' {
			if reference := l.next(); reference.kind == 'k' && string(reference.text) == "R" {
				return pdfRef{number: token.value, generation: generation.value}, nil
			}
		}
		l.pos = mark
		return token.value, nil
	case 'r':
		return token.number(), nil
	case 'n':
		return pdfName(token.text), nil
	case 's':
		return token.text, nil
	case ']', '}':
		// The library reads a closing delimiter where a value belongs as
		// null and goes on with the array or dictionary.
		return nil, nil
	case '[':
		var items []any
		for {
			mark := l.pos
			if closing := l.next(); closing.kind == ']' {
				return items, nil
			} else if closing.kind == 0 {
				return nil, errPDFSyntax
			}
			l.pos = mark
			item, err := l.value(values, depth+1)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
	case '{':
		members := map[string]any{}
		for {
			key := l.next()
			if key.kind == '}' {
				return members, nil
			}
			if key.kind != 'n' {
				return nil, errPDFSyntax
			}
			member, err := l.value(values, depth+1)
			if err != nil {
				return nil, err
			}
			members[string(key.text)] = member
		}
	case 'k':
		switch string(token.text) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null":
			return nil, nil
		}
	}
	return nil, errPDFSyntax
}

type pdfName string

type pdfRef struct {
	number, generation int64
}

// pdfCheck walks a file's cross-reference sections as the library will,
// from the startxref offset along each Prev, and builds from them the table
// the library builds. It then reads every object the table places in the
// file and every object stream the table names.
type pdfCheck struct {
	data     []byte
	deadline time.Time
	// entries is the library's cross-reference table.
	entries     map[int64]pdfEntry
	objStmBytes int
}

// pdfEntry is the library's cross-reference entry of an object: its offset
// in the file, or the object stream that holds it. fixed marks an entry an
// older cross-reference stream may not replace; an older table replaces any
// entry without an offset.
type pdfEntry struct {
	offset   int64
	stream   int64
	inStream bool
	fixed    bool
}

// stream reads "G obj <<...>> stream" from lexer, past the object number,
// and returns the dictionary and the file data its /Length, read through
// resolve, spans. An object that is not a stream returns no dictionary.
func (c *pdfCheck) stream(lexer *pdfLexer, resolve func(any) (any, error)) (map[string]any, []byte, error) {
	if generation, keyword := lexer.next(), lexer.next(); generation.kind != 'i' || keyword.kind != 'k' || string(keyword.text) != "obj" {
		return nil, nil, nil
	}
	values := maxPDFObjectValues
	value, err := lexer.value(&values, 0)
	if err != nil {
		return nil, nil, err
	}
	header, ok := value.(map[string]any)
	if keyword := lexer.next(); !ok || keyword.kind != 'k' || string(keyword.text) != "stream" {
		return nil, nil, nil
	}
	if lexer.pos < len(c.data) && c.data[lexer.pos] == '\r' {
		lexer.pos++
	}
	if lexer.pos < len(c.data) && c.data[lexer.pos] == '\n' {
		lexer.pos++
	}
	length, err := resolve(header["Length"])
	if err != nil {
		return nil, nil, err
	}
	// The library reads a /Length that is not a number as 0, and reads no
	// further than the end of the file.
	size, _ := length.(int64)
	size = min(max(size, 0), int64(len(c.data)-lexer.pos))
	return header, c.data[lexer.pos : lexer.pos+int(size)], nil
}

// directValue reads a member of a cross-reference stream's dictionary as the
// library does, before it has a table: a reference reads as null.
func directValue(value any) (any, error) {
	if _, isReference := value.(pdfRef); isReference {
		return nil, nil
	}
	return value, nil
}

// resolve reads a member of an object stream's dictionary as the library
// does: a reference reads the object it names from the file. A reference to
// an object in an object stream is refused, since the library would read
// that stream first, and its dictionary could lead back without end.
func (c *pdfCheck) resolve(value any) (any, error) {
	reference, isReference := value.(pdfRef)
	if !isReference {
		return value, nil
	}
	entry := c.entries[reference.number]
	if entry.inStream {
		return nil, errPDFSyntax
	}
	if entry.offset <= 0 || entry.offset >= int64(len(c.data)) {
		return nil, nil
	}
	lexer := pdfLexer{data: c.data, pos: int(entry.offset)}
	number, generation, keyword := lexer.next(), lexer.next(), lexer.next()
	if number.kind != 'i' || number.value != reference.number || generation.kind != 'i' || keyword.kind != 'k' || string(keyword.text) != "obj" {
		return nil, nil
	}
	values := maxPDFObjectValues
	resolved, err := lexer.value(&values, 0)
	if err != nil {
		return nil, err
	}
	// The library refuses an object that is itself a reference.
	if _, isReference := resolved.(pdfRef); isReference {
		return nil, nil
	}
	return resolved, nil
}

// object reads one object the table places in the file, which the library
// may read later: its values within maxPDFObjectValues.
func (c *pdfCheck) object(number, offset int64) error {
	if offset <= 0 || offset >= int64(len(c.data)) {
		return nil
	}
	lexer := pdfLexer{data: c.data, pos: int(offset)}
	if token := lexer.next(); token.kind != 'i' || token.value != number {
		// The library refuses an object that is not where its table says.
		return nil
	}
	if generation, keyword := lexer.next(), lexer.next(); generation.kind != 'i' || keyword.kind != 'k' || string(keyword.text) != "obj" {
		return nil
	}
	values := maxPDFObjectValues
	if _, err := lexer.value(&values, 0); errors.Is(err, errPDFLimit) {
		return err
	}
	return nil
}

// objectStream checks an object stream the library may read objects from.
// It must be an object of the file, and the members of its dictionary the
// library reads may not refer to an object in an object stream. Decoded, it
// must fit the object stream bounds and hold the pairs of numbers /N counts:
// the library reads /N pairs without reading the file again once the data
// ends. objectStream returns the number of the stream it extends, or -1.
func (c *pdfCheck) objectStream(number int64) (int64, error) {
	entry := c.entries[number]
	if entry.inStream {
		// The library would read this stream out of another one, which may
		// in turn be read out of this one, without end.
		return -1, errPDFSyntax
	}
	if entry.offset <= 0 || entry.offset >= int64(len(c.data)) {
		return -1, nil
	}
	lexer := pdfLexer{data: c.data, pos: int(entry.offset)}
	if token := lexer.next(); token.kind != 'i' || token.value != number {
		return -1, nil
	}
	header, data, err := c.stream(&lexer, c.resolve)
	if err != nil || header == nil {
		return -1, err
	}
	for _, name := range []string{"Type", "First", "Extends"} {
		if _, err := c.resolve(header[name]); err != nil {
			return -1, err
		}
	}
	count, err := c.resolve(header["N"])
	if err != nil {
		return -1, err
	}
	decoded, err := c.decode(header, data, maxPDFObjStmBytes, c.resolve)
	if err != nil {
		return -1, err
	}
	if c.objStmBytes += len(decoded); c.objStmBytes > maxPDFObjStmTotal {
		return -1, errPDFLimit
	}
	// Each pair takes at least two bytes.
	if objects, _ := count.(int64); objects < 0 || objects > maxPDFObjects || objects > int64(len(decoded)/2) {
		return -1, errPDFLimit
	}
	if reference, ok := header["Extends"].(pdfRef); ok {
		return reference.number, nil
	}
	return -1, nil
}
