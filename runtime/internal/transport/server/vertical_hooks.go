package server

import (
	"context"
	"net/http"
	"time"
)

// Optional capabilities. A vertical implements any of these small interfaces to
// take part in what the platform does; the platform asks every vertical that
// implements one. Without a vertical, each hook keeps the platform's default,
// written next to it.

// CustomerMessageShaper rewrites a customer's message before the agent reads it.
// Default: unchanged.
type CustomerMessageShaper interface {
	ShapeCustomerMessage(ctx context.Context, userID, text string) string
}

func (d *Daemon) shapeCustomerMessage(ctx context.Context, userID, text string) string {
	for _, v := range d.verticals() {
		if h, ok := v.(CustomerMessageShaper); ok {
			text = h.ShapeCustomerMessage(ctx, userID, text)
		}
	}
	return text
}

// GuardSettingsSource gives an owner's settings for the customer guard
// (customer_guard.go). Default: on, with the default report threshold (0).
type GuardSettingsSource interface {
	GuardSettings(ctx context.Context, owner string) (off bool, reports int)
}

func (d *Daemon) guardSettings(ctx context.Context, owner string) (off bool, reports int) {
	for _, v := range d.verticals() {
		if h, ok := v.(GuardSettingsSource); ok {
			return h.GuardSettings(ctx, owner)
		}
	}
	return false, 0
}

// CustomerMessageObserver learns of every customer message entering its
// conversation on a channel. Default: nothing.
type CustomerMessageObserver interface {
	CustomerMessageIn(ctx context.Context, owner, customer, text string)
}

func (d *Daemon) customerMessageIn(ctx context.Context, owner, customer, text string) {
	for _, v := range d.verticals() {
		if h, ok := v.(CustomerMessageObserver); ok {
			h.CustomerMessageIn(ctx, owner, customer, text)
		}
	}
}

// CustomerTurnPolicy decides whether the agent answers a customer.
// AdmitsCustomerTurn is asked once when a message arrives (false: never
// answered); HoldsCustomerTurn while the vertical holds the agent back.
// Defaults: admitted, not held.
type CustomerTurnPolicy interface {
	AdmitsCustomerTurn(ctx context.Context, owner, appID, sessionID, channel, lineID string) bool
	HoldsCustomerTurn(ctx context.Context, owner, appID, sessionID string) bool
}

func (d *Daemon) admitsCustomerTurn(ctx context.Context, owner, appID, sessionID, channel, lineID string) bool {
	for _, v := range d.verticals() {
		if h, ok := v.(CustomerTurnPolicy); ok && !h.AdmitsCustomerTurn(ctx, owner, appID, sessionID, channel, lineID) {
			return false
		}
	}
	return true
}

func (d *Daemon) holdsCustomerTurn(ctx context.Context, owner, appID, sessionID string) bool {
	for _, v := range d.verticals() {
		if h, ok := v.(CustomerTurnPolicy); ok && h.HoldsCustomerTurn(ctx, owner, appID, sessionID) {
			return true
		}
	}
	return false
}

// CustomerReplyShaper changes the agent's replies before they go out to a
// customer. Default: unchanged.
type CustomerReplyShaper interface {
	ShapeCustomerReplies(ctx context.Context, owner, sessionID string, texts []string) []string
}

func (d *Daemon) shapeCustomerReplies(ctx context.Context, owner, sessionID string, texts []string) []string {
	for _, v := range d.verticals() {
		if h, ok := v.(CustomerReplyShaper); ok {
			texts = h.ShapeCustomerReplies(ctx, owner, sessionID, texts)
		}
	}
	return texts
}

// CustomerPacing sets how often a customer may write and how long the agent
// stays quiet after the owner answered by hand. CustomerHourlyLimit: 0 keeps
// the default. OwnerReplyPause: ok=false keeps the default.
type CustomerPacing interface {
	CustomerHourlyLimit(ctx context.Context, owner string) int
	OwnerReplyPause(ctx context.Context, owner string) (pause time.Duration, ok bool)
}

func (d *Daemon) customerHourlyLimit(ctx context.Context, owner string) int {
	for _, v := range d.verticals() {
		if h, ok := v.(CustomerPacing); ok {
			if n := h.CustomerHourlyLimit(ctx, owner); n > 0 {
				return n
			}
		}
	}
	return 0
}

func (d *Daemon) ownerReplyPauseOf(ctx context.Context, owner string) (time.Duration, bool) {
	for _, v := range d.verticals() {
		if h, ok := v.(CustomerPacing); ok {
			if p, set := h.OwnerReplyPause(ctx, owner); set {
				return p, true
			}
		}
	}
	return 0, false
}

// CustomerBriefer adds lines to what the agent reads about a customer's
// conversation at each turn. Default: none.
type CustomerBriefer interface {
	CustomerBriefing(ctx context.Context, owner, sessionID string) []string
}

func (d *Daemon) customerBriefing(ctx context.Context, owner, sessionID string) []string {
	var out []string
	for _, v := range d.verticals() {
		if h, ok := v.(CustomerBriefer); ok {
			out = append(out, h.CustomerBriefing(ctx, owner, sessionID)...)
		}
	}
	return out
}

// WebVisitors follows the visitors who write from a page: their messages and
// the owner a visitor's conversation belongs to. Defaults: nothing, no owner.
type WebVisitors interface {
	WebCustomerMessage(ctx context.Context, e *embedUser, sessionID string)
	VisitorOwner(ctx context.Context, sessionID string) string
}

func (d *Daemon) webCustomerMessage(ctx context.Context, e *embedUser, sessionID string) {
	for _, v := range d.verticals() {
		if h, ok := v.(WebVisitors); ok {
			h.WebCustomerMessage(ctx, e, sessionID)
		}
	}
}

func (d *Daemon) visitorOwner(ctx context.Context, sessionID string) string {
	for _, v := range d.verticals() {
		if h, ok := v.(WebVisitors); ok {
			if owner := h.VisitorOwner(ctx, sessionID); owner != "" {
				return owner
			}
		}
	}
	return ""
}

// ChannelConnectGate may refuse a new channel (answering the request itself).
// Default: accepted.
type ChannelConnectGate interface {
	RefuseChannelConnect(w http.ResponseWriter, r *http.Request, userID, channel string) bool
}

func (d *Daemon) refuseChannelConnect(w http.ResponseWriter, r *http.Request, userID, channel string) bool {
	for _, v := range d.verticals() {
		if h, ok := v.(ChannelConnectGate); ok && h.RefuseChannelConnect(w, r, userID, channel) {
			return true
		}
	}
	return false
}

// TurnObserver learns of the end of every agent turn, answered or failed.
// Default: nothing.
type TurnObserver interface {
	TurnFinished(ctx context.Context, sessionID, appID, userID, userJWT string, turnErr error)
}

func (d *Daemon) turnFinished(ctx context.Context, sessionID, appID, userID, userJWT string, turnErr error) {
	for _, v := range d.verticals() {
		if h, ok := v.(TurnObserver); ok {
			h.TurnFinished(ctx, sessionID, appID, userID, userJWT, turnErr)
		}
	}
}

// CompanyFacts lets a vertical add to what agents know about a company, keep
// some of the company sheet's keys out of the agents' brief, and refuse
// answers to the sheet it manages elsewhere. Defaults: nothing added, nothing
// hidden, nothing refused.
type CompanyFacts interface {
	AddCompanyFacts(ctx context.Context, owner string, company map[string]any)
	HiddenCompanyKeys() []string
	RefuseCompanyAnswers(answers map[string]*sheetAnswer) (code, message string, refused bool)
}

func (d *Daemon) addCompanyFacts(ctx context.Context, owner string, company map[string]any) {
	for _, v := range d.verticals() {
		if h, ok := v.(CompanyFacts); ok {
			h.AddCompanyFacts(ctx, owner, company)
		}
	}
}

func (d *Daemon) refuseCompanyAnswers(answers map[string]*sheetAnswer) (string, string, bool) {
	for _, v := range d.verticals() {
		if h, ok := v.(CompanyFacts); ok {
			if code, msg, refused := h.RefuseCompanyAnswers(answers); refused {
				return code, msg, true
			}
		}
	}
	return "", "", false
}

// hiddenCompanyKeys is read where no daemon is at hand (workBriefFit): it asks
// the registered verticals' types, which answer without state.
func hiddenCompanyKeys() []string {
	var out []string
	for _, f := range verticalFactories {
		if h, ok := f(nil).(CompanyFacts); ok {
			out = append(out, h.HiddenCompanyKeys()...)
		}
	}
	return out
}

// PhoneObserver learns of every phone number an owner proved is theirs.
// Default: nothing.
type PhoneObserver interface {
	PhoneVerified(ctx context.Context, owner, phone string, at time.Time)
}

func (d *Daemon) phoneNumberProven(ctx context.Context, owner, phone string, at time.Time) {
	for _, v := range d.verticals() {
		if h, ok := v.(PhoneObserver); ok {
			h.PhoneVerified(ctx, owner, phone, at)
		}
	}
}

// WatchExplainer helps the team's watch (watchdog.go): why an owner's agent
// did not answer, and which app the team's alerts belong to. Defaults: no
// explanation, no app.
type WatchExplainer interface {
	WhyNoAnswer(ctx context.Context, owner string) string
	TeamAlertApp() string
}

func (d *Daemon) whyNoAnswer(ctx context.Context, owner string) string {
	for _, v := range d.verticals() {
		if h, ok := v.(WatchExplainer); ok {
			if why := h.WhyNoAnswer(ctx, owner); why != "" {
				return why
			}
		}
	}
	return ""
}

func (d *Daemon) teamAlertApp() string {
	for _, v := range d.verticals() {
		if h, ok := v.(WatchExplainer); ok {
			if app := h.TeamAlertApp(); app != "" {
				return app
			}
		}
	}
	return ""
}

// BoardOwner marks the task boards a vertical owns (locked for edits from the
// platform's board API, and scoped to the vertical's servers). Read without a
// daemon, like hiddenCompanyKeys. Default: none.
type BoardOwner interface {
	OwnsBoard(name string) bool
}

func isVerticalBoard(name string) bool {
	for _, f := range verticalFactories {
		if h, ok := f(nil).(BoardOwner); ok && h.OwnsBoard(name) {
			return true
		}
	}
	return false
}

// InboundFilter keeps the agent out of some inbound messages (a number the
// vertical knows is not a customer's). Default: none ignored.
type InboundFilter interface {
	IgnoresInbound(ctx context.Context, number string) bool
}

func (d *Daemon) ignoresInbound(ctx context.Context, number string) bool {
	for _, v := range d.verticals() {
		if h, ok := v.(InboundFilter); ok && h.IgnoresInbound(ctx, number) {
			return true
		}
	}
	return false
}
