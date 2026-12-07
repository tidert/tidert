package preview

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

const (
	compactElements = 50
	compactText     = 1500
)

func rank(role string) int {
	switch role {
	case "field":
		return 0
	case "button":
		return 1
	case "link":
		return 2
	default:
		return 3
	}
}

func fingerprint(s Snapshot) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%t|%t|%d|", s.URL, s.Ready, s.Blank, len(s.Elements))
	for _, e := range s.Elements {
		fmt.Fprintf(h, "%s\x1f%s\x1f%s\x1e", e.Role, e.Text, e.Value)
	}
	fmt.Fprintf(h, "|%d|%s", len(s.Text), s.Viewport)
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// trimRequests keeps every request's one-line summary but prunes response
// bodies so a busy page can't flood the agent's context: failures keep their
// (capped) body always; successful calls keep a body only for the most recent
// `maxBodies`, older ones drop it. Returns a fresh slice — never mutates the
// store's snapshot.
func trimRequests(reqs []Request, maxBodies, bodyCap int) []Request {
	if len(reqs) == 0 {
		return reqs
	}
	out := make([]Request, len(reqs))
	copy(out, reqs)
	budget := maxBodies
	for i := len(out) - 1; i >= 0; i-- { // newest first
		if out[i].Body == "" {
			continue
		}
		keep := !out[i].Ok || budget > 0
		if !keep {
			out[i].Body = ""
			continue
		}
		if len(out[i].Body) > bodyCap {
			out[i].Body = out[i].Body[:bodyCap] + "…"
		}
		if out[i].Ok {
			budget--
		}
	}
	return out
}

func present(s Snapshot, unchanged, full, wantText bool) (Snapshot, string) {
	if full {
		if !wantText {
			s.Text = ""
		}
		return s, ""
	}

	if unchanged {
		n := len(s.Elements)
		s.Elements = nil
		s.Text = ""
		s.Storage = nil
		s.Requests = trimRequests(s.Requests, 4, 400)
		return s, fmt.Sprintf(
			"Screen unchanged since your last inspect (same route, same %d elements) — "+
				"the description above still applies and its refs still resolve. "+
				"Anything new is in the failures below. Pass full:true to see it all again.", n)
	}

	var note string
	if len(s.Elements) > compactElements {
		ordered := append([]Element(nil), s.Elements...)
		sort.SliceStable(ordered, func(i, j int) bool { return rank(ordered[i].Role) < rank(ordered[j].Role) })
		dropped := len(ordered) - compactElements
		s.Elements = ordered[:compactElements]
		note = fmt.Sprintf("Showing the %d elements you are most likely to act on; %d more (mostly headings and repeated rows) are hidden — pass full:true for the lot.",
			compactElements, dropped)
	}

	if !wantText {
		s.Text = ""
	} else if len(s.Text) > compactText {
		cut := strings.LastIndex(s.Text[:compactText], "\n")
		if cut < compactText/2 {
			cut = compactText
		}
		s.Text = s.Text[:cut] + "\n…"
		if note != "" {
			note += " "
		}
		note += "Text truncated — pass full:true to read the whole page."
	}
	s.Requests = trimRequests(s.Requests, 6, 500)
	return s, note
}
