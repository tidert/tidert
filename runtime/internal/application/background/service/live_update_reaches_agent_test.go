package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter/cron"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/channels"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/daemonclient"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/processor"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/store"
)

// liveFakeDaemon stands in for fluxrtd's own API - the real boundary a
// dashboard edit has to cross to actually reach the agent: a real
// ChannelProcessor.Process() call ends here, the same HTTP shape the real
// daemon exposes (POST .../blobs, POST .../sessions).
type liveFakeDaemon struct {
	mu          sync.Mutex
	sessions    []map[string]json.RawMessage
	blobUploads int
}

func (f *liveFakeDaemon) server(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/blobs"):
			data, _ := io.ReadAll(r.Body)
			mime := r.Header.Get("Content-Type")
			f.blobUploads++
			sum := sha256.Sum256(data)
			liveWriteJSON(w, 201, map[string]any{"hash": hex.EncodeToString(sum[:]), "mime": mime, "size": len(data)})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/sessions"):
			raw, _ := io.ReadAll(r.Body)
			m := map[string]json.RawMessage{}
			_ = json.Unmarshal(raw, &m)
			f.sessions = append(f.sessions, m)
			liveWriteJSON(w, 200, map[string]any{"session_id": "x", "first_message": map[string]any{"seq": 2}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/history"):
			// AwaitTurnOutcome only counts events with seq > afterSeq (2,
			// from first_message above) - a turn_ended at or below that seq
			// is silently ignored and it polls for the full 30s grace
			// window before giving up, which is what made this test take
			// 60s (30s x 2 fires) before this event's seq was bumped past it.
			liveWriteJSON(w, 200, map[string]any{
				"turn_active": false,
				"messages":    []map[string]any{{"seq": 2, "role": "assistant", "content": "ok"}},
				"events":      []map[string]any{{"seq": 6, "type": "turn_ended"}},
			})
		default:
			liveWriteJSON(w, 404, map[string]any{})
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func liveWriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// newLiveCronRearm mirrors cmd/fluxrt-background/main.go's rearmFunc cron
// branch exactly (mgr.Arm + ca.Arm) - a real rearm, not a stub, so this test
// proves the same code path production wires up.
func newLiveCronRearm(st *store.Store, mgr *processor.Manager, ca *cron.Adapter) func(context.Context, CreateTriggerRequest) (store.Trigger, error) {
	return func(ctx context.Context, req CreateTriggerRequest) (store.Trigger, error) {
		sched, err := cron.Parse(req.Schedule)
		if err != nil {
			return store.Trigger{}, err
		}
		activation := channels.ActivationConfig{Session: channels.SessionPerEvent, Reply: channels.ReplyAuto}
		if req.Activation != nil {
			activation = *req.Activation
		}
		spec := processor.TriggerSpec{
			AppID: req.AppID, Provider: req.Provider, Adapter: "cron",
			Schedule: req.Schedule, Activation: activation, Config: req.Config,
		}
		id, err := mgr.Arm(ctx, spec)
		if err != nil {
			return store.Trigger{}, err
		}
		ca.Arm(cron.Provider{AppID: req.AppID, Name: req.Provider, Schedule: sched})
		return st.GetTrigger(ctx, id)
	}
}

// This is the test the user asked for by name: prove, by actually running
// it, that editing a live trigger's message and removing its attachment from
// the dashboard's new /ops/triggers/{id}/message and /attachment endpoints
// changes what the agent receives on the NEXT fire - not just what a GET
// reports back. Every piece is real: a real cron.Adapter, a real
// processor.Manager/ChannelProcessor, a real HTTP round trip through
// opsRoutes for create/fire/update-message/update-attachment, and a fake
// daemon standing in only for fluxrtd itself (the actual LLM call is out
// of this component's boundary - "reaches the agent" here means reaches the
// session-create call carrying the rendered message and attachment, exactly
// what the real daemon would hand to the agent).
func TestLive_MessageAndAttachmentEditsReachTheAgentOnNextFire(t *testing.T) {
	st := opsStore(t)
	fd := &liveFakeDaemon{}
	client := daemonclient.New(fd.server(t).URL, "")
	reg := adapter.NewRegistry()
	ca := cron.New(nil)
	reg.Register(ca)
	mgr := processor.NewManager(st, reg)
	proc := processor.New(st, client, reg, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	srv := httptest.NewServer(http.StripPrefix("/ops", opsRoutes(st, OpsConfig{Rearm: newLiveCronRearm(st, mgr, ca)})))
	t.Cleanup(srv.Close)

	fileA := base64.StdEncoding.EncodeToString([]byte("report-v1"))
	code, created := postJSON(t, srv.URL+"/ops/triggers", map[string]any{
		"app_id": "e2e-app", "provider": "weekly", "adapter": "cron",
		"schedule": "0 9 * * *",
		"activation": map[string]any{
			"Agent": "main", "Message": "Run at {{event.payload.scheduled_for}}",
			"Session": "per_event", "Reply": "none",
		},
		"config": map[string]any{
			"attachment_uploads": []map[string]any{{"name": "v1.txt", "mime": "text/plain", "data_base64": fileA}},
		},
	})
	if code != 201 {
		t.Fatalf("create: %d %v", code, created)
	}
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatalf("no trigger id in create response: %+v", created)
	}

	fireAndCapture := func() map[string]json.RawMessage {
		if code, body := postJSON(t, srv.URL+"/ops/triggers/"+id+"/fire", map[string]any{}); code != 200 {
			t.Fatalf("fire: %d %v", code, body)
		}
		jobs, err := st.Claim(context.Background(), 1, 30*time.Second)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("claim: %v n=%d", err, len(jobs))
		}
		if err := proc.Process(context.Background(), jobs[0]); err != nil {
			t.Fatalf("process: %v", err)
		}
		fd.mu.Lock()
		defer fd.mu.Unlock()
		if len(fd.sessions) == 0 {
			t.Fatalf("no session was created against the fake daemon")
		}
		return fd.sessions[len(fd.sessions)-1]
	}

	// --- Fire #1: must carry the ORIGINAL message and the ORIGINAL file. ---
	first := fireAndCapture()
	var msg1 string
	_ = json.Unmarshal(first["message"], &msg1)
	if !strings.HasPrefix(msg1, "Run at ") {
		t.Fatalf("fire 1: message not rendered as expected, got %q", msg1)
	}
	var atts1 []map[string]any
	_ = json.Unmarshal(first["attachments"], &atts1)
	if len(atts1) != 1 {
		t.Fatalf("fire 1: expected 1 attachment, got %+v", atts1)
	}
	if fd.blobUploads != 1 {
		t.Fatalf("fire 1: expected 1 blob upload, got %d", fd.blobUploads)
	}

	// --- Dashboard edits: new message text, and remove the attachment. ---
	if code, body := postJSON(t, srv.URL+"/ops/triggers/"+id+"/message", map[string]any{
		"message": "Updated message, run #2 - no attachment now",
	}); code != 200 {
		t.Fatalf("update message: %d %v", code, body)
	}
	if code, body := postJSON(t, srv.URL+"/ops/triggers/"+id+"/attachment", map[string]any{
		"attachment": nil,
	}); code != 200 {
		t.Fatalf("clear attachment: %d %v", code, body)
	}

	// --- Fire #2: must carry the NEW message and NO attachment. ---
	second := fireAndCapture()
	var msg2 string
	_ = json.Unmarshal(second["message"], &msg2)
	if msg2 != "Updated message, run #2 - no attachment now" {
		t.Fatalf("fire 2: did not pick up the edited message, got %q", msg2)
	}
	var atts2 []map[string]any
	_ = json.Unmarshal(second["attachments"], &atts2)
	if len(atts2) != 0 {
		t.Fatalf("fire 2: attachment should have been removed, got %+v", atts2)
	}
	if fd.blobUploads != 1 {
		t.Fatalf("fire 2: a removed attachment must not be re-uploaded, blobUploads=%d", fd.blobUploads)
	}
}
