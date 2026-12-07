package rag

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestLoadBytes_RefusesAnOfficeFileThatUnpacksToGigabytes(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	chunk := bytes.Repeat([]byte("a"), 1<<20)
	for i := 0; i < 300; i++ {
		_, _ = w.Write(chunk)
	}
	_ = zw.Close()
	if _, err := LoadBytes(".docx", buf.Bytes()); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("a %d KB docx unpacking to 300 MB is refused before reading, got %v", buf.Len()>>10, err)
	}
}
