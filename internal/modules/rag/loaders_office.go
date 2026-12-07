package rag

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"
)

// extractXLSX pulls human-readable text from an .xlsx workbook (an OOXML zip),
// with no external dependency: the shared-string table plus every sheet's cell
// values (shared-string refs resolved, inline strings, and raw numeric values).
// Good enough for retrieval — we want the words, not the grid layout.
func extractXLSX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("rag: xlsx: %w", err)
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}

	// Shared strings: <sst><si><t>text</t>…</si>…</sst> (a cell may carry runs).
	var shared []string
	if f := files["xl/sharedStrings.xml"]; f != nil {
		rc, e := f.Open()
		if e == nil {
			shared = parseSharedStrings(rc)
			rc.Close()
		}
	}

	var sheetNames []string
	for name := range files {
		if strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml") {
			sheetNames = append(sheetNames, name)
		}
	}
	sort.Strings(sheetNames)

	var b strings.Builder
	for _, name := range sheetNames {
		rc, e := files[name].Open()
		if e != nil {
			continue
		}
		writeSheetText(&b, rc, shared)
		rc.Close()
	}
	return strings.TrimSpace(b.String()), nil
}

func parseSharedStrings(r io.Reader) []string {
	dec := xml.NewDecoder(r)
	var out []string
	var cur strings.Builder
	inT := false
	depthSI := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				depthSI++
				cur.Reset()
			case "t":
				inT = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				if depthSI > 0 {
					out = append(out, cur.String())
					depthSI--
				}
			}
		case xml.CharData:
			if inT {
				cur.Write(t)
			}
		}
	}
	return out
}

// writeSheetText walks a worksheet's cells, resolving shared-string references
// and reading inline strings and numeric values.
func writeSheetText(b *strings.Builder, r io.Reader, shared []string) {
	dec := xml.NewDecoder(r)
	var cellType string
	inV, inT := false, false
	var v strings.Builder
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "c":
				cellType = ""
				for _, a := range t.Attr {
					if a.Name.Local == "t" {
						cellType = a.Value
					}
				}
			case "v":
				inV = true
				v.Reset()
			case "t":
				inT = true
				v.Reset()
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
				if cellType == "s" { // shared-string index
					if idx := atoiSafe(v.String()); idx >= 0 && idx < len(shared) {
						b.WriteString(shared[idx])
						b.WriteByte('\t')
					}
				} else if s := strings.TrimSpace(v.String()); s != "" {
					b.WriteString(s)
					b.WriteByte('\t')
				}
			case "t":
				inT = false
				if cellType == "inlineStr" {
					if s := strings.TrimSpace(v.String()); s != "" {
						b.WriteString(s)
						b.WriteByte('\t')
					}
				}
			case "row":
				b.WriteByte('\n')
			}
		case xml.CharData:
			if inV || inT {
				v.Write(t)
			}
		}
	}
}

func atoiSafe(s string) int {
	n := 0
	for _, c := range strings.TrimSpace(s) {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	if s == "" {
		return -1
	}
	return n
}

// extractPPTX pulls the text from a .pptx deck (an OOXML zip): every slide's
// text runs (<a:t>), slides in order, followed by speaker notes. No external
// dependency.
func extractPPTX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("rag: pptx: %w", err)
	}
	var slides, notes []string
	for _, f := range zr.File {
		switch {
		case strings.HasPrefix(f.Name, "ppt/slides/slide") && strings.HasSuffix(f.Name, ".xml"):
			slides = append(slides, f.Name)
		case strings.HasPrefix(f.Name, "ppt/notesSlides/notesSlide") && strings.HasSuffix(f.Name, ".xml"):
			notes = append(notes, f.Name)
		}
	}
	sort.Strings(slides)
	sort.Strings(notes)
	byName := map[string]*zip.File{}
	for _, f := range zr.File {
		byName[f.Name] = f
	}

	var b strings.Builder
	for i, name := range slides {
		rc, e := byName[name].Open()
		if e != nil {
			continue
		}
		txt := extractDrawingText(rc)
		rc.Close()
		if strings.TrimSpace(txt) != "" {
			fmt.Fprintf(&b, "# Slide %d\n%s\n\n", i+1, txt)
		}
	}
	for _, name := range notes {
		rc, e := byName[name].Open()
		if e != nil {
			continue
		}
		txt := extractDrawingText(rc)
		rc.Close()
		if strings.TrimSpace(txt) != "" {
			b.WriteString("Notes: " + txt + "\n")
		}
	}
	return strings.TrimSpace(b.String()), nil
}

// extractDrawingText collects DrawingML text runs (<a:t>) from a slide/notes
// part, inserting a newline at each paragraph (<a:p>).
func extractDrawingText(r io.Reader) string {
	dec := xml.NewDecoder(r)
	var b strings.Builder
	inT := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "t" {
				inT = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "p":
				b.WriteByte('\n')
			}
		case xml.CharData:
			if inT {
				b.Write(t)
			}
		}
	}
	return strings.TrimSpace(b.String())
}
