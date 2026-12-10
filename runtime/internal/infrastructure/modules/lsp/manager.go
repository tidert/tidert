package lsp

import (
	"context"
	"fmt"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type backend interface {
	notifyChange(ctx context.Context, path, content string, settle time.Duration) ([]Diagnostic, error)
	diagnosticsFor(path string) []Diagnostic
	projectSummary(excludePath string) ProjectSummary
	stop(ctx context.Context)
}

type serverSpec struct {
	name        string
	protocol    string
	argv        []string
	extensions  []string
	rootMarkers []string
}

type manager struct {
	mu      sync.Mutex
	specs   []serverSpec
	running map[string]backend
	failed  map[string]time.Time
	settle  time.Duration

	baseCtx context.Context
	cancel  context.CancelFunc
}

const failCooldown = 30 * time.Second

func newManager(specs []serverSpec, settle time.Duration) *manager {
	if settle <= 0 {
		settle = 10 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &manager{
		specs: specs, running: map[string]backend{}, failed: map[string]time.Time{},
		settle: settle, baseCtx: ctx, cancel: cancel,
	}
}

func builtinSpecs() []serverSpec {
	s := func(name, cmd string, exts []string, markers ...string) serverSpec {
		return serverSpec{
			name: name, protocol: "lsp",
			argv: strings.Fields(cmd), extensions: exts, rootMarkers: markers,
		}
	}
	b := func(name string, exts []string, markers ...string) serverSpec {
		return serverSpec{
			name: name, protocol: "builtin",
			extensions: exts, rootMarkers: markers,
		}
	}
	return []serverSpec{

		s("go", "gopls", []string{".go"}, "go.mod", "go.work"),
		s("rust", "rust-analyzer", []string{".rs"}, "Cargo.toml"),
		s("c-cpp", "clangd",
			[]string{".c", ".h", ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx", ".m", ".mm"},
			"compile_commands.json", ".clangd", "CMakeLists.txt", "Makefile", "meson.build"),
		s("zig", "zls", []string{".zig"}, "build.zig"),

		s("java", "jdtls", []string{".java"}, "pom.xml", "build.gradle", "build.gradle.kts"),
		s("kotlin", "kotlin-language-server", []string{".kt", ".kts"}, "build.gradle.kts", "build.gradle", "pom.xml"),
		s("scala", "metals", []string{".scala", ".sc", ".sbt"}, "build.sbt", "build.sc"),
		s("csharp", "omnisharp -lsp", []string{".cs", ".csx"}, "global.json"),
		s("fsharp", "fsautocomplete --adaptive-lsp-server-enabled", []string{".fs", ".fsx", ".fsi"}),

		s("python", "pyright-langserver --stdio", []string{".py", ".pyi"},
			"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt", "Pipfile"),
		s("typescript", "typescript-language-server --stdio",
			[]string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"},
			"tsconfig.json", "jsconfig.json", "package.json"),
		s("ruby", "solargraph stdio", []string{".rb"}, "Gemfile", ".solargraph.yml"),
		s("php", "intelephense --stdio", []string{".php"}, "composer.json"),
		s("bash", "bash-language-server start", []string{".sh", ".bash"}),
		s("lua", "lua-language-server", []string{".lua"}, ".luarc.json"),

		s("haskell", "haskell-language-server-wrapper --lsp", []string{".hs", ".lhs"}, "cabal.project", "stack.yaml"),
		s("elixir", "elixir-ls", []string{".ex", ".exs"}, "mix.exs"),
		s("erlang", "erlang_ls", []string{".erl", ".hrl"}, "rebar.config"),
		s("ocaml", "ocamllsp", []string{".ml", ".mli"}, "dune-project"),
		s("clojure", "clojure-lsp", []string{".clj", ".cljs", ".cljc", ".edn"}, "project.clj", "deps.edn"),
		s("elm", "elm-language-server", []string{".elm"}, "elm.json"),

		s("swift", "sourcekit-lsp", []string{".swift"}, "Package.swift"),
		s("dart", "dart language-server --protocol=lsp", []string{".dart"}, "pubspec.yaml"),

		b("json", []string{".json", ".jsonc", ".excalidraw"}),
		b("yaml", []string{".yaml", ".yml"}),
		b("html", []string{".html", ".htm"}),
		b("xml", []string{".xml", ".xsd", ".xsl", ".svg"}),

		b("mermaid", []string{".mmd", ".mermaid"}),
		s("css", "vscode-css-language-server --stdio", []string{".css", ".scss", ".sass", ".less"}),

		s("latex", "texlab", []string{".tex", ".bib"}),
		s("markdown", "marksman server", []string{".md", ".markdown"}),

		s("terraform", "terraform-ls serve", []string{".tf", ".tfvars"}, ".terraform"),
		s("nix", "nil", []string{".nix"}, "flake.nix"),
		s("dockerfile", "docker-langserver --stdio", []string{".dockerfile"}),
	}
}

func (m *manager) specFor(path string) (serverSpec, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	for _, s := range m.specs {
		for _, e := range s.extensions {
			if strings.EqualFold(e, ext) {
				return s, true
			}
		}
	}
	return serverSpec{}, false
}

func (m *manager) backendFor(ctx context.Context, path string) (backend, error) {
	spec, ok := m.specFor(path)
	if !ok {
		return nil, fmt.Errorf("no language server configured for %q", filepath.Ext(path))
	}
	root := findRoot(path, spec.rootMarkers)
	key := spec.name + "\x00" + root

	m.mu.Lock()
	if b, ok := m.running[key]; ok {
		m.mu.Unlock()
		return b, nil
	}
	if t, ok := m.failed[key]; ok {
		if time.Since(t) < failCooldown {
			m.mu.Unlock()
			return nil, fmt.Errorf("lsp: server %q recently failed to start; skipping (cooldown)", spec.name)
		}

		delete(m.failed, key)
	}
	m.mu.Unlock()

	b, err := startBackend(m.baseCtx, spec, root)
	if err != nil {
		m.mu.Lock()
		m.failed[key] = time.Now()
		m.mu.Unlock()
		return nil, err
	}

	m.mu.Lock()

	if existing, ok := m.running[key]; ok {
		m.mu.Unlock()
		b.stop(ctx)
		return existing, nil
	}
	delete(m.failed, key)
	m.running[key] = b
	m.mu.Unlock()
	return b, nil
}

func startBackend(ctx context.Context, spec serverSpec, root string) (backend, error) {
	switch spec.protocol {
	case "lsp", "":
		ls := newLangServer(spec.name, root)
		if err := ls.start(ctx, spec.argv); err != nil {
			return nil, err
		}
		return ls, nil
	case "builtin":
		v, ok := builtinValidator(spec.name)
		if !ok {
			return nil, fmt.Errorf("lsp: unknown builtin validator %q", spec.name)
		}
		return newLiteBackend(spec.name, root, v), nil
	default:
		return nil, fmt.Errorf("lsp: unknown protocol %q: use \"lsp\" or \"builtin\"", spec.protocol)
	}
}

func builtinValidator(name string) (func(path, content string) []Diagnostic, bool) {
	switch name {
	case "json":
		return validateJSONFile, true
	case "yaml":
		return validateAppYAML, true
	case "html":
		return contentOnly(validateHTML), true
	case "xml":
		return contentOnly(validateXML), true
	case "mermaid":
		return contentOnly(validateMermaid), true
	}
	return nil, false
}

func (m *manager) notifyChange(ctx context.Context, path, content string) ([]Diagnostic, error) {
	b, err := m.backendFor(ctx, path)
	if err != nil {
		return nil, err
	}
	return b.notifyChange(ctx, path, content, m.settle)
}

func (m *manager) diagnostics(ctx context.Context, path string) ([]Diagnostic, error) {
	b, err := m.backendFor(ctx, path)
	if err != nil {
		return nil, err
	}
	return b.diagnosticsFor(path), nil
}

func (m *manager) projectSummary(ctx context.Context, path string) ProjectSummary {
	b, err := m.backendFor(ctx, path)
	if err != nil {
		return ProjectSummary{}
	}
	return b.projectSummary(path)
}

func (m *manager) stopAll(ctx context.Context) {
	m.mu.Lock()
	running := m.running
	m.running = map[string]backend{}
	m.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(len(running))
	for _, b := range running {
		go func() {
			defer safego.Recover("lsp.stopAll")
			defer wg.Done()
			b.stop(ctx)
		}()
	}
	wg.Wait()
	m.cancel()
}

var universalRootMarkers = []string{

	".git", ".hg", ".svn", ".fossil", "_FOSSIL_", "_darcs", ".bzr",

	"go.work", "Cargo.toml", "rust-project.json",
	"pyproject.toml", "setup.py", "setup.cfg", "Pipfile", "requirements.txt",
	"package.json", "tsconfig.json", "jsconfig.json",
	"pom.xml", "build.gradle", "build.gradle.kts", "build.sbt", "build.sc",
	"Gemfile", "composer.json", "mix.exs",
	"stack.yaml", "cabal.project",
	"Package.swift", "pubspec.yaml", "Project.toml", "Manifest.toml",
	"deps.edn", "project.clj", "build.zig", "v.mod",
	"rebar.config", "dune-project", "elm.json", "shard.yml",
	"flake.nix", "default.nix",
	"global.json",

	"Makefile", "GNUmakefile", "CMakeLists.txt", "meson.build", "configure.ac",
	".editorconfig",
}

func findRoot(path string, markers []string) string {
	start := filepath.Dir(absOr(path))
	if r, ok := walkUpForMarkers(start, markers); ok {
		return r
	}
	if r, ok := walkUpForMarkers(start, universalRootMarkers); ok {
		return r
	}
	return start
}

func walkUpForMarkers(start string, markers []string) (string, bool) {
	if len(markers) == 0 {
		return "", false
	}
	dir := start
	for {
		for _, mk := range markers {
			if _, err := os.Stat(filepath.Join(dir, mk)); err == nil {
				return dir, true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func absOr(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
