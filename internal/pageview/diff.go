package pageview

import "strings"

// Change is what happened to a page between two observations.
type Change struct {
	// Navigated is set when the two observations are not the same page at all.
	// A diff would then be noise: everything appears removed and everything
	// added, which is longer than the page and says less.
	Navigated bool
	Added     []Node
	Removed   []Node
	Updated   []Update
}

// Update is one node that stayed but changed. Only the fields that moved are
// filled, so an agent reads the consequence of its action and not the node.
type Update struct {
	Node   Node
	Was    string // former value, when the value moved
	Fields []string
}

// Diff reports what an action did to the page.
//
// This is the single largest saving in a multi-step interaction. Re-reading the
// page after every click costs its full model each time — ten steps, ten pages,
// and the context is gone before the task is. What an agent actually needs
// after clicking is the consequence: the button that appeared, the error that
// showed up, the field that got filled.
//
// It falls back to the whole page in the one case where a diff is worse than
// useless: when the page changed underneath.
func Diff(before, after Page) Change {
	if before.URL != after.URL {
		return Change{Navigated: true}
	}

	prev := make(map[string]Node, len(before.Nodes))
	for _, n := range before.Nodes {
		prev[n.Ref] = n
	}
	seen := make(map[string]bool, len(after.Nodes))

	var c Change
	for _, n := range after.Nodes {
		seen[n.Ref] = true
		old, existed := prev[n.Ref]
		if !existed {
			c.Added = append(c.Added, n)
			continue
		}
		if f := changedFields(old, n); len(f) > 0 {
			c.Updated = append(c.Updated, Update{Node: n, Was: old.Value, Fields: f})
		}
	}
	for _, n := range before.Nodes {
		if !seen[n.Ref] {
			c.Removed = append(c.Removed, n)
		}
	}
	return c
}

func changedFields(a, b Node) []string {
	var f []string
	if a.Name != b.Name {
		f = append(f, "name")
	}
	if a.Value != b.Value {
		f = append(f, "value")
	}
	if a.URL != b.URL {
		f = append(f, "url")
	}
	if a.State != b.State {
		f = append(f, "state")
	}
	return f
}

// Empty reports an action that changed nothing on the page.
//
// Worth saying out loud rather than returning a blank: an agent told "nothing
// changed" knows its click missed, or that the page has not settled yet. An
// agent shown an empty result assumes success and moves on.
func (c Change) Empty() bool {
	return !c.Navigated && len(c.Added) == 0 && len(c.Removed) == 0 && len(c.Updated) == 0
}

// Compact renders the change the way the page itself is rendered — one line per
// entry, prefixed by what happened to it.
func (c Change) Compact() string {
	if c.Navigated {
		return "the page changed — full model follows\n"
	}
	if c.Empty() {
		return "nothing changed on the page\n"
	}
	var b strings.Builder
	for _, n := range c.Added {
		b.WriteString("+ ")
		writeNode(&b, n)
	}
	for _, u := range c.Updated {
		b.WriteString("~ ")
		writeNode(&b, u.Node)
		if len(u.Fields) == 1 && u.Fields[0] == "value" && u.Was != "" {
			b.WriteString("   (was \"")
			b.WriteString(u.Was)
			b.WriteString("\")\n")
		}
	}
	for _, n := range c.Removed {
		b.WriteString("- ")
		writeNode(&b, n)
	}
	return b.String()
}
