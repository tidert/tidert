package docextract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"

	"github.com/ledongthuc/pdf"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/ocr"
)

func Supported(mime string) bool { return kind(mime) != "" }

func kind(mime string) string {
	switch normalizeMime(mime) {
	case "application/pdf":
		return "pdf"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "docx"
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return "pptx"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "xlsx"
	}
	return ""
}

func normalizeMime(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	return m
}

func Extract(mime string, data []byte) (text string, ok bool) {
	defer func() {
		if recover() != nil {
			text, ok = "", false
		}
	}()
	if len(data) == 0 {
		return "", false
	}
	k := kind(mime)
	if k == "" {
		return "", false
	}
	t := extractIsolated(k, data)
	t = strings.TrimSpace(t)
	return t, t != ""
}

func extractPDFInProcess(data []byte) string {
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ""
	}
	tr, err := r.GetPlainText()
	if err != nil {
		return ""
	}
	var b bytes.Buffer
	if _, err := io.Copy(&b, tr); err != nil {
		return ""
	}
	return b.String()
}

func extractInProcess(k string, data []byte) string {
	switch k {
	case "pdf":
		if t := ocr.PDFText(data); strings.TrimSpace(t) != "" {
			return t
		}
		return extractPDFInProcess(data)
	case "docx", "pptx", "xlsx":
		return extractOOXML(data)
	}
	return ""
}

func extractOOXML(data []byte) string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, f := range zr.File {
		name := strings.ToLower(f.Name)
		if !strings.HasSuffix(name, ".xml") || !isContentPart(name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		dec := xml.NewDecoder(rc)
		for {
			tok, terr := dec.Token()
			if terr != nil {
				break
			}
			if cd, isCD := tok.(xml.CharData); isCD {
				if s := strings.TrimSpace(string(cd)); s != "" {
					b.WriteString(s)
					b.WriteByte(' ')
				}
			}
			if b.Len() >= maxOutputBytes {
				break
			}
		}
		rc.Close()
		if b.Len() >= maxOutputBytes {
			break
		}
	}
	return b.String()
}

func isContentPart(name string) bool {
	switch {
	case strings.HasPrefix(name, "word/document"),
		strings.HasPrefix(name, "word/header"),
		strings.HasPrefix(name, "word/footer"),
		strings.HasPrefix(name, "ppt/slides/slide"),
		strings.HasPrefix(name, "ppt/notesslides/notesslide"),
		name == "xl/sharedstrings.xml",
		strings.HasPrefix(name, "xl/worksheets/sheet"):
		return true
	}
	return false
}
