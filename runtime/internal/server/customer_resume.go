package server

import (
	"context"
	"time"

	persistdb "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

// After a restart (a deploy, a crash), every customer who wrote on a messaging app in the last hours and is
// still waiting for the agent gets their answer: the daemon finds those conversations and runs the agent.

const (
	customerResumeWindow = 2 * time.Hour
	customerResumeDelay  = 20 * time.Second
	customerResumeMax    = 500
)

type waitingCustomer struct{ session, app, owner string }

// resumeUnansweredCustomers runs once, shortly after boot, once the gateway and the runner are up.
func (d *Daemon) resumeUnansweredCustomers(ctx context.Context) {
	ctx = persistdb.Background(ctx)
	if d.gdb == nil || d.sessionRunner == nil {
		return
	}
	select {
	case <-time.After(customerResumeDelay):
	case <-ctx.Done():
		return
	}
	// First the WhatsApp messages a restart left on the way: handled now, they reach their conversation and their agent.
	d.replayWhatsAppInbox(ctx)
	// Then the customers a restart left waiting: their agent answers them now.
	since := time.Now().UTC().Add(-customerResumeWindow)
	resumed := 0
	for _, w := range d.waitingCustomers(ctx, since) {
		if ctx.Err() != nil {
			return
		}
		if d.sessionRunner.IsRunning(w.session) || !d.lastMessageUnanswered(w.session) || d.deskPaused(ctx, w.session) || d.holdsCustomerTurn(ctx, w.owner, w.app, w.session) {
			continue
		}
		// Without the owner's background key the agent cannot run alone: the customer is answered at the owner's next visit.
		jwt := d.wakeJWT(ctx, w.owner, "")
		if jwt == "" {
			continue
		}
		d.runTurnAsyncMsg(w.session, w.app, w.owner, jwt, "", "", "", "", "", 0)
		resumed++
		// A few at a time: a restart never floods the model with every waiting customer at once.
		if resumed%10 == 0 {
			select {
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
				return
			}
		}
	}
	if resumed > 0 && d.logger != nil {
		d.logger.Info("customers: answered the ones still waiting after a restart", "count", resumed)
	}
}

// waitingCustomers lists the customer conversations of every messaging app with a message in the window.
func (d *Daemon) waitingCustomers(ctx context.Context, since time.Time) []waitingCustomer {
	var out []waitingCustomer
	seen := map[string]bool{}
	add := func(session, app, owner string) {
		if session != "" && app != "" && owner != "" && !seen[session] {
			seen[session] = true
			out = append(out, waitingCustomer{session, app, owner})
		}
	}
	if d.gdb.WithContext(ctx).Migrator().HasTable(&models.WhatsAppThread{}) {
		var rows []models.WhatsAppThread
		d.gdb.WithContext(ctx).Where("last_inbound > ?", since).Order("last_inbound desc").Limit(customerResumeMax).Find(&rows)
		apps := map[string]string{}
		for _, t := range rows {
			app, ok := apps[t.LineID]
			if !ok {
				var l models.WhatsAppLine
				d.gdb.WithContext(ctx).Where("id = ?", t.LineID).Limit(1).Find(&l)
				app = l.AppID
				if !l.Enabled {
					app = ""
				}
				apps[t.LineID] = app
			}
			add(t.SessionID, app, t.UserID)
		}
	}
	if d.gdb.WithContext(ctx).Migrator().HasTable(&models.TelegramThread{}) {
		var rows []models.TelegramThread
		d.gdb.WithContext(ctx).Where("last_inbound > ?", since).Order("last_inbound desc").Limit(customerResumeMax).Find(&rows)
		apps := map[string]string{}
		for _, t := range rows {
			app, ok := apps[t.LineID]
			if !ok {
				var l models.TelegramLine
				d.gdb.WithContext(ctx).Where("id = ?", t.LineID).Limit(1).Find(&l)
				app = l.AppID
				if !l.Enabled {
					app = ""
				}
				apps[t.LineID] = app
			}
			add(t.SessionID, app, t.UserID)
		}
	}
	if d.gdb.WithContext(ctx).Migrator().HasTable(&models.MetaThread{}) {
		var rows []models.MetaThread
		d.gdb.WithContext(ctx).Where("last_inbound > ?", since).Order("last_inbound desc").Limit(customerResumeMax).Find(&rows)
		apps := map[string]string{}
		for _, t := range rows {
			app, ok := apps[t.PageID]
			if !ok {
				var p models.MetaPage
				d.gdb.WithContext(ctx).Where("page_id = ? AND user_id = ?", t.PageID, t.UserID).Limit(1).Find(&p)
				app = p.AppID
				if !p.Enabled {
					app = ""
				}
				apps[t.PageID] = app
			}
			add(t.SessionID, app, t.UserID)
		}
	}
	return out
}
