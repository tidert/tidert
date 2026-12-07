package pageview

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

func parse(t *testing.T, body string) Page {
	t.Helper()
	root, err := html.Parse(strings.NewReader("<html><body>" + body + "</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	return FromHTML(root, "https://site.example/a/b")
}

func find(p Page, role Role, name string) (Node, bool) {
	for _, n := range p.Nodes {
		if n.Role == role && n.Name == name {
			return n, true
		}
	}
	return Node{}, false
}

// ── Accessible name: the order is the specification's, not ours ─────────────

func TestNameFollowsSpecOrder(t *testing.T) {
	cases := []struct {
		what, html, want string
	}{
		{
			"aria-labelledby wins over everything",
			`<span id="l">From labelledby</span>
			 <button aria-labelledby="l" aria-label="From label" title="From title">Contents</button>`,
			"From labelledby",
		},
		{
			"aria-label wins over contents and title",
			`<button aria-label="From label" title="From title">Contents</button>`,
			"From label",
		},
		{
			"contents name a button",
			`<button title="From title">Contents</button>`,
			"Contents",
		},
		{
			"title is the fallback when nothing else names it",
			`<input type="text" title="From title">`,
			"From title",
		},
		{
			"placeholder is the last resort",
			`<input type="text" placeholder="From placeholder">`,
			"From placeholder",
		},
		{
			"labelledby may join several elements",
			`<span id="a">Card</span><span id="b">number</span>
			 <input type="text" aria-labelledby="a b">`,
			"Card number",
		},
	}
	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			p := parse(t, c.html)
			if len(p.Nodes) == 0 {
				t.Fatalf("no node built from %q", c.html)
			}
			if got := p.Nodes[0].Name; got != c.want {
				t.Errorf("name = %q, want %q", got, c.want)
			}
		})
	}
}

func TestNameFromLabelElement(t *testing.T) {
	// Both forms the HTML spec allows to name a control.
	p := parse(t, `<label for="e">Email address</label><input id="e" type="text">
	               <label>Postcode <input type="text" id="p"></label>`)
	if _, ok := find(p, RoleTextbox, "Email address"); !ok {
		t.Error("label[for] did not name the input")
	}
	if _, ok := find(p, RoleTextbox, "Postcode"); !ok {
		t.Error("wrapping label did not name the input")
	}
}

func TestSubmitAndResetCarryTheirDefaultNames(t *testing.T) {
	p := parse(t, `<input type="submit"><input type="reset"><input type="submit" value="Order">`)
	for _, want := range []string{"Submit", "Reset", "Order"} {
		if _, ok := find(p, RoleButton, want); !ok {
			t.Errorf("missing button %q", want)
		}
	}
}

func TestZeroWidthCharactersLeaveTheName(t *testing.T) {
	// Not whitespace to strings.Fields, so they used to survive and make two
	// identical labels compare unequal.
	p := parse(t, "<h2>Your first app​</h2>")
	if got := p.Nodes[0].Name; got != "Your first app" {
		t.Errorf("name = %q, want %q", got, "Your first app")
	}
}

func TestBlockChildrenDoNotRunTogether(t *testing.T) {
	p := parse(t, `<a href="/x"><div>Previous</div><div>Tutorial</div></a>`)
	if got := p.Nodes[0].Name; got != "Previous Tutorial" {
		t.Errorf("name = %q, want %q", got, "Previous Tutorial")
	}
}

// ── Roles: implicit mapping, explicit override ─────────────────────────────

func TestImplicitRoles(t *testing.T) {
	p := parse(t, `
		<a href="/x">L</a>
		<button>B</button>
		<input type="checkbox" aria-label="C">
		<input type="radio" aria-label="R">
		<input type="range" aria-label="S">
		<input type="email" aria-label="E">
		<textarea aria-label="T"></textarea>
		<select aria-label="Sel"><option>o</option></select>
		<h3>H</h3>`)
	want := map[Role]string{
		RoleLink: "L", RoleButton: "B", RoleCheckbox: "C", RoleRadio: "R",
		RoleSlider: "S", RoleTextbox: "E", RoleCombobox: "Sel", RoleHeading: "H",
	}
	for role, name := range want {
		if _, ok := find(p, role, name); !ok {
			t.Errorf("missing %s %q", role, name)
		}
	}
	if h, _ := find(p, RoleHeading, "H"); h.Level != 3 {
		t.Errorf("h3 level = %d, want 3", h.Level)
	}
}

func TestExplicitRoleWins(t *testing.T) {
	p := parse(t, `<div role="button" aria-label="Fake">x</div>`)
	if _, ok := find(p, RoleButton, "Fake"); !ok {
		t.Error("role=button on a div was not honoured")
	}
}

func TestPresentationRoleRemovesTheNode(t *testing.T) {
	p := parse(t, `<a href="/x" role="presentation">Decorative</a>`)
	if len(p.Nodes) != 0 {
		t.Errorf("role=presentation kept %d node(s)", len(p.Nodes))
	}
}

func TestHiddenIsNotReported(t *testing.T) {
	for _, h := range []string{
		`<button hidden>H</button>`,
		`<button aria-hidden="true">H</button>`,
		`<div style="display:none"><button>H</button></div>`,
		`<input type="hidden" value="x">`,
	} {
		if p := parse(t, h); len(p.Nodes) != 0 {
			t.Errorf("%s produced %d node(s)", h, len(p.Nodes))
		}
	}
}

// ── Links ──────────────────────────────────────────────────────────────────

func TestLinkURLsAreRelativeOnTheSameSite(t *testing.T) {
	p := parse(t, `<a href="/docs/x">Same</a><a href="https://other.example/y">Other</a>`)
	same, _ := find(p, RoleLink, "Same")
	if same.URL != "/docs/x" {
		t.Errorf("same-site URL = %q, want /docs/x", same.URL)
	}
	other, _ := find(p, RoleLink, "Other")
	if other.URL != "https://other.example/y" {
		t.Errorf("cross-site URL = %q, want absolute", other.URL)
	}
}

func TestNonNavigatingLinksAreDropped(t *testing.T) {
	p := parse(t, `<a href="#">Top</a><a href="javascript:void(0)">JS</a><a>NoHref</a>`)
	if len(p.Nodes) != 0 {
		t.Errorf("kept %d non-navigating link(s)", len(p.Nodes))
	}
}

// ── Zones come from landmarks ──────────────────────────────────────────────

func TestZonesFromLandmarks(t *testing.T) {
	p := parse(t, `
		<nav><a href="/n">N</a></nav>
		<main><a href="/m">M</a></main>
		<aside><a href="/a">A</a></aside>
		<footer><a href="/f">F</a></footer>
		<div role="dialog"><button>D</button></div>`)
	want := map[string]Zone{"N": ZoneNav, "M": ZoneMain, "A": ZoneAside, "F": ZoneFooter}
	for name, zone := range want {
		n, ok := find(p, RoleLink, name)
		if !ok {
			t.Fatalf("missing link %q", name)
		}
		if n.Zone != zone {
			t.Errorf("%s zone = %q, want %q", name, n.Zone, zone)
		}
	}
	if d, _ := find(p, RoleButton, "D"); d.Zone != ZoneDialog {
		t.Errorf("dialog zone = %q", d.Zone)
	}
}

// ── State: why an action would fail ────────────────────────────────────────

func TestStateCarriesWhatChangesTheNextMove(t *testing.T) {
	p := parse(t, `<span id="m">Email is not valid</span>
	  <input type="email" aria-label="Email" required aria-invalid="true" aria-errormessage="m">
	  <button aria-label="Menu" aria-expanded="false">M</button>
	  <button aria-label="Send" disabled>S</button>`)

	e, _ := find(p, RoleTextbox, "Email")
	if !e.State.Required || !e.State.Invalid {
		t.Errorf("required/invalid lost: %+v", e.State)
	}
	if e.State.Message != "Email is not valid" {
		t.Errorf("error message = %q", e.State.Message)
	}
	m, _ := find(p, RoleButton, "Menu")
	if m.State.Expanded == nil || *m.State.Expanded {
		t.Errorf("aria-expanded=false lost: %+v", m.State)
	}
	s, _ := find(p, RoleButton, "Send")
	if !s.State.Disabled {
		t.Error("disabled lost")
	}
}

// ── Budget ─────────────────────────────────────────────────────────────────

func TestBudgetKeepsTheDialogFirst(t *testing.T) {
	// A modal blocks everything under it: an agent that does not see it clicks
	// through it and believes the click landed.
	var b strings.Builder
	for i := 0; i < 200; i++ {
		b.WriteString(`<footer><a href="/f`)
		b.WriteString(string(rune('a' + i%26)))
		b.WriteString(`">Footer link long enough to cost</a></footer>`)
	}
	b.WriteString(`<div role="dialog"><button>Accept cookies</button></div>`)
	p := parse(t, b.String()).Fit(500)

	if _, ok := find(p, RoleButton, "Accept cookies"); !ok {
		t.Fatal("the dialog was dropped by the budget")
	}
	if p.Dropped[ZoneFooter] == 0 {
		t.Error("dropped footer links were not counted")
	}
}

func TestBudgetReportsWhatItRemoved(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 50; i++ {
		b.WriteString(`<nav><a href="/n` + string(rune('a'+i%26)) + string(rune('a'+i/26)) +
			`">Navigation entry</a></nav>`)
	}
	p := parse(t, b.String()).Fit(200)
	out := p.Compact()
	if !strings.Contains(out, "more hidden by the budget") {
		t.Errorf("truncation was silent:\n%s", out)
	}
}

func TestFitKeepsReadingOrder(t *testing.T) {
	p := parse(t, `<main><h1>One</h1><a href="/x">Two</a><h2>Three</h2></main>`).Fit(DefaultBudget)
	var names []string
	for _, n := range p.Nodes {
		names = append(names, n.Name)
	}
	got := strings.Join(names, ",")
	if got != "One,Two,Three" {
		t.Errorf("order = %q, want One,Two,Three", got)
	}
}

func TestSameTargetIsOneChoice(t *testing.T) {
	// A permalink and a table-of-contents entry pointing at the same anchor are
	// one decision, not two.
	p := parse(t, `<main>
		<a href="/a/b#s">Direct link to Section</a>
		<a href="/a/b#s">Section</a></main>`).Fit(DefaultBudget)
	n := 0
	for _, x := range p.Nodes {
		if x.Role == RoleLink {
			n++
			if x.Name != "Section" {
				t.Errorf("kept the long alternative %q", x.Name)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d links kept for one target", n)
	}
}

func TestUnnameableControlsAreDropped(t *testing.T) {
	p := parse(t, `<main><button></button><a href="/x"></a></main>`).Fit(DefaultBudget)
	if len(p.Nodes) != 0 {
		t.Errorf("kept %d control(s) nobody could refer to", len(p.Nodes))
	}
}

// ── Compact rendering ──────────────────────────────────────────────────────

func TestCompactIsLineOrientedAndCarriesState(t *testing.T) {
	p := parse(t, `<main>
		<h1>Title</h1>
		<a href="/x">Docs</a>
		<input type="email" aria-label="Email" required></main>`).Fit(DefaultBudget)
	out := p.Compact()

	for _, want := range []string{
		"# Title",
		`link "Docs" -> /x`,
		`textbox "Email" (required)`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"role":`) || strings.Contains(out, "{") {
		t.Errorf("output is JSON-shaped, which is what costs the tokens:\n%s", out)
	}
}

func TestRefIsReusedWhenTheElementAlreadyCarriesOne(t *testing.T) {
	// A page stamped by a client keeps the names that client will resolve.
	p := parse(t, `<button `+RefAttr+`="c7" aria-label="Buy">Buy</button>`)
	if p.Nodes[0].Ref != "c7" {
		t.Errorf("ref = %q, want c7", p.Nodes[0].Ref)
	}
}

// ── Diff: what the action did, not what the page is ────────────────────────

func TestDiffReportsOnlyTheConsequence(t *testing.T) {
	before := parse(t, `<main>
		<input type="email" aria-label="Email" required>
		<button>Send</button></main>`)
	after := parse(t, `<main>
		<input type="email" aria-label="Email" required value="a@b.c">
		<button>Send</button>
		<div role="alert">Thanks</div></main>`)

	c := Diff(before, after)
	if len(c.Added) != 1 || c.Added[0].Name != "Thanks" {
		t.Fatalf("added = %+v", c.Added)
	}
	if len(c.Updated) != 1 || c.Updated[0].Node.Value != "a@b.c" {
		t.Fatalf("updated = %+v", c.Updated)
	}
	if len(c.Removed) != 0 {
		t.Fatalf("removed = %+v", c.Removed)
	}

	out := c.Compact()
	if !strings.Contains(out, `+ [`) || !strings.Contains(out, `~ [`) {
		t.Errorf("compact diff lost its prefixes:\n%s", out)
	}
	// The whole point: the diff must be far smaller than the page it describes.
	if len(out) >= len(after.Compact()) {
		t.Errorf("diff (%d) is not smaller than the page (%d)", len(out), len(after.Compact()))
	}
}

func TestDiffSaysWhenNothingHappened(t *testing.T) {
	p := parse(t, `<main><button>Send</button></main>`)
	c := Diff(p, p)
	if !c.Empty() {
		t.Fatalf("identical pages produced %+v", c)
	}
	// An agent shown a blank result assumes its click worked.
	if !strings.Contains(c.Compact(), "nothing changed") {
		t.Errorf("silence instead of a statement: %q", c.Compact())
	}
}

func TestDiffRefusesToDiffTwoDifferentPages(t *testing.T) {
	root, _ := html.Parse(strings.NewReader("<html><body><main><button>A</button></main></body></html>"))
	before := FromHTML(root, "https://site.example/one")
	after := FromHTML(root, "https://site.example/two")
	c := Diff(before, after)
	if !c.Navigated {
		t.Fatal("a navigation was reported as a diff")
	}
}

func TestDiffNoticesAFieldTurningInvalid(t *testing.T) {
	before := parse(t, `<main><input type="email" aria-label="Email" value="x"></main>`)
	after := parse(t, `<main><span id="m">Not an email</span>
		<input type="email" aria-label="Email" value="x" aria-invalid="true" aria-errormessage="m"></main>`)
	c := Diff(before, after)
	if len(c.Updated) != 1 {
		t.Fatalf("updated = %+v", c.Updated)
	}
	if !c.Updated[0].Node.State.Invalid ||
		c.Updated[0].Node.State.Message != "Not an email" {
		t.Errorf("the reason for the refusal was lost: %+v", c.Updated[0].Node.State)
	}
}

// ── From an accessibility tree ─────────────────────────────────────────────

func ax(id, parent, role, name string, props map[string]string) AXNode {
	return AXNode{ID: id, ParentID: parent, DOMRef: "b" + id, Role: role, Name: name, Props: props}
}

func TestFromAXUsesTheBrowsersOwnSemantics(t *testing.T) {
	// A div soup that HTML parsing would read as nothing: the roles and names
	// only exist because the browser computed them.
	nodes := []AXNode{
		ax("1", "", "main", "", nil),
		ax("2", "1", "button", "Add to cart", nil),
		ax("3", "1", "textbox", "Quantity", map[string]string{"required": "true"}),
		ax("4", "", "contentinfo", "", nil),
		ax("5", "4", "link", "Terms", map[string]string{"url": "https://app.example/terms"}),
	}
	p := FromAX(nodes, "https://app.example/p/1", "Product")

	b, ok := find(p, RoleButton, "Add to cart")
	if !ok || b.Zone != ZoneMain {
		t.Fatalf("button = %+v", b)
	}
	if b.Ref != "b2" {
		t.Errorf("ref = %q, want the DOM ref b2", b.Ref)
	}
	q, _ := find(p, RoleTextbox, "Quantity")
	if !q.State.Required {
		t.Error("required was lost")
	}
	l, _ := find(p, RoleLink, "Terms")
	if l.Zone != ZoneFooter {
		t.Errorf("zone = %q, want footer", l.Zone)
	}
	if l.URL != "/terms" {
		t.Errorf("url = %q, want /terms — the origin is repetition", l.URL)
	}
}

func TestFromAXDropsWhatCannotBeActedOn(t *testing.T) {
	nodes := []AXNode{
		ax("1", "", "generic", "wrapper", nil),
		ax("2", "", "none", "", nil),
		{ID: "3", Role: "button", Name: "Hidden", Ignored: true},
		ax("4", "", "StaticText", "just words", nil),
	}
	if p := FromAX(nodes, "https://x.example/", ""); len(p.Nodes) != 0 {
		t.Errorf("kept %d unusable node(s): %+v", len(p.Nodes), p.Nodes)
	}
}

func TestFromAXReadsTheStateAtThisInstant(t *testing.T) {
	// The point of the accessibility tree over the markup: this is what the
	// control IS right now, not the attribute it was born with.
	nodes := []AXNode{
		{ID: "1", DOMRef: "b1", Role: "checkbox", Name: "Terms",
			Props: map[string]string{"checked": "true"}},
		{ID: "2", DOMRef: "b2", Role: "textbox", Name: "Email",
			Description: "Enter a valid address",
			Props:       map[string]string{"invalid": "true"}},
		{ID: "3", DOMRef: "b3", Role: "button", Name: "Menu",
			Props: map[string]string{"expanded": "false"}},
		{ID: "4", DOMRef: "b4", Role: "heading", Name: "Checkout",
			Props: map[string]string{"level": "2"}},
	}
	p := FromAX(nodes, "https://x.example/", "")

	if c, _ := find(p, RoleCheckbox, "Terms"); !c.State.Checked {
		t.Error("checked lost")
	}
	e, _ := find(p, RoleTextbox, "Email")
	if !e.State.Invalid || e.State.Message != "Enter a valid address" {
		t.Errorf("the reason for the refusal was lost: %+v", e.State)
	}
	m, _ := find(p, RoleButton, "Menu")
	if m.State.Expanded == nil || *m.State.Expanded {
		t.Errorf("expanded lost: %+v", m.State)
	}
	if h, _ := find(p, RoleHeading, "Checkout"); h.Level != 2 {
		t.Errorf("heading level = %d, want 2", h.Level)
	}
}

func TestFromAXSurvivesACycle(t *testing.T) {
	// The tree comes from outside — a visitor's browser, over a socket. It must
	// not be able to hang the daemon by claiming a node is its own ancestor.
	nodes := []AXNode{
		{ID: "1", ParentID: "2", DOMRef: "b1", Role: "button", Name: "A"},
		{ID: "2", ParentID: "1", DOMRef: "b2", Role: "button", Name: "B"},
	}
	done := make(chan Page, 1)
	go func() { done <- FromAX(nodes, "https://x.example/", "") }()
	select {
	case p := <-done:
		if len(p.Nodes) != 2 {
			t.Errorf("nodes = %d, want 2", len(p.Nodes))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a cycle in the tree hung the walk")
	}
}

func TestBothSourcesAgree(t *testing.T) {
	// The two paths must describe the same page the same way, or an agent
	// learns one vocabulary for the daemon's browser and another for the
	// visitor's.
	fromHTML := parse(t, `<main><button>Buy</button>
		<input type="email" aria-label="Email" required></main>`)
	fromAX := FromAX([]AXNode{
		ax("1", "", "main", "", nil),
		ax("2", "1", "button", "Buy", nil),
		ax("3", "1", "textbox", "Email", map[string]string{"required": "true"}),
	}, "https://site.example/a/b", "")

	strip := func(p Page) string {
		var b strings.Builder
		for _, n := range p.Nodes {
			b.WriteString(string(n.Role) + "|" + n.Name + "|" + string(n.Zone) +
				"|" + stateSuffix(n.State) + "\n")
		}
		return b.String()
	}
	if got, want := strip(fromAX), strip(fromHTML); got != want {
		t.Errorf("the two sources disagree:\nAX:\n%s\nHTML:\n%s", got, want)
	}
}

// ── Read: the zoom, paid for by the region ─────────────────────────────────

const readPage = `<html><body>
	<nav><a href="/n">Navigation everywhere</a></nav>
	<main>
	  <h1>Refunds</h1>
	  <p>You can return an item within 30 days.</p>
	  <ul><li>Unworn</li><li>With the receipt</li></ul>
	  <section id="s"><h2>Exceptions</h2><p>Sale items are final.</p></section>
	</main>
	<footer><a href="/f">Footer everywhere</a></footer>
	</body></html>`

func TestReadReturnsTheMainContentByDefault(t *testing.T) {
	root, _ := html.Parse(strings.NewReader(readPage))
	got := ReadHTML(root, "https://app.example/refunds", "", 0)

	for _, want := range []string{"# Refunds", "within 30 days", "- Unworn", "## Exceptions"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// Chrome is identical on every page of a site and says nothing about this
	// one — paying for it on each read is the waste this whole package targets.
	for _, unwanted := range []string{"Navigation everywhere", "Footer everywhere"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("read paid for %q:\n%s", unwanted, got)
		}
	}
}

func TestReadZoomsIntoOneRegion(t *testing.T) {
	root, _ := html.Parse(strings.NewReader(readPage))
	p := FromHTML(root, "https://app.example/refunds")
	var ref string
	for _, n := range p.Nodes {
		if n.Role == RoleHeading && n.Name == "Exceptions" {
			ref = n.Ref
		}
	}
	if ref == "" {
		t.Fatal("no ref for the section heading")
	}
	got := ReadHTML(root, "https://app.example/refunds", ref, 0)
	if !strings.Contains(got, "Exceptions") {
		t.Errorf("the region was not read:\n%s", got)
	}
	if strings.Contains(got, "within 30 days") {
		t.Errorf("a zoom returned the whole page:\n%s", got)
	}
}

func TestReadSaysWhatItCutOff(t *testing.T) {
	var b strings.Builder
	b.WriteString("<html><body><main>")
	for i := 0; i < 400; i++ {
		b.WriteString("<p>A sentence that exists only to take up room.</p>")
	}
	b.WriteString("</main></body></html>")
	root, _ := html.Parse(strings.NewReader(b.String()))

	got := ReadHTML(root, "https://x.example/", "", 500)
	if len(got) > 700 {
		t.Errorf("the budget was ignored: %d bytes", len(got))
	}
	// An agent told nothing answers from half a page believing it read it all.
	if !strings.Contains(got, "more characters") {
		t.Errorf("the truncation was silent:\n%s", got)
	}
}

func TestReadAXCollectsTheLeavesTheModelDrops(t *testing.T) {
	nodes := []AXNode{
		{ID: "1", Role: "main"},
		{ID: "2", ParentID: "1", Role: "heading", Name: "Refunds", Props: map[string]string{"level": "1"}},
		{ID: "3", ParentID: "1", Role: "StaticText", Name: "Within 30 days."},
		{ID: "4", Role: "navigation"},
		{ID: "5", ParentID: "4", Role: "StaticText", Name: "Navigation everywhere"},
	}
	got := ReadAX(nodes, "", 0)
	if !strings.Contains(got, "# Refunds") || !strings.Contains(got, "Within 30 days.") {
		t.Errorf("prose lost:\n%s", got)
	}
	if strings.Contains(got, "Navigation everywhere") {
		t.Errorf("read paid for the chrome:\n%s", got)
	}
}

func TestReadAXSurvivesACycle(t *testing.T) {
	nodes := []AXNode{
		{ID: "1", ParentID: "2", Role: "StaticText", Name: "A"},
		{ID: "2", ParentID: "1", Role: "StaticText", Name: "B"},
	}
	done := make(chan string, 1)
	go func() { done <- ReadAX(nodes, "1", 0) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a cycle hung the read")
	}
}

func TestObservingAPageCarriesNoProse(t *testing.T) {
	// The split is the whole point: acting is cheap, reading is asked for.
	root, _ := html.Parse(strings.NewReader(readPage))
	p := FromHTML(root, "https://app.example/refunds").Fit(DefaultBudget)
	if strings.Contains(p.Compact(), "within 30 days") {
		t.Errorf("the page model paid for prose nobody asked for:\n%s", p.Compact())
	}
}

// ── Actions and the engine ─────────────────────────────────────────────────

// fakeEngine is a page an agent can act on, with no browser involved. It exists
// so the orchestration — settle, diff, the guard, error recovery — is tested
// without Chrome, which is what makes these tests fast and honest.
type fakeEngine struct {
	pages   []Page // one per observation, in order
	seen    int
	done    []Action
	failOn  int // 1-based; 0 never fails
	settled bool
}

func (f *fakeEngine) Observe(context.Context) (Page, error) {
	p := f.pages[min(f.seen, len(f.pages)-1)]
	f.seen++
	return p, nil
}

func (f *fakeEngine) Perform(_ context.Context, a Action) error {
	if f.failOn == len(f.done)+1 {
		return errors.New("element not found on current page")
	}
	f.done = append(f.done, a)
	return nil
}

func (f *fakeEngine) Settle(context.Context) error { f.settled = true; return nil }

func TestActionsAreRejectedWithTheFix(t *testing.T) {
	cases := []struct {
		a    Action
		want string
	}{
		{Action{Do: Click}, "ref"},
		{Action{Do: Type, Ref: "e1"}, "clear:true"},
		{Action{Do: Select, Ref: "e1"}, "visible label"},
		{Action{Do: Press}, "enter"},
		{Action{Do: "teleport", Ref: "e1"}, "unknown action"},
		{Action{}, "every action needs"},
	}
	for _, c := range cases {
		err := c.a.Validate()
		if err == nil {
			t.Errorf("%+v was accepted", c.a)
			continue
		}
		// The message has to teach, not just refuse: a model that reads "invalid"
		// resends the same thing.
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %q does not mention %q", c.a, err, c.want)
		}
	}
}

func TestRunReturnsTheConsequenceNotThePage(t *testing.T) {
	before := parse(t, `<main><button>Add</button></main>`)
	after := parse(t, `<main><button>Add</button><div role="alert">Added</div></main>`)
	e := &fakeEngine{pages: []Page{before, after}}

	res, err := Run(context.Background(), e, AllowAll{}, []Action{{Do: Click, Ref: "e1"}}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if !e.settled {
		t.Error("the page was read before it settled — the first cause of flaky agents")
	}
	if res.Page != nil {
		t.Error("the whole page came back for a one-node change")
	}
	out := res.Compact()
	if !strings.Contains(out, "Added") {
		t.Errorf("the consequence is missing:\n%s", out)
	}
	if len(out) >= len(after.Compact()) {
		t.Errorf("result (%d) is not smaller than the page (%d)", len(out), len(after.Compact()))
	}
}

func TestRunReturnsThePageWhenItNavigated(t *testing.T) {
	root, _ := html.Parse(strings.NewReader("<html><body><main><button>Go</button></main></body></html>"))
	before := FromHTML(root, "https://site.example/one")
	after := FromHTML(root, "https://site.example/two")
	e := &fakeEngine{pages: []Page{before, after}}

	res, _ := Run(context.Background(), e, AllowAll{}, []Action{{Do: Click, Ref: "e1"}}, DefaultBudget)
	if res.Page == nil {
		t.Fatal("a navigation returned a diff, which would list the whole page twice")
	}
	if !strings.Contains(res.Compact(), "the page changed") {
		t.Errorf("the navigation was not announced:\n%s", res.Compact())
	}
}

func TestAFailedActionReportsWhereItStoppedAndWhatThePageLooksLike(t *testing.T) {
	p := parse(t, `<main><button>One</button><button>Two</button></main>`)
	e := &fakeEngine{pages: []Page{p}, failOn: 2}

	res, err := Run(context.Background(), e, AllowAll{},
		[]Action{{Do: Click, Ref: "e1"}, {Do: Click, Ref: "e2"}}, DefaultBudget)
	if err == nil {
		t.Fatal("the failure was swallowed")
	}
	if res.Done != 1 {
		t.Errorf("done = %d, want 1 — the agent must know where to resume", res.Done)
	}
	// The refs may have moved; without the page the agent resends the same
	// broken plan.
	if res.Page == nil {
		t.Error("no page came back with the failure")
	}
	if !strings.Contains(err.Error(), "action 2") {
		t.Errorf("the failing step is not named: %v", err)
	}
}

func TestReadOnlyGuardStopsEverythingButLooking(t *testing.T) {
	p := parse(t, `<main><button>Delete account</button></main>`)
	e := &fakeEngine{pages: []Page{p}}

	_, err := Run(context.Background(), e, ReadOnly{}, []Action{{Do: Click, Ref: "e1"}}, DefaultBudget)
	if err == nil {
		t.Fatal("a read-only page accepted a click")
	}
	if len(e.done) != 0 {
		t.Error("the action ran despite the refusal")
	}
	// Scrolling and waiting change nothing and stay allowed.
	if _, err := Run(context.Background(), &fakeEngine{pages: []Page{p}}, ReadOnly{},
		[]Action{{Do: Scroll, To: "bottom"}}, DefaultBudget); err != nil {
		t.Errorf("scrolling was refused: %v", err)
	}
}

func TestLiveBrowserMarksBeatTheMarkup(t *testing.T) {
	// A driving browser measures what CSS did and stamps it. Reading the HTML
	// could never know a class pushed the element off-screen, or that the user
	// ticked a box whose `checked` attribute says otherwise.
	p := parse(t, `<main>
		<button `+HiddenAttr+`="1">Off screen</button>
		<button>Visible</button>
		<input type="checkbox" aria-label="Terms" `+CheckedAttr+`="1"></main>`)

	if _, ok := find(p, RoleButton, "Off screen"); ok {
		t.Error("an element the browser measured as hidden was reported")
	}
	if _, ok := find(p, RoleButton, "Visible"); !ok {
		t.Error("a visible button was dropped")
	}
	c, _ := find(p, RoleCheckbox, "Terms")
	if !c.State.Checked {
		t.Error("the live checked state was ignored in favour of the attribute")
	}
}
