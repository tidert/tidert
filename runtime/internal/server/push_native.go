package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

// The mobile app (Android and iPhone) receives its alerts through Firebase Cloud Messaging. Its device token is kept
// beside the browsers' subscriptions, with this prefix in place of a push endpoint.
const nativePushPrefix = "fcm:"

var errNativeTokenGone = errors.New("the app is no longer on this phone")

// nativePushCredentials is the path of the Firebase service account JSON (never its content in the environment).
func nativePushCredentials() string { return strings.TrimSpace(os.Getenv("FLUXRT_FCM_CREDENTIALS")) }

var fcmAuth struct {
	sync.Mutex
	path    string
	project string
	tokens  oauth2.TokenSource
}

func fcmSource(ctx context.Context) (string, oauth2.TokenSource, error) {
	path := nativePushCredentials()
	if path == "" {
		return "", nil, errors.New("app notifications are not set up on this server")
	}
	fcmAuth.Lock()
	defer fcmAuth.Unlock()
	if fcmAuth.tokens != nil && fcmAuth.path == path {
		return fcmAuth.project, fcmAuth.tokens, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, fmt.Errorf("the Firebase credentials cannot be read: %w", err)
	}
	var meta struct {
		ProjectID string `json:"project_id"`
	}
	if json.Unmarshal(raw, &meta) != nil || meta.ProjectID == "" {
		return "", nil, errors.New("the Firebase credentials name no project")
	}
	creds, err := google.CredentialsFromJSON(context.WithoutCancel(ctx), raw, "https://www.googleapis.com/auth/firebase.messaging")
	if err != nil {
		return "", nil, fmt.Errorf("the Firebase credentials are not valid: %w", err)
	}
	fcmAuth.path, fcmAuth.project, fcmAuth.tokens = path, meta.ProjectID, oauth2.ReuseTokenSource(nil, creds.TokenSource)
	return fcmAuth.project, fcmAuth.tokens, nil
}

var fcmEndpoint = "https://fcm.googleapis.com/v1/projects/%s/messages:send"

// sendNativePush sends one alert to the app on one phone. A token Firebase no longer knows is errNativeTokenGone.
func (d *Daemon) sendNativePush(ctx context.Context, token, title, body, tag, link string) error {
	project, src, err := fcmSource(ctx)
	if err != nil {
		return err
	}
	tok, err := src.Token()
	if err != nil {
		return fmt.Errorf("no Firebase access: %w", err)
	}
	msg := map[string]any{"message": map[string]any{
		"token":        token,
		"notification": map[string]string{"title": title, "body": body},
		"data":         map[string]string{"url": link, "tag": tag},
		"android":      map[string]any{"priority": "HIGH", "notification": map[string]any{"tag": tag, "sound": "default"}},
		"apns": map[string]any{
			"headers": map[string]string{"apns-priority": "10", "apns-collapse-id": cut(tag, 64)},
			"payload": map[string]any{"aps": map[string]any{"sound": "default"}},
		},
	}}
	raw, _ := json.Marshal(msg)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf(fcmEndpoint, project), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 {
		return nil
	}
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode == http.StatusNotFound || strings.Contains(string(out), "UNREGISTERED") {
		return errNativeTokenGone
	}
	return fmt.Errorf("Firebase answered %d: %s", resp.StatusCode, cut(strings.TrimSpace(string(out)), 200))
}

// POST /api/push/native {token, platform, templates} — the mobile app on a phone asks for its alerts.
func (d *Daemon) pushSubscribeNative(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	var req struct {
		Token     string            `json:"token"`
		Platform  string            `json:"platform"`
		Templates map[string]string `json:"templates"`
	}
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	platform := strings.ToLower(strings.TrimSpace(req.Platform))
	if req.Token == "" || len(req.Token) > 1000 || (platform != "android" && platform != "ios") {
		writeError(w, http.StatusBadRequest, "bad_token", "this is not the app's notification token")
		return
	}
	tpl, _ := json.Marshal(req.Templates)
	if len(tpl) > pushTemplatesMax {
		writeError(w, http.StatusBadRequest, "bad_templates", "the notification texts are too long")
		return
	}
	ctx := r.Context()
	endpoint := nativePushPrefix + req.Token
	var existing models.PushSubscription
	d.gdb.WithContext(ctx).Where("endpoint = ?", endpoint).Limit(1).Find(&existing)
	if existing.ID != "" {
		existing.UserID, existing.Auth, existing.Templates = userID, platform, string(tpl)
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
	sub := models.PushSubscription{ID: uuid.NewString(), UserID: userID, Endpoint: endpoint, P256dh: "app", Auth: platform, Templates: string(tpl), CreatedAt: time.Now().UTC()}
	if err := d.gdb.WithContext(ctx).Create(&sub).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"subscribed": true})
}
