package server

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

// agentGuard is the owner's standing rules for one agent, enforced by the
// engine before any tool runs, whatever the agent's prompt says.
type agentGuard struct {
	// Approve: tools this agent may only run after the owner's yes.
	Approve []string `json:"approve,omitempty"`
	// Deny: tools this agent never runs.
	Deny []string `json:"deny,omitempty"`
	// Limits: for a tool, the only values a parameter may take (recipients,
	// domains). Anything else is refused.
	Limits []guardLimit `json:"limits,omitempty"`
	// Only: when set, the only outside systems this agent may reach — whole
	// connectors ("notion", "google_drive") or tools; every other connected
	// account, the web and HTTP are out of its reach. Its own work tools
	// (tasks, memory, questions to the owner) are never affected.
	Only []string `json:"only,omitempty"`
	// When: the owner's yes only in some cases — an amount over a threshold,
	// a recipient outside the company. Below that, the agent acts alone.
	When []guardWhen `json:"when,omitempty"`
}

type guardWhen struct {
	Tool  string `json:"tool"`
	Param string `json:"param"`
	// Op: gt, gte, lt, lte (numbers), eq, neq, contains (text), in, not_in (a list
	// of values, emails or "@domain").
	Op    string `json:"op"`
	Value any    `json:"value"`
}

var guardWhenOps = map[string]bool{"gt": true, "gte": true, "lt": true, "lte": true, "eq": true, "neq": true, "contains": true, "in": true, "not_in": true}

var firstNumber = regexp.MustCompile(`-?\d+(?:[.,]\d+)?`)

// guardNumber reads an amount as an agent writes it: 500, "500", "1 250,50 €".
func guardNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		s := strings.ReplaceAll(strings.ReplaceAll(x, " ", ""), " ", "")
		if strings.Count(s, ",") == 1 && !strings.Contains(s, ".") {
			s = strings.Replace(s, ",", ".", 1)
		} else {
			s = strings.ReplaceAll(s, ",", "")
		}
		m := firstNumber.FindString(s)
		if m == "" {
			return 0, false
		}
		var f float64
		_, err := fmt.Sscan(m, &f)
		return f, err == nil
	}
	return 0, false
}

// paramAt reads a parameter by name, or by a dotted path into an object
// ("invoice.total").
func paramAt(args map[string]any, name string) (any, bool) {
	var cur any = args
	for _, part := range strings.Split(name, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[part]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func (w guardWhen) holds(args map[string]any) bool {
	v, ok := paramAt(args, w.Param)
	if !ok || v == nil {
		return false
	}
	switch w.Op {
	case "gt", "gte", "lt", "lte":
		got, ok1 := guardNumber(v)
		limit, ok2 := guardNumber(w.Value)
		if !ok1 || !ok2 {
			// An amount the engine cannot read is not trusted: ask.
			return true
		}
		switch w.Op {
		case "gt":
			return got > limit
		case "gte":
			return got >= limit
		case "lt":
			return got < limit
		}
		return got <= limit
	case "eq", "neq":
		same := strings.EqualFold(strings.TrimSpace(fmt.Sprint(v)), strings.TrimSpace(fmt.Sprint(w.Value)))
		return same == (w.Op == "eq")
	case "contains":
		return strings.Contains(strings.ToLower(fmt.Sprint(v)), strings.ToLower(fmt.Sprint(w.Value)))
	case "in", "not_in":
		var list []string
		switch x := w.Value.(type) {
		case []any:
			for _, e := range x {
				list = append(list, fmt.Sprint(e))
			}
		case []string:
			list = x
		default:
			list = []string{fmt.Sprint(x)}
		}
		values := paramValues(v)
		if len(values) == 0 {
			return w.Op == "not_in"
		}
		for _, val := range values {
			in := valueAllowed(val, list)
			if w.Op == "not_in" && !in {
				return true
			}
			if w.Op == "in" && in {
				return true
			}
		}
	}
	return false
}

// outsideModules reach systems beyond the workspace: what `only` scopes.
var outsideModules = map[string]bool{"connector": true, "social": true, "web": true, "http": true, "mcp": true, "browser": true}

// onlyAllows tells whether an `only` entry admits a call: the tool itself, its
// module ("web") or, for a connected account, the connector it belongs to
// ("notion" admits notion.query_database and notion_create_page).
func onlyAllows(entry, module, action string) bool {
	if toolMatches(entry, module, action) {
		return true
	}
	e := strings.ToLower(strings.TrimSpace(entry))
	act := strings.ToLower(action)
	return e != "" && module == "connector" && (strings.HasPrefix(act, e+".") || strings.HasPrefix(act, e+"_"))
}

type guardLimit struct {
	Tool  string   `json:"tool"`
	Param string   `json:"param"`
	Allow []string `json:"allow"`
}

func parseGuard(raw string) (agentGuard, bool) {
	var g agentGuard
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &g) != nil {
		return g, false
	}
	return g, len(g.Approve)+len(g.Deny)+len(g.Limits)+len(g.Only)+len(g.When) > 0
}

// toolMatches compares a pattern to a call: "connector.gmail_send_email",
// "gmail_send_email", "connector" (a whole module) or a glob ("*send*").
func toolMatches(pattern, module, action string) bool {
	p := strings.ToLower(strings.TrimSpace(pattern))
	if p == "" {
		return false
	}
	full := strings.ToLower(module + "." + action)
	act := strings.ToLower(action)
	if p == full || p == act || p == strings.ToLower(module) {
		return true
	}
	for _, cand := range []string{full, act} {
		if ok, _ := path.Match(p, cand); ok {
			return true
		}
	}
	return false
}

var emailInText = regexp.MustCompile(`[^\s<>"',;:]+@[^\s<>"',;:]+`)

// paramValues are the values a limit checks: the email addresses in a
// recipient field ("Ana <ana@x.com>, bob@y.com"), else the field itself.
func paramValues(v any) []string {
	var out []string
	add := func(s string) {
		if found := emailInText.FindAllString(s, -1); len(found) > 0 {
			for _, e := range found {
				out = append(out, strings.ToLower(e))
			}
			return
		}
		if p := strings.ToLower(strings.TrimSpace(s)); p != "" {
			out = append(out, p)
		}
	}
	switch x := v.(type) {
	case string:
		add(x)
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				add(s)
			} else if m, ok := e.(map[string]any); ok {
				if s, ok := m["email"].(string); ok {
					add(s)
				}
			}
		}
	case []string:
		for _, s := range x {
			add(s)
		}
	}
	return out
}

func valueAllowed(v string, allow []string) bool {
	for _, a := range allow {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == "" {
			continue
		}
		if v == a || (strings.HasPrefix(a, "@") && strings.HasSuffix(v, a)) {
			return true
		}
	}
	return false
}

func (g agentGuard) verdict(module, action string, args map[string]any) (string, string) {
	for _, p := range g.Deny {
		if toolMatches(p, module, action) {
			return "deny", fmt.Sprintf("%s is not allowed for this agent", action)
		}
	}
	if len(g.Only) > 0 && outsideModules[strings.ToLower(module)] {
		allowed := false
		for _, e := range g.Only {
			allowed = allowed || onlyAllows(e, strings.ToLower(module), action)
		}
		if !allowed {
			return "deny", fmt.Sprintf("%s is outside what this agent may reach (%s)", action, strings.Join(g.Only, ", "))
		}
	}
	for _, l := range g.Limits {
		if !toolMatches(l.Tool, module, action) || l.Param == "" {
			continue
		}
		for _, v := range paramValues(args[l.Param]) {
			if !valueAllowed(v, l.Allow) {
				return "deny", fmt.Sprintf("%s %q is not allowed for this agent (only %s)", l.Param, v, strings.Join(l.Allow, ", "))
			}
		}
	}
	for _, p := range g.Approve {
		if toolMatches(p, module, action) {
			return "approve", fmt.Sprintf("the owner reviews every %s by this agent", action)
		}
	}
	for _, w := range g.When {
		if toolMatches(w.Tool, module, action) && w.holds(args) {
			return "approve", fmt.Sprintf("the owner reviews this %s: %s %s %v", action, w.Param, w.Op, w.Value)
		}
	}
	return "", ""
}

type cachedGuard struct {
	g        agentGuard
	ok       bool
	customer bool
	extra    []sessionVerdict
	at       time.Time
}

var (
	guardCache    sync.Map
	guardCacheTTL = 15 * time.Second
)

// customerReach is what an agent may touch while a customer talks to it: its
// selling and answering tools, the team's boards and tasks, and a calendar to
// book a slot. The owner's mailbox, files, shell and the open web stay out of
// reach of a stranger's message, whatever it asks.
var customerClosed = map[string]bool{"bash": true, "filesystem": true, "web": true, "http": true, "browser": true, "mcp": true, "agent_spawn": true, "social": true, "connector": true}

func customerVerdict(module, action string) (string, string) {
	m := strings.ToLower(module)
	if !customerClosed[m] && !strings.HasPrefix(m, "mcp_") {
		return "", ""
	}
	if m == "connector" && strings.Contains(strings.ToLower(action), "calendar") {
		return "", ""
	}
	return "deny", fmt.Sprintf("%s is not used while talking with a customer", action)
}

// identityGuard is the engine's IdentityGuard: the rules of the agent the
// session runs as, if the owner set any, and the closed reach of a customer
// conversation.
func (d *Daemon) identityGuard(sessionID, module, action string, args map[string]any) (string, string) {
	if c, ok := guardCache.Load(sessionID); ok {
		if cg := c.(cachedGuard); time.Since(cg.at) < guardCacheTTL {
			return cg.verdict(module, action, args)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var cg cachedGuard
	if id, _ := d.sessionAgent(ctx, sessionID); id != nil {
		cg.g, cg.ok = parseGuard(id.Guard)
	}
	root := sessionID
	if r, _, isSub := sessionstore.SubAgentSession(sessionID); isSub {
		root = r
	}
	cg.customer = d.gdb != nil && d.customerOwner(ctx, root) != ""
	cg.extra = sessionVerdictsFor(root)
	cg.at = time.Now()
	guardCache.Store(sessionID, cg)
	return cg.verdict(module, action, args)
}

func (cg cachedGuard) verdict(module, action string, args map[string]any) (string, string) {
	for _, verdict := range cg.extra {
		if v, why := verdict(module, action); v != "" {
			return v, why
		}
	}
	if cg.customer {
		if v, why := customerVerdict(module, action); v != "" {
			return v, why
		}
	}
	if !cg.ok {
		return "", ""
	}
	return cg.g.verdict(module, action, args)
}
