package requestmedia

import (
	"errors"
	"io"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
)

// Bounds of reading a PDF. checkPDF holds a file to them before the pdf
// library reads it, since the library sizes tables and buffers from numbers
// in the file: object numbers, xref field widths, predictor columns and the
// object count of an object stream. A stream the library decodes for the
// extractor is held to the filter and column bounds just before. Past a bound
// the file is unchecked; past the page and content bounds, or with a stream
// left out, its text is truncated.
const (
	maxPDFPages        = 100
	maxPDFObjects      = 200_000
	maxPDFObjectValues = 100_000
	maxPDFDepth        = 64
	maxPDFXrefSections = 64
	maxPDFColumns      = 4096
	// The library opens a decompressor for each filter of a stream.
	maxPDFFilters = 8
	// Object streams are decompressed whole each time the library reads an
	// object in them.
	maxPDFObjStmBytes = 2 << 20
	maxPDFObjStmTotal = 16 << 20
	// Content streams, decompressed: per page and in all.
	maxPDFContentBytes = 4 << 20
	maxPDFContentTotal = 32 << 20
	maxPDFCMapBytes    = 256 << 10
	maxPDFCMapCodes    = 1 << 16
	// Decoding a code compares it with every code space range.
	maxPDFCodespaceRanges = 256
	maxPDFDifferences     = 1024
	maxPDFFormDepth       = 4
	maxPDFOperands        = 16
	maxPDFArrayItems      = 8192
)

var (
	errPDFLimit  = errors.New("the PDF is past a reading limit")
	errPDFSyntax = errors.New("the PDF is malformed")
	errPDFTime   = errors.New("reading the PDF ran out of time")
)

// PDFText reads the text of a PDF: its first maxPDFPages pages, at most
// maxChars UTF-16 code units, until deadline. Encrypted files are unreadable.
func PDFText(data []byte, maxChars int, deadline time.Time) (result ExtractedText) {
	if reason := CheckPDF(data, deadline); reason != "" {
		return ExtractedText{Unchecked: reason}
	}
	source := &pdfSource{data: data, deadline: deadline}
	extractor := &pdfExtractor{source: source, sink: textSink{max: maxChars}, contentLeft: maxPDFContentTotal}
	defer func() {
		if recover() != nil {
			extractor.failed = true
			result = extractor.result()
		}
	}()
	reader, err := pdf.NewReader(source, int64(len(data)))
	if err != nil {
		extractor.failed = true
		return extractor.result()
	}
	pages := reader.NumPage()
	if pages > maxPDFPages {
		extractor.cut = true
	}
	for number := 1; number <= min(pages, maxPDFPages) && !extractor.done(); number++ {
		page := reader.Page(number)
		if page.V.IsNull() {
			continue
		}
		extractor.sink.newline()
		extractor.readContent(page.V.Key("Contents"), page.Resources(), 0)
	}
	return extractor.result()
}

// pdfSource is the file as the library reads it: every read past the
// deadline fails, which ends the library's work.
type pdfSource struct {
	data     []byte
	deadline time.Time
	expired  bool
}

// late reports whether the deadline has passed, after which every read fails.
func (s *pdfSource) late() bool {
	if !s.expired && time.Now().After(s.deadline) {
		s.expired = true
	}
	return s.expired
}

func (s *pdfSource) ReadAt(p []byte, offset int64) (int, error) {
	if s.late() {
		return 0, errPDFTime
	}
	if offset < 0 || offset >= int64(len(s.data)) {
		return 0, io.EOF
	}
	n := copy(p, s.data[offset:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

type pdfExtractor struct {
	source *pdfSource
	sink   textSink
	// contentLeft is what the content bound leaves; cut marks text left out
	// by a bound, refused a stream left out for its filters, failed a file
	// the library stopped reading.
	contentLeft int
	cut         bool
	refused     bool
	failed      bool
}

func (e *pdfExtractor) done() bool {
	return e.sink.truncated || e.source.expired || e.contentLeft <= 0
}

// result is the text read, truncated when a bound, the deadline or a failure
// left some out. A file with no text is unchecked: it ran out of time, has a
// stream past the filter bounds, failed, or has no text layer, as a scan has
// none.
func (e *pdfExtractor) result() ExtractedText {
	text := strings.TrimSpace(e.sink.text.String())
	switch {
	case text != "":
		return ExtractedText{Text: text, Truncated: e.sink.truncated || e.cut || e.refused || e.source.expired || e.failed || e.contentLeft <= 0}
	case e.source.expired, e.refused:
		return ExtractedText{Unchecked: UncheckedTooLarge}
	case e.failed:
		return ExtractedText{Unchecked: UncheckedUnreadable}
	}
	return ExtractedText{Unchecked: UncheckedNoText}
}

// CheckPDF returns "" for a file the library may read, otherwise the
// unchecked reason: too_large past a bound, unreadable when the file is not
// a PDF, is encrypted, or has broken cross-references or object streams the
// library cannot read in bounded work.
func CheckPDF(data []byte, deadline time.Time) string {
	check := &pdfCheck{data: data, deadline: deadline, entries: map[int64]pdfEntry{}}
	err := check.run()
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errPDFLimit), errors.Is(err, errPDFTime):
		return UncheckedTooLarge
	}
	return UncheckedUnreadable
}
