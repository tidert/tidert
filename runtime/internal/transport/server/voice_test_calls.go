package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

const voiceTicketTTL = 60 * time.Second

type voiceTicket struct {
	userID, appID, sessionID string
	params                   url.Values
	expires                  time.Time
}

var voiceTickets sync.Map

func issueVoiceTicket(t voiceTicket) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	t.expires = time.Now().Add(voiceTicketTTL)
	voiceTickets.Store(id, t)
	voiceTickets.Range(func(k, v any) bool {
		if time.Now().After(v.(voiceTicket).expires) {
			voiceTickets.Delete(k)
		}
		return true
	})
	return id
}

func takeVoiceTicket(id string) (voiceTicket, bool) {
	v, ok := voiceTickets.LoadAndDelete(id)
	if !ok {
		return voiceTicket{}, false
	}
	t := v.(voiceTicket)
	if time.Now().After(t.expires) {
		return voiceTicket{}, false
	}
	return t, true
}

// POST /api/voice/test-calls {app_id, channel_app}
func (d *Daemon) startTestCall(w http.ResponseWriter, r *http.Request) {
	uid, ok := d.voiceLineOwner(w, r)
	if !ok {
		return
	}
	var req struct {
		AppID      string `json:"app_id"`
		ChannelApp string `json:"channel_app"`
		Identity   string `json:"identity"`
		Language   string `json:"language"`
		SessionID  string `json:"session_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	line := &models.VoiceLine{UserID: uid, Enabled: true}
	if err := d.applyVoiceLine(r.Context(), uid, line, voiceLineRequest{AppID: &req.AppID, ChannelApp: &req.ChannelApp, Identity: &req.Identity, Language: &req.Language}); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.SessionID != "" {
		st, err := d.requireOwnedSession(r.Context(), req.SessionID)
		if err != nil {
			writeError(w, errStatus(err), errCode(err), err.Error())
			return
		}
		st.RLock()
		sameApp := st.AppID == line.AppID
		st.RUnlock()
		if !sameApp {
			writeError(w, http.StatusBadRequest, "bad_request", "this session belongs to another app")
			return
		}
	}
	call, out, err := d.beginVoiceCall(r.Context(), line, "", "", req.SessionID, userCallerKey(uid))
	if err != nil {
		writeError(w, http.StatusBadGateway, "session_failed", err.Error())
		return
	}
	params := url.Values{}
	for _, k := range []string{"engine", "stt_model", "tts_model", "realtime_model", "turn_detection", "transcription_model", "voice", "language", "opening", "opening_cache", "greeting"} {
		if v, ok := out[k].(string); ok && v != "" {
			key := k
			switch k {
			case "voice":
				key = "tts_voice"
			case "language":
				key = "language"
			}
			params.Set(key, v)
		}
	}
	out["ticket"] = issueVoiceTicket(voiceTicket{userID: uid, appID: call.AppID, sessionID: call.SessionID, params: params})
	out["stream_path"] = "/api/public/voice/stream"
	writeJSON(w, http.StatusCreated, out)
}

// POST /api/voice/test-calls/{call_id}/end
func (d *Daemon) endTestCall(w http.ResponseWriter, r *http.Request) {
	uid, ok := d.voiceLineOwner(w, r)
	if !ok {
		return
	}
	var call models.VoiceCall
	if err := d.gdb.WithContext(r.Context()).First(&call, "id = ? AND user_id = ? AND line_id = ''", chi.URLParam(r, "call_id"), uid).Error; err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such test call")
		return
	}
	d.finishVoiceCall(context.WithoutCancel(r.Context()), &call)
	writeJSON(w, http.StatusOK, map[string]any{"call": call})
}

// GET /api/public/voice/stream?ticket=...&rate=16000
func (d *Daemon) voiceTicketStream(w http.ResponseWriter, r *http.Request) {
	t, ok := takeVoiceTicket(strings.TrimSpace(r.URL.Query().Get("ticket")))
	if !ok {
		http.Error(w, "invalid or expired ticket", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	for k, vs := range t.params {
		q[k] = vs
	}
	q.Del("ticket")
	r2 := r.Clone(withActor(withUserID(r.Context(), t.userID), "voice-ticket"))
	r2.URL.RawQuery = q.Encode()
	d.serveVoiceAudio(w, r2, t.appID, t.sessionID, t.userID, d.resolveGatewayJWT(r2))
}
