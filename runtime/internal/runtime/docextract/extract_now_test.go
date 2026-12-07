package docextract

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type countingOCR struct {
	calls int
	text  string
	err   error
}

func (c *countingOCR) OCR(context.Context, string, []byte) (string, error) {
	c.calls++
	return c.text, c.err
}

func TestScannedPDF_IsReadByOCRBeforeTheTurn_AndOnlyOnce(t *testing.T) {
	ocr := &countingOCR{text: "REPUBLIQUE DU CAMEROUN PASSEPORT EBONGUE"}
	s := NewService(ocr, 0)
	scan := []byte("%PDF-1.5 image only, no text layer")
	text, ok := s.extractPDFNow("scan-1", "application/pdf", scan)
	if !ok || !strings.HasPrefix(text, ScannedNote) || !strings.Contains(text, "PASSEPORT EBONGUE") {
		t.Fatalf("a scanned PDF reaches the model as OCR text marked as such: ok=%v %q", ok, text)
	}
	if again, ok := s.extractPDFNow("scan-1", "application/pdf", scan); !ok || again != text || ocr.calls != 1 {
		t.Fatalf("the OCR result is reused on the next turns: ok=%v calls=%d", ok, ocr.calls)
	}
}

func TestScannedPDF_UnreadableByOCR_IsNotRetriedEveryTurn(t *testing.T) {
	ocr := &countingOCR{err: errors.New("blank page")}
	s := NewService(ocr, 0)
	for i := 0; i < 3; i++ {
		if _, ok := s.extractPDFNow("blank", "application/pdf", []byte("%PDF-1.5 blank")); ok {
			t.Fatal("an unreadable scan yields no text")
		}
	}
	if ocr.calls != 1 {
		t.Fatalf("a failed OCR is remembered, not rerun on every turn: calls=%d", ocr.calls)
	}
}

func TestScannedPDF_WithoutOCR_FallsBackLikeBefore(t *testing.T) {
	s := NewService(nil, 0)
	if _, ok := s.extractPDFNow("x", "application/pdf", []byte("%PDF-1.5 scan")); ok {
		t.Fatal("without an OCR backend nothing is invented")
	}
}
