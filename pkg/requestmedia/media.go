package requestmedia

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/maphash"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoeForge/moego/base64"
	"github.com/QuantumNous/new-api/common"
	"github.com/tidwall/gjson"
)

const (
	DefaultMaxImages         = 32
	DefaultMaxImageBytes     = 20 << 20
	DefaultMaxDocumentCount  = 4
	DefaultMaxDocumentChars  = 10000
	DefaultMaxTotalDocChars  = 40000
	DefaultMaxScanBodyBytes  = 32 << 20
	DefaultMaxMediaTextChars = 128 << 10
)

var (
	mediaSeed   = maphash.MakeSeed()
	extractions atomic.Int64
)

// ExtractionsCount returns the total number of document extractions performed.
func ExtractionsCount() int64 {
	return extractions.Load()
}

// AddExtraction increments the document extraction counter.
func AddExtraction() {
	extractions.Add(1)
}

// MediaRef returns the canonical placeholder reference string for an attachment index.
func MediaRef(index int) string {
	return "[media:" + strconv.Itoa(index) + "]"
}

// ParseMediaRef returns N of a media ref. Collision-safe refs carry an opaque
// lowercase hexadecimal suffix: "[media:N:token]".
func ParseMediaRef(ref string) (int, bool) {
	digits, found := strings.CutPrefix(ref, "[media:")
	if !found {
		return 0, false
	}
	if digits, found = strings.CutSuffix(digits, "]"); !found || digits == "" {
		return 0, false
	}
	indexText, token, hasToken := strings.Cut(digits, ":")
	if len(indexText) == 0 || len(indexText) > 6 || hasToken && (len(token) != 32 || strings.Trim(token, "0123456789abcdef") != "") {
		return 0, false
	}
	index, err := strconv.Atoi(indexText)
	if err != nil || index < 0 || strconv.Itoa(index) != indexText {
		return 0, false
	}
	return index, true
}

// EscapePointer escapes a JSON Pointer token per RFC 6901.
func EscapePointer(token string) string {
	return strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1")
}

// ScanMedia finds the inline media of a JSON body and returns the body with
// each media string replaced by its ref, the view a stage hook reads.
func ScanMedia(body []byte) ([]byte, []InlineMedia) {
	if !bytes.Contains(body, []byte("base64")) && !containsASCIIFold(body, "base64") && !bytes.Contains(body, []byte("nlineData")) && !bytes.Contains(body, []byte("nline_data")) && !bytes.Contains(body, []byte("input_audio")) {
		return body, nil
	}
	var reservedRefs map[string]struct{}
	if gjson.ValidBytes(body) {
		reservedRefs = collectMediaRefStrings(gjson.ParseBytes(body), reservedRefs, 0)
	}
	var view bytes.Buffer
	view.Grow(len(body))
	var media []InlineMedia
	walkMedia(gjson.ParseBytes(body), "", "", &view, &media, reservedRefs)
	if len(media) == 0 {
		return body, nil
	}
	return view.Bytes(), media
}

func walkMedia(value gjson.Result, pointer, key string, view *bytes.Buffer, media *[]InlineMedia, reservedRefs map[string]struct{}) {
	switch {
	case value.IsObject():
		mimeMember := ""
		if value.Get("type").Str == "base64" && value.Get("media_type").Type == gjson.String {
			mimeMember = "media_type"
		} else if key == "inlineData" || key == "inline_data" {
			for _, name := range []string{"mimeType", "mime_type"} {
				if value.Get(name).Type == gjson.String {
					mimeMember = name
				}
			}
		} else if key == "input_audio" && value.Get("format").Type == gjson.String {
			mimeMember = "format"
		}
		view.WriteByte('{')
		first := true
		own := len(*media)
		filename := ""
		value.ForEach(func(name, member gjson.Result) bool {
			if !first {
				view.WriteByte(',')
			}
			first = false
			view.WriteString(name.Raw)
			view.WriteByte(':')
			memberPointer := pointer + "/" + EscapePointer(name.String())
			if mimeMember != "" && name.String() == "data" && member.Type == gjson.String {
				item := InlineMedia{Path: memberPointer, MimePath: pointer + "/" + mimeMember, Mime: value.Get(mimeMember).Str, Data: member.Str}
				if mimeMember == "format" {
					item.MimePath, item.Mime, item.Audio = "", "audio/"+strings.ToLower(item.Mime), true
				}
				writePlaceholder(view, media, item, reservedRefs)
				return true
			}
			if name.String() == "filename" && member.Type == gjson.String {
				filename = member.Str
			}
			walkMedia(member, memberPointer, name.String(), view, media, reservedRefs)
			return true
		})
		view.WriteByte('}')
		// A file's name is a sibling of its data URL.
		for index := own; filename != "" && index < len(*media); index++ {
			if item := &(*media)[index]; strings.LastIndexByte(item.Path, '/') == len(pointer) && strings.HasPrefix(item.Path, pointer) {
				item.Filename = filename
			}
		}
	case value.IsArray():
		view.WriteByte('[')
		index := 0
		value.ForEach(func(_, item gjson.Result) bool {
			if index > 0 {
				view.WriteByte(',')
			}
			walkMedia(item, fmt.Sprintf("%s/%d", pointer, index), "", view, media, reservedRefs)
			index++
			return true
		})
		view.WriteByte(']')
	case value.Type == gjson.String:
		if header, data, found := strings.Cut(value.Str, ","); found && len(header) >= 12 && strings.EqualFold(header[:5], "data:") && strings.EqualFold(header[len(header)-7:], ";base64") {
			mime, _, _ := strings.Cut(header[5:], ";")
			writePlaceholder(view, media, InlineMedia{Path: pointer, Mime: mime, Data: data}, reservedRefs)
			return
		}
		view.WriteString(value.Raw)
	default:
		view.WriteString(value.Raw)
	}
}

func containsASCIIFold(value []byte, needle string) bool {
	for start := 0; start+len(needle) <= len(value); start++ {
		for index := range len(needle) {
			current := value[start+index]
			if current >= 'A' && current <= 'Z' {
				current += 'a' - 'A'
			}
			if current != needle[index] {
				break
			}
			if index == len(needle)-1 {
				return true
			}
		}
	}
	return false
}

func collectMediaRefStrings(value gjson.Result, refs map[string]struct{}, minIndex int) map[string]struct{} {
	switch {
	case value.IsObject(), value.IsArray():
		value.ForEach(func(_, member gjson.Result) bool {
			refs = collectMediaRefStrings(member, refs, minIndex)
			return true
		})
	case value.Type == gjson.String:
		if index, ok := ParseMediaRef(value.Str); ok && index >= minIndex {
			if refs == nil {
				refs = make(map[string]struct{})
			}
			refs[value.Str] = struct{}{}
		}
	}
	return refs
}

func writePlaceholder(view *bytes.Buffer, media *[]InlineMedia, item InlineMedia, reservedRefs map[string]struct{}) {
	index := len(*media)
	item.Ref = MediaRef(index)
	if _, collision := reservedRefs[item.Ref]; collision {
		for {
			token := strings.ReplaceAll(common.GetUUID(), "-", "")
			item.Ref = fmt.Sprintf("[media:%d:%s]", index, token)
			if _, collision := reservedRefs[item.Ref]; !collision {
				break
			}
		}
	}
	if reservedRefs != nil {
		reservedRefs[item.Ref] = struct{}{}
	}
	view.WriteByte('"')
	view.WriteString(item.Ref)
	view.WriteByte('"')
	*media = append(*media, item)
}

// Options configures ExtractRequestMedia.
type Options struct {
	ExtractDocuments bool
	ExtractImages    bool
	LatestTurnOnly   bool
	MaxDocuments     int
	MaxDocumentChars int
	MaxTotalDocChars int
	MaxImages        int
	MaxImageBytes    int
}

// ImageRef represents an image extracted from a request for multimodal moderation.
type ImageRef struct {
	URL          string // data:image/...;base64,... or http(s)://...
	Mime         string
	DecodedBytes int
	Digest       string
}

// DocumentText represents extracted text from a document attachment.
type DocumentText struct {
	Filename  string
	Mime      string
	Text      string
	Truncated bool
	Unchecked string
}

// Result holds all extracted images and documents from a request body.
type Result struct {
	Images             []ImageRef
	Documents          []DocumentText
	CoverageIncomplete bool
}

// ExtractRequestMedia scans a JSON request body for inline/remote images and
// document attachments (TXT/Code/PDF/DOCX) according to the provided options.
func ExtractRequestMedia(ctx context.Context, body []byte, opts Options) Result {
	if !opts.ExtractDocuments && !opts.ExtractImages {
		return Result{}
	}
	if len(body) == 0 {
		return Result{}
	}
	if len(body) > DefaultMaxScanBodyBytes || !gjson.ValidBytes(body) {
		return Result{CoverageIncomplete: true}
	}
	if opts.MaxDocuments <= 0 {
		opts.MaxDocuments = DefaultMaxDocumentCount
	}
	if opts.MaxDocumentChars <= 0 {
		opts.MaxDocumentChars = DefaultMaxDocumentChars
	}
	if opts.MaxTotalDocChars <= 0 {
		opts.MaxTotalDocChars = DefaultMaxTotalDocChars
	}
	if opts.MaxImages <= 0 {
		opts.MaxImages = DefaultMaxImages
	}
	if opts.MaxImageBytes <= 0 {
		opts.MaxImageBytes = DefaultMaxImageBytes
	}

	view, media := ScanMedia(body)
	parsedView := gjson.ParseBytes(view)
	var latestPrefixes []string
	if opts.LatestTurnOnly {
		latestPrefixes = latestUserTurnPrefixes(parsedView)
	}

	var result Result
	docBudget := opts.MaxTotalDocChars
	documentsSeen := 0
	var docMu sync.Mutex

	// Walk view in document order to collect inline media (images & documents)
	// and remote image URLs.
	walkExtractedAttachments(parsedView, "", "", "", func(kind, mime, url, filename, ref, pointer string) {
		if opts.LatestTurnOnly && len(latestPrefixes) > 0 && !matchesAnyPrefix(pointer, latestPrefixes) {
			return
		}
		if ref != "" {
			idx, ok := ParseMediaRef(ref)
			if !ok || idx < 0 || idx >= len(media) {
				return
			}
			item := media[idx]
			if item.Audio {
				return
			}
			mKind := MediaKind(item.Mime, item.Filename)
			if mKind == "image" {
				if !opts.ExtractImages {
					return
				}
				if len(result.Images) >= opts.MaxImages {
					result.CoverageIncomplete = true
					return
				}
				decoded := item.Size()
				if decoded <= 0 || decoded > opts.MaxImageBytes {
					result.CoverageIncomplete = true
					return
				}
				imageData := strings.Map(stripSpace, item.Data)
				decodedImageBytes, err := base64.StdEncoding.Strict().ValidateString(imageData)
				if err != nil || decodedImageBytes <= 0 || decodedImageBytes > opts.MaxImageBytes {
					result.CoverageIncomplete = true
					return
				}
				decoded = int(decodedImageBytes)
				dataURL := "data:" + safeMime(item.Mime) + ";base64," + imageData
				sum := sha256.Sum256([]byte(dataURL))
				result.Images = append(result.Images, ImageRef{
					URL:          dataURL,
					Mime:         item.Mime,
					DecodedBytes: decoded,
					Digest:       hex.EncodeToString(sum[:8]),
				})
				return
			}
			if opts.ExtractDocuments {
				format := TextFormat(item.Mime, item.Filename)
				if format == "" {
					result.CoverageIncomplete = true
					return
				}
				docMu.Lock()
				remainingDocs := opts.MaxDocuments - documentsSeen
				budget := min(opts.MaxDocumentChars, docBudget)
				docMu.Unlock()
				if remainingDocs <= 0 || budget <= 0 {
					result.CoverageIncomplete = true
					return
				}
				documentsSeen++
				var extracted ExtractedText
				if format == FormatText {
					extracted = ReadText(base64.NewDecoder(base64.StdEncoding, strings.NewReader(item.Data)), budget)
				} else {
					extracted = readInlineDocument(ctx, item, format, budget)
				}
				extractions.Add(1)
				if extracted.Unchecked != "" || extracted.Truncated {
					result.CoverageIncomplete = true
				}
				if strings.TrimSpace(extracted.Text) != "" {
					docMu.Lock()
					docBudget -= UTF16Len(extracted.Text)
					result.Documents = append(result.Documents, DocumentText{
						Filename:  item.Filename,
						Mime:      item.Mime,
						Text:      extracted.Text,
						Truncated: extracted.Truncated,
						Unchecked: extracted.Unchecked,
					})
					docMu.Unlock()
				}
			}
			return
		}
		if kind == "image" && opts.ExtractImages {
			if url == "" {
				result.CoverageIncomplete = true
				return
			}
			if len(result.Images) >= opts.MaxImages {
				result.CoverageIncomplete = true
				return
			}
			sum := sha256.Sum256([]byte(url))
			result.Images = append(result.Images, ImageRef{
				URL:    url,
				Mime:   mime,
				Digest: hex.EncodeToString(sum[:8]),
			})
		}
	})

	return result
}

func readInlineDocument(ctx context.Context, item InlineMedia, format string, maxChars int) ExtractedText {
	if item.Size() > MaxDocumentBytes {
		return ExtractedText{Unchecked: UncheckedTooLarge}
	}
	wait, cancel := context.WithTimeout(ctx, DocumentWait)
	defer cancel()
	select {
	case DocumentSlots <- struct{}{}:
	case <-wait.Done():
		return ExtractedText{Unchecked: UncheckedBusy}
	}
	defer func() { <-DocumentSlots }()
	decoded, err := io.ReadAll(io.LimitReader(item.Reader(), MaxDocumentBytes+1))
	if err != nil {
		return ExtractedText{Unchecked: UncheckedUnreadable}
	}
	if len(decoded) > MaxDocumentBytes {
		return ExtractedText{Unchecked: UncheckedTooLarge}
	}
	deadline := time.Now().Add(DocumentTimeout)
	if format == FormatDOCX {
		return DOCXText(decoded, maxChars, deadline)
	}
	return PDFText(decoded, maxChars, deadline)
}

func walkExtractedAttachments(value gjson.Result, pointer, key, parentType string, visit func(kind, mime, url, filename, ref, pointer string)) {
	switch {
	case value.IsObject():
		blockType := value.Get("type").Str
		switch {
		case key == "image_url" && value.Get("url").Type == gjson.String:
			u := value.Get("url").Str
			if _, ok := ParseMediaRef(u); ok {
				// ScanMedia replaced inline data with a ref; the recursive walk
				// visits and classifies that attachment once.
			} else if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
				visit("image", "", u, "", "", pointer+"/url")
			} else {
				visit("image", "", "", "", "", pointer+"/url")
			}
		case key == "source" && blockType == "url":
			if parentType == "image" {
				u := value.Get("url").Str
				if _, ok := ParseMediaRef(u); ok {
					// The recursive walk handles the inline attachment ref.
				} else if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
					visit("image", "", u, "", "", pointer+"/url")
				} else {
					visit("image", "", "", "", "", pointer+"/url")
				}
			}
		}
		value.ForEach(func(name, member gjson.Result) bool {
			walkExtractedAttachments(member, pointer+"/"+EscapePointer(name.String()), name.String(), blockType, visit)
			return true
		})
	case value.IsArray():
		index := 0
		value.ForEach(func(_, item gjson.Result) bool {
			walkExtractedAttachments(item, pointer+"/"+strconv.Itoa(index), "", parentType, visit)
			index++
			return true
		})
	case value.Type == gjson.String:
		if _, ok := ParseMediaRef(value.Str); ok {
			visit("", "", "", "", value.Str, pointer)
		} else if key == "image_url" {
			if strings.HasPrefix(value.Str, "https://") || strings.HasPrefix(value.Str, "http://") {
				visit("image", "", value.Str, "", "", pointer)
			} else {
				visit("image", "", "", "", "", pointer)
			}
		}
	}
}

func latestUserTurnPrefixes(root gjson.Result) []string {
	var prefixes []string
	// OpenAI Chat / Claude / standard messages
	if messages := root.Get("messages"); messages.IsArray() {
		items := messages.Array()
		lastUser := -1
		for i := len(items) - 1; i >= 0; i-- {
			if items[i].Get("role").Str == "user" {
				lastUser = i
				break
			}
		}
		if lastUser >= 0 {
			for i := lastUser; i < len(items); i++ {
				if items[i].Get("role").Str == "user" {
					prefixes = append(prefixes, "/messages/"+strconv.Itoa(i)+"/")
				}
			}
		}
		return prefixes
	}
	// OpenAI Responses API input array
	if input := root.Get("input"); input.IsArray() {
		items := input.Array()
		lastUser := -1
		for i := len(items) - 1; i >= 0; i-- {
			role := items[i].Get("role").Str
			if role == "user" || role == "" && items[i].Get("type").Str == "message" {
				lastUser = i
				break
			}
		}
		if lastUser >= 0 {
			prefixes = append(prefixes, "/input/"+strconv.Itoa(lastUser)+"/")
		}
		return prefixes
	}
	// Gemini contents array
	if contents := root.Get("contents"); contents.IsArray() {
		items := contents.Array()
		lastUser := -1
		for i := len(items) - 1; i >= 0; i-- {
			role := items[i].Get("role").Str
			if role == "user" || role == "" {
				lastUser = i
				break
			}
		}
		if lastUser >= 0 {
			prefixes = append(prefixes, "/contents/"+strconv.Itoa(lastUser)+"/")
		}
		return prefixes
	}
	return nil
}

func matchesAnyPrefix(pointer string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(pointer, p) {
			return true
		}
	}
	return false
}

func stripSpace(r rune) rune {
	if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
		return -1
	}
	return r
}

func safeMime(mime string) string {
	if !strings.Contains(mime, "/") {
		return "application/octet-stream"
	}
	for index := 0; index < len(mime); index++ {
		if char := mime[index]; !('a' <= char && char <= 'z' || 'A' <= char && char <= 'Z' || '0' <= char && char <= '9' || strings.IndexByte("/.+-_", char) >= 0) {
			return "application/octet-stream"
		}
	}
	return mime
}

// UTF16Len returns the UTF-16 code-unit length of s.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// MaphashString hashes a string with the package seed.
func MaphashString(s string) uint64 {
	return maphash.String(mediaSeed, s)
}

// MaphashBytes hashes a byte slice with the package seed.
func MaphashBytes(b []byte) uint64 {
	return maphash.Bytes(mediaSeed, b)
}
