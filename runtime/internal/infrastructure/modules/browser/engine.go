package browser

import (
	"context"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/browserdrv"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/pageview"
)

// driver adapts the browser engine to the interface the shared orchestration
// expects.
//
// It is deliberately thin. Everything that decides how good the agent is —
// what a page model contains, what an action costs in context, what needs
// approval — lives in pageview and is written once. This file only says how to
// reach one particular browser, which is what a second target (a visitor's own
// page) will replace without touching anything above it.
type driver struct {
	engine     *browserdrv.Engine
	sessionKey string
	profile    bool
	timeout    time.Duration
	domainOK   func(string) error
	allowPriv  bool
	// approved carries the human's yes through to the engine's own submit
	// gate, so a confirmed action is not stopped twice.
	approved bool
}

func (d *driver) Observe(ctx context.Context) (pageview.Page, error) {
	res, err := d.engine.Observe(ctx, d.sessionKey, d.profile, d.timeout, false)
	if err != nil {
		return pageview.Page{}, err
	}
	return d.model(res), nil
}

func (d *driver) Perform(ctx context.Context, a pageview.Action) error {
	_, err := d.engine.Act(ctx, d.sessionKey, []pageview.Action{a},
		d.allowPriv, d.timeout, d.domainOK, false, true, d.approved, d.profile)
	return err
}

// Settle waits for the network to go quiet.
//
// Acting on a page that has not stopped moving is the first cause of a browser
// agent that works once and fails the next time: the click lands where the
// element used to be. Expressed as an action so the one engine handles it,
// rather than a sleep chosen by guesswork.
func (d *driver) Settle(ctx context.Context) error {
	_, err := d.engine.Act(ctx, d.sessionKey,
		[]pageview.Action{{Do: pageview.Wait, For: "networkidle"}},
		d.allowPriv, d.timeout, d.domainOK, false, true, false, d.profile)
	return err
}

// model parses what the browser handed back. The HTML already carries the
// browser's own measurements — which elements are really visible, which boxes
// are really ticked — stamped on before it was serialised.
func (d *driver) model(res browserdrv.Result) pageview.Page {
	root, err := html.Parse(strings.NewReader(res.HTML))
	if err != nil {
		return pageview.Page{URL: res.FinalURL, Title: res.Title}
	}
	p := pageview.FromHTML(root, res.FinalURL)
	if p.Title == "" {
		p.Title = res.Title
	}
	return p
}

// readRegion returns the prose under one node, or the page's main content.
func (d *driver) readRegion(ctx context.Context, ref string, budget int) (string, error) {
	res, err := d.engine.Observe(ctx, d.sessionKey, d.profile, d.timeout, false)
	if err != nil {
		return "", err
	}
	root, err := html.Parse(strings.NewReader(res.HTML))
	if err != nil {
		return "", err
	}
	return pageview.ReadHTML(root, res.FinalURL, ref, budget), nil
}
