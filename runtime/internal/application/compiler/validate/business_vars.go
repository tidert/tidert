package validate

import (
	"regexp"
	"sort"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/position"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

var businessVarRe = regexp.MustCompile(`\{\{\s*(#if\s+)?(company|agent)\.(\w+)\s*(\|\s*default)?`)

var builtinAgentVars = map[string]bool{"id": true, "role": true, "name": true, "handle": true, "title": true, "bio": true, "mission": true, "brief": true}

func CheckBusinessVariables(def *schema.AppDefinition, bag *diagnostic.Bag) {
	if def == nil {
		return
	}
	agentVars, companyVars := map[string]bool{}, map[string]bool{}
	if def.App.Identity != nil {
		for _, q := range def.App.Identity.JobSheet {
			if q.Shared {
				companyVars[q.ID] = true
			} else {
				agentVars[q.ID] = true
			}
		}
	}
	texts := map[string]string{}
	for i := range def.Agents {
		a := &def.Agents[i]
		texts["agents."+a.ID+".system_prompt"] = a.SystemPrompt
		if a.Context != nil {
			for j, s := range a.Context.Sections {
				texts["agents."+a.ID+".context.sections["+itoa(j)+"]"] = s.Text + "\n" + s.Template
			}
		}
	}
	if def.Context != nil {
		for j, s := range def.Context.Sections {
			texts["context.sections["+itoa(j)+"]"] = s.Text + "\n" + s.Template
		}
	}
	paths := make([]string, 0, len(texts))
	for p := range texts {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, path := range paths {
		seen := map[string]bool{}
		for _, m := range businessVarRe.FindAllStringSubmatch(texts[path], -1) {
			if m[1] != "" || m[4] != "" {
				continue
			}
			ns, key := m[2], m[3]
			ref := ns + "." + key
			if seen[ref] {
				continue
			}
			seen[ref] = true
			switch {
			case ns == "agent" && (builtinAgentVars[key] || agentVars[key]):
			case ns == "company" && companyVars[key]:
			case ns == "agent":
				bag.Add(diagnostic.Warningf(diagnostic.CodeUndeclaredVariable, position.Pos{File: path},
					"%s uses {{%s}}, which no job_sheet question declares: its line is dropped for every owner until you add a question with id %q (or give the placeholder a default)", path, ref, key))
			default:
				bag.Add(diagnostic.Warningf(diagnostic.CodeUndeclaredVariable, position.Pos{File: path},
					"%s uses {{%s}}, which this agent never asks: add a job_sheet question with id %q and shared: true, or give the placeholder a default", path, ref, key))
			}
		}
	}
}
