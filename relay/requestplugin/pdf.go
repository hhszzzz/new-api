package requestplugin

import (
	"time"

	"github.com/QuantumNous/new-api/pkg/requestmedia"
)

func pdfText(data []byte, maxChars int, deadline time.Time) extractedText {
	return toLocalExtracted(requestmedia.PDFText(data, maxChars, deadline))
}

func checkPDF(data []byte, deadline time.Time) string {
	return requestmedia.CheckPDF(data, deadline)
}
