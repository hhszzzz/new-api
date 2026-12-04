package requestplugin

import (
	"io"
	"time"

	"github.com/QuantumNous/new-api/pkg/requestmedia"
)

func toLocalExtracted(r requestmedia.ExtractedText) extractedText {
	return extractedText{text: r.Text, truncated: r.Truncated, unchecked: r.Unchecked}
}

func readText(source io.Reader, maxChars int) extractedText {
	return toLocalExtracted(requestmedia.ReadText(source, maxChars))
}

func docxText(data []byte, maxChars int, deadline time.Time) extractedText {
	return toLocalExtracted(requestmedia.DOCXText(data, maxChars, deadline))
}
