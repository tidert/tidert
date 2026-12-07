package pageview

import "strings"

// DefaultBudget is what one observation may cost, in bytes of compact output.
// Roughly a quarter of that in tokens. Chosen so a ten-step interaction stays
// well inside a working context instead of eating it on page three.
const DefaultBudget = 6000

// Fit trims the page to a budget, keeping what an agent can act on and
// collapsing what it can only scroll past.
//
// The order is not cosmetic. A modal blocks every other control on the page, so
// it goes first or the agent tries to click through it. Then what is
// actionable in the content, then the structure that lets it navigate, then the
// chrome — nav and footer are the same on every page of a site and are the
// single biggest source of waste in the current model.
//
// What is cut is counted, never silently dropped: an agent that sees
// "footer: 18 more hidden" knows to ask; one that sees nothing concludes the
// page has no footer and stops looking.
func (p Page) Fit(budget int) Page {
	if budget <= 0 {
		budget = DefaultBudget
	}
	out := p
	out.Nodes = nil
	out.Dropped = nil

	nodes := dedupe(p.Nodes)

	// Cheapest possible ranking: a stable bucket per node, then first-come
	// inside a bucket so the page keeps its reading order.
	buckets := make([][]Node, 7)
	for _, n := range nodes {
		buckets[rank(n)] = append(buckets[rank(n)], n)
	}

	used := len(p.Title) + len(p.URL) + 8
	dropped := map[Zone]int{}
	for _, bucket := range buckets {
		for _, n := range bucket {
			cost := nodeCost(n)
			if used+cost > budget {
				dropped[n.Zone]++
				continue
			}
			used += cost
			out.Nodes = append(out.Nodes, n)
		}
	}
	if len(dropped) > 0 {
		out.Dropped = dropped
	}
	// Reading order, not bucket order: an agent reasons about a page top to
	// bottom, and the buckets only decide what survives.
	sortByOriginal(out.Nodes, nodes)
	return out
}

func rank(n Node) int {
	switch {
	case n.Zone == ZoneDialog:
		return 0
	case n.Role == RoleAlert:
		return 1
	case n.Zone == ZoneMain && n.Role.Actionable():
		return 2
	case n.Role == RoleHeading:
		return 3
	case n.Zone == ZoneMain:
		return 4
	case n.Role.Actionable():
		return 5
	default:
		return 6
	}
}

// nodeCost approximates the compact line this node will render to. Cheaper and
// steadier than rendering each candidate twice.
func nodeCost(n Node) int {
	c := len(n.Name) + len(n.Value) + len(n.URL) + len(n.Ref) + len(n.Role) + 8
	if !n.State.empty() {
		c += 16
	}
	return c
}

// dedupe drops repeats and nodes an agent could not name.
//
// A control with neither name nor value cannot be referred to in an
// instruction, cannot be reasoned about, and would only teach the model that
// the page is full of anonymous boxes.
func dedupe(in []Node) []Node {
	// Two links to the same place are one choice, however differently they are
	// worded. Sites routinely ship both a visible label and a longer spelled-out
	// one for assistive tech ("Direct link to X", "Read more about X"); listing
	// both doubles the link budget and offers the agent a decision that does not
	// exist. Where they collide, the shorter name is kept — it is the label, the
	// long one is the description of it.
	best := map[string]string{}
	for _, n := range in {
		if n.Role != RoleLink || n.URL == "" {
			continue
		}
		if cur, ok := best[n.URL]; !ok || len(n.Name) < len(cur) {
			best[n.URL] = n.Name
		}
	}

	seen := make(map[string]bool, len(in))
	out := make([]Node, 0, len(in))
	for _, n := range in {
		if strings.TrimSpace(n.Name) == "" && n.Value == "" && n.Role != RoleHeading {
			continue
		}
		if n.Role == RoleLink && n.URL != "" {
			if best[n.URL] != n.Name {
				continue
			}
			if seen["url\x00"+n.URL] {
				continue
			}
			seen["url\x00"+n.URL] = true
			out = append(out, n)
			continue
		}
		k := string(n.Role) + "\x00" + n.Name + "\x00" + n.URL + "\x00" + n.Value
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, n)
	}
	return out
}

func sortByOriginal(sel []Node, original []Node) {
	pos := make(map[string]int, len(original))
	for i, n := range original {
		if _, ok := pos[n.Ref]; !ok {
			pos[n.Ref] = i
		}
	}
	// Insertion sort: the selection is small and already nearly ordered.
	for i := 1; i < len(sel); i++ {
		for j := i; j > 0 && pos[sel[j].Ref] < pos[sel[j-1].Ref]; j-- {
			sel[j], sel[j-1] = sel[j-1], sel[j]
		}
	}
}
