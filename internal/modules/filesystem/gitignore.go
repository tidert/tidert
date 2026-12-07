package filesystem

import (
	"os"
	"path/filepath"
	"strings"
)

type ignoreRule struct {
	negate  bool
	dirOnly bool
	pattern string
}

type ignoreRules struct {
	rules []ignoreRule
}

func loadGitignore(root string) *ignoreRules {
	b, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		return nil
	}
	return parseGitignore(string(b))
}

func parseGitignore(s string) *ignoreRules {
	g := &ignoreRules{}
	for _, raw := range strings.Split(s, "\n") {
		line := strings.TrimRight(raw, "\r")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var r ignoreRule
		if strings.HasPrefix(line, "!") {
			r.negate = true
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			r.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		anchored := strings.HasPrefix(line, "/")
		line = strings.TrimPrefix(line, "/")
		if strings.Contains(line, "/") {
			anchored = true
		}
		if line == "" {
			continue
		}
		if anchored {
			r.pattern = line
		} else {
			r.pattern = "**/" + line
		}
		g.rules = append(g.rules, r)
	}
	if len(g.rules) == 0 {
		return nil
	}
	return g
}

func (g *ignoreRules) ignored(rel string, isDir bool) bool {
	if g == nil || rel == "" || rel == "." {
		return false
	}
	matched := false
	for _, r := range g.rules {
		if r.dirOnly && !isDir {
			continue
		}
		if matchGlob(r.pattern, rel) {
			matched = !r.negate
		}
	}
	return matched
}

func relUnder(base, abs string) (string, bool) {
	if base == "" {
		return "", false
	}
	r, err := filepath.Rel(base, abs)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(r), true
}
