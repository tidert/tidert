package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

const (
	alertCustomerAsks    = "customer_asks"
	alertMessageFailed   = "message_failed"
	alertCustomerFlood   = "customer_flood"
	alertCustomerSuspect = "customer_suspect"
	alertCustomerBlocked = "customer_blocked"
	alertListMax         = 100
	alertParamMax        = 600
	pushTTL              = 24 * 60 * 60
	pushTemplatesMax     = 64 << 10
	pushPerOwnerMax      = 10
)

// alertKinds are the alerts an owner can receive; channel_alerts.go and
// watchdog.go add their own.
var alertKinds = map[string]bool{alertCustomerAsks: true, alertMessageFailed: true, alertCustomerFlood: true, alertCustomerSuspect: true, alertCustomerBlocked: true, alertHandedOver: true}

var alertPlaceholder = regexp.MustCompile(`\{(\w+)\}`)

const (
	vapidSecretUser = "__system__"
	vapidSecretApp  = "__push__"
)

var vapidMu sync.Mutex

func (d *Daemon) vapidKeys() (string, string) {
	pub, priv := strings.TrimSpace(os.Getenv("FLUXRT_VAPID_PUBLIC_KEY")), strings.TrimSpace(os.Getenv("FLUXRT_VAPID_PRIVATE_KEY"))
	if pub != "" && priv != "" {
		return pub, priv
	}
	st := d.ensureSecretStore()
	if !st.persists() {
		return "", ""
	}
	vapidMu.Lock()
	defer vapidMu.Unlock()
	pub, _ = st.get(vapidSecretUser, vapidSecretApp, "public")
	priv, _ = st.get(vapidSecretUser, vapidSecretApp, "private")
	if pub != "" && priv != "" {
		return pub, priv
	}
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return "", ""
	}
	st.set(vapidSecretUser, vapidSecretApp, "private", priv)
	st.set(vapidSecretUser, vapidSecretApp, "public", pub)
	return pub, priv
}

func vapidSubject() string {
	if s := strings.TrimPrefix(strings.TrimSpace(os.Getenv("FLUXRT_VAPID_SUBJECT")), "mailto:"); s != "" {
		return s
	}
	return "push@noreply.invalid"
}

func (d *Daemon) ownerAlert(owner, appID, sessionID, reference, kind string, params map[string]string) {
	d.ownerAlertMail(owner, appID, sessionID, reference, kind, params, true)
}

// ownerAlertMail is ownerAlert, with or without its e-mail: an alert the owner already got by e-mail once for the same
// matter still reaches the bell and the phone, never the mailbox again.
func (d *Daemon) ownerAlertMail(owner, appID, sessionID, reference, kind string, params map[string]string, mail bool) {
	if d.gdb == nil || owner == "" || !alertKinds[kind] {
		return
	}
	for k, v := range params {
		if r := []rune(strings.TrimSpace(v)); len(r) > alertParamMax {
			params[k] = string(r[:alertParamMax])
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if reference != "" {
		var n int64
		d.gdb.WithContext(ctx).Model(&models.OwnerAlert{}).Where("user_id = ? AND kind = ? AND reference = ? AND done_at IS NULL", owner, kind, reference).Count(&n)
		if n > 0 {
			return
		}
	}
	raw, _ := json.Marshal(params)
	alert := models.OwnerAlert{ID: uuid.NewString(), UserID: owner, Kind: kind, Params: string(raw), SessionID: sessionID, Reference: reference, CreatedAt: time.Now().UTC()}
	if d.gdb.WithContext(ctx).Create(&alert).Error != nil {
		return
	}
	note := map[string]string{"alert": kind, "alert_id": alert.ID}
	for k, v := range params {
		note[k] = v
	}
	d.emitNotification(owner, "owner", kind, sessionID, appID, note)
	go d.pushToDevices(alert, params, false)
}

func (d *Daemon) closeAlerts(ctx context.Context, owner, reference string) {
	if d.gdb == nil || owner == "" || reference == "" || !d.gdb.Migrator().HasTable(&models.OwnerAlert{}) {
		return
	}
	now := time.Now().UTC()
	d.gdb.WithContext(ctx).Model(&models.OwnerAlert{}).Where("user_id = ? AND reference = ? AND done_at IS NULL", owner, reference).Update("done_at", &now)
}

// pushServiceOf names the push service of a subscription by its endpoint's host: apple, google or mozilla.
func pushServiceOf(endpoint string) string {
	switch {
	case strings.Contains(endpoint, "push.apple.com"):
		return "apple"
	case strings.Contains(endpoint, "googleapis.com"):
		return "google"
	case strings.Contains(endpoint, "mozilla"):
		return "mozilla"
	}
	return "other"
}

func fillAlert(tpl string, params map[string]string) string {
	return strings.TrimSpace(alertPlaceholder.ReplaceAllStringFunc(tpl, func(m string) string {
		return params[strings.Trim(m, "{}")]
	}))
}

func (d *Daemon) pushToDevices(alert models.OwnerAlert, params map[string]string, reminder bool) int {
	pub, priv := d.vapidKeys()
	sent := 0
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var subs []models.PushSubscription
	d.gdb.WithContext(ctx).Where("user_id = ?", alert.UserID).Find(&subs)
	for _, s := range subs {
		var tpl map[string]string
		_ = json.Unmarshal([]byte(s.Templates), &tpl)
		if tpl == nil {
			tpl = map[string]string{}
		}
		title := fillAlert(firstNonEmpty(tpl[alert.Kind+"_title"], tpl["title"]), params)
		if reminder {
			title = strings.TrimSpace(firstNonEmpty(tpl["reminder"], "⏰") + " " + title)
		}
		body := fillAlert(tpl[alert.Kind], params)
		if title == "" && body == "" {
			continue
		}
		tag, link := alert.Kind+":"+firstNonEmpty(alert.Reference, alert.ID), "/?alert="+alert.ID
		// The mobile app: through Firebase, to Android and iPhone alike.
		if token, ok := strings.CutPrefix(s.Endpoint, nativePushPrefix); ok {
			switch err := d.sendNativePush(ctx, token, title, body, tag, link); {
			case err == nil:
				sent++
			case errors.Is(err, errNativeTokenGone):
				d.gdb.WithContext(ctx).Delete(&models.PushSubscription{}, "id = ?", s.ID)
			case d.logger != nil:
				d.logger.Warn("push: not sent to the app", "user", alert.UserID, "platform", s.Auth, "err", err.Error())
			}
			continue
		}
		if pub == "" || priv == "" {
			continue
		}
		payload, _ := json.Marshal(map[string]string{"title": title, "body": body, "tag": tag, "url": link})
		resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{Endpoint: s.Endpoint, Keys: webpush.Keys{P256dh: s.P256dh, Auth: s.Auth}},
			&webpush.Options{Subscriber: vapidSubject(), VAPIDPublicKey: pub, VAPIDPrivateKey: priv, TTL: pushTTL, Urgency: webpush.UrgencyHigh})
		if err != nil {
			if d.logger != nil {
				d.logger.Warn("push: not sent", "user", alert.UserID, "err", err.Error())
			}
			continue
		}
		_ = resp.Body.Close()
		// Gone, or made with another key than the one signing now (403): it never works again; the phone makes a new
		// one the next time the app opens.
		if resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
			if resp.StatusCode == http.StatusForbidden && d.logger != nil {
				d.logger.Warn("push: a subscription made with another key is dropped", "user", alert.UserID, "service", pushServiceOf(s.Endpoint))
			}
			d.gdb.WithContext(ctx).Delete(&models.PushSubscription{}, "id = ?", s.ID)
			continue
		}
		if resp.StatusCode < 300 {
			sent++
		} else if d.logger != nil {
			// Refused by Apple, Google or Mozilla (a key that does not match, a bad request, too many): said, so a
			// notification that never arrives can be traced.
			d.logger.Warn("push: refused by the push service", "user", alert.UserID, "status", resp.StatusCode, "service", pushServiceOf(s.Endpoint))
		}
	}
	return sent
}

func alertView(a models.OwnerAlert) map[string]any {
	var params map[string]string
	_ = json.Unmarshal([]byte(a.Params), &params)
	return map[string]any{"id": a.ID, "kind": a.Kind, "params": params, "session_id": a.SessionID, "reference": a.Reference, "created_at": a.CreatedAt}
}

// GET /api/owner/alerts — what the owner still has to handle.
func (d *Daemon) listOwnerAlerts(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	var rows []models.OwnerAlert
	if d.gdb.Migrator().HasTable(&models.OwnerAlert{}) {
		d.gdb.WithContext(r.Context()).Where("user_id = ? AND done_at IS NULL", userID).Order("created_at desc").Limit(alertListMax).Find(&rows)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, a := range rows {
		out = append(out, alertView(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": out})
}

// POST /api/owner/alerts/{id}/done
func (d *Daemon) doneOwnerAlert(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	now := time.Now().UTC()
	res := d.gdb.WithContext(r.Context()).Model(&models.OwnerAlert{}).Where("id = ? AND user_id = ? AND done_at IS NULL", chi.URLParam(r, "id"), userID).Update("done_at", &now)
	if res.Error != nil || res.RowsAffected == 0 {
		writeError(w, http.StatusNotFound, "not_found", "no such alert")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"done": true})
}

// GET /api/push/key — the public key the browser subscribes with; empty when phone notifications are off on this server.
func (d *Daemon) pushPublicKey(w http.ResponseWriter, r *http.Request) {
	pub, priv := d.vapidKeys()
	if priv == "" {
		pub = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": pub})
}

// POST /api/push/subscribe {endpoint, keys{p256dh, auth}, templates}
func (d *Daemon) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
		// Every browser's subscription carries it (most often null): it is read, never refused.
		ExpirationTime *float64 `json:"expirationTime"`
		Keys           struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		Templates map[string]string `json:"templates"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	u, err := url.Parse(req.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || req.Keys.P256dh == "" || req.Keys.Auth == "" || len(req.Endpoint) > 1024 {
		writeError(w, http.StatusBadRequest, "bad_subscription", "this is not a browser push subscription")
		return
	}
	tpl, _ := json.Marshal(req.Templates)
	if len(tpl) > pushTemplatesMax {
		writeError(w, http.StatusBadRequest, "bad_templates", "the notification texts are too long")
		return
	}
	ctx := r.Context()
	var existing models.PushSubscription
	d.gdb.WithContext(ctx).Where("endpoint = ?", req.Endpoint).Limit(1).Find(&existing)
	if existing.ID != "" {
		existing.UserID, existing.P256dh, existing.Auth, existing.Templates = userID, req.Keys.P256dh, req.Keys.Auth, string(tpl)
		d.gdb.WithContext(ctx).Save(&existing)
		writeJSON(w, http.StatusOK, map[string]any{"subscribed": true})
		return
	}
	var n int64
	d.gdb.WithContext(ctx).Model(&models.PushSubscription{}).Where("user_id = ?", userID).Count(&n)
	if n >= pushPerOwnerMax {
		var oldest models.PushSubscription
		d.gdb.WithContext(ctx).Where("user_id = ?", userID).Order("created_at").Limit(1).Find(&oldest)
		d.gdb.WithContext(ctx).Delete(&models.PushSubscription{}, "id = ?", oldest.ID)
	}
	sub := models.PushSubscription{ID: uuid.NewString(), UserID: userID, Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth, Templates: string(tpl), CreatedAt: time.Now().UTC()}
	if err := d.gdb.WithContext(ctx).Create(&sub).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"subscribed": true})
}

// POST /api/push/unsubscribe {endpoint}
func (d *Daemon) pushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	_ = readJSON(r, &req)
	d.gdb.WithContext(r.Context()).Delete(&models.PushSubscription{}, "endpoint = ? AND user_id = ?", req.Endpoint, userID)
	writeJSON(w, http.StatusOK, map[string]any{"subscribed": false})
}
