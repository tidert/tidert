package pageview

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// Verb is what an agent can do to a page.
//
// One vocabulary, whichever browser is at the other end. The daemon's browser
// and a visitor's own page execute these differently, but an agent that learnt
// them for one has learnt them for both — which is what stops the embedded case
// from becoming a second product with a second set of instructions.
type Verb string

const (
	Click  Verb = "click"
	Type   Verb = "type"
	Press  Verb = "press"
	Select Verb = "select"
	Check  Verb = "check"
	Hover  Verb = "hover"
	Scroll Verb = "scroll"
	Wait   Verb = "wait"
	Upload Verb = "upload"
)

// Action is one step. Fields that do not apply to the verb are ignored rather
// than rejected: a model that adds a stray field should not lose its turn over
// it.
type Action struct {
	Do   Verb   `json:"do"`
	Ref  string `json:"ref,omitempty"`
	Text string `json:"text,omitempty"` // type: what to enter; select: the option's visible label
	Key  string `json:"key,omitempty"`  // press
	To   string `json:"to,omitempty"`   // scroll: top | bottom | a ref
	Ms   int    `json:"ms,omitempty"`   // wait: how long
	For  string `json:"for,omitempty"`  // wait: "networkidle", or a CSS selector
	Path string `json:"path,omitempty"` // upload
	// Clear empties a field before typing. Without it, typing into a filled
	// input appends, and an agent that meant to replace a value silently
	// doubles it.
	Clear bool `json:"clear,omitempty"`
}

// Actions is a list of steps, read the way models actually send it: the list,
// the list encoded as a string, or a single step without the brackets.
type Actions []Action

func (a *Actions) UnmarshalJSON(b []byte) error { return a.decode(b, 0) }

func (a *Actions) decode(b []byte, depth int) error {
	t := bytes.TrimSpace(b)
	if len(t) == 0 || string(t) == "null" {
		*a = nil
		return nil
	}
	switch t[0] {
	case '[':
		var list []Action
		if err := json.Unmarshal(t, &list); err != nil {
			return badActions
		}
		*a = list
		return nil
	case '{':
		var one Action
		if err := json.Unmarshal(t, &one); err != nil {
			return badActions
		}
		*a = Actions{one}
		return nil
	case '"':
		if depth >= 3 {
			return badActions
		}
		var s string
		if err := json.Unmarshal(t, &s); err != nil {
			return badActions
		}
		return a.decode([]byte(s), depth+1)
	}
	return badActions
}

var badActions = errors.New(
	`actions must be the list of steps itself, not text describing it — ` +
		`[{"do":"click","ref":"e12"}], or [{"do":"type","ref":"e3","text":"hello"}]`)

// Validate rejects an action the engine could not carry out, with the message
// that tells the model how to fix it rather than that it failed.
func (a Action) Validate() error {
	switch a.Do {
	case Click, Hover:
		if a.Ref == "" {
			return fmt.Errorf("%s needs a ref from the page model, e.g. {do:%q, ref:\"e12\"}", a.Do, a.Do)
		}
	case Type:
		if a.Ref == "" {
			return fmt.Errorf("type needs the ref of the field to fill")
		}
		if a.Text == "" && !a.Clear {
			return fmt.Errorf("type needs text, or clear:true to empty the field")
		}
	case Select:
		if a.Ref == "" || a.Text == "" {
			return fmt.Errorf("select needs a ref and the option's visible label, e.g. {do:\"select\", ref:\"e7\", text:\"France\"}")
		}
	case Check:
		if a.Ref == "" {
			return fmt.Errorf("check needs the ref of the checkbox or radio")
		}
	case Press:
		if a.Key == "" {
			return fmt.Errorf("press needs a key, e.g. enter, tab, escape")
		}
	case Upload:
		if a.Ref == "" || a.Path == "" {
			return fmt.Errorf("upload needs a ref and a path in the session workspace")
		}
	case Scroll:
		if a.To == "" {
			return fmt.Errorf("scroll needs to: top, bottom, or a ref")
		}
	case Wait:
		if a.Ms <= 0 && a.Ref == "" && a.For == "" {
			return fmt.Errorf("wait needs ms, a ref, or for:\"networkidle\" / a CSS selector")
		}
	case "":
		return fmt.Errorf("every action needs a `do`: click, type, press, select, check, hover, scroll, wait or upload")
	default:
		return fmt.Errorf("unknown action %q — use click, type, press, select, check, hover, scroll, wait or upload", a.Do)
	}
	return nil
}

// Describe puts an action in words, for the moment a human is asked to approve
// it. "click e42" tells a person nothing; the name does.
func (a Action) Describe(p Page) string {
	name := a.Ref
	for _, n := range p.Nodes {
		if n.Ref == a.Ref {
			if n.Name != "" {
				name = fmt.Sprintf("%s %q", n.Role, n.Name)
			}
			break
		}
	}
	switch a.Do {
	case Click:
		return "click " + name
	case Type:
		if a.Clear && a.Text == "" {
			return "clear " + name
		}
		return fmt.Sprintf("type %q into %s", a.Text, name)
	case Select:
		return fmt.Sprintf("choose %q in %s", a.Text, name)
	case Check:
		return "tick " + name
	case Press:
		return "press " + a.Key
	case Hover:
		return "hover " + name
	case Scroll:
		return "scroll to " + a.To
	case Wait:
		if a.Ref != "" {
			return "wait for " + name
		}
		if a.For != "" {
			return "wait for " + a.For
		}
		return fmt.Sprintf("wait %dms", a.Ms)
	case Upload:
		return fmt.Sprintf("upload %s to %s", a.Path, name)
	}
	return string(a.Do)
}

// ValidatePlan checks a whole sequence and reports the first thing wrong with
// it, prefixed by its position so a model can fix that step rather than resend
// everything.
func ValidatePlan(actions []Action) error {
	if len(actions) == 0 {
		return fmt.Errorf("no actions given")
	}
	for i, a := range actions {
		if err := a.Validate(); err != nil {
			return fmt.Errorf("action %d: %w", i+1, err)
		}
	}
	return nil
}
