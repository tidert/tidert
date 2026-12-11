//go:build livekit

package server

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/livekit/protocol/auth"
	lkproto "github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

func TestVoiceRooms_ACallerGetsARoomForTheirOwnSessionWithTheAgentAlreadyInside(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Post("/api/voice/test-calls", d.startTestCall)
		r.Post("/api/apps/{app_id}/sessions/{session_id}/voice/room", d.openVoiceRoom)
	})
	code, out := h.do(t, "POST", "/api/voice/test-calls", "alice", map[string]any{"app_id": "chat", "identity": "sarah", "channel_app": "team-x", "language": "fr"})
	if code != 201 {
		t.Fatalf("session: %d %v", code, out)
	}
	sid := out["session_id"].(string)
	path := "/api/apps/chat/sessions/" + sid + "/voice/room"

	if code, out := h.do(t, "POST", path, "alice", map[string]any{}); code != 503 || out["error"] != "voice_rooms_unavailable" {
		t.Fatalf("without a voice server the room is refused plainly: %d %v", code, out)
	}

	url := os.Getenv("LIVEKIT_TEST_URL")
	if url == "" {
		t.Skip("LIVEKIT_TEST_URL not set")
	}
	key, secret := os.Getenv("LIVEKIT_TEST_KEY"), os.Getenv("LIVEKIT_TEST_SECRET")
	d.cfg.Voice.LiveKit = config.LiveKit{URL: url, APIKey: key, APISecret: secret, JoinSeconds: 5}

	if code, _ := h.do(t, "POST", path, "bob", map[string]any{}); code < 400 || code == 503 {
		t.Fatalf("nobody opens a room on someone else's session: %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/apps/other/sessions/"+sid+"/voice/room", "alice", map[string]any{}); code != 400 {
		t.Fatalf("a session is reached only through its own app: %d", code)
	}

	code, out = h.do(t, "POST", path, "alice", map[string]any{})
	if code != 201 || out["url"] != url || out["agent"] != "agent" || out["topic"] != "voice" {
		t.Fatalf("open: %d %v", code, out)
	}
	token, room := out["token"].(string), out["room"].(string)
	v, err := auth.ParseAPIToken(token)
	if err != nil {
		t.Fatal(err)
	}
	_, grants, err := v.Verify(secret)
	if err != nil || grants.Identity != "alice" || grants.Video.Room != room {
		t.Fatalf("the token is alice's, for this room only: %+v %v", grants, err)
	}
	if room == sid || len(room) < 20 {
		t.Fatalf("the room name never gives the session away: %s", room)
	}

	patient, err := lksdk.ConnectToRoomWithToken(url, token, lksdk.NewRoomCallback())
	if err != nil {
		t.Fatal(err)
	}
	defer patient.Disconnect()
	agentInside := false
	for _, p := range patient.GetRemoteParticipants() {
		agentInside = agentInside || p.Identity() == "agent"
	}
	if !agentInside {
		t.Fatal("the agent is waiting in the room when the caller arrives")
	}

	code, again := h.do(t, "POST", path, "alice", map[string]any{})
	if code != 201 || again["room"] == room {
		t.Fatalf("opening again gives a fresh room: %d %v", code, again)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		rooms, err := lksdk.NewRoomServiceClient(httpOf(url), key, secret).ListRooms(context.Background(), &lkproto.ListRoomsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		open := false
		for _, r := range rooms.Rooms {
			open = open || r.Name == room
		}
		if !open {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the previous room is closed when a new one opens")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func httpOf(u string) string {
	if len(u) > 5 && u[:5] == "ws://" {
		return "http://" + u[5:]
	}
	if len(u) > 6 && u[:6] == "wss://" {
		return "https://" + u[6:]
	}
	return u
}
