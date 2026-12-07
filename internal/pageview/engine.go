package pageview

import (
	"context"
	"fmt"
)

// Engine is a browser, whichever one.
//
// Two implementations are expected and they are very different: the daemon
// drives Chrome over the DevTools protocol, while a visitor's page executes in
// JavaScript at the far end of a socket. Everything above this interface —
// vocabulary, budget, diffing, the safety gate — is written once and serves
// both. That is the whole reason the embedded case is not a second product.
type Engine interface {
	// Observe returns the page as it is now.
	Observe(ctx context.Context) (Page, error)
	// Perform carries out one action. It must fail loudly when the ref does not
	// resolve: an action that silently hits nothing teaches the agent that its
	// plan worked.
	Perform(ctx context.Context, a Action) error
	// Settle waits until the page has stopped moving — network quiet, DOM
	// still. Acting before that is the first cause of flaky browser agents:
	// the click lands on the element that was there a moment ago.
	Settle(ctx context.Context) error
}

// Guard says whether an app may act on pages at all. It is a capability, not
// an approval: asking a human is the daemon's job, declared by the app under
// capabilities.approve.
type Guard interface {
	Allow(a Action, p Page) error
}

// AllowAll runs anything. For the daemon's own browser on a page we opened.
type AllowAll struct{}

func (AllowAll) Allow(Action, Page) error { return nil }

// ReadOnly refuses every action. The default for a page we do not own — a
// visitor's site — until its owner opts in.
type ReadOnly struct{}

func (ReadOnly) Allow(a Action, p Page) error {
	if a.Do == Wait || a.Do == Scroll || a.Do == Hover {
		return nil
	}
	return fmt.Errorf("this page is read-only: %s is not permitted here", a.Describe(p))
}

// Result is what a run of actions did.
type Result struct {
	// Change is the consequence, which is what an agent needs after acting.
	Change Change
	// Page is filled only when the diff would not do: the first observation, or
	// after a navigation, when everything changed and listing it all is longer
	// than the page.
	Page *Page
	// Done is how many actions ran before an error stopped the sequence, so the
	// agent knows which step to resume from rather than replaying the lot.
	Done int
}

// Run performs a sequence and reports what changed.
//
// The shape is the point. Observe once, act, settle, observe again, and return
// the difference — not the page. Re-reading the whole model after every click
// is what empties a context three pages into a task.
func Run(ctx context.Context, e Engine, g Guard, actions []Action, budget int) (Result, error) {
	if err := ValidatePlan(actions); err != nil {
		return Result{}, err
	}
	before, err := e.Observe(ctx)
	if err != nil {
		return Result{}, err
	}
	before = before.Fit(budget)

	var res Result
	for i, a := range actions {
		if err := g.Allow(a, before); err != nil {
			return res, err
		}
		if err := e.Perform(ctx, a); err != nil {
			// The page as it stands is worth more than the failure alone: an
			// agent that sees the refs moved can retry, one that sees only an
			// error resends the same broken plan.
			if p, oerr := e.Observe(ctx); oerr == nil {
				fitted := p.Fit(budget)
				res.Page = &fitted
			}
			return res, fmt.Errorf("action %d (%s): %w", i+1, a.Describe(before), err)
		}
		res.Done++
	}

	if err := e.Settle(ctx); err != nil {
		return res, err
	}
	after, err := e.Observe(ctx)
	if err != nil {
		return res, err
	}
	after = after.Fit(budget)

	res.Change = Diff(before, after)
	// A re-render keeps the url, so the diff can come out longer than the page.
	if res.Change.Navigated || len(res.Change.Compact()) > len(after.Compact()) {
		res.Change.Navigated = true
		res.Page = &after
	}
	return res, nil
}

// Compact renders a result the way it is given to a model.
func (r Result) Compact() string {
	if r.Page != nil {
		if r.Change.Navigated {
			return "the page changed\n\n" + r.Page.Compact()
		}
		return r.Page.Compact()
	}
	return r.Change.Compact()
}
