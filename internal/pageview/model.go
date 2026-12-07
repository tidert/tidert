// Package pageview turns a web page into the smallest description an agent can
// act on.
//
// It is deliberately the ONLY page model in the codebase: the browser module
// and the web module both build it, so a page never means two different things
// depending on which tool looked at it.
//
// The semantics are not ours. A node's role and name come from the ARIA
// specification and the accessible-name algorithm — the same rules a screen
// reader follows, computed by the browser itself when one is driving. That is
// what makes this work on sites nobody has ever opened: we do not guess what a
// control is, we ask the engine that already knows.
package pageview

// Role is the ARIA role of a node, normalised to the small set an agent can
// actually do something with. Anything outside it is dropped: a `generic` or a
// `presentation` node costs tokens and offers no action.
type Role string

const (
	RoleHeading  Role = "heading"
	RoleLink     Role = "link"
	RoleButton   Role = "button"
	RoleTextbox  Role = "textbox"
	RoleCombobox Role = "combobox"
	RoleCheckbox Role = "checkbox"
	RoleRadio    Role = "radio"
	RoleTab      Role = "tab"
	RoleMenuitem Role = "menuitem"
	RoleOption   Role = "option"
	RoleSlider   Role = "slider"
	RoleDialog   Role = "dialog"
	RoleAlert    Role = "alert"
	RoleText     Role = "text"
)

// Actionable reports whether an agent can send an action to this role. Used to
// decide what survives the budget first: a button the agent can press is worth
// more than a heading it can only read.
func (r Role) Actionable() bool {
	switch r {
	case RoleLink, RoleButton, RoleTextbox, RoleCombobox, RoleCheckbox,
		RoleRadio, RoleTab, RoleMenuitem, RoleOption, RoleSlider:
		return true
	}
	return false
}

// Zone is where on the page a node sits. Landmark roles, not our guesswork.
//
// It exists for one reason: on a real site most links are navigation and
// footer boilerplate, identical on every page. Knowing the zone is what lets
// the budget spend on the content and collapse the chrome to a count.
type Zone string

const (
	ZoneMain   Zone = "main"
	ZoneNav    Zone = "nav"
	ZoneAside  Zone = "aside"
	ZoneFooter Zone = "footer"
	ZoneDialog Zone = "dialog"
)

// State carries the properties that change what an agent should do next, and
// nothing else. `invalid` and its message are why a form was refused;
// `disabled` is why a click would do nothing; `expanded` is whether a menu is
// already open. Decoration (focused, hovered) is left out on purpose.
type State struct {
	Disabled bool   `json:"disabled,omitempty"`
	Required bool   `json:"required,omitempty"`
	Invalid  bool   `json:"invalid,omitempty"`
	Checked  bool   `json:"checked,omitempty"`
	Expanded *bool  `json:"expanded,omitempty"`
	Message  string `json:"message,omitempty"`
}

func (s State) empty() bool {
	return !s.Disabled && !s.Required && !s.Invalid && !s.Checked &&
		s.Expanded == nil && s.Message == ""
}

// Node is one thing on the page worth telling an agent about.
type Node struct {
	// Ref is how an action names this node later. When a browser drives the
	// page it is the CDP backend node id, which survives a re-render — the
	// property that stops an agent from having to re-read the whole page after
	// every click.
	Ref   string `json:"ref"`
	Role  Role   `json:"role"`
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	// URL is set for links, already made relative to the page when it points
	// at the same origin: on a page with sixty links the origin is sixty
	// repetitions of the same forty characters.
	URL     string `json:"url,omitempty"`
	Level   int    `json:"level,omitempty"` // headings only
	Zone    Zone   `json:"zone,omitempty"`
	State   State  `json:"state,omitzero"`
	Visible bool   `json:"-"` // in the viewport when observed
}

// Page is a whole observation.
type Page struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Nodes []Node `json:"nodes"`
	// Text is the readable content, kept apart from the nodes so a caller can
	// ask for the structure without paying for the prose, or the other way.
	Text string `json:"text,omitempty"`
	// Dropped counts what the budget removed, per zone, so the agent knows
	// something exists rather than concluding the page has no footer.
	Dropped map[Zone]int `json:"dropped,omitempty"`
}
