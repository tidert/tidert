package web

import (
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/pageview"
)

// paginationHints spots the two things a crawler needs to keep going: a link to
// the next page, and a control that loads more in place.
//
// Kept on the web module rather than in pageview: knowing what a page contains
// is one job, deciding how to walk a site is another, and only the crawler
// cares about the second.
func paginationHints(p pageview.Page) map[string]any {
	out := map[string]any{}
	for _, n := range p.Nodes {
		if n.Role != pageview.RoleLink || n.URL == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(n.Name)) {
		case "next", "suivant", "next page", "page suivante", "\u203a", "\u00bb":
			out["next_page"] = n.URL
		}
		if _, ok := out["next_page"]; ok {
			break
		}
	}
	for _, n := range p.Nodes {
		if n.Role != pageview.RoleButton {
			continue
		}
		lt := strings.ToLower(n.Name)
		if strings.Contains(lt, "load more") || strings.Contains(lt, "charger plus") ||
			strings.Contains(lt, "show more") || strings.Contains(lt, "voir plus") {
			out["has_more"] = true
			out["load_more_ref"] = n.Ref
			break
		}
	}
	return out
}
