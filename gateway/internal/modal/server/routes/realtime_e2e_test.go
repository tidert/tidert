package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tidert/tidert/gateway/internal/auth"
	"github.com/tidert/tidert/gateway/internal/modal"
	"github.com/tidert/tidert/gateway/internal/quota"
)

// fakeSession echoes every frame the handler writes back onto its read
// side, so a client that sends a frame receives it back — proving the
// bidirectional relay end-to-end.
type fakeSession struct {
	out    chan modal.RealtimeFrame
	closed atomic.Bool
}

func (s *fakeSession) Read(ctx context.Context) (modal.RealtimeFrame, error) {
	select {
	case f := <-s.out:
		return f, nil
	case <-ctx.Done():
		return modal.RealtimeFrame{}, ctx.Err()
	}
}

func (s *fakeSession) Write(ctx context.Context, f modal.RealtimeFrame) error {
	select {
	case s.out <- f: // echo back to the client
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *fakeSession) Close(reason string) error { s.closed.Store(true); return nil }

type fakeProvider struct{ sess *fakeSession }

func (p *fakeProvider) Open(ctx context.Context, modelRealID, apiKey string, opts modal.RealtimeOpenOptions) (modal.RealtimeSession, error) {
	return p.sess, nil
}

type fakeResolver struct{ prov modal.RealtimeProvider }

func (r *fakeResolver) ResolveRealtime(ctx context.Context, alias string) (*modal.ResolvedRealtime, error) {
	return &modal.ResolvedRealtime{Provider: r.prov, RealModelID: "mock", APIKey: "sk-test"}, nil
}

func newRealtimeTestServer(t *testing.T, idleS int) (*httptest.Server, *fakeSession) {
	t.Helper()
	sess := &fakeSession{out: make(chan modal.RealtimeFrame, 8)}
	h := &RealtimeHandler{
		Registry:     &fakeResolver{prov: &fakeProvider{sess: sess}},
		IdleTimeoutS: idleS,
		MaxSessionS:  30,
	}
	srv := httptest.NewServer(http.HandlerFunc(h.Open))
	t.Cleanup(srv.Close)
	return srv, sess
}

func wsURL(s string) string { return "ws" + strings.TrimPrefix(s, "http") }

type blockedGate struct{}

func (blockedGate) CheckBlock(userID string) *quota.BlockInfo {
	return &quota.BlockInfo{Metric: "cost_usd", Window: "per_month", Limit: 3, Actual: 99, Reason: "quota_exceeded", BlockedUntil: time.Now().Add(time.Hour)}
}
func (blockedGate) Record(userID string, incs []quota.Increment) {}

// togglingGate is unblocked at open, then blocks once tripped — models a
// user who crosses their limit mid-session.
type togglingGate struct{ blocked atomic.Bool }

func (g *togglingGate) CheckBlock(userID string) *quota.BlockInfo {
	if g.blocked.Load() {
		return &quota.BlockInfo{Metric: "cost_usd", Window: "per_month", Limit: 3, Actual: 99, Reason: "quota_exceeded", BlockedUntil: time.Now().Add(time.Hour)}
	}
	return nil
}
func (g *togglingGate) Record(userID string, incs []quota.Increment) {}

func TestRealtimeE2E_MidSessionQuotaBlockClosesSession(t *testing.T) {
	sess := &fakeSession{out: make(chan modal.RealtimeFrame, 8)}
	gate := &togglingGate{}
	h := &RealtimeHandler{
		Registry:     &fakeResolver{prov: &fakeProvider{sess: sess}},
		Quota:        gate,
		IdleTimeoutS: 0, // watchdog runs for quota only
	}
	handler := func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithPrincipal(r.Context(), &auth.Principal{UserID: "u1"})
		h.Open(w, r.WithContext(ctx))
	}
	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, wsURL(srv.URL)+"/v1/realtime?model=mock", nil)
	if err != nil {
		t.Fatalf("dial (should succeed — not yet blocked): %v", err)
	}
	defer c.Close(websocket.StatusNormalClosure, "done")

	// User crosses their limit mid-session; the watchdog must surface a
	// quota error frame and then tear the session down.
	gate.blocked.Store(true)
	start := time.Now()
	sawQuota := false
	for {
		_, data, rerr := c.Read(ctx)
		if rerr != nil {
			break // connection closed
		}
		if strings.Contains(string(data), "quota_exceeded") {
			sawQuota = true
		}
	}
	if !sawQuota {
		t.Fatal("client must receive a quota_exceeded error before the session closes")
	}
	t.Logf("mid-session quota block closed the session after %v", time.Since(start))
}

func TestRealtimeE2E_QuotaBlockRefusesAtOpen(t *testing.T) {
	sess := &fakeSession{out: make(chan modal.RealtimeFrame, 8)}
	h := &RealtimeHandler{
		Registry: &fakeResolver{prov: &fakeProvider{sess: sess}},
		Quota:    blockedGate{},
	}
	// Inject an authenticated principal, as the auth middleware would.
	handler := func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithPrincipal(r.Context(), &auth.Principal{UserID: "u-blocked"})
		h.Open(w, r.WithContext(ctx))
	}
	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, wsURL(srv.URL)+"/v1/realtime?model=mock", nil)
	if err == nil {
		t.Fatal("a quota-blocked user must NOT establish a realtime session")
	}
	if resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %v", resp)
	}
	if sess.closed.Load() || len(sess.out) != 0 {
		t.Fatal("upstream must never be dialed for a blocked user")
	}
}

func TestRealtimeE2E_FrameRelay(t *testing.T) {
	srv, _ := newRealtimeTestServer(t, 0) // idle disabled
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, _, err := websocket.Dial(ctx, wsURL(srv.URL)+"/v1/realtime?model=mock", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close(websocket.StatusNormalClosure, "done")

	// Send a realtime event; the echo session must relay it straight back.
	sent := `{"type":"response.create"}`
	if err := c.Write(ctx, websocket.MessageText, []byte(sent)); err != nil {
		t.Fatalf("write: %v", err)
	}
	typ, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if typ != websocket.MessageText || string(data) != sent {
		t.Fatalf("relay mismatch: got %q", string(data))
	}
}

func TestRealtimeE2E_IdleTimeoutClosesSession(t *testing.T) {
	srv, sess := newRealtimeTestServer(t, 1) // 1s idle
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	c, _, err := websocket.Dial(ctx, wsURL(srv.URL)+"/v1/realtime?model=mock", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close(websocket.StatusNormalClosure, "done")

	// Send nothing — the idle watchdog must close the session. A blocking
	// Read returns an error once the server tears the connection down.
	start := time.Now()
	_, _, err = c.Read(ctx)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected the idle watchdog to close the session")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("idle close took too long: %v", elapsed)
	}
	// The upstream session must have been closed too (no leak).
	deadline := time.Now().Add(2 * time.Second)
	for !sess.closed.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !sess.closed.Load() {
		t.Fatal("upstream session was not closed on idle")
	}
	t.Logf("idle session closed after %v", elapsed)
}

func TestRealtimeE2E_AnAdminIsNotStoppedByTheQuota(t *testing.T) {
	sess := &fakeSession{out: make(chan modal.RealtimeFrame, 8)}
	h := &RealtimeHandler{
		Registry: &fakeResolver{prov: &fakeProvider{sess: sess}},
		Quota:    blockedGate{},
	}
	handler := func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithPrincipal(r.Context(), &auth.Principal{UserID: "u-admin", Roles: []string{"admin"}})
		h.Open(w, r.WithContext(ctx))
	}
	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL(srv.URL)+"/v1/realtime?model=mock", nil)
	if err != nil {
		t.Fatalf("an admin opens a realtime session like everywhere else in the gateway: %v", err)
	}
	conn.Close(websocket.StatusNormalClosure, "")
}

func TestRealtimeE2E_AQuotaBlockLeavesTimeToSayGoodbye(t *testing.T) {
	sess := &fakeSession{out: make(chan modal.RealtimeFrame, 8)}
	gate := &togglingGate{}
	h := &RealtimeHandler{
		Registry:    &fakeResolver{prov: &fakeProvider{sess: sess}},
		Quota:       gate,
		CloseGraceS: 2,
	}
	handler := func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithPrincipal(r.Context(), &auth.Principal{UserID: "u1"})
		h.Open(w, r.WithContext(ctx))
	}
	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, wsURL(srv.URL)+"/v1/realtime?model=mock", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close(websocket.StatusNormalClosure, "done")

	gate.blocked.Store(true)
	var warnedAt time.Time
	for {
		_, data, rerr := c.Read(ctx)
		if rerr != nil {
			break
		}
		if strings.Contains(string(data), `"code":"quota_exceeded"`) && strings.Contains(string(data), "session_closing") {
			warnedAt = time.Now()
		}
	}
	if warnedAt.IsZero() {
		t.Fatal("the client must be warned with a quota_exceeded closing event")
	}
	if kept := time.Since(warnedAt); kept < 1500*time.Millisecond {
		t.Fatalf("the session closed %v after the warning, before the 2s grace", kept)
	}
}
