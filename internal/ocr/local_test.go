package ocr

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLocalOCR_ReadsAScannedPage(t *testing.T) {
	if !LocalAvailable() {
		t.Skip("pdftoppm and tesseract are not installed")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed to draw a scanned page")
	}
	dir := t.TempDir()
	pdf := dir + "/scan.pdf"
	draw := "from PIL import Image, ImageDraw, ImageFont\n" +
		"import sys\n" +
		"img = Image.new('RGB', (1400, 400), 'white')\n" +
		"try:\n    f = ImageFont.truetype('DejaVuSans.ttf', 72)\nexcept Exception:\n    f = ImageFont.load_default(size=72)\n" +
		"ImageDraw.Draw(img).text((60, 150), 'INVOICE 2026-0019', fill='black', font=f)\n" +
		"img.save(sys.argv[1], 'PDF', resolution=150)\n"
	if out, err := exec.Command(py, "-c", draw, pdf).CombinedOutput(); err != nil {
		t.Skipf("could not draw the page: %v %s", err, out)
	}
	data, _ := os.ReadFile(pdf)
	if text := PDFText(data); strings.TrimSpace(text) != "" {
		t.Fatalf("a scanned page has no text layer, got %q", text)
	}
	text := LocalOCR(context.Background(), data, 5)
	if !strings.Contains(strings.ToUpper(text), "INVOICE") || !strings.Contains(text, "2026") {
		t.Fatalf("OCR reads the scanned words, got %q", text)
	}
}
