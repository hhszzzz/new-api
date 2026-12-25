package service

import (
	"bufio"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/requestmedia"
	"github.com/QuantumNous/new-api/relaykit/dto"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

var errPromptAuditTaskBodyTooLarge = errors.Join(
	common.ErrRequestBodyTooLarge,
	errors.New("prompt audit task body exceeds scan limit"),
)

var promptAuditTaskTextFields = map[string]struct{}{
	"actual_prompt":          {},
	"caption":                {},
	"content":                {},
	"description":            {},
	"final_prompt":           {},
	"final_zh_prompt":        {},
	"gpt_description_prompt": {},
	"image_prompt":           {},
	"input":                  {},
	"input_prompt":           {},
	"instruction":            {},
	"instructions":           {},
	"lyrics":                 {},
	"negative_prompt":        {},
	"orig_prompt":            {},
	"positive_prompt":        {},
	"prefix":                 {},
	"prompt":                 {},
	"prompt_en":              {},
	"query":                  {},
	"script":                 {},
	"suffix":                 {},
	"tags":                   {},
	"text":                   {},
	"text_prompt":            {},
	"title":                  {},
}

var promptAuditTaskExcludedFields = map[string]struct{}{
	"audio":             {},
	"audio_url":         {},
	"base64":            {},
	"data":              {},
	"encrypted_content": {},
	"file":              {},
	"files":             {},
	"function":          {},
	"functions":         {},
	"image":             {},
	"image_url":         {},
	"images":            {},
	"input_audio":       {},
	"input_image":       {},
	"input_reference":   {},
	"mask":              {},
	"metadata":          {},
	"reasoning":         {},
	"tool":              {},
	"tool_choice":       {},
	"tools":             {},
	"video":             {},
	"video_url":         {},
}

// ExtractTaskPromptAuditSnapshot extracts only client-supplied textual prompt
// fields from task/media requests. It deliberately ignores metadata, tool
// definitions, URLs, and binary/file fields.
func ExtractTaskPromptAuditSnapshot(c *gin.Context) (dto.PromptAuditSnapshot, string, error) {
	snapshot, modelName, _, err := extractTaskPromptAuditSnapshot(c)
	return snapshot, modelName, err
}

func extractTaskPromptAuditSnapshot(c *gin.Context) (dto.PromptAuditSnapshot, string, bool, error) {
	mediaType, parameters, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	mediaType = strings.ToLower(mediaType)
	switch {
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		return extractTaskPromptAuditJSONWithRecognition(c)
	case mediaType == "multipart/form-data":
		return extractTaskPromptAuditMultipartWithRecognition(c, parameters["boundary"])
	case mediaType == "application/x-www-form-urlencoded":
		return extractTaskPromptAuditFormWithRecognition(c)
	}

	// Existing task clients sometimes omit Content-Type while still sending JSON.
	// Use the streaming JSON walker here too so the audit order remains the exact
	// client wire order instead of being reconstructed from an unordered map.
	return extractTaskPromptAuditJSONWithRecognition(c)
}

// ReinspectTaskPromptAfterRequestProcessing checks a changed task submission
// after request-plugin ingress and before validation, pricing or reservation.
func ReinspectTaskPromptAfterRequestProcessing(c *gin.Context, protocol, modelName string) *hosttypes.NewAPIError {
	if c == nil || c.Request == nil || !common.GetContextKeyBool(c, constant.ContextKeyPromptAuditChecked) {
		return nil
	}
	snapshot, requestModel, recognized, err := extractTaskPromptAuditSnapshot(c)
	if err != nil {
		statusCode := http.StatusBadRequest
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			statusCode = http.StatusRequestEntityTooLarge
		}
		return hosttypes.NewErrorWithStatusCode(errors.New("invalid request"), hosttypes.ErrorCodeInvalidRequest, statusCode, hosttypes.ErrOptionWithSkipRetry())
	}
	if strings.TrimSpace(modelName) == "" {
		modelName = requestModel
	}
	if !recognized && PromptAuditSnapshotChanged(c, snapshot) {
		if PromptAuditEnforcesInput(c) {
			return PromptAuditUnavailableError(c)
		}
		MarkDeferredPromptAuditCoverageIncomplete(c)
		return nil
	}
	return ReinspectPromptAfterRequestProcessing(c, PromptAuditRequest{
		Snapshot: snapshot, Protocol: protocol, Model: modelName, Stage: "request_processing",
	})
}

// ReinspectOutboundTaskPrompt checks the known text fields in a task
// adapter's JSON or multipart request. Other provider formats keep the
// last available prompt snapshot, marked as incomplete.
func ReinspectOutboundTaskPrompt(c *gin.Context, protocol, modelName string, body io.Reader) *hosttypes.NewAPIError {
	if body == nil || !common.GetContextKeyBool(c, constant.ContextKeyPromptAuditChecked) {
		return nil
	}
	seeker, ok := body.(io.ReadSeeker)
	if !ok {
		if PromptAuditEnforcesInput(c) {
			return PromptAuditUnavailableError(c)
		}
		MarkDeferredPromptAuditCoverageIncomplete(c)
		return nil
	}
	reader := bufio.NewReader(seeker)
	mediaType, parameters, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	var snapshot dto.PromptAuditSnapshot
	var recognized bool
	var err error
	// A task plugin builds the upstream body independently of the client's
	// Content-Type. In particular, a multipart upload may become JSON after
	// its file placeholders are inlined, so prefer the body's actual JSON
	// shape over the original request header.
	jsonBody := taskPromptAuditBodyStartsAsJSON(reader)
	if _, err = seeker.Seek(0, io.SeekStart); err != nil {
		if PromptAuditEnforcesInput(c) {
			return PromptAuditUnavailableError(c)
		}
		MarkDeferredPromptAuditCoverageIncomplete(c)
		return nil
	}
	reader = bufio.NewReader(seeker)
	if jsonBody {
		snapshot, _, recognized, err = readTaskPromptAuditJSON(reader)
	} else if mediaType == "multipart/form-data" && parameters["boundary"] != "" {
		snapshot, _, recognized, err = readTaskPromptAuditMultipart(reader, parameters["boundary"])
	} else if mediaType == "application/x-www-form-urlencoded" {
		snapshot, _, recognized, err = readTaskPromptAuditForm(reader)
	} else {
		snapshot, _, recognized, err = readTaskPromptAuditJSON(reader)
	}
	if err != nil {
		if PromptAuditEnforcesInput(c) {
			return PromptAuditUnavailableError(c)
		}
		MarkDeferredPromptAuditCoverageIncomplete(c)
		return nil
	}
	if !recognized && PromptAuditSnapshotChanged(c, snapshot) {
		if PromptAuditEnforcesInput(c) {
			return PromptAuditUnavailableError(c)
		}
		MarkDeferredPromptAuditCoverageIncomplete(c)
		return nil
	}
	return ReinspectPromptAfterRequestProcessing(c, PromptAuditRequest{
		Snapshot: snapshot, Protocol: protocol, Model: modelName,
	})
}

func taskPromptAuditBodyStartsAsJSON(reader *bufio.Reader) bool {
	for {
		value, err := reader.ReadByte()
		if err != nil {
			return false
		}
		if value == ' ' || value == '\t' || value == '\r' || value == '\n' {
			continue
		}
		return value == '{' || value == '['
	}
}

func extractTaskPromptAuditJSONWithRecognition(c *gin.Context) (dto.PromptAuditSnapshot, string, bool, error) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return dto.PromptAuditSnapshot{}, "", false, err
	}
	reader, err := storage.NewReader()
	if err != nil {
		return dto.PromptAuditSnapshot{}, "", false, err
	}
	defer reader.Close()
	return readTaskPromptAuditJSON(reader)
}

func readTaskPromptAuditJSON(reader io.Reader) (dto.PromptAuditSnapshot, string, bool, error) {
	modelName := ""
	texts := make([]string, 0, 4)
	recognized := false
	err := common.WalkJsonStrings(reader, func(path []string, value string) error {
		if len(path) == 0 || taskPromptAuditPathExcluded(path) {
			return nil
		}
		field := strings.ToLower(strings.TrimSpace(path[len(path)-1]))
		if len(path) == 1 && field == "model" {
			modelName = strings.TrimSpace(value)
			return nil
		}
		if _, ok := promptAuditTaskTextFields[field]; ok {
			recognized = true
			appendTaskPromptAuditText(&texts, value)
		}
		return nil
	})
	if err != nil {
		return dto.PromptAuditSnapshot{}, "", false, err
	}
	return taskPromptAuditSnapshot(texts), modelName, recognized, nil
}

func extractTaskPromptAuditMultipartWithRecognition(c *gin.Context, boundary string) (dto.PromptAuditSnapshot, string, bool, error) {
	if strings.TrimSpace(boundary) == "" {
		return dto.PromptAuditSnapshot{}, "", false, errors.New("multipart boundary is required")
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return dto.PromptAuditSnapshot{}, "", false, err
	}
	reader, err := storage.NewReader()
	if err != nil {
		return dto.PromptAuditSnapshot{}, "", false, err
	}
	defer reader.Close()
	return readTaskPromptAuditMultipart(reader, boundary)
}

func readTaskPromptAuditMultipart(reader io.Reader, boundary string) (dto.PromptAuditSnapshot, string, bool, error) {
	modelName := ""
	texts := make([]string, 0, 4)
	recognized := false
	totalRead := 0
	limitedBody := &io.LimitedReader{R: reader, N: int64(requestmedia.DefaultMaxScanBodyBytes) + 1}
	parts := multipart.NewReader(limitedBody, boundary)
	for {
		part, err := parts.NextPart()
		if err == io.EOF {
			if limitedBody.N == 0 {
				return dto.PromptAuditSnapshot{}, "", false, errPromptAuditTaskBodyTooLarge
			}
			break
		}
		if err != nil {
			if limitedBody.N == 0 {
				return dto.PromptAuditSnapshot{}, "", false, errPromptAuditTaskBodyTooLarge
			}
			return dto.PromptAuditSnapshot{}, "", false, err
		}
		field := strings.ToLower(strings.TrimSpace(part.FormName()))
		if field == "" || part.FileName() != "" {
			_ = part.Close()
			continue
		}
		_, textField := promptAuditTaskTextFields[field]
		if field != "model" && !textField {
			_ = part.Close()
			continue
		}
		remaining := requestmedia.DefaultMaxScanBodyBytes - totalRead
		value, err := io.ReadAll(io.LimitReader(part, int64(remaining)+1))
		_ = part.Close()
		if err != nil {
			if limitedBody.N == 0 {
				return dto.PromptAuditSnapshot{}, "", false, errPromptAuditTaskBodyTooLarge
			}
			return dto.PromptAuditSnapshot{}, "", false, err
		}
		if len(value) > remaining {
			return dto.PromptAuditSnapshot{}, "", false, errPromptAuditTaskBodyTooLarge
		}
		totalRead += len(value)
		if field == "model" {
			modelName = strings.TrimSpace(string(value))
			continue
		}
		recognized = true
		appendTaskPromptAuditText(&texts, string(value))
	}
	return taskPromptAuditSnapshot(texts), modelName, recognized, nil
}

func extractTaskPromptAuditFormWithRecognition(c *gin.Context) (dto.PromptAuditSnapshot, string, bool, error) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return dto.PromptAuditSnapshot{}, "", false, err
	}
	reader, err := storage.NewReader()
	if err != nil {
		return dto.PromptAuditSnapshot{}, "", false, err
	}
	defer reader.Close()
	return readTaskPromptAuditForm(reader)
}

func readTaskPromptAuditForm(reader io.Reader) (dto.PromptAuditSnapshot, string, bool, error) {
	body, err := io.ReadAll(io.LimitReader(reader, requestmedia.DefaultMaxScanBodyBytes+1))
	if err != nil {
		return dto.PromptAuditSnapshot{}, "", false, err
	}
	if len(body) > requestmedia.DefaultMaxScanBodyBytes {
		return dto.PromptAuditSnapshot{}, "", false, errPromptAuditTaskBodyTooLarge
	}

	modelName := ""
	texts := make([]string, 0, 4)
	recognized := false
	for _, pair := range strings.Split(string(body), "&") {
		if pair == "" {
			continue
		}
		name, rawValue, _ := strings.Cut(pair, "=")
		name, err = url.QueryUnescape(name)
		if err != nil {
			return dto.PromptAuditSnapshot{}, "", false, err
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			return dto.PromptAuditSnapshot{}, "", false, err
		}
		field := strings.ToLower(strings.TrimSpace(name))
		if field == "model" {
			modelName = strings.TrimSpace(value)
			continue
		}
		if _, excluded := promptAuditTaskExcludedFields[field]; excluded {
			continue
		}
		if _, ok := promptAuditTaskTextFields[field]; ok {
			recognized = true
			appendTaskPromptAuditText(&texts, value)
		}
	}
	return taskPromptAuditSnapshot(texts), modelName, recognized, nil
}

func taskPromptAuditPathExcluded(path []string) bool {
	for _, field := range path {
		if _, excluded := promptAuditTaskExcludedFields[strings.ToLower(strings.TrimSpace(field))]; excluded {
			return true
		}
	}
	return false
}

func appendTaskPromptAuditText(texts *[]string, value string) {
	if text := strings.TrimSpace(value); text != "" && !looksLikePromptAuditTaskPayload(text) {
		*texts = append(*texts, text)
	}
}

func taskPromptAuditSnapshot(texts []string) dto.PromptAuditSnapshot {
	if len(texts) == 0 {
		return dto.PromptAuditSnapshot{}
	}
	return dto.PromptAuditSnapshot{Segments: []dto.PromptAuditSegment{{
		Role: "user", Scope: dto.PromptScopeTask, Text: strings.Join(texts, "\n"), User: true,
	}}}
}

func looksLikePromptAuditTaskPayload(value string) bool {
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "data:image/") || strings.HasPrefix(lower, "data:audio/") || strings.HasPrefix(lower, "data:video/") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return true
	}
	if len(value) < 256 {
		return false
	}
	for _, character := range value {
		alphaNumeric := character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9'
		if !alphaNumeric && character != '+' && character != '/' && character != '=' {
			return false
		}
	}
	return true
}
