package validate

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/parse"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

var expressionRoots = map[string]struct{}{
	"event": {}, "events": {}, "payload": {},
	"caller": {}, "client": {}, "user": {},
	"state": {}, "session": {}, "context": {}, "ctx": {},
	"message": {}, "msg": {}, "messages": {},
	"turn": {}, "turns": {},
	"result": {}, "results": {}, "output": {}, "outputs": {},
	"params": {}, "param": {}, "input": {},
	"tool": {}, "tools": {},
	"agent": {}, "agents": {},
	"workspace": {}, "ws": {},
	"steps": {}, "step": {}, "field": {},
	"previous": {}, "true": {}, "false": {}, "null": {}, "nil": {},
	"approvals": {}, "tasks": {}, "error": {},
}

func CheckExpressions(file string, doc *yaml.Node, def *schema.AppDefinition, bag *diagnostic.Bag) {
	for i, h := range def.RuntimeHooksOrNil() {
		checkHookExpr(file, doc, h, fmt.Sprintf("runtime.hooks.%d.condition", i), "", bag)
	}
	for i, a := range def.Agents {
		for j, h := range a.Hooks {
			checkHookExpr(file, doc, h, fmt.Sprintf("agents.%d.hooks.%d.condition", i, j), "", bag)
		}
	}
	if def.Flow != nil {
		nodeIDs := make(map[string]struct{}, len(def.Flow.Nodes))
		for _, n := range def.Flow.Nodes {
			if n.ID != "" {
				nodeIDs[strings.ToLower(n.ID)] = struct{}{}
			}
		}
		for i, n := range def.Flow.Nodes {
			lookup := fmt.Sprintf("flow.nodes.%d", i)
			logical := lookup
			if n.ID != "" {
				logical = "flow.nodes." + n.ID
			}
			for j, r := range n.Routes {
				if r.When != "" {
					checkExprStringWith(file, doc, r.When,
						fmt.Sprintf("%s.routes.%d.when", lookup, j),
						fmt.Sprintf("%s.routes.%d.when", logical, j),
						n.ID, bag, nodeIDs)
				}
			}
			if n.Expr != "" {
				checkExprStringWith(file, doc, n.Expr,
					lookup+".expr", logical+".expr", n.ID, bag, nodeIDs)
			}
		}
	}
}

func checkHookExpr(file string, doc *yaml.Node, h schema.Hook, path, nodeID string, bag *diagnostic.Bag) {
	if h.Condition.Type != "expr" {
		return
	}
	raw, _ := h.Condition.Params["expression"].(string)
	if raw == "" {
		return
	}
	p := path + ".expression"
	checkExprStringWith(file, doc, raw, p, p, nodeID, bag, nil)
}

func checkExprStringWith(
	file string,
	doc *yaml.Node,
	s, lookupPath, logicalPath, nodeID string,
	bag *diagnostic.Bag,
	extraRoots map[string]struct{},
) {
	pos := parse.LookupPos(file, doc, lookupPath)
	add := func(code diagnostic.Code, format string, args ...any) {
		d := diagnostic.Errorf(code, pos, format, args...).WithPath(logicalPath)
		if nodeID != "" {
			d = d.WithNodeID(nodeID)
		}
		bag.Add(d)
	}
	if err := balanced(s); err != nil {
		add(diagnostic.CodeBadPlaceholderSyntax, "%s", err.Error())
		return
	}
	for _, root := range leadingRefs(s) {
		if _, ok := expressionRoots[root]; ok {
			continue
		}
		if _, ok := extraRoots[root]; ok {
			continue
		}
		switch root {
		case "and", "or", "not", "in", "is":
			continue
		}
		add(diagnostic.CodeUnknownNamespace, "unknown expression root %q", root)
	}
}

func balanced(s string) error {
	stack := []byte{}
	inStr := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == inStr {
				inStr = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			inStr = c
		case '(', '[', '{':
			stack = append(stack, c)
		case ')', ']', '}':
			if len(stack) == 0 {
				return fmt.Errorf("unmatched %q", string(c))
			}
			open := stack[len(stack)-1]
			if !matches(open, c) {
				return fmt.Errorf("mismatched %q with %q", string(open), string(c))
			}
			stack = stack[:len(stack)-1]
		}
	}
	if inStr != 0 {
		return fmt.Errorf("unterminated string")
	}
	if len(stack) > 0 {
		return fmt.Errorf("unclosed %q", string(stack[len(stack)-1]))
	}
	return nil
}

func matches(open, close byte) bool {
	switch open {
	case '(':
		return close == ')'
	case '[':
		return close == ']'
	case '{':
		return close == '}'
	}
	return false
}

func leadingRefs(s string) []string {
	out := []string{}
	inStr := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == inStr {
				inStr = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inStr = c
			continue
		}
		if !isIdentStart(c) {
			continue
		}
		j := i
		for j < len(s) && (isIdentStart(s[j]) || (s[j] >= '0' && s[j] <= '9') || s[j] == '_') {
			j++
		}
		ident := s[i:j]
		i = j - 1
		if j < len(s) && s[j] == '.' {
			out = append(out, strings.ToLower(ident))
		}
	}
	return out
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}
