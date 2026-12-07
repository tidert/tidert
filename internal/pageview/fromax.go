package pageview

import (
	"strconv"
	"strings"
)

// AXNode is one node of an accessibility tree, in the shape both sources can
// produce.
//
// Deliberately not the CDP type. Two very different places build this tree —
// the daemon's browser, through the DevTools protocol, and a visitor's own
// browser, which has no protocol and computes it in JavaScript before sending
// it over. A neutral struct is what lets one function serve both, and keeps
// this package free of any browser dependency.
type AXNode struct {
	ID       string   `json:"id"`
	ParentID string   `json:"parent,omitempty"`
	ChildIDs []string `json:"children,omitempty"`

	// DOMRef is how an action finds this node again. From a browser it is the
	// CDP backend node id, which survives a re-render — that stability is what
	// stops an agent from re-reading the whole page after every click.
	DOMRef string `json:"ref"`

	Role        string `json:"role"`
	Name        string `json:"name,omitempty"`
	Value       string `json:"value,omitempty"`
	Description string `json:"description,omitempty"`
	Ignored     bool   `json:"ignored,omitempty"`

	// Props are the accessibility properties, by their CDP names: disabled,
	// required, invalid, checked, expanded, level, url, errormessage…
	Props map[string]string `json:"props,omitempty"`
}

// FromAX builds a page model from an accessibility tree.
//
// This is the path that matters. FromHTML has to re-derive role and name from
// markup; here the browser has already done it, following the same
// specifications but with everything HTML parsing cannot see: shadow DOM, ARIA
// that contradicts the tags, names assembled from several elements, and the
// computed state of a control at this instant rather than its initial
// attribute.
func FromAX(nodes []AXNode, pageURL, title string) Page {
	byID := make(map[string]AXNode, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
	}

	// A node's zone is the nearest landmark above it. Walking up per node is
	// O(depth) each; the tree is small, and it avoids assuming the source
	// emitted parents before children.
	zoneOf := make(map[string]Zone, len(nodes))
	var zone func(id string, seen int) Zone
	zone = func(id string, seen int) Zone {
		if z, ok := zoneOf[id]; ok {
			return z
		}
		if seen > 64 { // a cycle in a tree we did not build
			return ""
		}
		n, ok := byID[id]
		if !ok {
			return ""
		}
		z := landmarkRole(n.Role)
		if z == "" && n.ParentID != "" {
			z = zone(n.ParentID, seen+1)
		}
		zoneOf[id] = z
		return z
	}

	p := Page{URL: pageURL, Title: title}
	for _, n := range nodes {
		if n.Ignored {
			continue
		}
		role, level := axRole(n.Role, n.Props)
		if role == "" {
			continue
		}
		name := clip(n.Name)
		value := clip(n.Value)
		if name == "" && value == "" && role != RoleHeading {
			continue
		}
		node := Node{
			Ref:   n.DOMRef,
			Role:  role,
			Name:  name,
			Value: value,
			Level: level,
			Zone:  zone(n.ID, 0),
			State: axState(n),
		}
		if role == RoleLink {
			node.URL = relativeTo(pageURL, n.Props["url"])
		}
		p.Nodes = append(p.Nodes, node)
	}
	return p
}

// axRole maps an accessibility role to the small set an agent can act on.
// Everything else — generic, presentation, the structural wrappers — is
// dropped: it costs tokens and offers nothing to do.
func axRole(role string, props map[string]string) (Role, int) {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "link":
		return RoleLink, 0
	case "button", "menuitembutton", "popupbutton", "togglebutton", "disclosuretriangle":
		return RoleButton, 0
	case "textbox", "searchbox", "textfield", "spinbutton":
		return RoleTextbox, 0
	case "combobox", "listbox", "popupmenu", "menulistpopup":
		return RoleCombobox, 0
	case "checkbox", "menuitemcheckbox", "switch":
		return RoleCheckbox, 0
	case "radio", "menuitemradio", "radiobutton":
		return RoleRadio, 0
	case "tab":
		return RoleTab, 0
	case "menuitem":
		return RoleMenuitem, 0
	case "option", "menulistoption":
		return RoleOption, 0
	case "slider":
		return RoleSlider, 0
	case "dialog", "alertdialog":
		return RoleDialog, 0
	case "alert", "status":
		return RoleAlert, 0
	case "heading":
		lvl, _ := strconv.Atoi(props["level"])
		return RoleHeading, lvl
	}
	return "", 0
}

func landmarkRole(role string) Zone {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "navigation", "banner":
		return ZoneNav
	case "main":
		return ZoneMain
	case "complementary":
		return ZoneAside
	case "contentinfo":
		return ZoneFooter
	case "dialog", "alertdialog":
		return ZoneDialog
	}
	return ""
}

func axState(n AXNode) State {
	p := n.Props
	s := State{
		Disabled: p["disabled"] == "true",
		Required: p["required"] == "true",
	}
	// `checked` is tri-state in the protocol: true, false, mixed.
	if v := p["checked"]; v == "true" || v == "mixed" {
		s.Checked = true
	}
	if v := p["selected"]; v == "true" {
		s.Checked = true
	}
	if v := p["invalid"]; v != "" && v != "false" {
		s.Invalid = true
	}
	if v := p["expanded"]; v == "true" || v == "false" {
		e := v == "true"
		s.Expanded = &e
	}
	// The description is where a browser puts the reason a field was refused,
	// which is the difference between an agent that retries blindly and one
	// that fixes the input.
	if s.Invalid && n.Description != "" {
		s.Message = clip(n.Description)
	}
	return s
}
