package filesystem

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/fluxrt/fluxrt/runtime/internal/application/docextract"
	"github.com/fluxrt/fluxrt/runtime/internal/application/repomap"
	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/flexjson"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type Config struct {
	Workspace        string  `json:"workspace" yaml:"workspace"`
	MaxFileBytes     int64   `json:"max_file_bytes" yaml:"max_file_bytes"`
	AutoIndexWorkdir bool    `json:"auto_index_workdir" yaml:"auto_index_workdir"`
	CodeEmbedModel   string  `json:"code_embed_model" yaml:"code_embed_model"`
	Mounts           []Mount `json:"mounts" yaml:"mounts" jsonschema:"title=Mounts,description=A second sandboxed folder each agent can reach independent of its workdir - see the Workdir Sandbox doc."`
}

// Mount is one entry of Config.Mounts: a named, independently-sandboxed
// folder reachable via read/glob(mount=name)/grep(mount=name) as
// "mount:<name>/<rel>", regardless of the session's own workdir. Path is
// resolved by the daemon at session-creation time (internal/transport/server/
// workdir_source.go resolveMounts), never by this module directly - only
// the daemon knows the install-specific real directory a bundle-relative or
// cross-app path resolves to.
type Mount struct {
	Name string `json:"name" yaml:"name" jsonschema:"title=Name,description=Referenced as mount:<name>/... in read/glob/grep calls. Must be unique among this app's mounts."`
	Path string `json:"path" yaml:"path" jsonschema:"title=Path,description=A folder relative to this app's own install directory (e.g. \"knowledge\") - never .fluxrt/app.yaml/app.frc, never an absolute path or one escaping the bundle. Or app:<app_id>/<rel> to reach another installed app's bundle folder instead."`
	Mode string `json:"mode" yaml:"mode" jsonschema:"title=Mode,enum=read_only,default=read_only,description=read_only is the only supported mode today - read/glob/grep work, write/edit/multi_edit/delete are rejected for any path under this mount."`
}

type Module struct {
	module.Base
	cfg Config

	semanticApps sync.Map
	embedderSeen atomic.Bool
}

func (m *Module) PromptSections(domainmodule.PromptScope) []domainmodule.PromptSection {
	return []domainmodule.PromptSection{{
		Title:    "Filesystem",
		Priority: 50,
		Content: "All paths are relative to the workspace root and MUST include the filename — never a bare directory unless you deliberately want its tree (`read \"src\"`). Example: a file at the workspace root named `scene.excalidraw` is addressed as path `\"scene.excalidraw\"` — not `\"\"`, not `\".\"`, not `\"scene\"`. Nested: `\"src/components/App.tsx\"`. An absolute path INSIDE the workspace also works; only a path that escapes the workspace (a `..` beyond it, or an absolute path outside) is rejected — with a clear error, never a silent empty result.\n" +
			"Workflow that always works:\n" +
			"1. FIND: `glob` by name (`**` recurses) or `grep` contents — never guess a path.\n" +
			"2. MAP a big file: `read` with `outline: true` → functions/classes + line numbers, cheaply; then `read` a precise line range (offset/limit). Read several files at once with `paths: [...]`. Reading an IMAGE (png/jpg/…) shows it to you directly — you can SEE it.\n" +
			"3. EDIT surgically — pick the easiest locator, you do NOT need to retype the file:\n" +
			"   • by LINE (best): `edit{start_line, end_line, new_string}` to replace those lines (you saw the numbers in read); empty new_string deletes them.\n" +
			"   • INSERT: `edit{insert_after|insert_before: \"<unique line snippet>\", new_string}`, or `prepend`/`append`.\n" +
			"   • by TEXT: `edit{old_string, new_string}`; if it occurs many times add context, or set `occurrence: N`, or `replace_all`.\n" +
			"   Set `dry_run: true` first to preview the diff on a risky edit; set `expect` to a snippet the target must contain so you never edit the wrong place. `multi_edit` applies several edits to one file atomically.\n" +
			"`write` is only for creating or fully replacing a file. After an edit, the result shows a diff (+N/−N) confirming exactly what changed.",
	}}
}

func (m *Module) Invoke(ctx context.Context, name string, params []byte) (tool.Result, error) {
	m.snapshotSemanticStatus(ctx)
	return m.Base.Invoke(ctx, name, params)
}

func (m *Module) snapshotSemanticStatus(ctx context.Context) {
	id, ok := tool.IdentityFromContext(ctx)
	if !ok || id.AppID == "" {
		return
	}
	cfg := module.ModuleConfigFrom(ctx)
	autoIndex, _ := cfg["auto_index_workdir"].(bool)
	emb := module.EmbedderFrom(ctx)
	if emb != nil {
		m.embedderSeen.Store(true)
	}
	if autoIndex && emb != nil {
		m.semanticApps.Store(id.AppID, struct{}{})
	}
}

func (m *Module) DynamicToolPrompts(scope domainmodule.PromptScope) map[string]string {
	if scope.AppID == "" {
		return nil
	}
	if _, ok := m.semanticApps.Load(scope.AppID); !ok {
		return nil
	}
	return map[string]string{
		"filesystem.grep": semanticGrepPrompt,
	}
}

const semanticGrepPrompt = `
SEMANTIC SEARCH IS ACTIVE (ONNX vector embeddings operational).
grep returns TWO result sets fused together:
  1. "matches" — exact RE2 hits (trigram-indexed, instant).
  2. "related" — semantically similar code chunks ranked by vector score,
     even when they share NO common text with your pattern.

Each "related" hit includes:
  • snippet  — the relevant code block
  • symbol   — the enclosing function/type
  • callers  — who calls that symbol (call graph, no extra grep needed)
  • imports  — the file's imports

When to exploit "related":
  • Conceptual search: grep("handles authentication") → finds auth code even if "authentication" doesn't appear literally
  • Find similar implementations: grep("retry with backoff") → finds all retry patterns
  • Cross-language patterns: grep("rate limit") → finds limiters in any language
  • Alternative approaches: grep("parse JSON") → finds all JSON parsers

Workflow: run ONE grep with a descriptive phrase, read both "matches" and "related", then act. Skip the "find files → open each → search" loop entirely.`

func New() *Module {
	m := &Module{}
	m.Base = module.Base{
		ID:          "filesystem",
		Version:     "1.0.0",
		Description: "Read, write, edit, list and search files under a workspace.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux,
			domainmodule.PlatformMacOS,
			domainmodule.PlatformWindows,
		},
		ConfigSchema: module.SchemaFromType(&Config{}),
	}

	m.RegisterTool(module.Tool{
		Name:        "read",
		Description: "Read a file with line numbers (cat -n style). Read a DIRECTORY (e.g. \".\" for the project root) to get a .gitignore-aware TREE of its structure — the way to orient yourself in an unfamiliar project. IMAGES (PNG/JPG/GIF/WEBP/BMP) are returned as actual visual content you can SEE, not described. Use `outline: true` on a code file OR a directory to get a structural map (functions/classes/headings + line numbers) instead of full content — then read a precise line range or edit by line number. Pass `paths` (a list) to read several files (and/or images) in one call.",
		ToolPrompt: "DIRECTORY NAVIGATION — `read .` is your starting point for any unfamiliar project:\n" +
			"  `read .`              → ENRICHED TREE: every file with [package] NLines KeySymbols, every directory with (N files · N lines) totals. Jump directly to any file with Read(path, offset=N).\n" +
			"  `read . outline:true` → ALL SYMBOLS with line numbers across every file (up to 2000 files). Use this when you need to find any function/type without grep.\n" +
			"  `read <subdir>`       → Same enriched tree scoped to a subtree.\n" +
			"These two commands replace 90% of grep/glob use cases for navigation — prefer them.\n\n" +
			"FILE READING:\n" +
			"Read before you edit or write — never edit a file blind. When you already know the symbol or region, read just that range (offset/limit) rather than the whole file; on a large file run `outline: true` first to map it, then read the precise lines.\n" +
			"Batch related files in ONE call via `paths` instead of many sequential reads.\n" +
			"Avoid tiny repeated slices (30 line chunks) — if you need context for an edit, read a larger window (100-200 lines) so old_string matches cleanly.\n" +
			"The line numbers in the output are authoritative: cite locations as path:line and edit by those numbers.\n" +
			"READ OUTPUT FORMAT: every content line is prefixed with its 1-based line number and a TAB. Example:\n" +
			"  1\tpackage main\n" +
			"  2\t\n" +
			"  3\tfunc main() {\n" +
			"  The line number and tab are PURE DISPLAY — NOT part of the actual file content.\n" +
			"  When you call `edit` or `write`, NEVER include line numbers or tabs in old_string / new_string / content.\n" +
			"Do NOT re-read a file you just wrote or edited to confirm — the write/edit tool already errors on failure.\n" +
			"\n" +
			"CRITICAL: limit output tokens:\n" +
			"- Default output is capped at 100 KB per file.\n" +
			"- Always prefer reading a precise range with offset/limit instead of the whole file.\n" +
			"- When you need to read a large file, do it in consecutive chunks (e.g. offset=1 limit=400, then offset=401 limit=400).\n" +
			"- Use outline:true first when exploring large files, then read only the relevant lines.",
		Params: []tool.ParamSpec{
			{Name: "path", Type: "string", Description: "File path relative to the workspace root, filename included — e.g. \"scene.excalidraw\", \"src/app.tsx\", or \".\" for the root directory tree. Never empty.", Path: true},
			{Name: "paths", Type: "array", Description: "Read several files in one call (labeled sections). Use instead of path. Example: [\"scene.excalidraw\", \"src/app.tsx\"].", Items: &tool.ParamSpec{Type: "string", Path: true}},
			{Name: "offset", Type: "integer", Description: "1-based line to start from (default 1).", Default: 1},
			{Name: "limit", Type: "integer", Description: "Max lines to return (default 200). Set higher explicitly when you need more — e.g. limit:500.", Default: 0},
			{Name: "outline", Type: "boolean", Description: "Return a structural map (definitions + line numbers) instead of content — ideal to navigate a large file cheaply. On a JSON file it returns the deep structure (keys, array sizes, each element's id/type).", Default: false},
			{Name: "json_path", Type: "string", Description: "For a JSON file: return ONLY this subtree instead of the whole file. gjson syntax — query arrays by field, e.g. `elements.#(id==\"r1\")` (one) or `elements.#(type==\"text\")#` (all); a leading-slash JSON Pointer `/elements/3` works too. A large JSON without json_path auto-returns its structure map."},
		},
		RiskLevel: tool.RiskLow,
		Handler:   m.read,
	})

	m.RegisterTool(module.Tool{
		Name:        "write",
		Description: "Write content to a file, creating it if it does not exist (overwrites).",
		ToolPrompt: "Use `write` for a NEW file or a deliberate full rewrite — it replaces the entire file atomically (crash-safe). To change part of an existing file use `edit`/`multi_edit` instead: surgical edits are faster, safer, and never drop code by accident.\n" +
			"If the file already exists, read it first — never clobber content you didn't mean to touch.\n" +
			"\n" +
			"CRITICAL — content encoding rules (violations corrupt the file silently):\n" +
			"• `content` MUST be a plain JSON string — a single quoted value, never an array [], never an object {}.\n" +
			"• Wrong: content: [{\"color\":\"red\"}]  ← array, will be mangled\n" +
			"• Wrong: content: {\"body\":\"...\"}      ← object, will be mangled\n" +
			"• Right: content: \"body { color: red; }\" ← plain string, always correct\n" +
			"• CSS, TOML, YAML, JSX, JSON-inside-a-file: all go as a plain string. The { } : -- @ characters inside the string are fine — they are NOT JSON syntax once inside quotes.\n" +
			"• Never pre-encode or escape the content yourself. Pass the raw file body as-is.\n" +
			"\n" +
			"Style rules:\n" +
			"• Match the surrounding code's indentation, quotes, and conventions exactly.\n" +
			"• Never write credentials, API keys, or secrets into source.\n" +
			"• Preserve existing file encoding (UTF-8 unless the file is explicitly otherwise).\n" +
			"\n" +
			"PATH — must include the filename, relative to the workspace root:\n" +
			"• Right: path=\"scene.excalidraw\" (root file) · path=\"src/pages/index.tsx\" (nested).\n" +
			"• Wrong: path=\"\" (empty — the call is rejected) · path=\"src/\" or path=\".\" (a directory, not a file).\n" +
			"\n" +
			"LARGE CONTENT: for a big or JSON-heavy body, pass `content_b64` (base64 of the file bytes) instead of `content` — base64 has no quotes/backslashes/newlines, so it can never break argument escaping (the #1 cause of a giant write arriving empty). Otherwise, write a MINIMAL version first (skeleton), confirm it succeeded, then grow it with `edit`/`patch` in smaller calls.",
		Params: []tool.ParamSpec{
			{Name: "path", Type: "string", Description: "File path relative to the workspace root, filename included — e.g. \"scene.excalidraw\", \"src/app.tsx\". Never empty, never just a directory.", Required: true, Path: true},
			{Name: "content", Type: "string", Description: "Full content to write (plain string)."},
			{Name: "content_b64", Type: "string", Description: "Alternative to content: base64 of the full file bytes. Use for LARGE or JSON-heavy content — base64 has no quotes/backslashes/newlines so it can't break escaping. When set, content is ignored."},
		},
		RiskLevel:    tool.RiskMedium,
		Irreversible: true,
		Handler:      m.write,
		Output:       module.SchemaFromType(&writeOutput{}),
	})

	m.RegisterTool(module.Tool{
		Name: "edit",
		Description: "Edit a file surgically. Pick ONE way to locate the edit, then `new_string` is the content to put there:\n" +
			"• JSON files — use `patch`: a full RFC 6902 JSON Patch array to change a .json (config, Excalidraw scene…) WITHOUT rewriting it. e.g. patch=[{\"op\":\"replace\",\"path\":\"/agents/3/model\",\"value\":\"gpt-5.5\"}, {\"op\":\"add\",\"path\":\"/elements/-\",\"value\":{…}}, {\"op\":\"remove\",\"path\":\"/elements/2\"}]. Ops: add/remove/replace/move/copy/test; path is a JSON Pointer; `/-` appends to an array. Read the file first (it shows the structure + indices) to build correct pointers. This is the way to edit large JSON — never re-emit the whole document.\n" +
			"• By LINE NUMBER (easiest — you saw the numbers in `read`): set `start_line` (and `end_line` for a range) to replace those lines. `new_string` empty deletes them. No need to reproduce the text.\n" +
			"• INSERT: `insert_after` / `insert_before` a short unique snippet from the target line, or `prepend` / `append` to add at the file's start/end.\n" +
			"• By TEXT: `old_string` (exact match, with a forgiving whitespace/indentation fallback). If it occurs N times: add surrounding context, OR set `occurrence` to the Nth match, OR `replace_all`.\n" +
			"Set `dry_run` to preview the unified diff without writing. `expect` (optional) is a snippet the target must still contain — if not, the edit is refused (guards against editing the wrong place after the file changed).",
		ToolPrompt: "DEFAULT: use start_line/end_line. It never fails — you give numbers, not text.\n" +
			"old_string is for quick single-line fixes only when you have the EXACT text fresh from a read in the SAME step.\n\n" +
			"RULE: if you are not 100% sure of every character in old_string (whitespace, quotes, indentation), use start_line/end_line instead. Reconstructing text from memory causes failures.\n\n" +
			"HOW TO GET LINE NUMBERS — pick the fastest source:\n" +
			"• Code index in the system prompt: `L302-L450 func Run(...)` → start_line=302, end_line=450\n" +
			"• grep with context:3 → the line numbers are in the output\n" +
			"• read(path, outline=true) → every symbol with its line range\n" +
			"• read(path, offset=N, limit=M) → content with line numbers; use those numbers directly\n\n" +
			"WHEN old_string IS SAFE:\n" +
			"• You just ran read/grep in this SAME tool-call batch and are copy-pasting the exact output — not retyping it\n" +
			"• The change is a single short line with no ambiguous whitespace\n" +
			"• old_string must be unique in the file; add context lines or use occurrence:N if it appears multiple times\n\n" +
			"NEVER include the line-number prefix from read ('  142\\t') in old_string — strip it first.\n" +
			"dry_run:true previews the diff before writing. expect:\"snippet\" guards against editing a stale version.\n\n" +
			"PATH must include the filename, relative to the workspace root — e.g. path=\"scene.excalidraw\", path=\"src/app.tsx\". Never empty, never just a directory.\n" +
			"BATCH SIZE (patch mode): if you reasoned at length before calling `edit`, a huge `patch` array (many ops, large `value` objects) risks the same mid-generation cutoff as an oversized `write` — the call then arrives empty and fails. Send `patch` in several smaller calls (a handful of ops each) rather than one massive one.",
		Params: []tool.ParamSpec{
			{Name: "path", Type: "string", Description: "File path relative to the workspace root, filename included — e.g. \"scene.excalidraw\", \"src/app.tsx\". Never empty, never just a directory.", Required: true, Path: true},
			{Name: "new_string", Type: "string", Description: "Content to insert or to replace the located region with. Empty string deletes the targeted lines."},
			{Name: "new_string_b64", Type: "string", Description: "Alternative to new_string: base64 of the replacement bytes. Use for large/JSON-heavy replacements — can't break escaping. When set, new_string is ignored."},
			{Name: "old_string", Type: "string", Description: "TEXT locator: substring to find (exact, with whitespace/indentation fuzzy fallback)."},
			{Name: "replace_all", Type: "boolean", Description: "With old_string: replace every occurrence.", Default: false},
			{Name: "occurrence", Type: "integer", Description: "With old_string: replace ONLY the Nth match (1-based)."},
			{Name: "start_line", Type: "integer", Description: "LINE locator: first line to replace (1-based, as shown by read)."},
			{Name: "end_line", Type: "integer", Description: "LINE locator: last line to replace (1-based, inclusive). Omit for a single line."},
			{Name: "insert_after", Type: "string", Description: "INSERT new_string after the unique line containing this text."},
			{Name: "insert_before", Type: "string", Description: "INSERT new_string before the unique line containing this text."},
			{Name: "prepend", Type: "boolean", Description: "Insert new_string at the very start of the file.", Default: false},
			{Name: "append", Type: "boolean", Description: "Append new_string at the end of the file.", Default: false},
			{Name: "expect", Type: "string", Description: "Safety check: the targeted region must contain this text or the edit is refused."},
			{Name: "dry_run", Type: "boolean", Description: "Preview the unified diff without writing anything.", Default: false},
			{Name: "patch", Type: "array", Description: "RFC 6902 JSON Patch to edit a .json surgically (see the JSON bullet above). Each item = {op, path, value}. When set, the text locators are ignored.", Items: &tool.ParamSpec{Type: "object"}},
		},
		RiskLevel:    tool.RiskMedium,
		Irreversible: true,
		Handler:      m.edit,
		Output:       module.SchemaFromType(&editOutput{}),
	})

	m.RegisterTool(module.Tool{
		Name:        "multi_edit",
		Description: "Apply several edits to one file in a single atomic write (all-or-nothing). Edits apply in order; each sees the previous result. Each edit accepts the SAME locators as `edit` (old_string / occurrence / insert_after / insert_before / prepend / append; expect). Prefer text/anchor locators here — line numbers shift as earlier edits apply. Set dry_run to preview the combined diff.",
		ToolPrompt:  "Prefer this over several separate `edit` calls when changing one file in multiple places — it's atomic (all edits land or none do) and you review one combined diff. Because edits apply in sequence, use text/anchor locators, not line numbers (earlier edits move later lines). Order edits top-to-bottom and make each `old_string` unique. `dry_run: true` to preview the whole change first. Always set `path`, even with a large `edits` array — it's easy to drop when one edit's `new_string` is long.",
		Params: []tool.ParamSpec{
			{Name: "path", Type: "string", Description: "File path relative to the workspace root, filename included — e.g. \"scene.excalidraw\", \"src/app.tsx\". Never empty, never just a directory.", Required: true, Path: true},
			{Name: "dry_run", Type: "boolean", Description: "Preview the combined unified diff without writing.", Default: false},
			{Name: "edits", Type: "array", Description: "Edits applied in order.", Required: true, Items: &tool.ParamSpec{
				Type: "object",
				Properties: []tool.ParamSpec{
					{Name: "old_string", Type: "string", Description: "Text locator: substring to find (exact + fuzzy fallback)."},
					{Name: "new_string", Type: "string", Description: "Content to insert/replace. Empty deletes the located region."},
					{Name: "replace_all", Type: "boolean", Description: "Replace every occurrence.", Default: false},
					{Name: "occurrence", Type: "integer", Description: "Replace only the Nth match (1-based)."},
					{Name: "insert_after", Type: "string", Description: "Insert new_string after the unique line containing this."},
					{Name: "insert_before", Type: "string", Description: "Insert new_string before the unique line containing this."},
					{Name: "expect", Type: "string", Description: "Safety check: located region must contain this."},
				},
			}},
		},
		RiskLevel:    tool.RiskMedium,
		Irreversible: true,
		Handler:      m.multiEdit,
		Output:       module.SchemaFromType(&multiEditOutput{}),
	})

	m.RegisterTool(module.Tool{
		Name:        "delete",
		Description: "Delete a single file from the workspace (irreversible). Errors if the path does not exist or is a directory.",
		ToolPrompt: "Remove a file you created or no longer need. This is irreversible — the file is gone from disk and disappears from the client's view. It deletes ONE file, never a directory, and errors if the path is missing so a delete never silently no-ops.\n" +
			"Prefer editing over delete-then-rewrite; reach for delete only when the file should genuinely cease to exist.",
		Params: []tool.ParamSpec{
			{Name: "path", Type: "string", Description: "File path relative to the workspace root, filename included — e.g. \"scene.excalidraw\", \"src/old-notes.md\". Never empty, never a directory.", Required: true, Path: true},
		},
		RiskLevel:    tool.RiskMedium,
		Irreversible: true,
		Handler:      m.delete,
		Output:       module.SchemaFromType(&deleteOutput{}),
	})

	m.RegisterTool(module.Tool{
		Name:        "glob",
		Description: "Find paths matching a glob pattern (supports ** for recursion), newest first. VCS/build dirs are skipped. Pass `tree: true` to get an ENRICHED tree: each file shows its package, line count, and key symbols — use this to understand a subtree without reading files one by one. To understand the full project layout, prefer `read .` (complete enriched tree with metadata) or `read . outline:true` (all definitions per file with line numbers).",
		ToolPrompt: "Reach for `glob` when you know the NAME or path shape (\"**/*.go\", \"src/**/*.{ts,tsx}\", \"cmd/*/main.go\"); reach for `grep` when you know the CONTENT.\n" +
			"Full glob syntax: recursive **, brace alternation {a,b}, ranges, character classes. Results are newest-first — doubles as \"what changed recently\".\n" +
			"ALWAYS use `tree: true` for any multi-file result: the output is an ENRICHED tree showing [package]  NLines  KeySymbols for every file, and (N files · N lines) totals per directory.\n" +
			"Example: glob(\"internal/runtime/**/*.go\", tree: true) → shows every file in that subtree with its package, line count, and top symbols — no extra reads needed.\n" +
			"To orient in an unfamiliar project: `read .` gives the full enriched project tree (package + lines + symbols per file, directory totals). `read . outline:true` gives every symbol with line numbers across all files.\n" +
			"Skip glob for orientation — `read .` is always better than `glob(\"**/*\", tree: true)` because it adds directory aggregate stats.",
		Params: []tool.ParamSpec{
			{Name: "pattern", Type: "string", Description: "Glob pattern, e.g. \"**/*.go\" or \"src/*.ts\".", Required: true},
			{Name: "type", Type: "string", Description: "Filter: \"file\", \"dir\", or \"any\" (default).", Default: "any"},
			{Name: "max_results", Type: "integer", Description: "Cap on matches (default 10000). Only lower this if you want a short preview.", Default: 0},
			{Name: "tree", Type: "boolean", Description: "Render as enriched tree: each file shows [package] NLines KeySymbols, directories show (N files · N lines) totals. Default true — pass false only when you need a raw path list.", Default: true},
			{Name: "mount", Type: "string", Description: "Restrict the search to ONE declared mount (tools.modules.filesystem.config.mounts) by name. Usually leave this empty: an empty (workdir) glob AUTOMATICALLY also searches every declared mount, and any file found in a mount comes back with a mount:<name>/ prefix in its path so you can tell its source and read it back by that exact path. Set this only to scope to a single mount.", Default: ""},
		},
		RiskLevel: tool.RiskLow,
		Handler:   m.glob,
		Output:    module.SchemaFromType(&globToolOutput{}),
	})

	m.RegisterTool(module.Tool{
		Name:        "grep",
		Description: "Search file contents: exact RE2 regex (trigram-indexed, instant) AND semantic vector search (ONNX embeddings, when auto_index_workdir is enabled). Returns exact \"matches\" + semantically similar \"related\" chunks with callers and imports — one grep call replaces many read+search cycles.",
		ToolPrompt: "Your primary way to locate code by content. TWO search engines run in parallel:\n" +
			"  1. EXACT (always): RE2 regex, trigram-indexed — O(matches) not O(files).\n" +
			"  2. SEMANTIC (active when auto_index_workdir=true + embedder running): ONNX vector search returns a `related` field with the most similar code chunks ranked by score, even with zero text overlap with your pattern.\n\n" +
			"The `related` field contains: snippet · enclosing symbol · callers (call graph) · imports. One grep = exact hits + semantic context + callers. No follow-up reads needed in most cases.\n\n" +
			"HOW TO USE:\n" +
			"• SCOPE: set `include` (\"*.go\", \"*.{ts,tsx}\") and `path` (subtree) so results stay sharp.\n" +
			"• FIND FIRST: output_mode \"files_with_matches\" → cheap list of matching files; \"count\" → tallies per file. Default \"content\" → the lines.\n" +
			"• SEE CONTEXT: `context: 3` shows surrounding lines — understand the hit without a separate read.\n" +
			"• SEMANTIC PATTERNS: use a descriptive phrase like \"handles rate limiting\", \"parses JWT\", \"retries with backoff\" — the vector engine finds conceptually matching code even if the exact words don't appear.\n" +
			"• FLAGS: `ignore_case`, `multiline`, or inline RE2 flags (?i) (?m) (?s).\n" +
			"• LITERALS: invalid regex (Foo(, a[i], /path/) is auto-escaped and searched as literal text.\n" +
			"• CALL GRAPH: each match already carries its callers — follow the thread without more greps.\n" +
			"Note: RE2 has no lookbehind/backreferences. For those edge cases: bash + `rg -P`.",
		Params: []tool.ParamSpec{
			{Name: "pattern", Type: "string", Description: "RE2 regular expression. Inline flags supported: (?i) case-insensitive, (?m) multiline ^/$, (?s) dot matches newline.", Required: true},
			{Name: "path", Type: "string", Description: "Directory (or file) to search under, relative to the workspace root — e.g. \"src/components\" scopes to that subtree, \".\" (default) searches the whole workspace.", Default: ".", Path: true},
			{Name: "include", Type: "string", Description: "Glob to scope files, e.g. \"*.go\" or \"*.{ts,tsx}\".", Default: ""},
			{Name: "output_mode", Type: "string", Description: "\"content\" (matching lines, default), \"files_with_matches\" (just the paths — find WHERE fast), or \"count\" (match counts per file).", Default: "content"},
			{Name: "context", Type: "integer", Description: "Lines of surrounding context shown around each match (default 3, max 20). Use a higher value when you need to see more of the function to write new_string.", Default: 3},
			{Name: "ignore_case", Type: "boolean", Description: "Case-insensitive match. When omitted, a pattern written all in lowercase already ignores case (smart case) and one with a capital letter matches case exactly; set it to force either way."},
			{Name: "multiline", Type: "boolean", Description: "Let the pattern match across line boundaries (a single match can span lines).", Default: false},
			{Name: "max_results", Type: "integer", Description: "Cap on match count.", Default: 500},
			{Name: "ast_pattern", Type: "string", Description: "Structural symbol search via treesitter AST. Space-separated tokens ALL matched against each symbol's body. Returns full symbol bodies in `ast_matches`. Example: \"context.Context error\" finds every function taking a context that returns an error. Runs in parallel, never slows exact search.", Default: ""},
			{Name: "mount", Type: "string", Description: "Restrict the search to ONE declared mount (tools.modules.filesystem.config.mounts) by name; `path` then scopes within that mount. Usually leave this empty: an empty (workdir) grep AUTOMATICALLY also searches every declared mount, and any hit in a mount comes back with a mount:<name>/ prefix in its path so you can tell its source and read it back by that exact path. Set this only to scope to a single mount.", Default: ""},
		},
		RiskLevel: tool.RiskLow,
		Handler:   m.grep,
		Output:    module.SchemaFromType(&grepToolOutput{}),
	})

	return m
}

func (m *Module) Init(ctx context.Context, cfg map[string]any) error {
	if cfg != nil {
		raw, _ := json.Marshal(cfg)
		_ = json.Unmarshal(raw, &m.cfg)
	}
	if m.cfg.Workspace == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("filesystem: getwd: %w", err)
		}
		m.cfg.Workspace = wd
	}
	abs, err := filepath.Abs(m.cfg.Workspace)
	if err != nil {
		return fmt.Errorf("filesystem: abs(%s): %w", m.cfg.Workspace, err)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	m.cfg.Workspace = abs
	return nil
}

func (m *Module) resolve(target string) (string, error) {
	if target == "" {
		return "", errors.New("path must not be empty")
	}
	var abs string
	if filepath.IsAbs(target) {
		abs = filepath.Clean(target)
	} else {
		a, err := filepath.Abs(filepath.Join(m.cfg.Workspace, target))
		if err != nil {
			return "", err
		}
		abs = a
	}
	resolved := resolveExistingPrefix(abs)
	rel, err := filepath.Rel(m.cfg.Workspace, resolved)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the workspace %q", target, m.cfg.Workspace)
	}
	return resolved, nil
}

func resolveExistingPrefix(abs string) string {
	cur := abs
	tail := ""
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			if tail == "" {
				return real
			}
			return filepath.Join(real, tail)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}

// denyIfReadOnlyMount rejects a write to an already-resolved absolute path
// that falls under a mount declared read_only (Config.Mounts). Called from
// every write-side handler (write/edit/multiEdit/delete) right after
// resolveCtx/resolveReadable succeeds, before touching disk - resolveCtx
// itself stays intent-agnostic (read handlers use it too) on purpose.
func denyIfReadOnlyMount(ctx context.Context, path, abs string) error {
	pp, ok := workdir.PathPolicyFromContext(ctx)
	if !ok || !pp.DeniesWrite(abs) {
		return nil
	}
	return fmt.Errorf("%s is inside a read-only mount - reading, globbing and grepping it is fine, but it cannot be written to, edited or deleted", path)
}

func (m *Module) resolveCtx(ctx context.Context, target string) (string, error) {
	var abs string
	var err error
	if pp, ok := workdir.PathPolicyFromContext(ctx); ok {
		abs, err = pp.Enforce(target)
	} else {
		abs, err = m.resolve(target)
	}
	if err != nil {
		return "", err
	}
	if isProtectedFile(abs) {
		return "", fmt.Errorf("access denied: %s is an internal runtime configuration file", target)
	}
	return abs, nil
}

func (m *Module) globBase(ctx context.Context) (string, bool) {
	if pp, ok := workdir.PathPolicyFromContext(ctx); ok {
		if !pp.HasWorkdir() {
			return "", false
		}
		return pp.Root(), true
	}
	return m.cfg.Workspace, m.cfg.Workspace != ""
}

// mountBase resolves the `mount` param glob/grep accept: when non-empty, the
// walk is scoped to (and results are computed relative to) exactly that
// mount's root instead of the session's primary workdir - an explicit,
// opt-in switch, never a merge of every granted root. An unknown mount name
// is a clear error, not a silent fall-through to the primary workdir (a typo
// would otherwise search the wrong thing without any signal).
func (m *Module) mountBase(ctx context.Context, name string) (string, error) {
	pp, ok := workdir.PathPolicyFromContext(ctx)
	if !ok {
		return "", fmt.Errorf("mount %q: no mounts are configured in this session", name)
	}
	root, ok := pp.ResolveMount(name)
	if !ok {
		return "", fmt.Errorf("mount %q is not declared on this app's filesystem module (tools.modules.filesystem.config.mounts)", name)
	}
	return root, nil
}

func relInside(base, abs string) (string, bool) {
	rel, err := filepath.Rel(base, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

type readParams struct {
	Path     string               `json:"path"`
	FilePath string               `json:"file_path"`
	Filename string               `json:"filename"`
	File     string               `json:"file"`
	Paths    flexjson.StringSlice `json:"paths"`
	Offset   flexjson.Int         `json:"offset"`
	Limit    flexjson.Int         `json:"limit"`
	Outline  flexjson.Bool        `json:"outline"`
	JSONPath string               `json:"json_path"`
}

const (
	readDefaultLines    = 200
	readAutoOutlineOver = 300
)

// parseMaybeJSONArray recovers a batch list the model passed under `path`
// (singular) instead of `paths`: lenient tool-param coercion stringifies an
// array to `["a","b"]`, which would otherwise be looked up as one literal
// filename and 404. Returns (list, true) for that shape, (nil, false) for a
// normal single path.
func parseMaybeJSONArray(s string) ([]string, bool) {
	t := strings.TrimSpace(s)
	if len(t) < 2 || t[0] != '[' || t[len(t)-1] != ']' {
		return nil, false
	}
	var arr []string
	if err := json.Unmarshal([]byte(t), &arr); err != nil {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func (m *Module) read(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p readParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	// Tolerate a batch list accidentally passed under `path` (singular) instead
	// of `paths`: route the stringified array to `paths` so the read succeeds
	// rather than 404-ing on a literal `["a","b"]` filename. Purely additive:
	// a normal single path and an explicit `paths` array behave exactly as before.
	if len(p.Paths) == 0 {
		if arr, ok := parseMaybeJSONArray(effectivePath(p.Path, p.FilePath, p.Filename, p.File)); ok {
			p.Paths = arr
			p.Path, p.FilePath, p.Filename, p.File = "", "", "", ""
		}
	}
	p.Path = relToWorkdir(ctx, effectivePath(p.Path, p.FilePath, p.Filename, p.File))
	targets := p.Paths
	if len(targets) == 0 {
		if p.Path == "" {
			err := errors.New("read: provide 'path' (or 'paths' for several files)")
			return errResult(err), err
		}
		targets = []string{p.Path}
	}

	if len(targets) == 1 {
		body, blob, err := m.readBody(ctx, targets[0], p)
		if err != nil {
			return errResult(err), err
		}
		res := tool.Result{Success: true, Data: body, Display: &tool.DisplayHint{Type: "code", Title: filepath.Base(targets[0])}}
		if blob != nil {
			res.OutputParts = []tool.OutputPart{{Kind: tool.OutputText, Text: body}, *blob}
		}
		return res, nil
	}

	var b strings.Builder
	var blobs []tool.OutputPart
	for _, rel := range targets {
		fmt.Fprintf(&b, "===== %s =====\n", rel)
		body, blob, err := m.readBody(ctx, rel, p)
		if err != nil {
			fmt.Fprintf(&b, "[error: %v]\n\n", err)
			continue
		}
		b.WriteString(body)
		if !strings.HasSuffix(body, "\n") {
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
		if blob != nil {
			blobs = append(blobs, *blob)
		}
	}
	res := tool.Result{Success: true, Data: b.String(), Display: &tool.DisplayHint{Type: "code", Title: fmt.Sprintf("%d files", len(targets))}}
	if len(blobs) > 0 {
		res.OutputParts = append([]tool.OutputPart{{Kind: tool.OutputText, Text: b.String()}}, blobs...)
	}
	return res, nil
}

const maxVisionBytes = 10 << 20

// maxDocBytes caps how much of a binary document (PDF, …) we pull in to extract
// text from — separate from the small text read cap, like maxVisionBytes for
// images. A PDF over this is extracted from its first maxDocBytes only.
const maxDocBytes = 25 << 20

func (m *Module) readBody(ctx context.Context, rel string, p readParams) (string, *tool.OutputPart, error) {
	requested := strings.TrimSpace(rel)
	abs, actual, err := m.resolveReadable(ctx, rel)
	if err != nil {
		return "", nil, err
	}
	rel = actual
	if strings.HasPrefix(requested, "mount:") {
		rel = requested
	}
	fi, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, fmt.Errorf("%s: no such file under the workspace — run glob to find the exact path first", rel)
		}
		return "", nil, err
	}
	if fi.IsDir() {
		label := rel
		if label == "" || label == "." {
			label = "."
		}
		if p.Outline {
			return fmt.Sprintf("Outline of %s (definitions per file):\n\n%s", label, renderDirOutline(abs)), nil, nil
		}
		return fmt.Sprintf("Directory %s (tree; files are read individually):\n\n%s", label, renderDirTree(abs)), nil, nil
	}
	if !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a regular file (pipe, socket or device) and cannot be read", rel)
	}

	capBytes := m.cfg.MaxFileBytes
	if capBytes <= 0 {
		capBytes = 100 << 10
	}
	data, overCap, err := readCapped(abs, capBytes)
	if err != nil {
		return "", nil, err
	}
	head := data
	if len(head) > 8192 {
		head = head[:8192]
	}
	if k := detectKind(head); k.kind != "text" {
		switch k.kind {
		case "image":
			// An image is gated by the VISION cap, not the (deliberately small)
			// text read cap: max_file_bytes keeps the agent from slurping huge
			// text/code files into context, but an image the model can see is a
			// separate budget. If the text cap clipped it, re-read the whole
			// image up to maxVisionBytes before deciding.
			imgData, imgOver := data, overCap
			if imgOver {
				if full, over, rerr := readCapped(abs, maxVisionBytes); rerr == nil {
					imgData, imgOver = full, over
				}
			}
			if imgOver || int64(len(imgData)) > maxVisionBytes {
				return fmt.Sprintf("[image %s is %d bytes — too large to view inline (max %d); resize it first]", filepath.Base(abs), fi.Size(), maxVisionBytes), nil, nil
			}
			note := fmt.Sprintf("[image %s — %s, %d bytes (shown below)]", filepath.Base(abs), k.media, fi.Size())
			return note, &tool.OutputPart{Kind: tool.OutputImage, Bytes: imgData, Mime: k.media, Name: filepath.Base(abs)}, nil
		case "pdf":
			// Extract the PDF's text and let it flow through the SAME text path
			// below (offset/limit line slicing + truncation notes) instead of
			// dead-ending on a placeholder. Re-read the whole file up to the doc
			// cap first (the small text cap above may have clipped it).
			// docextract is panic-safe and returns ok=false on anything it can't
			// parse, so a scanned/broken PDF degrades to a clear message, never a
			// crash — and nothing else in this tool changes.
			pdfData, pdfOver := data, overCap
			if full, over, rerr := readCapped(abs, maxDocBytes); rerr == nil {
				pdfData, pdfOver = full, over
			}
			extracted, ok := docextract.Extract(k.media, pdfData)
			if extracted = strings.TrimSpace(extracted); !ok || extracted == "" {
				extracted, ok = docextract.OCRNow(fmt.Sprintf("%s:%d:%d", abs, fi.Size(), fi.ModTime().UnixNano()), k.media, pdfData)
				if !ok {
					return fmt.Sprintf("[PDF %s — %d bytes: no extractable text, and OCR could not read it either (blank or unreadable scan)]", filepath.Base(abs), fi.Size()), nil, nil
				}
				extracted = "[scanned PDF, text read by OCR — check amounts and references before relying on them]\n" + extracted
			}
			// Hand the extracted text to the normal text path below.
			data = []byte(extracted)
			overCap = pdfOver
		default:
			return fmt.Sprintf("[binary file: %s, %d bytes — not displayed]", filepath.Base(abs), fi.Size()), nil, nil
		}
	}

	if looksJSON(data) {
		content := string(data)
		if p.JSONPath != "" {
			sub, err := selectJSONPath(content, p.JSONPath)
			if err != nil {
				return "", nil, err
			}
			return fmt.Sprintf("%s @ json_path=%q:\n%s", filepath.Base(abs), p.JSONPath, sub), nil, nil
		}
		if bool(p.Outline) || len(data) > 2048 {
			if st, err := jsonStructureFor(abs, content); err == nil {
				return fmt.Sprintf("JSON structure of %s — pass json_path=\"…\" for a subtree's full content (e.g. elements.#(id==\"r1\")), or edit(patch=[…]) to modify by pointer:\n\n%s",
					filepath.Base(abs), st), nil, nil
			}
		}
	}

	if p.Outline {
		if om, n := outlineOf(string(data)); n > 0 {
			return fmt.Sprintf("outline of %s (%d definitions):\n%s\nRead a line range (start_line/end_line via edit, or offset/limit here) for full detail.", filepath.Base(abs), n, om), nil, nil
		}
	}

	lines := splitLines(string(data))
	total := len(lines)
	start := int(p.Offset) - 1
	if p.Offset <= 0 {
		start = 0
	}
	explicitLimit := int(p.Limit) > 0
	limit := int(p.Limit)
	if limit <= 0 {
		limit = readDefaultLines
	}

	var autoOutlinePrefix string
	if !bool(p.Outline) && start == 0 && !explicitLimit && total > readAutoOutlineOver {
		if om, n := outlineOf(string(data)); n > 0 {
			autoOutlinePrefix = fmt.Sprintf("[%s has %d lines. Structure:\n%s\nShowing first %d lines below — use offset to read more.]\n\n",
				filepath.Base(abs), total, om, limit)
		}
	}
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}

	if start >= total && int(p.Offset) > 1 {
		return "", nil, fmt.Errorf("offset %d is out of range — the file has only %d lines", p.Offset, total)
	}
	body := autoOutlinePrefix + numberedSlice(lines, start, end)
	truncated := overCap || end < total || start > 0
	if truncated {
		note := fmt.Sprintf("\n[showing lines %d-%d of %d", start+1, end, total)
		if overCap {
			note += fmt.Sprintf("; file exceeds the %d-byte read cap and was clipped", capBytes)
		}
		if end < total {
			note += fmt.Sprintf("; pass offset=%d to continue", end+1)
		}
		body += note + "]"
	} else {
		body += fmt.Sprintf("\n\n(End of file - total %d lines)", total)
	}
	return body, nil, nil
}

func readCapped(abs string, cap int64) (data []byte, overCap bool, err error) {
	f, err := os.Open(abs)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	buf := make([]byte, cap+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, false, err
	}
	if int64(n) > cap {
		return buf[:cap], true, nil
	}
	return buf[:n], false, nil
}

type writeParams struct {
	Path       string           `json:"path"`
	FilePath   string           `json:"file_path"`
	Filename   string           `json:"filename"`
	File       string           `json:"file"`
	Content    flexjson.Content `json:"content"`
	ContentB64 string           `json:"content_b64"`
}

// decodeFlexibleBase64 decodes base64 in whatever shape a producing tool handed
// it: a `data:<mime>;base64,` data-URI prefix, embedded whitespace/newlines, the
// URL-safe alphabet (Gmail attachments are base64url — `-`/`_`), or missing
// padding. Standard-strict decoding rejected all of these, which is why an
// attachment fetched from Gmail could never be written to disk (and so never
// reached Drive): it failed at the first `-`/`_`.
func decodeFlexibleBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, ";base64,"); i >= 0 {
		s = s[i+len(";base64,"):]
	} else if strings.HasPrefix(s, "data:") {
		if i := strings.IndexByte(s, ','); i >= 0 {
			s = s[i+1:]
		}
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r':
			return -1
		}
		return r
	}, s)
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.URLEncoding,
		base64.RawStdEncoding, base64.RawURLEncoding,
	} {
		if dec, err := enc.DecodeString(s); err == nil {
			return dec, nil
		}
	}
	return nil, fmt.Errorf("not valid base64 (tried std/url, padded and raw)")
}

var reLineNumber = regexp.MustCompile(`^\s*\d+\t`)

func stripLineNumbers(s string) string {
	lines := strings.Split(s, "\n")
	allNumbered := true
	for _, l := range lines {
		if l == "" {
			continue
		}
		if !reLineNumber.MatchString(l) {
			allNumbered = false
			break
		}
	}
	if !allNumbered {
		return s
	}
	result := make([]string, len(lines))
	for i, l := range lines {
		result[i] = reLineNumber.ReplaceAllString(l, "")
	}
	return strings.Join(result, "\n")
}

func (m *Module) write(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var intermediate map[string]json.RawMessage
	if err := json.Unmarshal(raw, &intermediate); err != nil {
		return errResult(err), err
	}
	normalized, err := json.Marshal(intermediate)
	if err != nil {
		return errResult(err), err
	}

	var p writeParams
	if err := json.Unmarshal(normalized, &p); err != nil {
		return errResult(err), err
	}

	if s := strings.TrimSpace(p.ContentB64); s != "" {
		dec, derr := decodeFlexibleBase64(s)
		if derr != nil {
			err := fmt.Errorf("content_b64 is not valid base64: %w", derr)
			return errResult(err), err
		}
		p.Content = flexjson.Content(dec)
	} else {
		p.Content = flexjson.Content(stripLineNumbers(string(p.Content)))
	}

	p.Path = relToWorkdir(ctx, effectivePath(p.Path, p.FilePath, p.Filename, p.File))
	abs, err := m.resolveCtx(ctx, p.Path)
	if err != nil {
		return errResult(err), err
	}
	if err := denyIfReadOnlyMount(ctx, p.Path, abs); err != nil {
		return errResult(err), err
	}
	if unlock, lerr := lockFile(abs); lerr == nil {
		defer unlock()
	}
	existed := false
	var oldContent string
	if fi, e := os.Stat(abs); e == nil {
		if fi.IsDir() {
			err := fmt.Errorf("%s is a directory — cannot overwrite with a file", p.Path)
			return errResult(err), err
		}
		existed = true
		if fi.Size() <= diffContentCap {
			if b, e := os.ReadFile(abs); e == nil {
				oldContent = string(b)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return errResult(err), err
	}
	if err := atomicWrite(abs, []byte(string(p.Content)), fileMode(abs, 0o644)); err != nil {
		return errResult(err), err
	}
	tindexes.markDirty(abs)
	sindexes.markDirty(abs)
	repomap.MarkDirty(abs)
	notifyFileChange(ctx, abs)
	action := "created"
	if existed {
		action = "overwrote"
	}
	emitFileEvent(ctx, "file."+action, p.Path, map[string]any{
		"bytes":   len(string(p.Content)),
		"action":  action,
		"existed": existed,
	})
	data := map[string]any{"path": p.Path, "bytes": len(string(p.Content)), "action": action}
	if s := docSyncData(ctx, abs); s != nil {
		data["sync"] = s
	}
	return tool.Result{
		Success: true,
		Data:    data,
		Diff:    diffView(p.Path, oldContent, string(p.Content)),
	}, nil
}

type editParams struct {
	Path         string            `json:"path"`
	FilePath     string            `json:"file_path"`
	Filename     string            `json:"filename"`
	File         string            `json:"file"`
	OldString    string            `json:"old_string"`
	NewString    string            `json:"new_string"`
	NewStringB64 string            `json:"new_string_b64"`
	ReplaceAll   flexjson.Bool     `json:"replace_all"`
	Occurrence   flexjson.Int      `json:"occurrence"`
	StartLine    flexjson.Int      `json:"start_line"`
	EndLine      flexjson.Int      `json:"end_line"`
	InsertAfter  string            `json:"insert_after"`
	InsertBefore string            `json:"insert_before"`
	Prepend      flexjson.Bool     `json:"prepend"`
	Append       flexjson.Bool     `json:"append"`
	Expect       string            `json:"expect"`
	DryRun       flexjson.Bool     `json:"dry_run"`
	Patch        flexjson.RawArray `json:"patch"`
}

func (p editParams) locator() editLocator {
	return editLocator{
		OldString: p.OldString, NewString: p.NewString, ReplaceAll: bool(p.ReplaceAll),
		Occurrence: int(p.Occurrence), StartLine: int(p.StartLine), EndLine: int(p.EndLine),
		InsertAfter: p.InsertAfter, InsertBefore: p.InsertBefore,
		Prepend: bool(p.Prepend), Append: bool(p.Append), Expect: p.Expect,
	}
}

type editError struct {
	kind    string
	message string
	closest []suggestion
}

func (e *editError) Error() string { return e.message }

// isStructuredEditPath reports whether a path is an indentation- or
// syntax-significant format where the fuzzy edit fallback must be off: a
// near-match reindented to fit silently changes nesting and breaks the file.
func isStructuredEditPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml", ".json":
		return true
	}
	return false
}

func applyEdit(content, oldStr, newStr string, replaceAll, exactOnly bool) (updated string, count int, strategy string, err error) {
	return applyEditTry(content, oldStr, newStr, replaceAll, true, exactOnly)
}

func applyEditTry(content, oldStr, newStr string, replaceAll, allowStrip, exactOnly bool) (updated string, count int, strategy string, err error) {
	if oldStr == "" {
		return "", 0, "", &editError{kind: "empty", message: "old_string must not be empty"}
	}
	if c := strings.Count(content, oldStr); c >= 1 {
		if c > 1 && !replaceAll {
			lines := make([]int, 0, c)
			for off := 0; len(lines) < 20; {
				i := strings.Index(content[off:], oldStr)
				if i < 0 {
					break
				}
				abs := off + i
				lines = append(lines, 1+strings.Count(content[:abs], "\n"))
				off = abs + len(oldStr)
			}
			return "", 0, "", &editError{kind: "ambiguous", message: fmt.Sprintf("old_string is not unique (%d matches at lines %v) — add surrounding context to target one, or pass replace_all=true to change them all", c, lines)}
		}
		if replaceAll {
			updated = strings.ReplaceAll(content, oldStr, newStr)
		} else {
			updated = strings.Replace(content, oldStr, newStr, 1)
		}
		return updated, c, "exact", nil
	}
	var spans []matchSpan
	var strat string
	if !exactOnly {
		// Structured files (YAML/JSON) skip fuzzy: indentation IS structure, so a
		// reindented near-match corrupts nesting silently. Fall straight through
		// to the not-found error below (with closest_matches) so the caller
		// re-reads and retries against the real bytes.
		spans, strat = locateFuzzy(content, oldStr)
	}
	if len(spans) == 0 {
		if allowStrip {
			if s := stripReadLineNumbers(oldStr); s != oldStr && s != "" {
				return applyEditTry(content, s, newStr, replaceAll, false, exactOnly)
			}
		}
		cms := closestMatches(content, oldStr, 3)
		hint := "old_string not found in the file."
		if len(cms) > 0 {
			hint += fmt.Sprintf(
				" IMMEDIATE FIX: copy closest_matches[0].preview VERBATIM as your new old_string — do not retype it, do not paraphrase it. The preview is the exact text at L%d-L%d (similarity %.0f%%). Alternatively use start_line=%d end_line=%d.",
				cms[0].StartLine, cms[0].EndLine, cms[0].Similarity*100, cms[0].StartLine, cms[0].EndLine)
		} else {
			hint += " No close match found. Likely causes: (1) line-number prefix from `read` included — strip it; (2) file changed — re-read the target lines; (3) use start_line/end_line locator instead of old_string."
		}
		return "", 0, "", &editError{kind: "not_found", message: hint, closest: cms}
	}
	if len(spans) > 1 && !replaceAll {
		lines := make([]int, 0, len(spans))
		for _, s := range spans {
			lines = append(lines, 1+strings.Count(content[:s.start], "\n"))
		}
		return "", 0, "", &editError{kind: "ambiguous", message: fmt.Sprintf("old_string matches %d places (fuzzy, via %s) at lines %v — pass replace_all=true or add surrounding context", len(spans), strat, lines)}
	}
	return applyFuzzySpans(content, spans, newStr), len(spans), strat, nil
}

func effectivePath(primary string, aliases ...string) string {
	if strings.TrimSpace(primary) != "" {
		return primary
	}
	for _, a := range aliases {
		if strings.TrimSpace(a) != "" {
			return a
		}
	}
	return primary
}

func (m *Module) edit(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p editParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	p.Path = relToWorkdir(ctx, effectivePath(p.Path, p.FilePath, p.Filename, p.File))
	if s := strings.TrimSpace(p.NewStringB64); s != "" {
		dec, derr := decodeFlexibleBase64(s)
		if derr != nil {
			err := fmt.Errorf("new_string_b64 is not valid base64: %w", derr)
			return errResult(err), err
		}
		p.NewString = string(dec)
	}
	abs, actual, err := m.resolveReadable(ctx, p.Path)
	if err != nil {
		return errResult(err), err
	}
	p.Path = actual
	if err := denyIfReadOnlyMount(ctx, p.Path, abs); err != nil {
		return errResult(err), err
	}
	if unlock, lerr := lockFile(abs); lerr == nil {
		defer unlock()
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		return errResult(err), err
	}
	content := string(src)

	var updated, strategy string
	var count int
	if len(p.Patch) > 0 {
		u, n, perr := applyJSONPatch(content, json.RawMessage(p.Patch))
		if perr != nil {
			data := map[string]any{
				"error": perr.Error(), "path": p.Path,
				"hint": "patch is an RFC 6902 array, e.g. [{\"op\":\"replace\",\"path\":\"/agents/3/model\",\"value\":\"x\"}]. Call read with json_path to see current values/indices first.",
			}
			return tool.Result{Success: false, Error: perr.Error(), Data: data}, perr
		}
		updated, count, strategy = u, n, "json_patch"
	} else {
		loc := p.locator()
		loc.ExactOnly = isStructuredEditPath(p.Path)
		u, n, s, eerr := resolveEditOp(content, loc)
		if eerr != nil {
			if ee, ok := eerr.(*editError); ok && ee.kind == "not_found" {
				data := map[string]any{"error": ee.message, "path": p.Path}
				if len(ee.closest) > 0 {
					data["closest_matches"] = ee.closest
				}
				return tool.Result{Success: false, Error: ee.message, Data: data}, eerr
			}
			return errResult(eerr), eerr
		}
		updated, count, strategy = u, n, s
	}
	d := computeDiff(p.Path, content, updated)
	data := map[string]any{
		"path": p.Path, "replacements": count, "strategy": strategy,
		"fuzzy": isFuzzyStrategy(strategy), "additions": d.Added, "deletions": d.Removed,
	}
	if d.Summary != "" {
		data["summary"] = d.Summary
	}
	if p.DryRun {
		data["dry_run"] = true
		data["note"] = "DRY RUN — nothing written. Re-call without dry_run to apply."
		if d.Unified != "" {
			data["diff"] = d.Unified
		}
		return tool.Result{Success: true, Data: data, Diff: diffView(p.Path, content, updated)}, nil
	}
	if err := atomicWrite(abs, []byte(updated), fileMode(abs, 0o644)); err != nil {
		return errResult(err), err
	}
	tindexes.markDirty(abs)
	sindexes.markDirty(abs)
	repomap.MarkDirty(abs)
	notifyFileChange(ctx, abs)
	emitFileEvent(ctx, "file.modified", p.Path, map[string]any{
		"replacements": count,
		"strategy":     strategy,
		"additions":    d.Added,
		"deletions":    d.Removed,
	})
	if s := docSyncData(ctx, abs); s != nil {
		data["sync"] = s
	}
	return tool.Result{Success: true, Data: data, Diff: diffView(p.Path, content, updated)}, nil
}

type multiEditParams struct {
	Path     string `json:"path"`
	FilePath string `json:"file_path"`
	Filename string `json:"filename"`
	File     string `json:"file"`
	Edits    []struct {
		OldString    string        `json:"old_string"`
		NewString    string        `json:"new_string"`
		ReplaceAll   flexjson.Bool `json:"replace_all"`
		Occurrence   flexjson.Int  `json:"occurrence"`
		StartLine    flexjson.Int  `json:"start_line"`
		EndLine      flexjson.Int  `json:"end_line"`
		InsertAfter  string        `json:"insert_after"`
		InsertBefore string        `json:"insert_before"`
		Prepend      flexjson.Bool `json:"prepend"`
		Append       flexjson.Bool `json:"append"`
		Expect       string        `json:"expect"`
	} `json:"edits"`
	DryRun flexjson.Bool `json:"dry_run"`
}

func unwrapStringifiedArray(raw json.RawMessage, field string) json.RawMessage {
	var mp map[string]json.RawMessage
	if json.Unmarshal(raw, &mp) != nil {
		return raw
	}
	v, ok := mp[field]
	if !ok || len(v) == 0 || v[0] != '"' {
		return raw
	}
	var s string
	if json.Unmarshal(v, &s) != nil {
		return raw
	}
	if s = strings.TrimSpace(s); !strings.HasPrefix(s, "[") {
		return raw
	}
	mp[field] = json.RawMessage(s)
	out, err := json.Marshal(mp)
	if err != nil {
		return raw
	}
	return out
}

// aliasField renames raw[from] to raw[to] when to is absent and from is
// present - a defensive fallback for a model that reaches for a more common
// param name ("patch", "diffs") than this tool's actual one ("edits"),
// costing a full round-trip (call, error, re-call) it never needed to make.
func aliasField(raw json.RawMessage, to string, from ...string) json.RawMessage {
	var mp map[string]json.RawMessage
	if json.Unmarshal(raw, &mp) != nil {
		return raw
	}
	if _, has := mp[to]; has {
		return raw
	}
	for _, f := range from {
		v, ok := mp[f]
		if !ok {
			continue
		}
		mp[to] = v
		delete(mp, f)
		out, err := json.Marshal(mp)
		if err != nil {
			return raw
		}
		return out
	}
	return raw
}

func (m *Module) multiEdit(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	raw = aliasField(raw, "edits", "patch", "diffs", "changes")
	raw = unwrapStringifiedArray(raw, "edits")
	var p multiEditParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	p.Path = relToWorkdir(ctx, effectivePath(p.Path, p.FilePath, p.Filename, p.File))
	if len(p.Edits) == 0 {
		err := errors.New("edits must not be empty")
		return errResult(err), err
	}
	abs, actual, err := m.resolveReadable(ctx, p.Path)
	if err != nil {
		return errResult(err), err
	}
	p.Path = actual
	if err := denyIfReadOnlyMount(ctx, p.Path, abs); err != nil {
		return errResult(err), err
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		return errResult(err), err
	}
	original := string(src)
	cur := original
	total := 0
	applied := make([]map[string]any, 0, len(p.Edits))
	for i, e := range p.Edits {
		loc := editLocator{
			OldString: e.OldString, NewString: e.NewString, ReplaceAll: bool(e.ReplaceAll),
			Occurrence: int(e.Occurrence), StartLine: int(e.StartLine), EndLine: int(e.EndLine),
			InsertAfter: e.InsertAfter, InsertBefore: e.InsertBefore,
			Prepend: bool(e.Prepend), Append: bool(e.Append), Expect: e.Expect,
			ExactOnly: isStructuredEditPath(p.Path),
		}
		upd, count, strategy, aerr := resolveEditOp(cur, loc)
		if aerr != nil {
			msg := fmt.Sprintf("edits[%d] in %s: %v", i, p.Path, aerr)
			data := map[string]any{"error": msg, "path": p.Path, "failed_edit": i}
			if ee, ok := aerr.(*editError); ok && ee.kind == "not_found" && len(ee.closest) > 0 {
				data["closest_matches"] = ee.closest
			}
			return tool.Result{Success: false, Error: msg, Data: data}, aerr
		}
		cur = upd
		total += count
		applied = append(applied, map[string]any{"index": i, "replacements": count, "strategy": strategy})
	}
	if cur == original {
		return tool.Result{Success: true, Data: map[string]any{"path": p.Path, "replacements": 0, "note": "no change"}}, nil
	}
	d := computeDiff(p.Path, original, cur)
	if p.DryRun {
		data := map[string]any{
			"path": p.Path, "edits": applied, "replacements": total, "dry_run": true,
			"additions": d.Added, "deletions": d.Removed,
			"note": "DRY RUN — nothing written. Re-call without dry_run to apply.",
		}
		if d.Unified != "" {
			data["diff"] = d.Unified
		}
		return tool.Result{Success: true, Data: data, Diff: diffView(p.Path, original, cur)}, nil
	}
	if err := atomicWrite(abs, []byte(cur), fileMode(abs, 0o644)); err != nil {
		return errResult(err), err
	}
	tindexes.markDirty(abs)
	sindexes.markDirty(abs)
	repomap.MarkDirty(abs)
	notifyFileChange(ctx, abs)
	emitFileEvent(ctx, "file.modified", p.Path, map[string]any{
		"replacements": total,
		"edits":        len(p.Edits),
		"additions":    d.Added,
		"deletions":    d.Removed,
	})
	mdata := map[string]any{
		"path": p.Path, "edits": applied, "replacements": total,
		"additions": d.Added, "deletions": d.Removed,
	}
	if s := docSyncData(ctx, abs); s != nil {
		mdata["sync"] = s
	}
	return tool.Result{Success: true, Data: mdata, Diff: diffView(p.Path, original, cur)}, nil
}

type deleteParams struct {
	Path     string `json:"path"`
	FilePath string `json:"file_path"`
	Filename string `json:"filename"`
	File     string `json:"file"`
}

func (m *Module) delete(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p deleteParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	p.Path = relToWorkdir(ctx, effectivePath(p.Path, p.FilePath, p.Filename, p.File))
	if strings.TrimSpace(p.Path) == "" {
		err := errors.New("delete: 'path' is required")
		return errResult(err), err
	}
	abs, err := m.resolveCtx(ctx, p.Path)
	if err != nil {
		return errResult(err), err
	}
	if err := denyIfReadOnlyMount(ctx, p.Path, abs); err != nil {
		return errResult(err), err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			e := fmt.Errorf("%s: no such file under the workspace", p.Path)
			return errResult(e), e
		}
		return errResult(err), err
	}
	if fi.IsDir() {
		e := fmt.Errorf("%s is a directory — delete only removes files", p.Path)
		return errResult(e), e
	}
	if err := os.Remove(abs); err != nil {
		return errResult(err), err
	}
	tindexes.markDirty(abs)
	notifyFileChange(ctx, abs)
	emitFileEvent(ctx, "file.deleted", p.Path, nil)
	ddata := map[string]any{"path": p.Path, "deleted": true}
	if s := docSyncData(ctx, abs); s != nil {
		ddata["sync"] = s
	}
	return tool.Result{Success: true, Data: ddata}, nil
}

func applyFuzzySpans(content string, spans []matchSpan, newStr string) string {
	var b strings.Builder
	b.Grow(len(content) + len(newStr))
	prev := 0
	for _, s := range spans {
		b.WriteString(content[prev:s.start])
		b.WriteString(reindentReplacement(newStr, s.indent))
		prev = s.end
	}
	b.WriteString(content[prev:])
	return b.String()
}

type globParams struct {
	Pattern    string         `json:"pattern"`
	Glob       string         `json:"glob"`
	Type       string         `json:"type"`
	MaxResults flexjson.Int   `json:"max_results"`
	Tree       *flexjson.Bool `json:"tree"`
	Mount      string         `json:"mount"`
}

func (p globParams) effectivePattern() string {
	if s := strings.TrimSpace(p.Pattern); s != "" {
		return s
	}
	return strings.TrimSpace(p.Glob)
}

func (m *Module) glob(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p globParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	return m.globDispatch(ctx, p)
}

// globDispatch mirrors grepDispatch: an unscoped workdir glob (no explicit
// mount) auto-extends across every declared mount, each mount hit tagged
// mount:<name>/<rel>. Mount names come from the policy generically. No mounts
// declared -> straight pass-through to globOne, behaviour unchanged.
func (m *Module) globDispatch(ctx context.Context, p globParams) (tool.Result, error) {
	var mounts []string
	if pp, ok := workdir.PathPolicyFromContext(ctx); ok {
		mounts = pp.MountNames()
	}
	if strings.TrimSpace(p.Mount) == "" {
		if rest, ok := strings.CutPrefix(p.effectivePattern(), "mount:"); ok {
			if name, sub, _ := strings.Cut(rest, "/"); name != "" {
				p.Mount, p.Pattern, p.Glob = name, sub, ""
				if strings.TrimSpace(p.Pattern) == "" {
					p.Pattern = "**/*"
				}
			}
		}
	}
	if name := strings.TrimSpace(p.Mount); name != "" {
		wantTree := p.Tree == nil || bool(*p.Tree)
		flat := flexjson.Bool(false)
		pf := p
		pf.Tree = &flat
		res, err := m.globOne(ctx, pf)
		if err != nil {
			return res, err
		}
		files := globFilesOf(res.Data)
		for i := range files {
			files[i] = "mount:" + name + "/" + files[i]
		}
		data := map[string]any{"count": len(files), "truncated": globBoolOf(res.Data, "truncated")}
		if wantTree {
			data["tree"] = renderPathsTree(files)
		} else {
			data["files"] = files
		}
		return tool.Result{Success: true, Data: data}, nil
	}
	if len(mounts) == 0 {
		return m.globOne(ctx, p)
	}
	wantTree := p.Tree == nil || bool(*p.Tree)
	// Sub-calls return plain file lists so we can merge and re-render once.
	flat := flexjson.Bool(false)
	pf := p
	pf.Tree = &flat

	wd, err := m.globOne(ctx, pf)
	if err != nil {
		return wd, err
	}
	files := globFilesOf(wd.Data)
	truncated := globBoolOf(wd.Data, "truncated")
	searched := make([]string, 0, len(mounts))
	for _, name := range mounts {
		pm := pf
		pm.Mount = name
		mr, mErr := m.globOne(ctx, pm)
		if mErr != nil {
			continue
		}
		mf := globFilesOf(mr.Data)
		if len(mf) == 0 {
			continue
		}
		for _, f := range mf {
			files = append(files, "mount:"+name+"/"+f)
		}
		if globBoolOf(mr.Data, "truncated") {
			truncated = true
		}
		searched = append(searched, name)
	}
	maxResults := int(p.MaxResults)
	if maxResults <= 0 {
		maxResults = globDefaultCap
	}
	if len(files) > maxResults {
		files = files[:maxResults]
		truncated = true
	}
	data := map[string]any{"count": len(files), "truncated": truncated}
	if wantTree {
		data["tree"] = renderPathsTree(files)
	} else {
		data["files"] = files
	}
	if len(searched) > 0 {
		data["mounts_searched"] = searched
		data["mounts_note"] = "Also searched declared mounts. A path starting with mount:<name>/ is in that mounted reference folder, not the workdir - read it back by that exact path."
	}
	return tool.Result{Success: true, Data: data}, nil
}

func globFilesOf(d any) []string {
	if mp, ok := d.(map[string]any); ok {
		if fs, ok := mp["files"].([]string); ok {
			return fs
		}
	}
	return nil
}

func globBoolOf(d any, key string) bool {
	if mp, ok := d.(map[string]any); ok {
		if b, ok := mp[key].(bool); ok {
			return b
		}
	}
	return false
}

func (m *Module) globOne(ctx context.Context, p globParams) (tool.Result, error) {
	patternIn := p.effectivePattern()
	if patternIn == "" {
		err := errors.New("pattern must not be empty")
		return errResult(err), err
	}
	var base string
	if strings.TrimSpace(p.Mount) != "" {
		b, err := m.mountBase(ctx, strings.TrimSpace(p.Mount))
		if err != nil {
			return errResult(err), err
		}
		base = b
	} else {
		b, ok := m.globBase(ctx)
		if !ok {
			return tool.Result{Success: true, Data: map[string]any{"files": []string{}, "count": 0, "truncated": false}}, nil
		}
		base = b
	}
	realBase := base
	if rb, e := filepath.EvalSymlinks(base); e == nil {
		realBase = rb
	}
	pp, hasPolicy := workdir.PathPolicyFromContext(ctx)
	maxResults := int(p.MaxResults)
	if maxResults <= 0 {
		maxResults = globDefaultCap
	}
	pattern := filepath.ToSlash(patternIn)
	ignore := loadGitignore(realBase)

	type hit struct {
		rel   string
		mtime int64
	}
	var hits []hit
	_ = filepath.WalkDir(realBase, func(abs string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if isSkipped(d.Name(), abs) && abs != realBase {
				return filepath.SkipDir
			}
			if ignore != nil && abs != realBase {
				if rel, ok := relUnder(realBase, abs); ok && ignore.ignored(rel, true) {
					return filepath.SkipDir
				}
			}
		}
		if abs == realBase {
			return nil
		}
		if ignore != nil && !d.IsDir() {
			if rel, ok := relUnder(realBase, abs); ok && ignore.ignored(rel, false) {
				return nil
			}
		}
		switch p.Type {
		case "file":
			if d.IsDir() {
				return nil
			}
		case "dir":
			if !d.IsDir() {
				return nil
			}
		}

		real := abs
		if hasPolicy {
			r, e := pp.Enforce(abs)
			if e != nil {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			real = r
		} else if r, e := filepath.EvalSymlinks(abs); e == nil {
			real = r
		}
		rel, in := relInside(realBase, real)
		if !in || rel == "." || !matchGlob(pattern, rel) {
			return nil
		}
		var mt int64
		if info, e := d.Info(); e == nil {
			mt = info.ModTime().UnixNano()
		}
		hits = append(hits, hit{rel, mt})
		return nil
	})

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].mtime != hits[j].mtime {
			return hits[i].mtime > hits[j].mtime
		}
		return hits[i].rel < hits[j].rel
	})
	truncated := false
	if len(hits) > maxResults {
		hits = hits[:maxResults]
		truncated = true
	}
	files := make([]string, len(hits))
	for i, h := range hits {
		files[i] = h.rel
	}
	if p.Tree == nil || bool(*p.Tree) {
		var treeOut string
		if base != "" {
			treeOut = renderPathsTreeRich(base, files)
		} else {
			treeOut = renderPathsTree(files)
		}
		return tool.Result{Success: true, Data: map[string]any{"tree": treeOut, "count": len(files), "truncated": truncated}}, nil
	}
	return tool.Result{Success: true, Data: map[string]any{"files": files, "count": len(files), "truncated": truncated}}, nil
}

type astHit struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Symbol  string `json:"symbol"`
	Kind    string `json:"kind"`
	Sig     string `json:"sig"`
	Snippet string `json:"snippet"`
}

type grepParams struct {
	Pattern    string        `json:"pattern"`
	Grep       string        `json:"grep"`
	Path       string        `json:"path"`
	Include    string        `json:"include"`
	MaxResults flexjson.Int  `json:"max_results"`
	Context    flexjson.Int  `json:"context"`
	OutputMode string        `json:"output_mode"`
	Multiline  flexjson.Bool `json:"multiline"`
	IgnoreCase flexjson.Bool `json:"ignore_case"`
	Semantic   string        `json:"semantic"`
	ASTPattern string        `json:"ast_pattern"`
	Mount      string        `json:"mount"`
}

func (m *Module) grep(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p grepParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	var present map[string]json.RawMessage
	_ = json.Unmarshal(raw, &present)
	if _, set := present["ignore_case"]; !set && smartCaseInsensitive(p.Pattern+p.Grep) {
		p.IgnoreCase = true
	}
	res, err := m.grepDispatch(ctx, p)
	if err == nil {
		addEmptyGrepHint(res.Data, p)
	}
	return res, err
}

func smartCaseInsensitive(pattern string) bool {
	escaped := false
	for _, r := range pattern {
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if unicode.IsUpper(r) {
			return false
		}
	}
	return strings.TrimSpace(pattern) != ""
}

func addEmptyGrepHint(dataAny any, p grepParams) {
	data, ok := dataAny.(map[string]any)
	if !ok {
		return
	}
	empty := true
	if f, ok := data["files"].([]string); ok && len(f) > 0 {
		empty = false
	}
	if mm, ok := data["matches"].([]grepMatch); ok && len(mm) > 0 {
		empty = false
	}
	if c, ok := data["count"].(int); ok && c > 0 {
		empty = false
	}
	if !empty {
		return
	}
	var tips []string
	if strings.TrimSpace(p.Include) != "" {
		tips = append(tips, "drop include=\""+p.Include+"\" to search every file type")
	}
	if !bool(p.IgnoreCase) {
		tips = append(tips, "set ignore_case=true")
	}
	tips = append(tips, "use a shorter or broader pattern (one distinctive word, or alternatives joined with |)")
	if !strings.HasPrefix(strings.TrimSpace(p.Path), "mount:") && strings.TrimSpace(p.Mount) == "" {
		if _, searched := data["mounts_searched"]; !searched {
			tips = append(tips, "if reference files are mounted, search them with path=\"mount:<name>\"")
		}
	}
	data["hint"] = "No match. " + strings.Join(tips, "; ") + "."
}

// grepDispatch runs the search and, when the app declares mounts and this is an
// unscoped workdir search (no explicit mount, path "."), auto-extends it across
// every declared mount, tagging each mount hit's path as mount:<name>/<rel> so
// the agent sees exactly which folder a result came from. Mount names are read
// generically from the policy - nothing is hardcoded. With no mounts declared
// it is a straight pass-through to grepOne and behaviour is unchanged.
func (m *Module) grepDispatch(ctx context.Context, p grepParams) (tool.Result, error) {
	p = mountPathToMount(p)
	var mounts []string
	if pp, ok := workdir.PathPolicyFromContext(ctx); ok {
		mounts = pp.MountNames()
	}
	scoped := strings.TrimSpace(p.Path) == "" || strings.TrimSpace(p.Path) == "."
	autoExtend := strings.TrimSpace(p.Mount) == "" &&
		strings.TrimSpace(p.ASTPattern) == "" &&
		scoped && len(mounts) > 0
	if !autoExtend {
		res, err := m.grepOne(ctx, p)
		if name := strings.TrimSpace(p.Mount); err == nil && name != "" {
			prefixMountResult(res.Data, name)
		}
		return res, err
	}
	maxResults := int(p.MaxResults)
	if maxResults <= 0 {
		maxResults = 1000
	}
	wd, err := m.grepOne(ctx, p) // p.Mount == "" -> the primary workdir
	if err != nil {
		return wd, err
	}
	searched := make([]string, 0, len(mounts))
	for _, name := range mounts {
		pm := p
		pm.Mount = name
		mr, mErr := m.grepOne(ctx, pm)
		if mErr != nil {
			continue // a broken/empty mount must not sink the whole search
		}
		if mergeMountGrep(wd.Data, mr.Data, name, maxResults) {
			searched = append(searched, name)
		}
	}
	if wdMap, ok := wd.Data.(map[string]any); ok && len(searched) > 0 {
		wdMap["mounts_searched"] = searched
		wdMap["mounts_note"] = "Also searched declared mounts. A result whose path starts with mount:<name>/ comes from that mounted reference folder, not the workdir - read it back by that exact path."
	}
	return wd, nil
}

// mergeMountGrep folds one mount's grep result into the workdir result, prefixing
// every mount path with mount:<name>/ so its origin is unambiguous. Returns true
// if the mount contributed anything. Defensive on types: an unexpected shape is
// skipped, never panics.
func mergeMountGrep(wdAny, mrAny any, name string, maxResults int) bool {
	wd, ok := wdAny.(map[string]any)
	if !ok {
		return false
	}
	mr, ok := mrAny.(map[string]any)
	if !ok {
		return false
	}
	prefix := "mount:" + name + "/"
	contributed := false

	if mm, ok := mr["matches"].([]grepMatch); ok && len(mm) > 0 {
		for i := range mm {
			mm[i].File = prefix + mm[i].File
			if mm[i].Ref != "" {
				mm[i].Ref = prefix + mm[i].Ref
			}
		}
		wm, _ := wd["matches"].([]grepMatch)
		merged := append(wm, mm...)
		if maxResults > 0 && len(merged) > maxResults {
			merged = merged[:maxResults]
			wd["truncated"] = true
		}
		wd["matches"] = merged
		wd["output"] = formatGrepOutput(merged)
		contributed = true
	}

	if mf, ok := mr["files"].([]string); ok && len(mf) > 0 {
		wf, _ := wd["files"].([]string)
		for _, f := range mf {
			wf = append(wf, prefix+f)
		}
		if maxResults > 0 && len(wf) > maxResults {
			wf = wf[:maxResults]
			wd["truncated"] = true
		}
		wd["files"] = wf
		contributed = true
	}

	if mc, ok := mr["count"].(int); ok && mc > 0 {
		wc, _ := wd["count"].(int)
		wd["count"] = wc + mc
		contributed = true
	}
	if ms, ok := mr["scanned"].(int); ok {
		ws, _ := wd["scanned"].(int)
		wd["scanned"] = ws + ms
	}
	return contributed
}

func (m *Module) grepOne(ctx context.Context, p grepParams) (tool.Result, error) {
	if strings.TrimSpace(p.Pattern) == "" {
		p.Pattern = strings.TrimSpace(p.Grep)
	}
	if strings.TrimSpace(p.Pattern) == "" {

		if strings.TrimSpace(p.ASTPattern) != "" {
			return m.grepASTOnly(ctx, p)
		}
		err := errors.New("pattern must not be empty (or pass ast_pattern for a structural search)")
		return errResult(err), err
	}
	if p.MaxResults <= 0 {
		p.MaxResults = 1000
	}
	switch {
	case p.Context <= 0:
		p.Context = 3
	case p.Context > 20:
		p.Context = 20
	}
	if p.Path == "" {
		p.Path = "."
	}
	mount := strings.TrimSpace(p.Mount)
	var root string
	var err error
	if mount != "" {
		// Reuse resolveCtx's own alias substitution + escape/symlink
		// checking (pp.Enforce) instead of hand-rolling a parallel
		// containment check - path stays scoped to this ONE mount, the
		// same way "." scopes to the primary workdir below.
		mountRef := "mount:" + mount
		if p.Path != "." {
			mountRef += "/" + strings.TrimPrefix(p.Path, "/")
		}
		root, err = m.resolveCtx(ctx, mountRef)
	} else {
		root, err = m.resolveCtx(ctx, p.Path)
	}
	if err != nil {
		return errResult(err), err
	}

	var base string
	if mount != "" {
		b, berr := m.mountBase(ctx, mount)
		if berr != nil {
			return errResult(berr), berr
		}
		base = b
	} else {
		b, ok := m.globBase(ctx)
		if !ok {
			b = root
		}
		base = b
	}
	if rb, e := filepath.EvalSymlinks(base); e == nil {
		base = rb
	}
	pat := p.Pattern
	if p.IgnoreCase {

		pat = "(?i)" + pat
	}
	re, literal, err := compilePattern(pat, bool(p.Multiline))
	literalFallback := false
	if err != nil {

		flags := "m"
		if p.Multiline {
			flags += "s"
		}
		if p.IgnoreCase {
			flags += "i"
		}
		re, err = regexp.Compile("(?" + flags + ")" + regexp.QuoteMeta(p.Pattern))
		literal = nil
		literalFallback = true
	}
	if err != nil {
		return errResult(fmt.Errorf("invalid pattern: %w", err)), err
	}
	pp, hasPolicy := workdir.PathPolicyFromContext(ctx)

	mode := grepOutput(p.OutputMode)
	switch mode {
	case grepContent, grepFiles, grepCount:
	default:
		mode = grepContent
	}

	req := grepRequest{
		root:        root,
		base:        base,
		ignore:      loadGitignore(base),
		include:     p.Include,
		includeAlts: expandBraces(p.Include),
		re:          re,
		literal:     literal,
		mode:        mode,
		contextN:    int(p.Context),
		maxResults:  int(p.MaxResults),
		maxFileSize: m.cfg.MaxFileBytes,

		confine: func(abs string) bool {
			if hasPolicy {
				_, e := pp.Enforce(abs)
				return e == nil
			}
			real := abs
			if r, e := filepath.EvalSymlinks(abs); e == nil {
				real = r
			}
			_, in := relInside(base, real)
			return in
		},
		rel: func(abs string) (string, bool) {
			real := abs
			if r, e := filepath.EvalSymlinks(abs); e == nil {
				real = r
			}
			return relInside(base, real)
		},
	}

	var astCh chan []astHit
	if strings.TrimSpace(p.ASTPattern) != "" {
		astCh = make(chan []astHit, 1)
		astRoot := root
		astPat := strings.TrimSpace(p.ASTPattern)
		astMax := int(p.MaxResults)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					astCh <- nil
				}
			}()
			astCh <- m.astSearch(ctx, astRoot, astPat, astMax)
		}()
	}

	var relCh chan []sHit
	if mode == grepContent && strings.ToLower(p.Semantic) != "off" {
		if model, on := codeIndexConfig(ctx); on {
			if emb := module.EmbedderFrom(ctx); emb != nil {
				relCh = make(chan []sHit, 1)
				go func() {
					defer func() { _ = recover() }()
					relCh <- m.codeEnrich(ctx, root, emb, model, p.Pattern)
				}()
			}
		}
	}

	idx := tindexes.get(root, m.cfg.MaxFileBytes)
	idx.maybeBuild()
	enum := walkEnum(req)
	caseFolded := bool(p.IgnoreCase) || strings.Contains(p.Pattern, "(?i")
	if cand, usable := idx.candidates(p.Pattern); usable && !caseFolded {
		enum = listEnum(req, cand)
	}
	res, err := runGrep(ctx, req, enum)
	if err != nil {
		return errResult(err), err
	}
	data := map[string]any{"truncated": res.Truncated, "scanned": res.Scanned}
	if literalFallback {
		data["note"] = "pattern wasn't valid regex (looks like literal text with metacharacters like '(' or '['); searched it as a literal string"
	}
	switch mode {
	case grepFiles:
		data["files"] = res.Files
	case grepCount:
		data["count"] = res.Count
	default:
		data["matches"] = res.Matches
		if len(res.Matches) > 0 {
			data["output"] = formatGrepOutput(res.Matches)
		}
	}

	if relCh != nil {
		select {
		case rel := <-relCh:
			if len(rel) > 0 {
				data["related"] = rel
			}
		case <-time.After(codeEnrichBudget):
		case <-ctx.Done():
		}
	}

	if astCh != nil {
		select {
		case hits := <-astCh:
			if len(hits) > 0 {
				data["ast_matches"] = hits
			}
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	return tool.Result{Success: true, Data: data}, nil
}

func (m *Module) grepASTOnly(ctx context.Context, p grepParams) (tool.Result, error) {
	if p.Path == "" {
		p.Path = "."
	}
	root, err := m.resolveCtx(ctx, p.Path)
	if err != nil {
		return errResult(err), err
	}
	max := int(p.MaxResults)
	if max <= 0 {
		max = 1000
	}
	hits := m.astSearch(ctx, root, strings.TrimSpace(p.ASTPattern), max)
	data := map[string]any{"scanned": 0, "truncated": false}
	if len(hits) > 0 {
		data["ast_matches"] = hits
	}
	return tool.Result{Success: true, Data: data}, nil
}

func formatGrepOutput(matches []grepMatch) string {
	var b strings.Builder
	lastFile := ""
	for i, m := range matches {
		if m.File != lastFile {
			if lastFile != "" {
				b.WriteString("--\n")
			}
			lastFile = m.File
		}
		for j, line := range m.Before {
			ln := m.LineNum - len(m.Before) + j
			fmt.Fprintf(&b, "%s:%d: %s\n", m.File, ln, line)
		}
		fmt.Fprintf(&b, "%s:%d: %s\n", m.File, m.LineNum, m.Text)
		for j, line := range m.After {
			fmt.Fprintf(&b, "%s:%d: %s\n", m.File, m.LineNum+1+j, line)
		}
		if i < len(matches)-1 && matches[i+1].File == m.File {

			next := matches[i+1]
			gap := next.LineNum - m.LineNum - len(m.After)
			if gap > 1 {
				b.WriteString("--\n")
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

const codeEnrichBudget = 200 * time.Millisecond

func (m *Module) codeEnrich(ctx context.Context, root string, emb module.Embedder, model, pattern string) (hits []sHit) {
	defer func() { _ = recover() }()
	si := sindexes.get(root, m.cfg.MaxFileBytes)
	si.maybeBuild(emb, model)

	hits = si.search(ctx, emb, model, pattern, 16)
	for i := range hits {
		sc := codeContextFor(root, m.cfg.MaxFileBytes, hits[i].Path, hits[i].Line)
		if hits[i].Symbol == "" {
			hits[i].Symbol = sc.Symbol
		}
		hits[i].Callers = sc.Callers
		hits[i].Imports = sc.Imports
	}

	if reranker := module.RerankerFrom(ctx); reranker != nil && len(hits) > 1 {
		func() {
			defer func() { _ = recover() }()
			rctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()
			docs := make([]string, len(hits))
			for i, h := range hits {
				docs[i] = h.Snippet
			}
			scores, err := reranker.Rerank(rctx, "bge-reranker-base", pattern, docs)
			if err != nil || len(scores) != len(hits) {
				return
			}
			type scored struct {
				h sHit
				s float32
			}
			sv := make([]scored, len(hits))
			for i := range hits {
				sv[i] = scored{hits[i], scores[i]}
			}
			sort.Slice(sv, func(a, b int) bool { return sv[a].s > sv[b].s })
			for i := range hits {
				hits[i] = sv[i].h
			}
		}()
	}

	if len(hits) > 8 {
		hits = hits[:8]
	}
	return hits
}

func codeIndexConfig(ctx context.Context) (model string, enabled bool) {
	cfg := module.ModuleConfigFrom(ctx)
	if cfg == nil {
		return "", false
	}
	if v, ok := cfg["auto_index_workdir"].(bool); ok {
		enabled = v
	}
	model = "code"
	if s, ok := cfg["code_embed_model"].(string); ok && strings.TrimSpace(s) != "" {
		model = strings.TrimSpace(s)
	}
	return model, enabled
}

func errResult(err error) tool.Result {
	return tool.Result{Success: false, Error: err.Error()}
}

func notifyFileChange(ctx context.Context, paths ...string) {
	workdir.NotifyFileChangePath(ctx, paths...)
}

func (m *Module) DeclaredEvents() []map[string]string {
	return []map[string]string{
		{"topic": "filesystem.file.created", "type": "file.created"},
		{"topic": "filesystem.file.modified", "type": "file.modified"},
		{"topic": "filesystem.file.deleted", "type": "file.deleted"},
	}
}

func emitFileEvent(ctx context.Context, eventType, path string, extra map[string]any) {
	busRaw, ok := tool.EventBusFromContext(ctx)
	if !ok || busRaw == nil {
		return
	}
	bus, ok := busRaw.(ports.EventBus)
	if !ok || bus == nil {
		return
	}
	id, _ := tool.IdentityFromContext(ctx)
	evt := ports.Event{
		Topic:  "filesystem." + eventType,
		Type:   eventType,
		Source: id.AppID,
		Data: map[string]any{
			"path": path,
		},
		Metadata: map[string]any{
			"session_id": id.SessionID,
			"user_id":    id.UserID,
			"agent_id":   id.AgentID,
			"module_id":  "filesystem",
		},
	}
	if len(extra) > 0 {
		data, ok := evt.Data.(map[string]any)
		if ok {
			for k, v := range extra {
				data[k] = v
			}
		}
	}
	_ = bus.Publish(ctx, evt)
}

func mountPathToMount(p grepParams) grepParams {
	path := strings.TrimSpace(p.Path)
	rest, ok := strings.CutPrefix(path, "mount:")
	if !ok || strings.TrimSpace(p.Mount) != "" {
		return p
	}
	name, sub, _ := strings.Cut(rest, "/")
	if name == "" {
		return p
	}
	p.Mount = name
	p.Path = strings.Trim(sub, "/")
	if p.Path == "" {
		p.Path = "."
	}
	return p
}

func prefixMountResult(dataAny any, name string) {
	data, ok := dataAny.(map[string]any)
	if !ok {
		return
	}
	prefix := "mount:" + name + "/"
	if mm, ok := data["matches"].([]grepMatch); ok && len(mm) > 0 {
		for i := range mm {
			mm[i].File = prefix + mm[i].File
			if mm[i].Ref != "" {
				mm[i].Ref = prefix + mm[i].Ref
			}
		}
		data["matches"] = mm
		data["output"] = formatGrepOutput(mm)
	}
	if files, ok := data["files"].([]string); ok {
		for i := range files {
			files[i] = prefix + files[i]
		}
		data["files"] = files
	}
}
