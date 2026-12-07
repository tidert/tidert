package lsp

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type langServer struct {
	name string
	root string
	cl   *client

	posEncoding string

	mu        sync.Mutex
	opened    map[string]bool
	diags     map[string][]lspDiagnostic
	content   map[string]string
	waiters   map[string]chan struct{}
	fileOrder []string

	uriLocks sync.Map
}

const (
	settleGrace = 250 * time.Millisecond

	emptyFollowupWindow = 800 * time.Millisecond

	maxTrackedFiles = 2048
)

func newLangServer(name, root string) *langServer {
	return &langServer{
		name:        name,
		root:        root,
		posEncoding: "utf-16",
		opened:      map[string]bool{},
		diags:       map[string][]lspDiagnostic{},
		content:     map[string]string{},
		waiters:     map[string]chan struct{}{},
	}
}

func (s *langServer) lockURI(key string) func() {
	m, _ := s.uriLocks.LoadOrStore(key, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (s *langServer) trackFileLocked(key string) {
	if s.opened[key] {

		return
	}
	s.fileOrder = append(s.fileOrder, key)
	for len(s.fileOrder) > maxTrackedFiles {
		victim := s.fileOrder[0]
		s.fileOrder = s.fileOrder[1:]
		delete(s.opened, victim)
		delete(s.diags, victim)
		delete(s.content, victim)

	}
}

func (s *langServer) start(baseCtx context.Context, argv []string) error {
	cl, err := startClient(baseCtx, argv, s.root, s.onNotify)
	if err != nil {
		return err
	}
	s.cl = cl

	ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
	defer cancel()

	rootURI := pathToURI(s.root)
	initParams := map[string]any{
		"processId": nil,
		"rootUri":   rootURI,
		"capabilities": map[string]any{
			"general": map[string]any{
				"positionEncodings": []string{"utf-8", "utf-16"},
			},
			"textDocument": map[string]any{
				"publishDiagnostics": map[string]any{"relatedInformation": true},
				"synchronization":    map[string]any{"didSave": true, "didOpen": true, "didChange": true},
			},
		},
		"workspaceFolders":      []map[string]any{{"uri": rootURI, "name": filepath.Base(s.root)}},
		"initializationOptions": lspInitOptions(s.name, s.root),
	}
	res, err := cl.call(ctx, "initialize", initParams)
	if err != nil {
		cl.close(ctx)
		return err
	}

	var initResp struct {
		Capabilities struct {
			PositionEncoding string `json:"positionEncoding"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(res, &initResp); err == nil && initResp.Capabilities.PositionEncoding != "" {
		s.posEncoding = initResp.Capabilities.PositionEncoding
	}
	if err := cl.notify("initialized", map[string]any{}); err != nil {
		cl.close(ctx)
		return err
	}
	return nil
}

func (s *langServer) onNotify(method string, params json.RawMessage) {
	if method != "textDocument/publishDiagnostics" {
		return
	}
	var p publishDiagnosticsParams
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	key := cacheKey(p.URI)
	s.mu.Lock()
	s.diags[key] = p.Diagnostics
	if w := s.waiters[key]; w != nil {
		select {
		case w <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *langServer) notifyChange(ctx context.Context, path, content string, settle time.Duration) ([]Diagnostic, error) {
	uri := pathToURI(path)
	key := cacheKey(uri)

	unlock := s.lockURI(key)
	defer unlock()

	wait := make(chan struct{}, 1)
	s.mu.Lock()
	s.waiters[key] = wait
	first := !s.opened[key]
	s.trackFileLocked(key)
	s.opened[key] = true
	s.content[key] = content
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiters, key)
		s.mu.Unlock()
	}()

	if first {
		if err := s.cl.notify("textDocument/didOpen", map[string]any{
			"textDocument": map[string]any{
				"uri": uri, "languageId": languageID(path), "version": 1, "text": content,
			},
		}); err != nil {
			return nil, err
		}
	} else {
		if err := s.cl.notify("textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": uri, "version": 2},
			"contentChanges": []map[string]any{{"text": content}},
		}); err != nil {
			return nil, err
		}
	}

	select {
	case <-wait:
	case <-time.After(settle):
		return s.diagnosticsFor(path), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if len(s.diagnosticsFor(path)) == 0 {
		select {
		case <-wait:
		case <-time.After(emptyFollowupWindow):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return s.diagnosticsFor(path), nil
	}
	select {
	case <-time.After(settleGrace):
	case <-ctx.Done():
	}
	return s.diagnosticsFor(path), nil
}

func (s *langServer) diagnosticsFor(path string) []Diagnostic {
	key := cacheKey(pathToURI(path))
	s.mu.Lock()
	raw := s.diags[key]
	content := s.content[key]
	s.mu.Unlock()
	return toDiagnosticsBytes(path, raw, content, s.posEncoding)
}

type ProjectSummary struct {
	TotalErrors   int            `json:"total_errors"`
	TotalWarnings int            `json:"total_warnings"`
	AffectedFiles []AffectedFile `json:"affected_files,omitempty"`
}

type AffectedFile struct {
	File     string `json:"file"`
	Errors   int    `json:"errors"`
	Warnings int    `json:"warnings"`
}

func (s *langServer) projectSummary(excludePath string) ProjectSummary {
	excludeKey := cacheKey(pathToURI(excludePath))
	s.mu.Lock()
	defer s.mu.Unlock()
	sum := ProjectSummary{}
	for key, raw := range s.diags {
		if key == excludeKey {
			continue
		}
		errs, warns := 0, 0
		for _, d := range raw {
			switch d.Severity {
			case 1:
				errs++
			case 2:
				warns++
			}
		}
		if errs == 0 && warns == 0 {
			continue
		}
		sum.TotalErrors += errs
		sum.TotalWarnings += warns
		sum.AffectedFiles = append(sum.AffectedFiles, AffectedFile{
			File:     s.keyToDisplayPath(key),
			Errors:   errs,
			Warnings: warns,
		})
	}
	sort.Slice(sum.AffectedFiles, func(i, j int) bool {
		if sum.AffectedFiles[i].Errors != sum.AffectedFiles[j].Errors {
			return sum.AffectedFiles[i].Errors > sum.AffectedFiles[j].Errors
		}
		return sum.AffectedFiles[i].File < sum.AffectedFiles[j].File
	})
	return sum
}

func (s *langServer) keyToDisplayPath(key string) string {
	p := strings.TrimPrefix(key, "file://")
	if len(p) > 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if rel, err := filepath.Rel(s.root, p); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(p)
}

func (s *langServer) stop(ctx context.Context) {
	if s.cl != nil {
		s.cl.close(ctx)
	}
}

func pathToURI(p string) string {
	if runtime.GOOS == "windows" {
		if rest, ok := stripUNCPrefix(p); ok {
			return "file://" + encodeURIPath(filepath.ToSlash(rest))
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	s := filepath.ToSlash(abs)
	if len(s) >= 2 && s[1] == ':' {
		s = "/" + s
	}
	return "file://" + encodeURIPath(s)
}

func stripUNCPrefix(p string) (string, bool) {
	if len(p) < 3 {
		return "", false
	}
	if (p[0] == '\\' && p[1] == '\\') || (p[0] == '/' && p[1] == '/') {
		return p[2:], true
	}
	return "", false
}

func encodeURIPath(s string) string {
	const upper = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '/' || c == ':' || c == '-' || c == '_' || c == '.' || c == '~' ||
			(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upper[c>>4])
		b.WriteByte(upper[c&0xf])
	}
	return b.String()
}

func cacheKey(uri string) string {
	if dec, err := url.PathUnescape(uri); err == nil {
		uri = dec
	}
	if isCaseInsensitiveFS() {
		return strings.ToLower(uri)
	}
	return uri
}

func isCaseInsensitiveFS() bool {
	switch runtime.GOOS {
	case "windows", "darwin":
		return true
	default:
		return false
	}
}

func languageID(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".rs":
		return "rust"
	case ".c":
		return "c"
	case ".h":
		return "c"
	case ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx":
		return "cpp"
	case ".m":
		return "objective-c"
	case ".mm":
		return "objective-cpp"
	case ".zig":
		return "zig"
	case ".java":
		return "java"
	case ".kt", ".kts":
		return "kotlin"
	case ".scala", ".sc", ".sbt":
		return "scala"
	case ".cs", ".csx":
		return "csharp"
	case ".fs", ".fsx", ".fsi":
		return "fsharp"
	case ".py", ".pyi":
		return "python"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	case ".jsx":
		return "javascriptreact"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "typescriptreact"
	case ".rb":
		return "ruby"
	case ".php":
		return "php"
	case ".sh", ".bash":
		return "shellscript"
	case ".lua":
		return "lua"
	case ".hs", ".lhs":
		return "haskell"
	case ".ex", ".exs":
		return "elixir"
	case ".erl", ".hrl":
		return "erlang"
	case ".ml", ".mli":
		return "ocaml"
	case ".clj", ".cljs", ".cljc", ".edn":
		return "clojure"
	case ".elm":
		return "elm"
	case ".swift":
		return "swift"
	case ".dart":
		return "dart"
	case ".tex":
		return "latex"
	case ".bib":
		return "bibtex"
	case ".json", ".jsonc", ".excalidraw":
		return "json"
	case ".mmd", ".mermaid":
		return "mermaid"
	case ".yaml", ".yml":
		return "yaml"
	case ".md", ".markdown":
		return "markdown"
	case ".html", ".htm":
		return "html"
	case ".css":
		return "css"
	case ".scss":
		return "scss"
	case ".sass":
		return "sass"
	case ".less":
		return "less"
	case ".tf", ".tfvars":
		return "terraform"
	case ".nix":
		return "nix"
	case ".dockerfile":
		return "dockerfile"
	case ".xml", ".xsd", ".xsl":
		return "xml"
	case ".svg":
		return "svg"
	default:
		return "plaintext"
	}
}

func readFileText(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func lspInitOptions(serverName, root string) map[string]any {
	excluded := gitignoreExcludedDirs(root)
	if len(excluded) == 0 {
		return nil
	}
	switch serverName {
	case "typescript":

		globs := make([]string, len(excluded))
		for i, d := range excluded {
			globs[i] = "**/" + d
		}
		return map[string]any{
			"tsserver": map[string]any{
				"watchOptions": map[string]any{
					"excludeDirectories": globs,
				},
			},
			"preferences": map[string]any{
				"autoImportFileExcludePatterns": globs,
			},
		}
	case "python":

		patterns := make([]string, len(excluded))
		for i, d := range excluded {
			patterns[i] = d + "/**"
		}
		return map[string]any{
			"python": map[string]any{
				"analysis": map[string]any{
					"exclude": patterns,
				},
			},
		}
	}
	return nil
}

func gitignoreExcludedDirs(root string) []string {
	b, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		return nil
	}
	var out []string
	for _, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		name := strings.TrimSuffix(line, "/")
		if strings.ContainsAny(name, "*?[/\\") {
			continue
		}
		out = append(out, name)
	}
	return out
}
