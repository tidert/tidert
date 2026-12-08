package rag

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	htmltomd "github.com/JohannesKaufmann/html-to-markdown/v2"
)

type Loaded struct {
	Text string
	Meta map[string]any
}

var textExtensions = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".rst": true, ".csv": true,
	".tsv": true, ".json": true, ".jsonl": true, ".yaml": true, ".yml": true,
	".toml": true, ".xml": true, ".log": true,
	".go": true, ".py": true, ".js": true, ".ts": true, ".tsx": true, ".jsx": true,
	".java": true, ".c": true, ".h": true, ".cpp": true, ".cc": true, ".hpp": true,
	".rs": true, ".rb": true, ".php": true, ".cs": true, ".swift": true, ".kt": true,
	".sh": true, ".bash": true, ".sql": true, ".scala": true, ".lua": true, ".r": true,
}

// officeConvertExts are legacy/other office formats we extract by shelling out
// to LibreOffice in the worker (best-effort; unavailable → a clear failure).
var officeConvertExts = map[string]bool{
	".doc": true, ".ppt": true, ".xls": true, ".rtf": true, ".odt": true,
	".ods": true, ".odp": true, ".epub": true,
}

func SupportedExt(ext string) bool {
	ext = strings.ToLower(ext)
	switch ext {
	case ".pdf", ".html", ".htm", ".docx", ".xlsx", ".pptx":
		return true
	}
	return textExtensions[ext] || officeConvertExts[ext]
}

// LoadBytes extracts text from in-memory bytes by extension (no temp file) —
// used to ingest files linked from a crawled website. Mirrors LoadFile.
const maxUnzippedBytes = 256 << 20

func unzippedTooLarge(data []byte) bool {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	var total uint64
	for _, f := range zr.File {
		total += f.UncompressedSize64
		if total > maxUnzippedBytes {
			return true
		}
	}
	return false
}

func LoadBytes(ext string, data []byte) (Loaded, error) {
	switch strings.ToLower(ext) {
	case ".docx", ".xlsx", ".pptx":
		if unzippedTooLarge(data) {
			return Loaded{}, fmt.Errorf("rag: %s unpacks to more than %d MB, refused", strings.TrimPrefix(strings.ToLower(ext), "."), maxUnzippedBytes>>20)
		}
	}
	switch strings.ToLower(ext) {
	case ".pdf":
		return Loaded{Text: extractPDF(data), Meta: map[string]any{"format": "pdf"}}, nil
	case ".html", ".htm":
		md, err := htmltomd.ConvertString(string(data))
		if err != nil {
			return Loaded{}, fmt.Errorf("rag: html: %w", err)
		}
		return Loaded{Text: md, Meta: map[string]any{"format": "html"}}, nil
	case ".docx":
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return Loaded{}, fmt.Errorf("rag: docx: %w", err)
		}
		for _, zf := range zr.File {
			if zf.Name != "word/document.xml" {
				continue
			}
			rc, err := zf.Open()
			if err != nil {
				return Loaded{}, err
			}
			defer rc.Close()
			text, err := docxText(rc)
			if err != nil {
				return Loaded{}, fmt.Errorf("rag: docx: %w", err)
			}
			return Loaded{Text: text, Meta: map[string]any{"format": "docx"}}, nil
		}
		return Loaded{}, fmt.Errorf("rag: docx: no word/document.xml")
	case ".xlsx":
		txt, err := extractXLSX(data)
		return Loaded{Text: txt, Meta: map[string]any{"format": "xlsx"}}, err
	case ".pptx":
		txt, err := extractPPTX(data)
		return Loaded{Text: txt, Meta: map[string]any{"format": "pptx"}}, err
	default:
		e := strings.ToLower(ext)
		if officeConvertExts[e] {
			txt, err := extractViaSoffice(data, e)
			return Loaded{Text: txt, Meta: map[string]any{"format": strings.TrimPrefix(e, ".")}}, err
		}
		if !utf8.Valid(data) {
			return Loaded{}, fmt.Errorf("rag: not UTF-8 text")
		}
		return Loaded{Text: string(data), Meta: map[string]any{"format": "text"}}, nil
	}
}

func LoadFile(path string) (Loaded, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".pdf":
		return loadPDF(path)
	case ".html", ".htm":
		return loadHTML(path)
	case ".docx", ".xlsx", ".pptx":
		data, err := os.ReadFile(path)
		if err != nil {
			return Loaded{}, err
		}
		return LoadBytes(ext, data)
	default:
		if officeConvertExts[ext] {
			data, err := os.ReadFile(path)
			if err != nil {
				return Loaded{}, err
			}
			return LoadBytes(ext, data)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return Loaded{}, err
		}
		if !utf8.Valid(b) {
			return Loaded{}, fmt.Errorf("rag: %s is not UTF-8 text", filepath.Base(path))
		}
		return Loaded{Text: string(b), Meta: map[string]any{"format": "text"}}, nil
	}
}

func loadHTML(path string) (Loaded, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Loaded{}, err
	}
	md, err := htmltomd.ConvertString(string(b))
	if err != nil {
		return Loaded{}, fmt.Errorf("rag: html %s: %w", filepath.Base(path), err)
	}
	return Loaded{Text: md, Meta: map[string]any{"format": "html"}}, nil
}

func loadPDF(path string) (Loaded, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Loaded{}, fmt.Errorf("rag: pdf %s: %w", filepath.Base(path), err)
	}
	return Loaded{Text: extractPDF(data), Meta: map[string]any{"format": "pdf"}}, nil
}

func docxText(r io.Reader) (string, error) {
	dec := xml.NewDecoder(r)
	var b strings.Builder
	inText := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "t" {
				inText = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				b.WriteByte('\n')
			}
		case xml.CharData:
			if inText {
				b.Write(t)
			}
		}
	}
	return strings.TrimSpace(b.String()), nil
}
