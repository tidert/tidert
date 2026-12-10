//go:build livekit

package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	lkproto "github.com/livekit/protocol/livekit"

	lktransport "github.com/fluxrt/fluxrt/runtime/internal/application/voice/transport/livekit"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

const voiceRoomTokenTTL = 10 * time.Minute

type voiceRoomLimits struct {
	rate, bitrate, participants int
	maxCall, joinWithin         time.Duration
}

func (d *Daemon) voiceRoomServer() (lktransport.Server, voiceRoomLimits) {
	lim := voiceRoomLimits{rate: 16000, bitrate: 24000, participants: 2, maxCall: 30 * time.Minute, joinWithin: time.Minute}
	if d.cfg == nil {
		return lktransport.Server{}, lim
	}
	c := d.cfg.Voice.LiveKit
	if c.Rate > 0 {
		lim.rate = c.Rate
	}
	if c.Bitrate > 0 {
		lim.bitrate = c.Bitrate
	}
	if c.Participants > 1 {
		lim.participants = c.Participants
	}
	if c.MaxMinutes > 0 {
		lim.maxCall = time.Duration(c.MaxMinutes) * time.Minute
	}
	if c.JoinSeconds > 0 {
		lim.joinWithin = time.Duration(c.JoinSeconds) * time.Second
	}
	return lktransport.Server{URL: c.URL, APIKey: c.APIKey, APISecret: c.APISecret}, lim
}

type voiceRoom struct{ cancel context.CancelFunc }

var voiceRooms sync.Map

func newVoiceRoomName() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "voice-" + hex.EncodeToString(b)
}

// POST /api/apps/{app_id}/sessions/{session_id}/voice/room
func (d *Daemon) openVoiceRoom(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	appID := chi.URLParam(r, "app_id")
	st, err := d.requireOwnedSession(r.Context(), sid)
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	st.RLock()
	sameApp := st.AppID == appID
	st.RUnlock()
	if !sameApp {
		writeError(w, http.StatusBadRequest, "bad_request", "this session belongs to another app")
		return
	}
	srv, lim := d.voiceRoomServer()
	if !srv.Configured() {
		writeError(w, http.StatusServiceUnavailable, "voice_rooms_unavailable", "voice rooms are not configured on this server")
		return
	}
	uid := userIDOf(r.Context())
	q := r.URL.Query()
	q.Set("rate", strconv.Itoa(lim.rate))
	r2 := r.Clone(r.Context())
	r2.URL.RawQuery = q.Encode()
	orch, opts, err := d.prepareVoiceCall(r2, appID, sid, uid, d.resolveGatewayJWT(r))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", err.Error())
		return
	}

	room := newVoiceRoomName()
	if err := srv.CreateRoom(r.Context(), lktransport.RoomSpec{Name: room, MaxParticipants: lim.participants, EmptyTimeout: lim.joinWithin, Departure: 10 * time.Second}); err != nil {
		slog.Warn("voice room: create failed", "session", sid, "err", err.Error())
		writeError(w, http.StatusBadGateway, "voice_room_failed", "the voice room could not be opened")
		return
	}
	token, err := srv.Token(lktransport.Grant{Room: room, Identity: uid, TTL: voiceRoomTokenTTL, Sources: []lkproto.TrackSource{lkproto.TrackSource_MICROPHONE}})
	if err != nil {
		_ = srv.DeleteRoom(context.WithoutCancel(r.Context()), room)
		writeError(w, http.StatusInternalServerError, "voice_room_failed", "the voice room could not be opened")
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), lim.maxCall)
	call, err := lktransport.Join(ctx, srv, lktransport.JoinOptions{Room: room, Caller: uid, Rate: lim.rate, Bitrate: lim.bitrate, JoinWithin: lim.joinWithin})
	if err != nil {
		cancel()
		_ = srv.DeleteRoom(context.WithoutCancel(r.Context()), room)
		slog.Warn("voice room: agent could not join", "session", sid, "err", err.Error())
		writeError(w, http.StatusBadGateway, "voice_room_failed", "the voice room could not be opened")
		return
	}
	handle := &voiceRoom{cancel: cancel}
	if prev, ok := voiceRooms.Swap(sid, handle); ok {
		prev.(*voiceRoom).cancel()
	}
	go func() {
		defer safego.Recover("server.openVoiceRoom")
		defer func() {
			voiceRooms.CompareAndDelete(sid, handle)
			cancel()
			_ = call.Close()
			dctx, dcancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = srv.DeleteRoom(dctx, room)
			dcancel()
		}()
		select {
		case <-call.Joined():
		case <-call.Done():
			return
		}
		slog.Info("voice room: caller joined", "app", appID, "session", sid, "room", room)
		_ = orch.Handle(ctx, call, opts)
	}()

	writeJSON(w, http.StatusCreated, map[string]any{
		"url":        srv.URL,
		"token":      token,
		"room":       room,
		"agent":      lktransport.AgentIdentity,
		"topic":      lktransport.DataTopic,
		"expires_in": int(voiceRoomTokenTTL / time.Second),
	})
}
