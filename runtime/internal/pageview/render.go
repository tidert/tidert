package pageview

import (
	"sort"
	"strconv"
	"strings"
)

// Compact renders the page the way it is given to a model.
//
// Not JSON. A page of sixty links serialised as objects repeats `"role":`,
// `"name":`, `"url":`, `"ref":` sixty times each — several hundred tokens spent
// on punctuation that carries no information. One line per node says the same
// thing, and a model reads it without being taught a schema:
//
//	# Getting Started
//	[e73] textbox "Search" (required)
//	[e58] link "Reference" -> /docs/reference
//	nav: 24 more links
//
// Zones become section headers instead of a field repeated on every node, and
// links are relative because the origin is the same forty characters over and
// over.
func (p Page) Compact() string {
	var b strings.Builder
	if p.Title != "" {
		b.WriteString(p.Title)
		if p.URL != "" {
			b.WriteString(" — ")
			b.WriteString(p.URL)
		}
		b.WriteByte('\n')
	}

	// Main first: it is what the agent came for. Chrome zones follow, and are
	// usually collapsed to a count by the budget before reaching here.
	order := []Zone{ZoneDialog, ZoneMain, "", ZoneAside, ZoneNav, ZoneFooter}
	byZone := map[Zone][]Node{}
	for _, n := range p.Nodes {
		byZone[n.Zone] = append(byZone[n.Zone], n)
	}

	for _, z := range order {
		nodes := byZone[z]
		if len(nodes) == 0 {
			continue
		}
		if z != "" && z != ZoneMain {
			b.WriteByte('\n')
			b.WriteString(string(z))
			b.WriteString(":\n")
		} else if b.Len() > 0 {
			b.WriteByte('\n')
		}
		for _, n := range nodes {
			writeNode(&b, n)
		}
	}

	if len(p.Dropped) > 0 {
		zones := make([]string, 0, len(p.Dropped))
		for z := range p.Dropped {
			zones = append(zones, string(z))
		}
		sort.Strings(zones)
		b.WriteByte('\n')
		for _, z := range zones {
			b.WriteString(z)
			b.WriteString(": ")
			b.WriteString(strconv.Itoa(p.Dropped[Zone(z)]))
			b.WriteString(" more hidden by the budget\n")
		}
	}

	if p.Text != "" {
		b.WriteString("\n")
		b.WriteString(p.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

func writeNode(b *strings.Builder, n Node) {
	// A heading is structure, not a target: no ref, and markdown hashes a model
	// already reads without being told what they mean.
	if n.Role == RoleHeading {
		lvl := n.Level
		if lvl < 1 {
			lvl = 1
		}
		if lvl > 6 {
			lvl = 6
		}
		b.WriteString(strings.Repeat("#", lvl))
		b.WriteByte(' ')
		b.WriteString(n.Name)
		b.WriteByte('\n')
		return
	}
	if n.Role == RoleText {
		b.WriteString(n.Name)
		b.WriteByte('\n')
		return
	}

	b.WriteByte('[')
	b.WriteString(n.Ref)
	b.WriteString("] ")
	b.WriteString(string(n.Role))
	if n.Name != "" {
		b.WriteString(" \"")
		b.WriteString(n.Name)
		b.WriteByte('"')
	}
	if n.Value != "" {
		b.WriteString(" = \"")
		b.WriteString(n.Value)
		b.WriteByte('"')
	}
	if n.URL != "" {
		b.WriteString(" -> ")
		b.WriteString(n.URL)
	}
	if s := stateSuffix(n.State); s != "" {
		b.WriteByte(' ')
		b.WriteString(s)
	}
	b.WriteByte('\n')
}

func stateSuffix(s State) string {
	if s.empty() {
		return ""
	}
	parts := make([]string, 0, 5)
	if s.Disabled {
		parts = append(parts, "disabled")
	}
	if s.Required {
		parts = append(parts, "required")
	}
	if s.Checked {
		parts = append(parts, "checked")
	}
	if s.Expanded != nil {
		if *s.Expanded {
			parts = append(parts, "expanded")
		} else {
			parts = append(parts, "collapsed")
		}
	}
	if s.Invalid {
		if s.Message != "" {
			parts = append(parts, "invalid: "+s.Message)
		} else {
			parts = append(parts, "invalid")
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "(" + strings.Join(parts, ", ") + ")"
}
