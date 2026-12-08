package lsp

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
	yaml "gopkg.in/yaml.v3"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
)

type liteBackend struct {
	name      string
	root      string
	validator func(path, content string) []Diagnostic

	mu    sync.Mutex
	diags map[string][]Diagnostic
}

func newLiteBackend(name, root string, v func(path, content string) []Diagnostic) *liteBackend {
	return &liteBackend{
		name:      name,
		root:      root,
		validator: v,
		diags:     map[string][]Diagnostic{},
	}
}

func contentOnly(v func(string) []Diagnostic) func(string, string) []Diagnostic {
	return func(_, content string) []Diagnostic { return v(content) }
}

func (b *liteBackend) notifyChange(_ context.Context, path, content string, _ time.Duration) ([]Diagnostic, error) {
	diags := b.validator(path, content)
	for i := range diags {
		diags[i].File = path
	}
	key := cacheKey(pathToURI(path))
	b.mu.Lock()
	b.diags[key] = diags
	b.mu.Unlock()
	return diags, nil
}

func (b *liteBackend) diagnosticsFor(path string) []Diagnostic {
	key := cacheKey(pathToURI(path))
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.diags[key]
}

func (b *liteBackend) projectSummary(excludePath string) ProjectSummary {
	excludeKey := cacheKey(pathToURI(excludePath))
	b.mu.Lock()
	defer b.mu.Unlock()
	sum := ProjectSummary{}
	for key, diags := range b.diags {
		if key == excludeKey {
			continue
		}
		errs, warns := 0, 0
		for _, d := range diags {
			switch d.Severity {
			case "error":
				errs++
			case "warning":
				warns++
			}
		}
		if errs == 0 && warns == 0 {
			continue
		}
		sum.TotalErrors += errs
		sum.TotalWarnings += warns
		sum.AffectedFiles = append(sum.AffectedFiles, AffectedFile{
			File:     b.displayPath(key),
			Errors:   errs,
			Warnings: warns,
		})
	}
	return sum
}

func (b *liteBackend) stop(_ context.Context) {}

func (b *liteBackend) displayPath(key string) string {
	p := strings.TrimPrefix(key, "file://")
	if len(p) > 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if rel, err := filepath.Rel(b.root, p); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(p)
}

func validateJSON(content string) []Diagnostic {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	var raw any
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		offset := 0
		var se *json.SyntaxError
		var ute *json.UnmarshalTypeError
		switch {
		case errors.As(err, &se):
			offset = int(se.Offset)
		case errors.As(err, &ute):
			offset = int(ute.Offset)
		}
		l, c := lineColAt(content, offset)
		return []Diagnostic{{Line: l, Column: c, Severity: "error", Source: "json", Message: err.Error()}}
	}
	return nil
}

func validateYAML(content string) []Diagnostic {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	dec := yaml.NewDecoder(strings.NewReader(content))
	var out []Diagnostic
	for {
		var doc any
		err := dec.Decode(&doc)
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		l, c := extractYAMLLineCol(err.Error())
		out = append(out, Diagnostic{Line: l, Column: c, Severity: "error", Source: "yaml", Message: err.Error()})
		break
	}
	return out
}

// validateAppYAML upgrades the plain YAML syntax check to the real FluxRT
// compiler when the changed file is part of a FluxRT app bundle - the same
// schema-aware diagnostics `fluxrt lint` produces, surfaced through the
// SAME notify_change/diagnostics tools and lsp_diagnose hook every other
// language already uses, so a Builder-editing agent gets a compile error
// back automatically after each edit, no extra tool to learn.
//
// This is deliberately NOT limited to the manifest itself: an agent
// following the bundle-namespace conventions edits fragments/*.yaml and
// behavior/*.yaml directly, and a bad include or a bad fragment only ever
// shows up as an error against the WHOLE bundle, not the fragment file read
// in isolation - so any .yaml file inside a bundle re-compiles the bundle
// root, not just app.yaml. A .yaml file outside any bundle keeps the plain
// syntax-only check, unchanged from before.
func validateAppYAML(path, content string) []Diagnostic {
	dir, ok := bundleRoot(path)
	if !ok {
		return validateYAML(content)
	}
	res, err := compiler.New().Compile(dir)
	if err != nil {
		return []Diagnostic{{File: path, Line: 1, Column: 1, Severity: "error", Source: "fluxrt", Message: err.Error()}}
	}
	if res.Diagnostics == nil {
		return nil
	}
	var out []Diagnostic
	for _, d := range res.Diagnostics.Sorted() {
		sev := "error"
		if d.Severity == diagnostic.SeverityWarning {
			sev = "warning"
		}
		file := d.Pos.File
		switch {
		case file == "":
			file = path
		case !filepath.IsAbs(file):
			file = filepath.Join(dir, file)
		}
		out = append(out, Diagnostic{
			File: file, Line: d.Pos.Line, Column: d.Pos.Column,
			Severity: sev, Code: string(d.Code), Source: "fluxrt",
			Message: d.Message,
		})
	}
	return out
}

// bundleRoot walks up from a changed file looking for a sibling app.yaml -
// true for the manifest itself, and for any file inside its bundle
// (fragments/*.yaml, behavior/*.yaml, etc: the bundle-namespace convention
// folders all live one level under the root). Bounded to a handful of
// levels so an unrelated .yaml file deep in an unrelated tree doesn't walk
// all the way to the filesystem root on every keystroke.
func bundleRoot(path string) (string, bool) {
	dir := filepath.Dir(path)
	if filepath.Base(path) == "app.yaml" {
		return dir, true
	}
	cur := dir
	for i := 0; i < 4; i++ {
		if info, err := os.Stat(filepath.Join(cur, "app.yaml")); err == nil && !info.IsDir() {
			return cur, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", false
}

func validateXML(content string) []Diagnostic {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	dec := xml.NewDecoder(strings.NewReader(content))
	for {
		_, err := dec.Token()
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		pos := dec.InputOffset()
		l, c := lineColAt(content, int(pos))
		return []Diagnostic{{Line: l, Column: c, Severity: "error", Source: "xml", Message: err.Error()}}
	}
}

func validateHTML(content string) []Diagnostic {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	z := html.NewTokenizer(strings.NewReader(content))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if errors.Is(z.Err(), io.EOF) {
				return nil
			}
			return []Diagnostic{{
				Line: 1, Column: 1, Severity: "error", Source: "html",
				Message: z.Err().Error(),
			}}
		}
	}
}

var mermaidReserved = map[string]bool{
	"end": true, "graph": true, "subgraph": true, "style": true,
	"classDef": true, "class": true, "click": true, "direction": true,
	"linkStyle": true, "default": true, "flowchart": true,
}

var (
	mermaidHeaderRe     = regexp.MustCompile(`(?i)^(flowchart|graph|sequenceDiagram|classDiagram(-v2)?|erDiagram|stateDiagram(-v2)?|journey|gantt|pie|mindmap|timeline|gitGraph|quadrantChart|requirementDiagram|sankey(-beta)?|xychart(-beta)?|block(-beta)?|C4Context|C4Container|C4Component|C4Dynamic|C4Deployment)\b`)
	mermaidClassDefRe   = regexp.MustCompile(`^classDef\s+([A-Za-z_][\w-]*)\b`)
	mermaidClassApplyRe = regexp.MustCompile(`^class\s+[\w,\s]+?\s+([A-Za-z_][\w-]*)\s*$`)
	mermaidEndNodeRe    = regexp.MustCompile(`(?i)(\bend\s*[\[({])|((--+>|--+|-\.-+>?|==+>)\s*end\b)|(\bend\s*(--+>|--+|==+>))`)
)

func validateMermaid(content string) []Diagnostic {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	var diags []Diagnostic
	headerChecked := false
	subgraphDepth := 0
	for i, raw := range strings.Split(content, "\n") {
		ln := i + 1
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "```") {
			diags = append(diags, Diagnostic{Line: ln, Column: 1, Severity: "error", Source: "mermaid",
				Message: "remove the ``` markdown fence — the file must contain only Mermaid, starting with a diagram header"})
			continue
		}
		if strings.HasPrefix(line, "%%") {
			continue
		}
		if !headerChecked {
			headerChecked = true
			if !mermaidHeaderRe.MatchString(line) {
				diags = append(diags, Diagnostic{Line: ln, Column: 1, Severity: "error", Source: "mermaid",
					Message: "first line must be a diagram header (flowchart TD, sequenceDiagram, classDiagram, erDiagram, stateDiagram-v2, …)"})
			}
		}
		low := strings.ToLower(line)
		if low == "subgraph" || strings.HasPrefix(low, "subgraph ") {
			subgraphDepth++
		}
		if low == "end" {
			subgraphDepth--
			continue
		}
		if m := mermaidClassDefRe.FindStringSubmatch(line); m != nil && mermaidReserved[m[1]] {
			diags = append(diags, Diagnostic{Line: ln, Column: 1, Severity: "error", Source: "mermaid",
				Message: "'" + m[1] + "' is a reserved word and cannot be a classDef name — rename the style (e.g. '" + m[1] + "_s')"})
		} else if m := mermaidClassApplyRe.FindStringSubmatch(line); m != nil && mermaidReserved[m[1]] {
			diags = append(diags, Diagnostic{Line: ln, Column: 1, Severity: "error", Source: "mermaid",
				Message: "'" + m[1] + "' is a reserved word and cannot be a class/style name — rename it (e.g. '" + m[1] + "_s')"})
		}
		if mermaidEndNodeRe.MatchString(line) {
			diags = append(diags, Diagnostic{Line: ln, Column: 1, Severity: "error", Source: "mermaid",
				Message: "'end' is a reserved word and cannot be a node id — use 'End'/'Done' or a quoted label like n1[\"end\"]"})
		}
	}
	if subgraphDepth > 0 {
		diags = append(diags, Diagnostic{Line: 1, Column: 1, Severity: "error", Source: "mermaid",
			Message: fmt.Sprintf("unbalanced subgraph: %d subgraph block(s) missing a matching 'end'", subgraphDepth)})
	}
	return diags
}

func lineColAt(content string, offset int) (int, int) {
	if offset <= 0 || offset > len(content) {
		return 1, 1
	}
	line, col := 1, 1
	for i := 0; i < offset; i++ {
		if content[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

func extractYAMLLineCol(msg string) (int, int) {
	i := strings.Index(msg, "line ")
	if i < 0 {
		return 1, 1
	}
	rest := msg[i+5:]
	end := strings.IndexAny(rest, ": ")
	if end < 0 {
		end = len(rest)
	}
	var n int
	if _, err := fmt.Sscanf(rest[:end], "%d", &n); err != nil || n < 1 {
		return 1, 1
	}
	return n, 1
}
