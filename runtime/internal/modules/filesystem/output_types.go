package filesystem

// Named result shapes used only so module.SchemaFromType can reflect a real
// tool.Spec.Output for each tool below - handlers keep building their
// map[string]any Data exactly as before (zero behaviour change), these just
// mirror the real keys/types for the ones with a genuinely structured
// result. `read` is deliberately not covered: its Data is a bare string
// (file content), not an object - a schema would be misleading there.

type writeOutput struct {
	Path   string         `json:"path"`
	Bytes  int            `json:"bytes"`
	Action string         `json:"action"`
	Sync   map[string]any `json:"sync,omitempty"`
}

type editOutput struct {
	Path         string         `json:"path"`
	Replacements int            `json:"replacements"`
	Strategy     string         `json:"strategy"`
	Fuzzy        bool           `json:"fuzzy"`
	Additions    int            `json:"additions"`
	Deletions    int            `json:"deletions"`
	Summary      string         `json:"summary,omitempty"`
	DryRun       bool           `json:"dry_run,omitempty"`
	Note         string         `json:"note,omitempty"`
	Diff         string         `json:"diff,omitempty"`
	Sync         map[string]any `json:"sync,omitempty"`
}

type multiEditAppliedEdit struct {
	Index        int    `json:"index"`
	Replacements int    `json:"replacements"`
	Strategy     string `json:"strategy"`
}

type multiEditOutput struct {
	Path         string                 `json:"path"`
	Edits        []multiEditAppliedEdit `json:"edits,omitempty"`
	Replacements int                    `json:"replacements"`
	Additions    int                    `json:"additions,omitempty"`
	Deletions    int                    `json:"deletions,omitempty"`
	DryRun       bool                   `json:"dry_run,omitempty"`
	Note         string                 `json:"note,omitempty"`
	Diff         string                 `json:"diff,omitempty"`
	Sync         map[string]any         `json:"sync,omitempty"`
}

type deleteOutput struct {
	Path    string         `json:"path"`
	Deleted bool           `json:"deleted"`
	Sync    map[string]any `json:"sync,omitempty"`
}

type globToolOutput struct {
	Files     []string `json:"files,omitempty"`
	Tree      string   `json:"tree,omitempty"`
	Count     int      `json:"count"`
	Truncated bool     `json:"truncated"`
}

type grepToolOutput struct {
	Truncated  bool        `json:"truncated"`
	Scanned    int         `json:"scanned"`
	Note       string      `json:"note,omitempty"`
	Files      []string    `json:"files,omitempty"`
	Count      int         `json:"count,omitempty"`
	Matches    []grepMatch `json:"matches,omitempty"`
	Output     string      `json:"output,omitempty"`
	Related    []sHit      `json:"related,omitempty"`
	ASTMatches []astHit    `json:"ast_matches,omitempty"`
}
