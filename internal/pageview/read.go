package pageview

import (
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// DefaultReadBudget is what one read may cost, in bytes. Smaller than the page
// budget on purpose: a read is a zoom, and an agent that asks for a region and
// gets the whole site back has learnt nothing about how to ask again.
const DefaultReadBudget = 4000

// ReadHTML returns the prose under one node, or the page's main content when
// ref is empty.
//
// This is the other half of not saturating a context. The page model says what
// is on the page and what can be done with it; it deliberately carries no
// prose, because most of the time an agent needs to act, not to read. When it
// does need to read, it asks for one region — and pays for that region only.
func ReadHTML(root *html.Node, pageURL, ref string, budget int) string {
	if budget <= 0 {
		budget = DefaultReadBudget
	}
	target := findTarget(root, pageURL, ref)
	if target == nil {
		return ""
	}
	return clamp(prose(target), budget)
}

// findTarget resolves a ref back to its element by replaying the same walk that
// assigned it. The walk is deterministic, so the sequence is the same one
// FromHTML produced — no DOM is retained between the two calls.
func findTarget(root *html.Node, pageURL, ref string) *html.Node {
	if ref == "" {
		return mainLandmark(root)
	}
	b := &builder{refs: map[*html.Node]string{}, keep: map[string]*html.Node{}}
	if u := strings.TrimSpace(pageURL); u != "" {
		b.base = parseURL(u)
	}
	b.walk(root, "", false)
	return b.keep[ref]
}

// mainLandmark is where the content is when nobody asked for a region: the
// main landmark, or the body if the page never declared one.
func mainLandmark(root *html.Node) *html.Node {
	var found, body *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != nil {
			return
		}
		if n.Type == html.ElementNode {
			if n.DataAtom == atom.Body && body == nil {
				body = n
			}
			if n.DataAtom == atom.Main || strings.EqualFold(attr(n, "role"), "main") {
				found = n
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	if found != nil {
		return found
	}
	return body
}

// prose renders readable text, keeping the little structure that helps a reader
// and dropping everything that only helps a browser.
//
// Headings stay as markdown hashes and list items as dashes: a model already
// reads both, and they cost one character. Navigation and footers are skipped —
// they are the same on every page of a site and say nothing about this one.
func prose(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(c *html.Node) {
		switch c.Type {
		case html.TextNode:
			b.WriteString(c.Data)
			return
		case html.ElementNode:
			switch c.DataAtom {
			case atom.Script, atom.Style, atom.Noscript, atom.Svg,
				atom.Nav, atom.Footer, atom.Aside:
				return
			}
			if isHidden(c) {
				return
			}
			if lvl := headingLevel(c.DataAtom); lvl > 0 {
				b.WriteString("\n\n" + strings.Repeat("#", lvl) + " ")
			} else if c.DataAtom == atom.Li {
				b.WriteString("\n- ")
			} else if isBlock(c.DataAtom) {
				b.WriteString("\n")
			}
		}
		for k := c.FirstChild; k != nil; k = k.NextSibling {
			walk(k)
		}
	}
	walk(n)
	return tidyProse(b.String())
}

func headingLevel(a atom.Atom) int {
	switch a {
	case atom.H1:
		return 1
	case atom.H2:
		return 2
	case atom.H3:
		return 3
	case atom.H4:
		return 4
	case atom.H5:
		return 5
	case atom.H6:
		return 6
	}
	return 0
}

// ReadAX returns the prose under one node of an accessibility tree.
//
// The text lives in the leaves the page model drops on purpose — a StaticText
// node is something to read, never something to do.
func ReadAX(nodes []AXNode, id string, budget int) string {
	if budget <= 0 {
		budget = DefaultReadBudget
	}
	children := make(map[string][]AXNode, len(nodes))
	roots := make([]AXNode, 0, 4)
	for _, n := range nodes {
		if n.ParentID == "" {
			roots = append(roots, n)
		}
		children[n.ParentID] = append(children[n.ParentID], n)
	}

	var start []AXNode
	if id == "" {
		start = roots
	} else {
		for _, n := range nodes {
			if n.ID == id {
				start = []AXNode{n}
				break
			}
		}
	}

	var b strings.Builder
	seen := make(map[string]bool, len(nodes))
	var walk func(AXNode, int)
	walk = func(n AXNode, depth int) {
		if seen[n.ID] || depth > 64 {
			return
		}
		seen[n.ID] = true
		switch strings.ToLower(n.Role) {
		case "statictext", "text", "paragraph", "listitem":
			if n.Name != "" {
				b.WriteString(n.Name)
				b.WriteByte('\n')
			}
		case "heading":
			lvl, _ := strconv.Atoi(n.Props["level"])
			if lvl < 1 {
				lvl = 1
			}
			b.WriteString("\n" + strings.Repeat("#", lvl) + " " + n.Name + "\n")
		case "navigation", "banner", "contentinfo", "complementary":
			// Chrome on every page of the site; nothing about this one.
			return
		}
		for _, c := range children[n.ID] {
			walk(c, depth+1)
		}
	}
	for _, n := range start {
		walk(n, 0)
	}
	return clamp(tidyProse(b.String()), budget)
}

// clamp cuts to the budget and says so. Silence would let an agent answer from
// half a page while believing it read all of it.
func clamp(s string, budget int) string {
	if len(s) <= budget {
		return s
	}
	cut := budget
	// Prefer a paragraph edge, then any space, so the text does not stop
	// mid-word.
	if i := strings.LastIndex(s[:cut], "\n"); i > budget/2 {
		cut = i
	} else if i := strings.LastIndex(s[:cut], " "); i > budget/2 {
		cut = i
	}
	rest := len(s) - cut
	return s[:cut] + "\n\n… " + strconv.Itoa(rest) + " more characters — read again from here to continue\n"
}

func tidyProse(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, l := range lines {
		l = strings.TrimSpace(strings.Join(strings.Fields(l), " "))
		if l == "" {
			blank++
			if blank > 1 || len(out) == 0 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
