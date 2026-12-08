package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestStress_MultiTenant_NoEventCrossLeak(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	h := newAPIHarness(t)
	const users = 50
	const sessionsPerUser = 4
	const eventsPerSession = 50

	type ident struct{ user, app, session string }
	sessions := make([]ident, 0, users*sessionsPerUser)

	for u := 0; u < users; u++ {
		uid := fmt.Sprintf("u%02d", u)
		for s := 0; s < sessionsPerUser; s++ {
			code, body := h.do(t, "POST", "/api/apps/app-1/sessions", uid, `{"title":"s"}`)
			if code != http.StatusCreated {
				t.Fatalf("create %s: %d %s", uid, code, string(body))
			}
			var resp map[string]any
			decodeBody(t, body, &resp)
			sessions = append(sessions, ident{
				user: uid, app: "app-1", session: resp["session_id"].(string),
			})
		}
	}

	type record struct {
		sid string
		seq uint64
	}
	type subState struct {
		owner  string
		sid    string
		seen   []record
		mu     sync.Mutex
		errors atomic.Int64
	}
	subs := make([]*subState, 0, len(sessions))
	subscriptions := make([]*sessionstore.Subscription, 0, len(sessions))
	for _, s := range sessions {
		s := s
		ss := &subState{owner: s.user, sid: s.session}
		sub, err := h.bus.Subscribe(s.session, func(ev sessionstore.Event) {
			if ev.SessionID != ss.sid {
				ss.errors.Add(1)
				t.Errorf("LEAK: subscriber for %s received event with session_id=%s", ss.sid, ev.SessionID)
				return
			}
			ss.mu.Lock()
			ss.seen = append(ss.seen, record{sid: ev.SessionID, seq: ev.Seq})
			ss.mu.Unlock()
		})
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, ss)
		subscriptions = append(subscriptions, sub)
	}
	defer func() {
		for _, s := range subscriptions {
			s.Cancel()
		}
	}()

	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		s := s
		go func() {
			defer wg.Done()
			for i := 0; i < eventsPerSession; i++ {
				code, _ := h.do(t, "POST",
					fmt.Sprintf("/api/apps/%s/sessions/%s/messages", s.app, s.session),
					s.user,
					fmt.Sprintf(`{"content":"m%d"}`, i))
				if code != http.StatusCreated {
					t.Errorf("post %s/%s/%d: %d", s.user, s.session, i, code)
					return
				}
			}
		}()
	}
	wg.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h.flusher.Flush(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ok := true
		for _, ss := range subs {
			ss.mu.Lock()
			if len(ss.seen) < eventsPerSession {
				ok = false
			}
			ss.mu.Unlock()
			if !ok {
				break
			}
		}
		if ok {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	var totalLeaks int64
	for _, ss := range subs {
		totalLeaks += ss.errors.Load()
		ss.mu.Lock()
		seen := len(ss.seen)
		ss.mu.Unlock()
		if seen != eventsPerSession {
			t.Errorf("session %s: received %d events, expected %d", ss.sid, seen, eventsPerSession)
		}
	}
	if totalLeaks != 0 {
		t.Fatalf("CROSS-SESSION LEAKS DETECTED : %d", totalLeaks)
	}
}

func TestStress_HTTP_CrossUserAccessAlwaysBlocked(t *testing.T) {
	h := newAPIHarness(t)
	_, body := h.do(t, "POST", "/api/apps/app-1/sessions", "alice", `{}`)
	var resp map[string]any
	decodeBody(t, body, &resp)
	sid := resp["session_id"].(string)

	attacks := []struct {
		method, path string
		body         string
	}{
		{"GET", "/api/apps/app-1/sessions/" + sid, ""},
		{"DELETE", "/api/apps/app-1/sessions/" + sid, ""},
		{"GET", "/api/apps/app-1/sessions/" + sid + "/history", ""},
		{"GET", "/api/apps/app-1/sessions/" + sid + "/events", ""},
		{"GET", "/api/apps/app-1/sessions/" + sid + "/state", ""},
		{"GET", "/api/apps/app-1/sessions/" + sid + "/memory", ""},
		{"GET", "/api/apps/app-1/sessions/" + sid + "/agents", ""},
		{"GET", "/api/apps/app-1/sessions/" + sid + "/queue", ""},
		{"POST", "/api/apps/app-1/sessions/" + sid + "/messages", `{"content":"hi"}`},
		{"POST", "/api/apps/app-1/sessions/" + sid + "/abort", ""},
		{"POST", "/api/apps/app-1/sessions/" + sid + "/compact", ""},
		{"POST", "/api/apps/app-1/approve",
			fmt.Sprintf(`{"session_id":"%s","approval_id":"x","action":"grant"}`, sid)},
	}
	for _, a := range attacks {
		code, body := h.do(t, a.method, a.path, "mallory", a.body)
		if code != http.StatusForbidden {
			t.Errorf("ATTACK SUCCEEDED %s %s : got %d (expected 403), body=%s",
				a.method, a.path, code, string(body))
		}
	}
}

func TestStress_History_NoCrossUserEventLeak(t *testing.T) {
	h := newAPIHarness(t)
	_, bodyA := h.do(t, "POST", "/api/apps/app-1/sessions", "alice", `{}`)
	_, bodyB := h.do(t, "POST", "/api/apps/app-1/sessions", "bob", `{}`)
	var ra, rb map[string]any
	decodeBody(t, bodyA, &ra)
	decodeBody(t, bodyB, &rb)
	sidA := ra["session_id"].(string)
	sidB := rb["session_id"].(string)

	for i := 0; i < 10; i++ {
		h.do(t, "POST", "/api/apps/app-1/sessions/"+sidA+"/messages", "alice", `{"content":"a"}`)
		h.do(t, "POST", "/api/apps/app-1/sessions/"+sidB+"/messages", "bob", `{"content":"b"}`)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h.flusher.Flush(ctx)

	_, hb := h.do(t, "GET", "/api/apps/app-1/sessions/"+sidB+"/history", "bob", "")
	if strings.Contains(string(hb), `"content":"a"`) {
		t.Fatalf("LEAK: bob's history contains alice's content. body=%s", string(hb))
	}
	if strings.Contains(string(hb), sidA) {
		t.Fatalf("LEAK: bob's history mentions alice's session_id=%s", sidA)
	}
}

func TestStress_Longevity_NoGoroutineGrowthOver10kEvents(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	h := newAPIHarness(t)
	_, body := h.do(t, "POST", "/api/apps/app-1/sessions", "alice", `{}`)
	var resp map[string]any
	decodeBody(t, body, &resp)
	sid := resp["session_id"].(string)

	runtime.GC()
	baseline := runtime.NumGoroutine()
	t.Logf("baseline goroutines: %d", baseline)

	const N = 10000
	for i := 0; i < N; i++ {
		h.do(t, "POST", "/api/apps/app-1/sessions/"+sid+"/messages", "alice", `{"content":"x"}`)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h.flusher.Flush(ctx)
	time.Sleep(100 * time.Millisecond)
	runtime.GC()
	after := runtime.NumGoroutine()
	t.Logf("after %d events, goroutines: %d (delta %d)", N, after, after-baseline)

	if after > baseline+5 {
		t.Fatalf("goroutine leak suspected : baseline=%d after=%d (delta %d)", baseline, after, after-baseline)
	}
}

func TestStress_AppendBlocking_PerSidQuotaFastFails(t *testing.T) {
	paths := sessionstore.NewPaths(t.TempDir())
	flusher, _ := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths:            paths,
		NumShards:        1,
		QueueCapPerShard: 8,
		BatchMax:         1,
		FlushInterval:    1 * time.Hour,
		PerSidQuotaPct:   25,
	})
	flusher.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		flusher.Stop(ctx)
	}()
	bus, _ := sessionstore.NewBus(sessionstore.BusConfig{Paths: paths, Flusher: flusher})
	bus.Start(context.Background())
	defer bus.Stop(context.Background())

	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		_, err := bus.AppendBlocking(ctx, sessionstore.Event{
			Type:      sessionstore.EventUserMessage,
			SessionID: fmt.Sprintf("filler%d", i),
			Message:   &sessionstore.MessagePayload{Role: "u", Content: "x"},
		})
		cancel()
		if err != nil {
			t.Fatalf("filler %d: %v", i, err)
		}
	}

	var ctxFulls int
	for i := 0; i < 10; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		t0 := time.Now()
		_, err := bus.AppendBlocking(ctx, sessionstore.Event{
			Type:      sessionstore.EventUserMessage,
			SessionID: "victim",
			Message:   &sessionstore.MessagePayload{Role: "u", Content: "x"},
		})
		elapsed := time.Since(t0)
		cancel()
		if errors.Is(err, sessionstore.ErrQueueFull) {
			ctxFulls++
			if elapsed > 150*time.Millisecond {
				t.Errorf("per-sid quota refusal took %v: it waited for the 250ms deadline instead of failing at once", elapsed)
			}
		}
	}
	if ctxFulls == 0 {
		t.Fatal("expected per-sid quota to trip at least once")
	}
	t.Logf("per-sid quota fast-failed %d / 10 victim pushes", ctxFulls)
}

func TestStress_Backpressure_FullQueueDoesNotHang(t *testing.T) {
	paths := sessionstore.NewPaths(t.TempDir())
	flusher, _ := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths:            paths,
		NumShards:        1,
		QueueCapPerShard: 4,
		BatchMax:         1,
		FlushInterval:    1 * time.Hour,
		PerSidQuotaPct:   100,
	})
	flusher.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		flusher.Stop(ctx)
	}()
	bus, _ := sessionstore.NewBus(sessionstore.BusConfig{Paths: paths, Flusher: flusher})
	bus.Start(context.Background())
	defer bus.Stop(context.Background())

	var dropped int
	for i := 0; i < 20; i++ {
		_, err := bus.Append(context.Background(), sessionstore.Event{
			Type: sessionstore.EventUserMessage, SessionID: "s",
			Message: &sessionstore.MessagePayload{Role: "u", Content: "x"},
		})
		if err != nil {
			dropped++
		}
	}
	if dropped == 0 {
		t.Fatal("expected some drops with tiny queue, got none")
	}
	t.Logf("dropped %d / 20 (queue cap 4)", dropped)
}

func TestStress_ConcurrentCompaction_KeepsEveryEvent(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	h := newAPIHarness(t)
	const N = 50
	sids := make([]string, 0, N)
	for i := 0; i < N; i++ {
		uid := fmt.Sprintf("u%03d", i)
		_, body := h.do(t, "POST", "/api/apps/app-1/sessions", uid, `{}`)
		var resp map[string]any
		decodeBody(t, body, &resp)
		sid := resp["session_id"].(string)
		sids = append(sids, sid)
		for j := 0; j < 20; j++ {
			h.do(t, "POST", "/api/apps/app-1/sessions/"+sid+"/messages", uid, `{"content":"x"}`)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h.flusher.Flush(ctx)
	countEvents := func(sid string) int {
		res, err := sessionstore.ReadJSONL(h.paths.EventsFile(sid), sessionstore.JSONLBestEffort, "")
		if err != nil {
			t.Fatalf("read %s: %v", sid, err)
		}
		return len(res.Events)
	}
	before := make(map[string]int, N)
	for _, sid := range sids {
		before[sid] = countEvents(sid)
	}

	var wg sync.WaitGroup
	for i, sid := range sids {
		wg.Add(1)
		uid := fmt.Sprintf("u%03d", i)
		sid := sid
		go func() {
			defer wg.Done()
			code, _ := h.do(t, "POST", "/api/apps/app-1/sessions/"+sid+"/compact", uid, "")
			if code != http.StatusOK {
				t.Errorf("compact %s: %d", sid, code)
			}
		}()
	}
	wg.Wait()
	h.flusher.Flush(ctx)

	for _, sid := range sids {
		if after := countEvents(sid); after < before[sid] {
			t.Errorf("session %s lost history under concurrent compaction: %d -> %d events", sid, before[sid], after)
		}
	}
}

func TestStress_JWT_TokenBelongsToAttacker_CannotAccessVictimSession(t *testing.T) {
	h := newAPIHarness(t)
	_, body := h.do(t, "POST", "/api/apps/app-1/sessions", "alice", `{}`)
	var resp map[string]any
	decodeBody(t, body, &resp)
	sid := resp["session_id"].(string)

	for _, action := range []string{
		"send_message", "abort_turn", "resolve_approval", "replay", "latest_seq",
	} {
		c, err := authedClient(h.rt, "atk", "mallory")
		if err != nil {
			t.Fatal(err)
		}
		payload := map[string]any{
			"session_id":  sid,
			"app_id":      "app-1",
			"text":        "attempt",
			"approval_id": "x",
			"action":      "grant",
			"since":       0,
		}
		err = h.rt.trigger(context.Background(), action, c, payload)
		if err == nil {
			t.Errorf("ATTACK : mallory's %s on alice's session succeeded", action)
		}
	}
}

func TestStress_CreateDeleteCycles_NoStateLeak(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	h := newAPIHarness(t)
	const cycles = 200
	for i := 0; i < cycles; i++ {
		uid := fmt.Sprintf("u%04d", i%10)
		_, body := h.do(t, "POST", "/api/apps/app-1/sessions", uid, `{}`)
		var resp map[string]any
		decodeBody(t, body, &resp)
		sid := resp["session_id"].(string)
		h.do(t, "DELETE", "/api/apps/app-1/sessions/"+sid, uid, "")
	}
	stats := h.bus.Stats()
	if stats.StatesLoaded > 50 {
		t.Errorf("memory bloat : %d states loaded after %d create/delete cycles", stats.StatesLoaded, cycles)
	}
	t.Logf("after %d cycles : states_loaded=%d states_evicted=%d", cycles, stats.StatesLoaded, stats.StatesEvicted)
}

func TestStress_PostMessage_LatencyP99(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	h := newAPIHarness(t)
	_, body := h.do(t, "POST", "/api/apps/app-1/sessions", "alice", `{}`)
	var resp map[string]any
	decodeBody(t, body, &resp)
	sid := resp["session_id"].(string)

	const N = 200
	durs := make([]time.Duration, N)
	for i := 0; i < N; i++ {
		start := time.Now()
		code, _ := h.do(t, "POST", "/api/apps/app-1/sessions/"+sid+"/messages", "alice", `{"content":"x"}`)
		durs[i] = time.Since(start)
		if code != http.StatusCreated {
			t.Fatalf("post %d failed: %d", i, code)
		}
	}
	sortDurations(durs)
	p50 := durs[N/2]
	p99 := durs[(N*99)/100]
	t.Logf("POST /messages : p50=%v p99=%v over %d ops", p50, p99, N)
	if p99 > 50*time.Millisecond {
		t.Errorf("p99 latency %v exceeds 50ms budget", p99)
	}
}

func sortDurations(d []time.Duration) {
	for i := 1; i < len(d); i++ {
		for j := i; j > 0 && d[j-1] > d[j]; j-- {
			d[j-1], d[j] = d[j], d[j-1]
		}
	}
}
