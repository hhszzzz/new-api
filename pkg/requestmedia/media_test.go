package requestmedia

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testDOCXBytes(t *testing.T, xmlContent string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("word/document.xml")
	require.NoError(t, err)
	_, err = f.Write([]byte(xmlContent))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func testOnePagePDF(text string) []byte {
	w := newPDFWriter()
	w.pages()
	w.object(4, pdfStream("", textContent(text)))
	w.object(5, fontObject)
	return w.finish(w.xref(6, w.rows(1, 2, 3, 4, 5), "", nil))
}

func TestExtractRequestMediaDocumentsAndImages(t *testing.T) {
	txtData := base64.StdEncoding.EncodeToString([]byte("secret notes line"))
	pdfData := base64.StdEncoding.EncodeToString(testOnePagePDF("Confidential PDF text"))
	docxData := base64.StdEncoding.EncodeToString(testDOCXBytes(t, `<w:document><w:body><w:p><w:r><w:t>DOCX body content</w:t></w:r></w:p></w:body></w:document>`))
	tinyPNG := "data:image/png;base64,iVBORw0KGgo="

	body := fmt.Sprintf(`{
		"model": "gpt-4o",
		"messages": [
			{
				"role": "user",
				"content": [
					{"type": "text", "text": "older turn"},
					{"type": "image_url", "image_url": {"url": "https://example.com/old.png"}},
					{"type": "file", "file": {"filename": "old.txt", "file_data": "data:text/plain;base64,%s"}}
				]
			},
			{"role": "assistant", "content": "ok"},
			{
				"role": "user",
				"content": [
					{"type": "text", "text": "latest turn"},
					{"type": "image_url", "image_url": {"url": "%s"}},
					{"type": "image_url", "image_url": {"url": "https://example.com/new.png"}},
					{"type": "file", "file": {"filename": "report.pdf", "file_data": "data:application/pdf;base64,%s"}},
					{"type": "file", "file": {"filename": "memo.docx", "file_data": "data:%s;base64,%s"}}
				]
			}
		]
	}`, txtData, tinyPNG, pdfData, DocxMime, docxData)

	t.Run("extracts all documents and images across turns", func(t *testing.T) {
		res := ExtractRequestMedia(context.Background(), []byte(body), Options{
			ExtractDocuments: true,
			ExtractImages:    true,
			LatestTurnOnly:   false,
		})
		require.Len(t, res.Documents, 3)
		assert.Equal(t, "secret notes line", res.Documents[0].Text)
		assert.Equal(t, "Confidential PDF text", res.Documents[1].Text)
		assert.Equal(t, "DOCX body content", res.Documents[2].Text)

		require.Len(t, res.Images, 3)
		assert.Equal(t, "https://example.com/old.png", res.Images[0].URL)
		assert.Equal(t, tinyPNG, res.Images[1].URL)
		assert.Equal(t, "https://example.com/new.png", res.Images[2].URL)
		assert.NotEmpty(t, res.Images[1].Digest)
		assert.NotEqual(t, res.Images[0].Digest, res.Images[2].Digest)
	})

	t.Run("latest turn only ignores earlier turns", func(t *testing.T) {
		res := ExtractRequestMedia(context.Background(), []byte(body), Options{
			ExtractDocuments: true,
			ExtractImages:    true,
			LatestTurnOnly:   true,
		})
		require.Len(t, res.Documents, 2)
		assert.Equal(t, "Confidential PDF text", res.Documents[0].Text)
		assert.Equal(t, "DOCX body content", res.Documents[1].Text)
		require.Len(t, res.Images, 2)
		assert.Equal(t, tinyPNG, res.Images[0].URL)
		assert.Equal(t, "https://example.com/new.png", res.Images[1].URL)
	})

	t.Run("flags independently toggle documents and images", func(t *testing.T) {
		docsOnly := ExtractRequestMedia(context.Background(), []byte(body), Options{ExtractDocuments: true, ExtractImages: false})
		assert.Len(t, docsOnly.Documents, 3)
		assert.Empty(t, docsOnly.Images)

		imgsOnly := ExtractRequestMedia(context.Background(), []byte(body), Options{ExtractDocuments: false, ExtractImages: true})
		assert.Empty(t, imgsOnly.Documents)
		assert.Len(t, imgsOnly.Images, 3)
	})

	t.Run("enforces document count and char caps", func(t *testing.T) {
		longTxt := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 500)))
		cappedBody := fmt.Sprintf(`{"messages":[{"role":"user","content":[
			{"type":"file","file":{"filename":"a.txt","file_data":"data:text/plain;base64,%s"}},
			{"type":"file","file":{"filename":"b.txt","file_data":"data:text/plain;base64,%s"}}
		]}]}`, longTxt, longTxt)
		res := ExtractRequestMedia(context.Background(), []byte(cappedBody), Options{
			ExtractDocuments: true,
			MaxDocuments:     1,
			MaxDocumentChars: 100,
		})
		require.Len(t, res.Documents, 1)
		assert.Len(t, res.Documents[0].Text, 100)
		assert.True(t, res.Documents[0].Truncated)
		assert.True(t, res.CoverageIncomplete)
	})
}

func TestExtractRequestMediaReportsIncompleteCoverageForSkippedMedia(t *testing.T) {
	t.Run("unreadable document", func(t *testing.T) {
		data := base64.StdEncoding.EncodeToString([]byte("not a PDF"))
		body := `{"messages":[{"role":"user","content":[{"type":"file","file":{"filename":"report.pdf","file_data":"data:application/pdf;base64,` + data + `"}}]}]}`
		result := ExtractRequestMedia(context.Background(), []byte(body), Options{ExtractDocuments: true})
		assert.Empty(t, result.Documents)
		assert.True(t, result.CoverageIncomplete)
	})

	t.Run("document count limit", func(t *testing.T) {
		data := base64.StdEncoding.EncodeToString([]byte("first document"))
		body := `{"messages":[{"role":"user","content":[{"type":"file","file":{"filename":"a.txt","file_data":"data:text/plain;base64,` + data + `"}},{"type":"file","file":{"filename":"b.txt","file_data":"data:text/plain;base64,` + data + `"}}]}]}`
		result := ExtractRequestMedia(context.Background(), []byte(body), Options{ExtractDocuments: true, MaxDocuments: 1})
		assert.Len(t, result.Documents, 1)
		assert.True(t, result.CoverageIncomplete)
	})

	t.Run("image count limit", func(t *testing.T) {
		body := `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}},{"type":"image_url","image_url":{"url":"https://example.com/second.png"}}]}]}`
		result := ExtractRequestMedia(context.Background(), []byte(body), Options{ExtractImages: true, MaxImages: 1})
		assert.Len(t, result.Images, 1)
		assert.True(t, result.CoverageIncomplete)
	})

	t.Run("invalid inline image base64", func(t *testing.T) {
		body := `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,abcd?"}}]}]}`
		result := ExtractRequestMedia(context.Background(), []byte(body), Options{ExtractImages: true})
		assert.Empty(t, result.Images)
		assert.True(t, result.CoverageIncomplete)
	})

	t.Run("scan body limit", func(t *testing.T) {
		body := bytes.Repeat([]byte{' '}, DefaultMaxScanBodyBytes+1)
		result := ExtractRequestMedia(context.Background(), body, Options{ExtractDocuments: true})
		assert.True(t, result.CoverageIncomplete)
	})
}
