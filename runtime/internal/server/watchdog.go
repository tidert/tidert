package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/brand"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

// The team's watch: every few minutes, whether every channel a business connected still works and every customer who
// wrote got an answer. What goes wrong is told to the team (bell, e-mail, Telegram) while it lasts, and closed by
// itself once it is fixed. It only reads and tells: it never changes a business. Off until FLUXRT_WATCHDOG_USERS names
// who receives it.

const (
	alertWatchUnanswered = "watch_unanswered"
	alertWatchChannel    = "watch_channel"
	alertWatchBackup     = "watch_backup"

	watchEvery  = 5 * time.Minute
	watchQuiet  = 5 * time.Minute // a customer waiting longer than this is told
	watchWindow = 3 * time.Hour   // how far back customers are looked at
	watchMax    = 400

	backupLate = 30 * time.Hour // a nightly backup that has not succeeded for this long is told
	backupRef  = "watch:backup"
)

func init() {
	alertKinds[alertWatchUnanswered] = true
	alertKinds[alertWatchChannel] = true
	alertKinds[alertWatchBackup] = true
}

// watchUsers are the team accounts the watch tells.
func watchUsers() []string {
	var out []string
	for _, u := range strings.Split(os.Getenv("FLUXRT_WATCHDOG_USERS"), ",") {
		if u = strings.TrimSpace(u); u != "" {
			out = append(out, u)
		}
	}
	return out
}

func (d *Daemon) startWatchdog(ctx context.Context) {
	if len(watchUsers()) == 0 || d.gdb == nil {
		return
	}
	go func() {
		t := time.NewTicker(watchEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				d.watchOnce(ctx, time.Now())
			}
		}
	}()
}

// watchOnce is one round, bounded in time; a failure inside it is logged, never fatal.
func (d *Daemon) watchOnce(parent context.Context, now time.Time) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	defer func() {
		if r := recover(); r != nil && d.logger != nil {
			d.logger.Error("watchdog: a round failed", "panic", fmt.Sprint(r))
		}
	}()
	d.watchChannels(ctx)
	d.watchAnswers(ctx, now)
	d.watchBackup(ctx, now)
}

// watchBackup tells the team when the nightly backup has not succeeded for too long. The backup writes the time of
// its last success (unix seconds) in the file FLUXRT_WATCHDOG_BACKUP_FILE names; unset, nothing is watched.
func (d *Daemon) watchBackup(ctx context.Context, now time.Time) {
	path := strings.TrimSpace(os.Getenv("FLUXRT_WATCHDOG_BACKUP_FILE"))
	if path == "" {
		return
	}
	var last time.Time
	if raw, err := os.ReadFile(path); err == nil {
		if secs, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && secs > 0 {
			last = time.Unix(secs, 0)
		}
	}
	if !last.IsZero() && now.Sub(last) < backupLate {
		d.watchClear(ctx, backupRef)
		return
	}
	hours, when := "?", "jamais"
	if !last.IsZero() {
		hours, when = fmt.Sprint(int(now.Sub(last).Hours())), last.UTC().Format("2006-01-02 15:04")+" UTC"
	}
	d.watchRaise(ctx, backupRef, alertWatchBackup, map[string]string{"hours": hours, "last": when},
		fmt.Sprintf("Pas de sauvegarde réussie depuis %s h (dernière : %s)", hours, when))
}

func watchLineRef(id string) string    { return "watch:line:" + id }
func watchAnswerRef(sid string) string { return "watch:answer:" + sid }

// watchChannels tells every connected WhatsApp that has a problem, and closes it once it is gone.
func (d *Daemon) watchChannels(ctx context.Context) {
	if !d.gdb.Migrator().HasTable(&models.WhatsAppLine{}) {
		return
	}
	var lines []models.WhatsAppLine
	d.gdb.WithContext(ctx).Where("enabled = ?", true).Limit(watchMax).Find(&lines)
	down := map[string]bool{}
	defer func() {
		if len(lines) < watchMax {
			d.watchCloseStale(ctx, "watch:line:", down)
		}
	}()
	for _, l := range lines {
		ref := watchLineRef(l.ID)
		if l.Problem == "" {
			d.watchClear(ctx, ref)
			continue
		}
		down[ref] = true
		account := firstNonEmpty(d.companyNameOf(ctx, l.UserID), l.UserID)
		d.watchRaise(ctx, ref, alertWatchChannel, map[string]string{"name": account, "channel": "WhatsApp +" + l.Number, "detail": firstNonEmpty(l.ProblemDetail, l.Problem)},
			fmt.Sprintf("WhatsApp down for %s (+%s): %s", account, l.Number, firstNonEmpty(l.ProblemDetail, l.Problem)))
	}
}

// watchAnswers tells every customer who wrote and is still waiting for an answer, on any channel, with why the
// agent did not answer when it can be told.
func (d *Daemon) watchAnswers(ctx context.Context, now time.Time) {
	if d.sessionStore == nil || !d.gdb.Migrator().HasTable(&models.Customer{}) {
		return
	}
	var rows []models.Customer
	d.gdb.WithContext(ctx).Where("last_contact_at > ? AND forgotten_at IS NULL", now.Add(-watchWindow)).Order("last_contact_at desc").Limit(watchMax).Find(&rows)
	waitingNow := map[string]bool{}
	for _, c := range rows {
		if ctx.Err() != nil {
			return
		}
		waiting, since := d.customerWaiting(c.SessionID)
		ref := watchAnswerRef(c.SessionID)
		if !waiting || now.Sub(since) < watchQuiet {
			d.watchClear(ctx, ref)
			continue
		}
		// A turn still running, the owner who took the conversation, or the agent's own pause hours are not a fault.
		if d.sessionRunner != nil && d.sessionRunner.IsRunning(c.SessionID) {
			waitingNow[ref] = true
			continue
		}
		if d.threadPaused(ctx, c.SessionID) || d.holdsCustomerTurn(ctx, c.UserID, c.AppID, c.SessionID) {
			d.watchClear(ctx, ref)
			continue
		}
		waitingNow[ref] = true
		account := firstNonEmpty(d.companyNameOf(ctx, c.UserID), c.UserID)
		why := d.whyNoAnswer(ctx, c.UserID)
		minutes := fmt.Sprint(int(now.Sub(since).Minutes()))
		d.watchRaise(ctx, ref, alertWatchUnanswered, map[string]string{"name": account, "customer": firstNonEmpty(c.Name, "a customer"), "channel": c.LastChannel, "minutes": minutes, "reason": why},
			fmt.Sprintf("No answer for %s min for %s: %s (%s). Reason: %s", minutes, account, firstNonEmpty(c.Name, "a customer"), c.LastChannel, firstNonEmpty(why, "unknown")))
	}
	// A full page may have left customers unread: none of their alerts is closed on a guess.
	if len(rows) < watchMax {
		d.watchCloseStale(ctx, "watch:answer:", waitingNow)
	}
}

// watchCloseStale closes the team's open alerts of one kind of subject that this round no longer finds in fault: a
// customer gone out of the window, a line turned off. Left open, they would also hide that subject's next incident.
func (d *Daemon) watchCloseStale(ctx context.Context, prefix string, still map[string]bool) {
	if ctx.Err() != nil {
		return
	}
	for _, u := range watchUsers() {
		// Open ones, and ones the team set aside whose fault was never seen gone: both end with their subject.
		var refs []string
		d.gdb.WithContext(ctx).Model(&models.OwnerAlert{}).Where("user_id = ? AND reference LIKE ? AND params NOT LIKE ?", u, prefix+"%", "%"+watchClearedMark+"%").
			Distinct().Pluck("reference", &refs)
		for _, ref := range refs {
			if !still[ref] {
				d.closeAlerts(ctx, u, ref)
				d.watchMarkCleared(ctx, u, ref)
			}
		}
	}
}

// customerWaiting says whether the last thing the customer wrote has no answer after it, and since when.
func (d *Daemon) customerWaiting(sid string) (bool, time.Time) {
	if sid == "" {
		return false, time.Time{}
	}
	// Peek, not State: looking every few minutes must never keep a conversation in memory.
	st, err := d.sessionStore.Peek(sid)
	if err != nil || st == nil {
		return false, time.Time{}
	}
	st.RLock()
	defer st.RUnlock()
	for i := len(st.Messages) - 1; i >= 0; i-- {
		m := st.Messages[i]
		switch {
		case m.Role == "assistant" && cutReply(m.Content):
			continue
		case m.Role == "assistant" && strings.TrimSpace(m.Content) != "":
			return false, time.Time{}
		case m.Role == "user" && strings.HasPrefix(m.Content, ownerReplyPrefix):
			return false, time.Time{}
		case m.Role == "user" && !m.Internal && !strings.HasPrefix(m.Content, ownerNotePrefix):
			return true, time.Unix(0, m.TsUnixNano)
		}
	}
	return false, time.Time{}
}

// cutReply is what the runtime keeps of a turn that stopped on the way (a model failing mid-answer, a turn stuck
// past the safety window): it is no answer to the customer.
func cutReply(content string) bool {
	return strings.Contains(content, `<fluxrt-directive type="interrupted"`) || strings.HasPrefix(strings.TrimSpace(content), "[Turn stopped:")
}

// watchRaise tells every team account once while the problem lasts; Telegram only when it is new.
func (d *Daemon) watchRaise(ctx context.Context, ref, kind string, params map[string]string, text string) {
	users := watchUsers()
	if len(users) == 0 {
		return
	}
	var open int64
	d.gdb.WithContext(ctx).Model(&models.OwnerAlert{}).Where("user_id = ? AND reference = ? AND done_at IS NULL", users[0], ref).Count(&open)
	// One alert per fault: one the team already saw and set aside while the fault goes on is not raised again; it
	// comes back only once the fault was gone (watchClear) and returns.
	if open == 0 {
		var last models.OwnerAlert
		d.gdb.WithContext(ctx).Where("user_id = ? AND reference = ?", users[0], ref).Order("created_at desc").Limit(1).Find(&last)
		if last.ID != "" && last.DoneAt != nil && !strings.Contains(last.Params, watchClearedMark) {
			return
		}
	}
	for _, u := range users {
		p := map[string]string{}
		for k, v := range params {
			p[k] = v
		}
		d.ownerAlert(u, d.teamAlertApp(), "", ref, kind, p)
	}
	if open == 0 {
		go watchTelegram(text)
		if d.logger != nil {
			d.logger.Warn("watchdog: " + text)
		}
	}
}

func (d *Daemon) watchClear(ctx context.Context, ref string) {
	for _, u := range watchUsers() {
		d.closeAlerts(ctx, u, ref)
		d.watchMarkCleared(ctx, u, ref)
	}
}

// watchClearedMark notes on a watch alert that its fault is gone, so the next fault of the same subject is told.
const watchClearedMark = `"watch_cleared"`

func (d *Daemon) watchMarkCleared(ctx context.Context, user, ref string) {
	var last models.OwnerAlert
	if d.gdb.WithContext(ctx).Where("user_id = ? AND reference = ?", user, ref).Order("created_at desc").Limit(1).Find(&last).Error != nil || last.ID == "" ||
		strings.Contains(last.Params, watchClearedMark) {
		return
	}
	p := map[string]string{}
	_ = json.Unmarshal([]byte(last.Params), &p)
	p["watch_cleared"] = "1"
	raw, _ := json.Marshal(p)
	d.gdb.WithContext(ctx).Model(&models.OwnerAlert{}).Where("id = ?", last.ID).Update("params", string(raw))
}

// watchTelegram sends the team a line on Telegram when a bot is set; nothing is logged of its token.
func watchTelegram(text string) {
	token, chat := strings.TrimSpace(os.Getenv("FLUXRT_WATCHDOG_TELEGRAM_TOKEN")), strings.TrimSpace(os.Getenv("FLUXRT_WATCHDOG_TELEGRAM_CHAT"))
	if token == "" || chat == "" {
		return
	}
	body, _ := json.Marshal(map[string]any{"chat_id": chat, "text": brand.Name() + " · " + text, "disable_web_page_preview": true})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if res, err := http.DefaultClient.Do(req); err == nil {
		res.Body.Close()
	}
}
