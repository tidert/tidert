// Package clientpage drives the page a visitor is actually looking at.
//
// The other engine drives a browser the daemon started: a stranger's session,
// on a machine the visitor cannot see. This one reaches the page they already
// have open, in the session they are already signed into, on the site that
// embedded us. Nothing is re-authenticated, nothing is simulated, and what the
// agent does they watch happen.
//
// It is the same interface as the daemon's browser, deliberately: the page
// model, the action vocabulary, the budget, the diff and the safety gate are
// all decided above, once. This file only carries requests across a socket and
// waits for the answer.
package clientpage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/html"

	"github.com/tidert/tidert/runtime/internal/application/pending"
	"github.com/tidert/tidert/runtime/internal/infrastructure/pageview"
)

// Kind is what the page is being asked to do.
type Kind string

const (
	KindObserve Kind = "observe"
	KindAct     Kind = "act"
	KindRead    Kind = "read"
)

// Request is what crosses to the visitor's browser.
type Request struct {
	ID     string           `json:"id"`
	Do     Kind             `json:"do"`
	Action *pageview.Action `json:"action,omitempty"`
	Ref    string           `json:"ref,omitempty"`
	Budget int              `json:"budget,omitempty"`
}

// Response is what comes back.
//
// Nodes carry the accessibility tree the page computed for itself. The daemon's
// browser gets that tree from Chrome's DevTools protocol; a visitor's page has
// no protocol and computes it in JavaScript, against the same W3C rules. Both
// arrive here in the same shape, so the model built from them is the same
// model.
type Response struct {
	ID    string            `json:"id"`
	URL   string            `json:"url,omitempty"`
	Title string            `json:"title,omitempty"`
	Nodes []pageview.AXNode `json:"nodes,omitempty"`
	// HTML is the page serialised by the visitor's browser, already stamped
	// with what only it could measure: which elements really have a box on
	// screen, which boxes are really ticked.
	//
	// Preferred over asking the page to compute an accessibility tree in
	// JavaScript. That would mean a second implementation of the naming and
	// role rules — in another language, on customers' sites, drifting from the
	// Go one the moment either is touched. Sending the markup instead means one
	// perception, already tested, running where we control it.
	HTML  string `json:"html,omitempty"`
	Text  string `json:"text,omitempty"`
	Error string `json:"error,omitempty"`
}

// Transport carries a request to one visitor's page. The socket layer
// implements it; this package never learns how a message travels.
type Transport interface {
	Send(ctx context.Context, sessionID string, req Request) error
}

// Driver is a pageview.Engine backed by a visitor's own browser.
type Driver struct {
	transport Transport
	sessionID string
	timeout   time.Duration
	calls     *pending.Registry[Response]
	seq       atomic.Uint64
}

// NewDriver builds a driver for one session.
//
// The timeout is short by design. There is a human on the other end watching a
// page: an agent that hangs for a minute on a click has already lost them, and
// a page that has closed will never answer at all.
func NewDriver(t Transport, sessionID string, timeout time.Duration) *Driver {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Driver{
		transport: t,
		sessionID: sessionID,
		timeout:   timeout,
		calls:     pending.New[Response](),
	}
}

// Deliver hands back an answer that arrived from the page. Reports whether
// anyone was still waiting for it.
func (d *Driver) Deliver(resp Response) bool {
	if resp.Error != "" {
		return d.calls.Fail(resp.ID, errors.New(resp.Error))
	}
	return d.calls.Resolve(resp.ID, resp)
}

// Close releases every waiting call, for when the visitor closes the page.
func (d *Driver) Close() { d.calls.Close() }

func (d *Driver) ask(ctx context.Context, req Request) (Response, error) {
	req.ID = fmt.Sprintf("c%d", d.seq.Add(1))
	// Armed before sending: an answer can come back before Send returns, and a
	// registry that learns of the call afterwards drops it.
	call := d.calls.Arm(req.ID)
	if err := d.transport.Send(ctx, d.sessionID, req); err != nil {
		call.Cancel()
		return Response{}, fmt.Errorf("the page could not be reached: %w", err)
	}
	resp, err := call.Wait(ctx, d.timeout)
	if errors.Is(err, pending.ErrTimeout) {
		return Response{}, errors.New("the page did not answer — the visitor may have closed it or navigated away")
	}
	if errors.Is(err, pending.ErrGone) {
		return Response{}, errors.New("the page is gone")
	}
	return resp, err
}

// Observe asks the page to describe itself.
func (d *Driver) Observe(ctx context.Context) (pageview.Page, error) {
	resp, err := d.ask(ctx, Request{Do: KindObserve})
	if err != nil {
		return pageview.Page{}, err
	}
	return resp.page(), nil
}

// page builds the model from whichever form the browser sent.
func (r Response) page() pageview.Page {
	if len(r.Nodes) > 0 {
		return pageview.FromAX(r.Nodes, r.URL, r.Title)
	}
	root, err := html.Parse(strings.NewReader(r.HTML))
	if err != nil {
		return pageview.Page{URL: r.URL, Title: r.Title}
	}
	p := pageview.FromHTML(root, r.URL)
	if p.Title == "" {
		p.Title = r.Title
	}
	return p
}

// Perform asks the page to carry out one action.
func (d *Driver) Perform(ctx context.Context, a pageview.Action) error {
	_, err := d.ask(ctx, Request{Do: KindAct, Action: &a})
	return err
}

// Settle waits for the page to stop moving.
//
// Sent as an action so the far side decides when it is quiet — it is the only
// side that can see its own network and its own animations. A duration guessed
// here would be either too short on a slow connection or wasted on a fast one.
func (d *Driver) Settle(ctx context.Context) error {
	a := pageview.Action{Do: pageview.Wait, For: "networkidle"}
	_, err := d.ask(ctx, Request{Do: KindAct, Action: &a})
	return err
}

// Read asks the page for the prose of one region.
func (d *Driver) Read(ctx context.Context, ref string, budget int) (string, error) {
	resp, err := d.ask(ctx, Request{Do: KindRead, Ref: ref, Budget: budget})
	if err != nil {
		return "", err
	}
	if resp.Text != "" {
		return resp.Text, nil
	}
	if len(resp.Nodes) > 0 {
		return pageview.ReadAX(resp.Nodes, ref, budget), nil
	}
	root, err := html.Parse(strings.NewReader(resp.HTML))
	if err != nil {
		return "", err
	}
	return pageview.ReadHTML(root, resp.URL, ref, budget), nil
}

// DecodeResponse parses what arrived from the socket.
func DecodeResponse(raw []byte) (Response, error) {
	var r Response
	if err := json.Unmarshal(raw, &r); err != nil {
		return Response{}, err
	}
	if r.ID == "" {
		return Response{}, errors.New("response has no call id")
	}
	return r, nil
}
