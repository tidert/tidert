package rag

import (
	"context"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/docextract"
	"github.com/tidert/tidert/runtime/internal/infrastructure/ocr"
)

// extractPDF turns PDF bytes into text, best tool first:
//  1. poppler `pdftotext` — robust on real-world PDFs (columns, fonts).
//  2. OCR (`pdftoppm` → `tesseract`) when the PDF has no text layer (scanned/
//     image) and both tools are present.
//  3. the pure-Go pdf lib as a last resort.
//
// Runs in the worker (heavy), never on the agent loop. Returns "" (no error)
// when nothing readable came out — the caller marks the doc failed with a clear
// "no text extracted" message rather than storing an empty, unsearchable doc.
func extractPDF(data []byte) string {
	if txt := ocr.PDFText(data); strings.TrimSpace(txt) != "" {
		return txt
	}
	if txt := ocr.LocalOCR(context.Background(), data, 50); strings.TrimSpace(txt) != "" {
		return txt
	}
	return goPDFExtract(data)
}

func goPDFExtract(data []byte) string {
	text, _ := docextract.Extract("application/pdf", data)
	return text
}
