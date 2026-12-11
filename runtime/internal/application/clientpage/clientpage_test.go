package clientpage

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/infrastructure/pageview"
)

// fakePage stands in for a visitor's browser: it receives requests and answers
// them the way the JavaScript at the far end will.
type fakePage struct {
	mu       sync.Mutex
	got      []Request
	answer   func(Request) Response
	sendErr  error
	deliverd *Driver
}

func (f *fakePage) Send(_ context.Context, _ string, req Request) error {
	f.mu.Lock()
	f.got = append(f.got, req)
	answer := f.answer
	f.mu.Unlock()
	if f.sendErr != nil {
		return f.sendErr
	}
	if answer == nil {
		return nil // deliberately silent: the page never replies
	}
	go func() {
		resp := answer(req)
		resp.ID = req.ID
		f.deliverd.Deliver(resp)
	}()
	return nil
}

func (f *fakePage) requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.got...)
}

func newPair(t *testing.T, answer func(Request) Response) (*Driver, *fakePage) {
	t.Helper()
	f := &fakePage{answer: answer}
	d := NewDriver(f, "sess-1", 500*time.Millisecond)
	f.deliverd = d
	return d, f
}

func TestObserveBuildsTheSameModelAsTheDaemonsBrowser(t *testing.T) {
	d, _ := newPair(t, func(Request) Response {
		return Response{
			URL: "https://app.example/cart", Title: "Cart",
			Nodes: []pageview.AXNode{
				{ID: "1", Role: "main"},
				{ID: "2", ParentID: "1", DOMRef: "n2", Role: "button", Name: "Checkout"},
				{ID: "3", ParentID: "1", DOMRef: "n3", Role: "textbox", Name: "Promo code",
					Props: map[string]string{"required": "true"}},
			},
		}
	})
	p, err := d.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := p.Fit(pageview.DefaultBudget).Compact()
	for _, want := range []string{`button "Checkout"`, `textbox "Promo code" (required)`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// The visitor's page and the daemon's browser must speak the same model, or
	// an agent needs two sets of instructions.
	if !strings.Contains(out, "[n2]") {
		t.Errorf("the page's own refs were lost:\n%s", out)
	}
}

func TestTheWholeOrchestrationRunsOverTheSocket(t *testing.T) {
	// The point of the shared interface: Run does not know or care that this
	// engine is a socket rather than Chrome.
	state := "empty"
	d, f := newPair(t, func(r Request) Response {
		if r.Do == KindAct && r.Action != nil && r.Action.Do == pageview.Type {
			state = "filled"
		}
		nodes := []pageview.AXNode{
			{ID: "1", DOMRef: "n1", Role: "textbox", Name: "Email"},
		}
		if state == "filled" {
			nodes[0].Value = "a@b.c"
			nodes = append(nodes, pageview.AXNode{ID: "2", DOMRef: "n2", Role: "alert", Name: "Looks good"})
		}
		return Response{URL: "https://x.example/", Nodes: nodes}
	})

	res, err := pageview.Run(context.Background(), d, pageview.AllowAll{},
		[]pageview.Action{{Do: pageview.Type, Ref: "n1", Text: "a@b.c"}}, pageview.DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := res.Compact()
	if !strings.Contains(out, "Looks good") {
		t.Errorf("the consequence is missing:\n%s", out)
	}
	// Settle has to have been asked for, or the page is read while still moving.
	var settled bool
	for _, r := range f.requests() {
		if r.Action != nil && r.Action.Do == pageview.Wait {
			settled = true
		}
	}
	if !settled {
		t.Error("the page was read without waiting for it to settle")
	}
}

func TestAPageThatNeverAnswersFailsWithSomethingUsable(t *testing.T) {
	// A visitor closes the tab mid-task. The agent must be told what happened,
	// not left hanging and not handed a bare "timeout".
	d, _ := newPair(t, nil)
	_, err := d.Observe(context.Background())
	if err == nil {
		t.Fatal("a silent page was reported as success")
	}
	if !strings.Contains(err.Error(), "closed it or navigated away") {
		t.Errorf("unhelpful error: %v", err)
	}
}

func TestAnUnreachablePageIsNotConfusedWithASlowOne(t *testing.T) {
	f := &fakePage{sendErr: errors.New("socket closed")}
	d := NewDriver(f, "sess-1", 500*time.Millisecond)
	f.deliverd = d
	start := time.Now()
	_, err := d.Observe(context.Background())
	if err == nil || !strings.Contains(err.Error(), "could not be reached") {
		t.Fatalf("err = %v", err)
	}
	// It must fail at once rather than sit out the whole timeout.
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("an unreachable page took %v to fail", d)
	}
}

func TestAnErrorFromThePageTravelsBack(t *testing.T) {
	d, _ := newPair(t, func(Request) Response {
		return Response{Error: "element n9 is no longer on the page"}
	})
	err := d.Perform(context.Background(), pageview.Action{Do: pageview.Click, Ref: "n9"})
	if err == nil || !strings.Contains(err.Error(), "no longer on the page") {
		t.Fatalf("err = %v — the agent cannot tell why its click failed", err)
	}
}

func TestClosingThePageReleasesAWaitingAgent(t *testing.T) {
	d, _ := newPair(t, nil)
	done := make(chan error, 1)
	go func() {
		_, err := d.Observe(context.Background())
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	d.Close()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "gone") {
			t.Errorf("err = %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("closing the page left the agent waiting")
	}
}

func TestReadFallsBackToTheTreeWhenNoProseCame(t *testing.T) {
	d, _ := newPair(t, func(Request) Response {
		return Response{Nodes: []pageview.AXNode{
			{ID: "1", Role: "main"},
			{ID: "2", ParentID: "1", Role: "StaticText", Name: "Returns within 30 days."},
		}}
	})
	got, err := d.Read(context.Background(), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Returns within 30 days.") {
		t.Errorf("prose lost: %q", got)
	}
}

func TestCallsDoNotCrossAnswers(t *testing.T) {
	d, _ := newPair(t, func(r Request) Response {
		return Response{URL: "https://x.example/", Title: r.ID}
	})
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := d.Observe(context.Background()); err != nil {
				t.Errorf("%v", err)
			}
		}()
	}
	wg.Wait()
}

func TestDecodeRejectsAnAnswerWithNoCallID(t *testing.T) {
	// It arrives from a browser we do not control; an answer nobody asked for
	// must not be able to resolve someone else's call.
	if _, err := DecodeResponse([]byte(`{"url":"https://x.example/"}`)); err == nil {
		t.Fatal("an answer with no call id was accepted")
	}
	if _, err := DecodeResponse([]byte(`{"id":"c1","url":"https://x.example/"}`)); err != nil {
		t.Fatalf("a valid answer was rejected: %v", err)
	}
}

func TestSerialisedMarkupIsPerceivedByTheSameCode(t *testing.T) {
	// The visitor's page sends markup, not a tree it computed itself. A second
	// implementation of the naming and role rules — in another language, on
	// customers' sites — would drift from the Go one the day either is touched.
	d, _ := newPair(t, func(Request) Response {
		return Response{
			URL: "https://app.example/cart",
			HTML: `<html><head><title>Cart</title></head><body><main>
				<h1>Your cart</h1>
				<label for="q">Quantity</label><input id="q" type="number" value="2">
				<button data-dgn-ref="k9">Checkout</button>
				<button data-dgn-hidden="1">Off screen</button>
			</main></body></html>`,
		}
	})
	p, err := d.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := p.Fit(pageview.DefaultBudget).Compact()

	for _, want := range []string{"# Your cart", `textbox "Quantity"`, `[k9] button "Checkout"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// The browser measured this one as having no box on screen; trusting it is
	// the whole reason for stamping before serialising.
	if strings.Contains(out, "Off screen") {
		t.Errorf("an element the page measured as hidden was reported:\n%s", out)
	}
}

func TestReadWorksFromMarkupToo(t *testing.T) {
	d, _ := newPair(t, func(Request) Response {
		return Response{
			URL:  "https://app.example/returns",
			HTML: `<html><body><nav><a href="/x">Menu</a></nav><main><h1>Returns</h1><p>Within 30 days.</p></main></body></html>`,
		}
	})
	got, err := d.Read(context.Background(), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Within 30 days.") {
		t.Errorf("prose lost: %q", got)
	}
	if strings.Contains(got, "Menu") {
		t.Errorf("the read paid for chrome: %q", got)
	}
}

// ── The registry that lets a tool find a visitor's page ────────────────────

func TestAToolFindsThePageOrDrivesItsOwnBrowser(t *testing.T) {
	defer Detach("s1")
	if For("s1") != nil {
		t.Fatal("a session with no page returned a driver")
	}
	d, _ := newPair(t, nil)
	Attach("s1", d)
	if For("s1") != d {
		t.Error("the attached page was not found")
	}
	Detach("s1")
	// nil is the ordinary case: most sessions are a chat with no host page,
	// and the tool simply drives Chrome instead.
	if For("s1") != nil {
		t.Error("the page survived being detached")
	}
}

func TestReloadingReleasesTheAgentWaitingOnTheOldPage(t *testing.T) {
	defer Detach("s2")
	old, _ := newPair(t, nil)
	Attach("s2", old)

	done := make(chan error, 1)
	go func() {
		_, err := old.Observe(context.Background())
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)

	// The visitor reloads: new page, new socket, and the agent must be told
	// rather than left waiting on something that no longer exists.
	fresh, _ := newPair(t, nil)
	Attach("s2", fresh)

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "gone") {
			t.Errorf("err = %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("a reload left the agent hanging on the old page")
	}
}

func TestAnAnswerForAnUnknownSessionIsRefused(t *testing.T) {
	// It arrives over a socket from a browser we do not control.
	if Deliver("nobody", Response{ID: "c1"}) {
		t.Error("an answer for an unknown session was accepted")
	}
}
