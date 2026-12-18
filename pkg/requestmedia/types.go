package requestmedia

import (
	"bytes"
	"encoding/base64"
	"image"
	"io"
	"path"
	"strings"
	"time"
)

// Caps of reading attachment text and media.
const (
	// MaxDocumentBytes bounds the decoded size of a PDF or DOCX file.
	MaxDocumentBytes = 10 << 20
	// MaxRequestTextChars bounds the attachment text read for one request,
	// in UTF-16 code units: four attachments read whole.
	MaxRequestTextChars = 512 << 10
	// DocumentTimeout bounds reading one PDF or DOCX file.
	DocumentTimeout = 3 * time.Second
	// DocumentWait bounds the wait for a document slot.
	DocumentWait = 5 * time.Second
)

// DocumentSlots bounds the PDF and DOCX files read at once in the process.
var DocumentSlots = make(chan struct{}, 2)

// The reasons an attachment is unchecked.
const (
	UncheckedUnsupported   = "unsupported"
	UncheckedReference     = "reference"
	UncheckedTooLarge      = "too_large"
	UncheckedUnreadable    = "unreadable"
	UncheckedLimit         = "limit"
	UncheckedBusy          = "busy"
	UncheckedNoText        = "no_text"
	UncheckedNotRewritable = "not_rewritable"
)

// Formats the host reads text from.
const (
	FormatText = "text"
	FormatDOCX = "docx"
	FormatPDF  = "pdf"
)

const DocxMime = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

// ExtractedText is the text read from one attachment, or the reason it was
// not read.
type ExtractedText struct {
	Text      string
	Truncated bool
	Unchecked string
}

// InlineMedia is one inline media string of a JSON body: a base64 data URL,
// or the data of a Claude base64 source, a Gemini inline data part or a chat
// input_audio part, whose mime type or audio format is a sibling member.
type InlineMedia struct {
	Ref      string
	Path     string
	MimePath string
	Mime     string
	Data     string
	Filename string
	Audio    bool
}

// Size is the decoded byte length of the payload.
func (m InlineMedia) Size() int {
	return len(m.Data)*3/4 - strings.Count(m.Data[max(0, len(m.Data)-2):], "=")
}

// Dimensions reads the pixel size of an image from its header; zero when the
// media is not an image the host decodes.
func (m InlineMedia) Dimensions() (int, int) {
	if !strings.HasPrefix(m.Mime, "image/") {
		return 0, 0
	}
	config, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(m.Data)))
	if err != nil {
		return 0, 0
	}
	return config.Width, config.Height
}

// Reader returns a decoded reader over the inline base64 payload.
func (m InlineMedia) Reader() io.Reader {
	return base64.NewDecoder(base64.StdEncoding, strings.NewReader(m.Data))
}

// TextExtensions are the file extensions of text files, for a file whose
// mime type does not say.
var TextExtensions = map[string]bool{
	".txt": true, ".text": true, ".md": true, ".markdown": true, ".csv": true, ".tsv": true, ".json": true, ".jsonl": true,
	".ndjson": true, ".xml": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true, ".cfg": true, ".conf": true,
	".log": true, ".html": true, ".htm": true, ".css": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true,
	".tsx": true, ".jsx": true, ".vue": true, ".svelte": true, ".py": true, ".go": true, ".java": true, ".kt": true,
	".kts": true, ".scala": true, ".c": true, ".h": true, ".cc": true, ".cpp": true, ".hpp": true, ".cs": true,
	".rb": true, ".php": true, ".rs": true, ".swift": true, ".m": true, ".sh": true, ".bash": true, ".zsh": true,
	".ps1": true, ".sql": true, ".r": true, ".lua": true, ".pl": true, ".dart": true, ".tex": true, ".rst": true,
	".srt": true, ".vtt": true, ".properties": true, ".proto": true, ".graphql": true, ".diff": true, ".patch": true,
}

// DocumentExtensions are the extensions of documents the host cannot read.
var DocumentExtensions = map[string]bool{
	".doc": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true, ".odt": true, ".ods": true, ".odp": true,
	".rtf": true, ".epub": true, ".pages": true, ".numbers": true, ".key": true,
}

// TextFormat is the format the host reads text from for a file of mime and
// filename: text, docx or pdf; "" for any other file.
func TextFormat(mime, filename string) string {
	mime = strings.ToLower(mime)
	extension := strings.ToLower(path.Ext(filename))
	switch {
	case strings.HasPrefix(mime, "image/") || strings.HasPrefix(mime, "audio/") || strings.HasPrefix(mime, "video/"):
		return ""
	case mime == "application/pdf" || extension == ".pdf":
		return FormatPDF
	case mime == DocxMime || extension == ".docx":
		return FormatDOCX
	case TextMime(mime) || TextExtensions[extension]:
		return FormatText
	}
	return ""
}

// TextMime reports whether mime is a known plain-text or structured-text MIME type.
func TextMime(mime string) bool {
	if strings.HasPrefix(mime, "text/") || strings.HasSuffix(mime, "+json") || strings.HasSuffix(mime, "+xml") {
		return true
	}
	switch mime {
	case "application/json", "application/xml", "application/yaml", "application/x-yaml", "application/toml",
		"application/x-toml", "application/javascript", "application/x-javascript", "application/ecmascript",
		"application/x-sh", "application/x-shellscript", "application/sql", "application/x-sql", "application/csv",
		"application/x-ndjson", "application/jsonl", "application/graphql", "application/x-tex", "application/x-latex",
		"application/x-python", "application/x-httpd-php":
		return true
	}
	return false
}

// MediaKind is the kind utils.media and the record give a file.
func MediaKind(mime, filename string) string {
	mime = strings.ToLower(mime)
	switch {
	case strings.HasPrefix(mime, "image/"):
		return "image"
	case strings.HasPrefix(mime, "audio/"):
		return "audio"
	case strings.HasPrefix(mime, "video/"):
		return "video"
	case TextFormat(mime, filename) != "" || DocumentExtensions[strings.ToLower(path.Ext(filename))] ||
		mime == "application/msword" || mime == "application/rtf" || mime == "application/epub+zip" ||
		strings.HasPrefix(mime, "application/vnd.openxmlformats-officedocument.") || strings.HasPrefix(mime, "application/vnd.ms-") ||
		strings.HasPrefix(mime, "application/vnd.oasis.opendocument."):
		return "document"
	}
	return "other"
}

// TypeByExtension returns the inferred MIME type for a filename extension.
func TypeByExtension(filename string) string {
	switch strings.ToLower(path.Ext(filename)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	case ".mp4":
		return "video/mp4"
	case ".pdf":
		return "application/pdf"
	case ".docx":
		return DocxMime
	}
	if TextExtensions[strings.ToLower(path.Ext(filename))] {
		return "text/plain"
	}
	return "application/octet-stream"
}

// ReadBytesText extracts text from raw bytes of a document (text, docx, or pdf)
// using the shared DocumentSlots semaphore for PDF/DOCX.
func ReadBytesText(raw []byte, format string, maxChars int) ExtractedText {
	if format == FormatText {
		return ReadText(bytes.NewReader(raw), maxChars)
	}
	if len(raw) > MaxDocumentBytes {
		return ExtractedText{Unchecked: UncheckedTooLarge}
	}
	DocumentSlots <- struct{}{}
	defer func() { <-DocumentSlots }()
	deadline := time.Now().Add(DocumentTimeout)
	if format == FormatDOCX {
		return DOCXText(raw, maxChars, deadline)
	}
	return PDFText(raw, maxChars, deadline)
}
