package validate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/position"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

var mountRefRe = regexp.MustCompile("mount:([A-Za-z0-9_-]+)/([^\\s`'\"()<>\\]]+)")

func CheckMountReferences(bundleRoot string, def *schema.AppDefinition, bag *diagnostic.Bag) {
	if bundleRoot == "" || def == nil {
		return
	}
	mounts := declaredMounts(def)
	for _, sub := range []string{"prompts", "skills"} {
		root := filepath.Join(bundleRoot, sub)
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			seen := map[string]bool{}
			for _, m := range mountRefRe.FindAllStringSubmatch(string(data), -1) {
				name, file := m[1], strings.TrimRight(m[2], ".,;:!?")
				ref := name + "/" + file
				if seen[ref] || strings.ContainsAny(file, "*{$") {
					continue
				}
				seen[ref] = true
				if msg := missingMountFile(bundleRoot, mounts, name, file); msg != "" {
					rel, _ := filepath.Rel(bundleRoot, path)
					bag.Add(diagnostic.Warningf(diagnostic.CodeMissingMountFile, position.Pos{File: path},
						"%s cites mount:%s, %s", filepath.ToSlash(rel), ref, msg))
				}
			}
			return nil
		})
	}
}

func missingMountFile(bundleRoot string, mounts map[string]string, name, file string) string {
	dir, ok := mounts[name]
	if !ok {
		return fmt.Sprintf("but no filesystem mount named %q is declared, so the agent cannot open it", name)
	}
	if dir == "" || filepath.IsAbs(dir) || strings.ContainsAny(dir, "{$~") {
		return ""
	}
	target := filepath.Join(bundleRoot, filepath.FromSlash(dir), filepath.FromSlash(file))
	if _, err := os.Stat(target); err == nil {
		return ""
	}
	return fmt.Sprintf("but %s is not in the app, so the agent will look for it in vain; add the file or remove the reference", filepath.ToSlash(filepath.Join(dir, file)))
}

func declaredMounts(def *schema.AppDefinition) map[string]string {
	out := map[string]string{}
	if def.Tools == nil {
		return out
	}
	mod, ok := def.Tools.Modules["filesystem"]
	if !ok {
		return out
	}
	raw, _ := mod.Config["mounts"].([]any)
	for _, it := range raw {
		m, _ := it.(map[string]any)
		name, _ := m["name"].(string)
		path, _ := m["path"].(string)
		if name != "" {
			out[name] = path
		}
	}
	return out
}
