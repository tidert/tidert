package docextract

import (
	"archive/zip"
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

func onePagePDF(content string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	var offs []int
	for i, o := range objs {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return []byte(b.String())
}

func heapMB() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc >> 20
}

func TestExtract_ReadsAPlainPDF(t *testing.T) {
	text, ok := Extract("application/pdf", onePagePDF("BT /F1 12 Tf (Hello) Tj ET"))
	if !ok || !strings.Contains(text, "Hello") {
		t.Fatalf("a plain PDF is read: ok=%v %q", ok, text)
	}
}

func TestExtract_APDFThatExplodesThePDFLibraryCannotTakeTheDaemonDown(t *testing.T) {
	before := heapMB()
	start := time.Now()
	text, ok := Extract("application/pdf", onePagePDF("BT [ (a) "))
	took := time.Since(start)
	if ok || text != "" {
		t.Fatalf("a PDF the library cannot read yields nothing, got ok=%v %q", ok, text)
	}
	if took > isolateTimeout+5*time.Second {
		t.Fatalf("the extraction is cut short, took %s", took)
	}
	if grown := heapMB() - before; heapMB() > before && grown > 64 {
		t.Fatalf("the caller's memory must not follow the library's, grew by %d MB", grown)
	}
}

func zipBombDOCX(t *testing.T, mb int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("<w:document><w:body><w:p><w:r><w:t>"))
	chunk := bytes.Repeat([]byte("a"), 1<<20)
	for i := 0; i < mb; i++ {
		_, _ = w.Write(chunk)
	}
	_, _ = w.Write([]byte("</w:t></w:r></w:p></w:body></w:document>"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtract_AZipBombDocumentStaysOutOfTheDaemon(t *testing.T) {
	bomb := zipBombDOCX(t, 300)
	before := heapMB()
	text, _ := Extract("application/vnd.openxmlformats-officedocument.wordprocessingml.document", bomb)
	if len(text) > maxOutputBytes {
		t.Fatalf("extracted text is capped at %d bytes, got %d", maxOutputBytes, len(text))
	}
	if after := heapMB(); after > before && after-before > 64 {
		t.Fatalf("a %d KB document must not make the caller hold hundreds of MB, grew by %d MB", len(bomb)>>10, after-before)
	}
}
