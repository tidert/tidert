package preview

import "testing"

// Probe tests for the "advanced preview" work (slices C + D): live-state
// reproduction helpers, network-body pruning, and the new drag/coordinate
// command validation. Pure functions only — no browser, no store I/O.

func TestHashRoute(t *testing.T) {
	cases := map[string]string{
		"https://h/preview/serve/?t=x#/checkout": "#/checkout",
		"https://h/preview/serve/?t=x#/dash/42":  "#/dash/42",
		"https://h/preview/serve/?t=x":           "", // no hash
		"https://h/preview/serve/?t=x#":          "", // bare hash
		"https://h/preview/serve/?t=x#/":         "", // home route
	}
	for in, want := range cases {
		if got := hashRoute(in); got != want {
			t.Errorf("hashRoute(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestViewportDims(t *testing.T) {
	if w, _ := viewportDims("mobile"); w != 375 {
		t.Errorf("mobile width = %d, want 375", w)
	}
	if w, _ := viewportDims("tablet"); w != 768 {
		t.Errorf("tablet width = %d, want 768", w)
	}
	if w, _ := viewportDims("desktop"); w != 1280 {
		t.Errorf("desktop width = %d, want 1280", w)
	}
	if w, h := viewportDims("bogus"); w != 0 || h != 0 {
		t.Errorf("unknown viewport = (%d,%d), want (0,0)", w, h)
	}
}

func TestTrimRequests(t *testing.T) {
	// Newest last. Failures must keep their body; only the most recent N
	// successful calls keep a (capped) body; older successes drop it.
	reqs := []Request{
		{URL: "/a", Ok: true, Body: "OLD_SUCCESS"},
		{URL: "/b", Ok: false, Body: "FAILURE_BODY"},
		{URL: "/c", Ok: true, Body: "RECENT_SUCCESS_1"},
		{URL: "/d", Ok: true, Body: "RECENT_SUCCESS_2"},
	}
	out := trimRequests(reqs, 2, 8) // keep 2 recent success bodies, cap 8 chars

	if out[0].Body != "" {
		t.Errorf("old success body should be dropped, got %q", out[0].Body)
	}
	if out[1].Body == "" {
		t.Error("failure body must be kept")
	}
	if out[2].Body == "" || out[3].Body == "" {
		t.Error("the two most recent success bodies must be kept")
	}
	if len(out[3].Body) > 8+len("…") {
		t.Errorf("body not capped: %q", out[3].Body)
	}
	// Must not mutate the caller's slice.
	if reqs[0].Body != "OLD_SUCCESS" {
		t.Error("trimRequests mutated the input slice")
	}
}

func TestToCommandDragAndCoordClick(t *testing.T) {
	// Coordinate click (no ref/match) must be accepted.
	if _, err := toCommand("1", actionParam{Do: "click", X: 420, Y: 300}); err != nil {
		t.Errorf("coord click rejected: %v", err)
	}
	// Click with neither ref/match nor coords must fail.
	if _, err := toCommand("2", actionParam{Do: "click"}); err == nil {
		t.Error("click with no target should error")
	}
	// Drag point-to-point.
	c, err := toCommand("3", actionParam{Do: "drag", X: 10, Y: 20, X2: 100, Y2: 200})
	if err != nil {
		t.Errorf("point drag rejected: %v", err)
	}
	if c.X != 10 || c.Y2 != 200 {
		t.Errorf("drag coords not carried: %+v", c)
	}
	// Drag element-to-element.
	if _, err := toCommand("4", actionParam{Do: "drag", Ref: "e5", ToMatch: "Done"}); err != nil {
		t.Errorf("element drag rejected: %v", err)
	}
	// Drag missing an end must fail.
	if _, err := toCommand("5", actionParam{Do: "drag", X: 10, Y: 20}); err == nil {
		t.Error("drag with no end should error")
	}
}
