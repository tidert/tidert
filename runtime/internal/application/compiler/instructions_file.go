package compiler

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/compiler/bundle"
	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/expr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/position"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func checkBundleFileRefs(b *bundle.Bundle, def *schema.AppDefinition, bag *diagnostic.Bag) {
	if def.Dev != nil {
		for i, s := range def.Dev.Skills {
			path := fmt.Sprintf("dev.skills.%d.path", i)
			cmd := strings.TrimSpace(s.Command)
			rel := strings.TrimSpace(s.Path)
			if rel == "" {
				bag.Add(diagnostic.Errorf(diagnostic.CodeBundleEntryMissing,
					position.Pos{File: b.Entry},
					"%s: skill %q has no file to read", path, cmd).WithPath(path))
				continue
			}
			if bundleFileMissing(b, rel) {
				bag.Add(diagnostic.Errorf(diagnostic.CodeBundleEntryMissing,
					position.Pos{File: b.Entry},
					"%s: skill %q reads %q, which the app does not carry: the command fails the first time it is typed",
					path, cmd, rel).WithPath(path))
			}
		}
	}

	for i, tpl := range def.Templates {
		if rel := strings.TrimSpace(tpl.SeedDir); rel != "" {
			path := fmt.Sprintf("templates.%d.seed_dir", i)
			if !bundleDirExists(b, rel) {
				bag.Add(diagnostic.Errorf(diagnostic.CodeBundleEntryMissing,
					position.Pos{File: b.Entry},
					"%s: template %q seeds from %q, which the app does not carry: picking the template would leave an empty workspace and say nothing",
					path, tpl.ID, rel).WithPath(path))
			}
		}
		if rel := strings.TrimSpace(tpl.PreviewPath); rel != "" {
			path := fmt.Sprintf("templates.%d.preview_path", i)
			if bundleFileMissing(b, rel) {
				bag.Add(diagnostic.Errorf(diagnostic.CodeBundleEntryMissing,
					position.Pos{File: b.Entry},
					"%s: template %q previews from %q, which the app does not carry: the thumbnail is served straight from the bundle",
					path, tpl.ID, rel).WithPath(path))
			}
		}
	}

	if def.Docs != nil {
		for i, page := range def.Docs.Pages {
			rel := strings.TrimSpace(page.Path)
			if rel == "" {
				continue
			}
			path := fmt.Sprintf("docs.pages.%d.path", i)
			if bundleFileMissing(b, rel) {
				bag.Add(diagnostic.Errorf(diagnostic.CodeBundleEntryMissing,
					position.Pos{File: b.Entry},
					"%s: documentation page %q reads %q, which the app does not carry: opening it answers that the file is missing",
					path, page.ID, rel).WithPath(path))
			}
		}
	}

	for i, a := range def.Agents {
		if strings.TrimSpace(a.Skills) == "" {
			continue
		}
		path := fmt.Sprintf("agents.%d.skills", i)
		bag.Add(diagnostic.Warningf(diagnostic.CodeDeprecatedField,
			position.Pos{File: b.Entry},
			"%s: nothing reads this field. Skills are declared under dev.skills and given to an agent through agents[].capabilities",
			path).WithPath(path))
	}
}

func bundleDirExists(b *bundle.Bundle, rel string) bool {
	if filepath.IsAbs(rel) || strings.Contains(rel, "..") {
		return false
	}
	info, err := os.Stat(filepath.Join(b.Root, rel))
	return err == nil && info.IsDir()
}

func bundleFileMissing(b *bundle.Bundle, rel string) bool {
	if filepath.IsAbs(rel) || strings.Contains(rel, "..") {
		return true
	}
	info, err := os.Stat(filepath.Join(b.Root, rel))
	return err != nil || info.IsDir()
}

func mergeAgentInstructionFiles(b *bundle.Bundle, def *schema.AppDefinition, bag *diagnostic.Bag, engine *expr.Engine) {
	for i := range def.Agents {
		a := &def.Agents[i]
		if a.Instructions == nil {
			continue
		}
		rel := strings.TrimSpace(a.Instructions.File)
		if rel == "" {
			continue
		}
		path := fmt.Sprintf("agents.%d.instructions.file", i)
		if filepath.IsAbs(rel) || strings.Contains(rel, "..") {
			bag.Add(diagnostic.Errorf(diagnostic.CodeBundleBadStructure,
				position.Pos{File: b.Entry},
				"%s: %q must be a path inside the app, not %s", path, rel,
				map[bool]string{true: "an absolute path", false: "a path climbing out of it"}[filepath.IsAbs(rel)]).
				WithPath(path))
			continue
		}

		abs := filepath.Join(b.Root, rel)
		data, err := os.ReadFile(abs)
		if err != nil {
			bag.Add(diagnostic.Errorf(diagnostic.CodeBundleEntryMissing,
				position.Pos{File: b.Entry},
				"%s: agent %q reads its instructions from %q, which the app does not carry",
				path, a.ID, rel).WithPath(path))
			continue
		}
		body := strings.TrimSpace(string(data))
		if engine != nil && body != "" {
			resolved, err := engine.ResolveStringIn(body, path)
			if err != nil {
				bag.Add(diagnostic.Errorf(diagnostic.CodeBundleBadStructure,
					position.Pos{File: b.Entry},
					"%s: agent %q instructions file %q: %v", path, a.ID, rel, err).WithPath(path))
				continue
			}
			body = resolved
		}
		if body == "" {
			bag.Add(diagnostic.Errorf(diagnostic.CodeBundleEntryMissing,
				position.Pos{File: b.Entry},
				"%s: agent %q reads its instructions from %q, which is empty",
				path, a.ID, rel).WithPath(path))
			continue
		}

		if strings.TrimSpace(a.SystemPrompt) != "" {
			bag.Add(diagnostic.Warningf(diagnostic.CodeDeprecatedField,
				position.Pos{File: b.Entry},
				"%s: agent %q has both a system_prompt and an instructions file; the file wins",
				path, a.ID).WithPath(path))
		}
		a.SystemPrompt = body
	}
}
