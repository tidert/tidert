package sessionstore

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBus_Subscribe_RejectsEmptySID(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()
	if _, err := bus.Subscribe("", func(Event) {}); err == nil {
		t.Fatal("expected error when subscribing with empty sid")
	}
}

func TestBus_Subscribe_RejectsNilCallback(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()
	if _, err := bus.Subscribe("sess", nil); err == nil {
		t.Fatal("expected error with nil cb")
	}
	if _, err := bus.SubscribeAll(nil); err == nil {
		t.Fatal("expected error with nil cb on SubscribeAll")
	}
}

func TestBus_NoSubscriberLeak_AcrossSessions(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()

	var aSeen, bSeen atomic.Int64
	var doneA, doneB sync.WaitGroup
	doneA.Add(10)
	doneB.Add(10)

	subA, err := bus.Subscribe("sess-A", func(ev Event) {
		if ev.SessionID != "sess-A" {
			t.Errorf("subA leak: got event for %s", ev.SessionID)
		}
		aSeen.Add(1)
		doneA.Done()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer subA.Cancel()

	subB, err := bus.Subscribe("sess-B", func(ev Event) {
		if ev.SessionID != "sess-B" {
			t.Errorf("subB leak: got event for %s", ev.SessionID)
		}
		bSeen.Add(1)
		doneB.Done()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer subB.Cancel()

	for i := 0; i < 10; i++ {
		if _, err := bus.Append(context.Background(), makeUserMsg("sess-A", "a")); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		if _, err := bus.Append(context.Background(), makeUserMsg("sess-B", "b")); err != nil {
			t.Fatal(err)
		}
	}
	doneA.Wait()
	doneB.Wait()

	if aSeen.Load() != 10 || bSeen.Load() != 10 {
		t.Fatalf("counts: A=%d B=%d", aSeen.Load(), bSeen.Load())
	}
}

func TestBus_SubscribeAll_OnlySeesAfterSubscribe(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()

	var count atomic.Int64
	var wg sync.WaitGroup
	wg.Add(5)
	sub, err := bus.SubscribeAll(func(ev Event) {
		count.Add(1)
		wg.Done()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()

	for i := 0; i < 5; i++ {
		if _, err := bus.Append(context.Background(), makeUserMsg("any", "x")); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	if c := count.Load(); c != 5 {
		t.Fatalf("global got %d want 5", c)
	}
}

func TestBus_SlowSubscriber_DoesNotBlockOthers(t *testing.T) {
	paths := NewPaths(t.TempDir())
	flusher, _ := NewDiskFlusher(DiskFlusherConfig{
		Paths: paths, NumShards: 2, QueueCapPerShard: 65536,
		BatchMax: 100, FlushInterval: 2 * time.Millisecond,
	})
	flusher.Start()
	bus, _ := NewBus(BusConfig{
		Paths:                  paths,
		Flusher:                flusher,
		SubscriberQueueSize:    200,
		SubscriberMaxSlowDrops: 1_000_000,
	})
	bus.Start(context.Background())

	sid := "sess-mix"
	slowReleased := make(chan struct{})
	defer func() {
		select {
		case <-slowReleased:
		default:
			close(slowReleased)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	}()
	var slowReceived, fastReceived atomic.Int64
	var fastWG sync.WaitGroup
	fastWG.Add(100)

	subSlow, err := bus.Subscribe(sid, func(ev Event) {
		slowReceived.Add(1)
		select {
		case <-slowReleased:
		case <-time.After(3 * time.Second):
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer subSlow.Cancel()

	subFast, err := bus.Subscribe(sid, func(ev Event) {
		fastReceived.Add(1)
		fastWG.Done()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer subFast.Cancel()

	start := time.Now()
	for i := 0; i < 100; i++ {
		if _, err := bus.Append(context.Background(), makeUserMsg(sid, "x")); err != nil {
			t.Fatal(err)
		}
	}
	appendDur := time.Since(start)
	if appendDur > 500*time.Millisecond {
		t.Errorf("Append took %v with blocked slow subscriber — should be <500ms (blocking!)", appendDur)
	}

	fastWG.Wait()
	fastDur := time.Since(start)
	if fastReceived.Load() != 100 {
		t.Fatalf("fast subscriber received %d, expected 100", fastReceived.Load())
	}
	if fastDur > 1*time.Second {
		t.Errorf("fast subscriber delivery took %v with slow blocked — too slow (isolation broken?)", fastDur)
	}
	close(slowReleased)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestBus_PanicInSubscriber_LoggedAndIsolated(t *testing.T) {
	logBuf := &syncBuffer{}
	paths := NewPaths(t.TempDir())
	flusher, _ := NewDiskFlusher(DiskFlusherConfig{
		Paths: paths, NumShards: 1, QueueCapPerShard: 1024,
		BatchMax: 100, FlushInterval: 2 * time.Millisecond,
	})
	flusher.Start()
	bus, _ := NewBus(BusConfig{
		Paths:   paths,
		Flusher: flusher,
		Logger:  slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelError})),
	})
	bus.Start(context.Background())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	}()

	sid := "sess-panic"
	var panicCount atomic.Int64
	var goodReceived atomic.Int64
	var wg, panicWG sync.WaitGroup
	wg.Add(5)
	panicWG.Add(5)

	subPanic, err := bus.Subscribe(sid, func(ev Event) {
		panicCount.Add(1)
		panicWG.Done()
		panic("boom")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer subPanic.Cancel()

	subGood, err := bus.Subscribe(sid, func(ev Event) {
		goodReceived.Add(1)
		wg.Done()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer subGood.Cancel()

	for i := 0; i < 5; i++ {
		if _, err := bus.Append(context.Background(), makeUserMsg(sid, "x")); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	panicWG.Wait()

	if panicCount.Load() == 0 {
		t.Fatal("expected panic subscriber to have been called")
	}
	if goodReceived.Load() != 5 {
		t.Fatalf("good subscriber received %d, expected 5 (panic broke isolation!)", goodReceived.Load())
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "panic") {
		t.Fatalf("expected panic to be LOGGED (not silent); got log: %q", logs)
	}
	stats := bus.Stats()
	if stats.CallbackPanics == 0 {
		t.Fatal("CallbackPanics metric must increment")
	}
}

func TestBus_NoGoroutineLeak_AfterStop(t *testing.T) {
	runtime.GC()
	baseline := runtime.NumGoroutine()

	paths := NewPaths(t.TempDir())
	flusher, _ := NewDiskFlusher(DiskFlusherConfig{
		Paths: paths, NumShards: 4, QueueCapPerShard: 4096,
		BatchMax: 100, FlushInterval: 2 * time.Millisecond,
	})
	flusher.Start()
	bus, _ := NewBus(BusConfig{Paths: paths, Flusher: flusher})
	bus.Start(context.Background())

	for i := 0; i < 20; i++ {
		sid := fmt.Sprintf("s%d", i)
		sub, _ := bus.Subscribe(sid, func(Event) {})
		_ = sub
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := bus.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := flusher.Stop(ctx); err != nil {
		t.Fatalf("flusher stop: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	runtime.GC()
	final := runtime.NumGoroutine()
	if final > baseline+3 {
		t.Fatalf("goroutine leak: baseline=%d final=%d", baseline, final)
	}
}

func TestBus_StateEviction_FreesIdleSessions(t *testing.T) {
	paths := NewPaths(t.TempDir())
	flusher, _ := NewDiskFlusher(DiskFlusherConfig{
		Paths: paths, NumShards: 2, QueueCapPerShard: 1024,
		BatchMax: 100, FlushInterval: 2 * time.Millisecond,
	})
	flusher.Start()

	var frozenNs atomic.Int64
	frozenNs.Store(time.Now().UnixNano())
	var forgotten sync.Map
	bus, _ := NewBus(BusConfig{
		Paths:               paths,
		Flusher:             flusher,
		StateIdleEvictAfter: 10 * time.Millisecond,
		EvictionInterval:    20 * time.Millisecond,
		Now:                 func() time.Time { return time.Unix(0, frozenNs.Load()) },
		OnEvict:             func(sid string) { forgotten.Store(sid, true) },
	})
	bus.Start(context.Background())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	}()

	for i := 0; i < 10; i++ {
		sid := fmt.Sprintf("idle-%d", i)
		if _, err := bus.Append(context.Background(), makeUserMsg(sid, "x")); err != nil {
			t.Fatal(err)
		}
	}
	if stats := bus.Stats(); stats.StatesLoaded != 10 {
		t.Fatalf("expected 10 states loaded, got %d", stats.StatesLoaded)
	}

	frozenNs.Store(frozenNs.Load() + int64(time.Hour))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if bus.Stats().StatesEvicted >= 10 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	stats := bus.Stats()
	if stats.StatesEvicted < 10 {
		t.Fatalf("expected 10 evictions, got %d (loaded=%d)", stats.StatesEvicted, stats.StatesLoaded)
	}
	for i := 0; i < 10; i++ {
		if _, ok := forgotten.Load(fmt.Sprintf("idle-%d", i)); !ok {
			t.Fatalf("idle-%d was evicted without telling the owner of its caches, which then keep it in memory for ever", i)
		}
	}
}

func TestBus_PeekNeverKeepsASessionInMemory(t *testing.T) {
	paths := NewPaths(t.TempDir())
	flusher, _ := NewDiskFlusher(DiskFlusherConfig{
		Paths: paths, NumShards: 2, QueueCapPerShard: 1024,
		BatchMax: 100, FlushInterval: 2 * time.Millisecond,
	})
	flusher.Start()
	var frozenNs atomic.Int64
	frozenNs.Store(time.Now().UnixNano())
	bus, _ := NewBus(BusConfig{
		Paths:               paths,
		Flusher:             flusher,
		StateIdleEvictAfter: 10 * time.Millisecond,
		EvictionInterval:    20 * time.Millisecond,
		Now:                 func() time.Time { return time.Unix(0, frozenNs.Load()) },
	})
	bus.Start(context.Background())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	}()

	if _, err := bus.Append(context.Background(), makeUserMsg("peeked", "bonjour")); err != nil {
		t.Fatal(err)
	}
	frozenNs.Store(frozenNs.Load() + int64(time.Hour))
	// Peeked again and again while idle, it is still freed.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && bus.Stats().StatesEvicted < 1 {
		if st, err := bus.Peek("peeked"); err != nil || st == nil {
			t.Fatalf("peek reads the session: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}
	if bus.Stats().StatesEvicted < 1 {
		t.Fatal("a session only peeked at is freed when idle")
	}
	flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = flusher.Flush(flushCtx)
	before := bus.Stats().StatesLoaded
	st, err := bus.Peek("peeked")
	if err != nil || st == nil || len(st.Messages) == 0 {
		t.Fatalf("a session no longer in memory is read from disk: %v", err)
	}
	if bus.Stats().StatesLoaded != before {
		t.Fatal("reading it from disk does not keep it in memory")
	}
}

func TestBus_StateEviction_OverCapEvictsOldest(t *testing.T) {
	paths := NewPaths(t.TempDir())
	flusher, _ := NewDiskFlusher(DiskFlusherConfig{
		Paths: paths, NumShards: 2, QueueCapPerShard: 1024,
		BatchMax: 100, FlushInterval: 2 * time.Millisecond,
	})
	flusher.Start()

	clock := atomic.Int64{}
	clock.Store(time.Now().UnixNano())
	tick := func() time.Time {
		v := clock.Add(int64(10 * time.Millisecond))
		return time.Unix(0, v)
	}

	bus, _ := NewBus(BusConfig{
		Paths:               paths,
		Flusher:             flusher,
		MaxStatesInMemory:   3,
		StateIdleEvictAfter: 1 * time.Hour,
		EvictionInterval:    20 * time.Millisecond,
		Now:                 tick,
	})
	bus.Start(context.Background())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	}()

	for i := 0; i < 6; i++ {
		sid := fmt.Sprintf("cap-%d", i)
		if _, err := bus.Append(context.Background(), makeUserMsg(sid, "x")); err != nil {
			t.Fatal(err)
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if bus.Stats().StatesLoaded <= 3 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	stats := bus.Stats()
	if stats.StatesLoaded > 3 {
		t.Fatalf("expected at most 3 states, got %d (evicted=%d)", stats.StatesLoaded, stats.StatesEvicted)
	}
	if stats.StatesEvicted < 3 {
		t.Fatalf("expected at least 3 evictions, got %d", stats.StatesEvicted)
	}
}

func TestBus_CancelledSubscription_StopsReceivingEvents(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()
	sid := "sess-cancel"

	var received atomic.Int64
	sub, err := bus.Subscribe(sid, func(Event) {
		received.Add(1)
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 5; i++ {
		bus.Append(context.Background(), makeUserMsg(sid, "x"))
	}
	time.Sleep(50 * time.Millisecond)
	if r := received.Load(); r != 5 {
		t.Fatalf("phase1 received %d, want 5", r)
	}

	sub.Cancel()

	for i := 0; i < 5; i++ {
		bus.Append(context.Background(), makeUserMsg(sid, "x"))
	}
	time.Sleep(50 * time.Millisecond)
	if r := received.Load(); r != 5 {
		t.Fatalf("phase2 received %d after cancel, want still 5", r)
	}
}

func TestBus_Append_RejectsWhenStopped(t *testing.T) {
	bus, flusher, _ := startBus(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	bus.Stop(ctx)
	defer flusher.Stop(ctx)

	if _, err := bus.Append(context.Background(), makeUserMsg("s", "x")); err == nil {
		t.Fatal("expected ErrBusStopped after Stop")
	}
}

func TestBus_Append_RejectsWhenNotStarted(t *testing.T) {
	paths := NewPaths(t.TempDir())
	flusher, _ := NewDiskFlusher(DiskFlusherConfig{Paths: paths, NumShards: 1})
	flusher.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		flusher.Stop(ctx)
	}()
	bus, _ := NewBus(BusConfig{Paths: paths, Flusher: flusher})
	if _, err := bus.Append(context.Background(), makeUserMsg("s", "x")); err == nil {
		t.Fatal("expected ErrBusNotStarted before Start")
	}
}

func TestBus_StateAccess_TouchesLRU(t *testing.T) {
	paths := NewPaths(t.TempDir())
	flusher, _ := NewDiskFlusher(DiskFlusherConfig{Paths: paths, NumShards: 1, QueueCapPerShard: 1024, BatchMax: 100, FlushInterval: 2 * time.Millisecond})
	flusher.Start()

	clock := atomic.Int64{}
	clock.Store(time.Now().UnixNano())
	tick := func() time.Time {
		v := clock.Add(int64(time.Millisecond))
		return time.Unix(0, v)
	}

	bus, _ := NewBus(BusConfig{
		Paths:               paths,
		Flusher:             flusher,
		MaxStatesInMemory:   2,
		StateIdleEvictAfter: 1 * time.Hour,
		EvictionInterval:    50 * time.Millisecond,
		Now:                 tick,
	})
	bus.Start(context.Background())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	}()

	bus.Append(context.Background(), makeUserMsg("old-1", "x"))
	bus.Append(context.Background(), makeUserMsg("old-2", "x"))
	bus.Append(context.Background(), makeUserMsg("new-3", "x"))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if bus.Stats().StatesLoaded <= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if bus.Stats().StatesLoaded > 2 {
		t.Fatalf("expected eviction down to 2, got %d", bus.Stats().StatesLoaded)
	}
}

type explodingValue struct{}

func (explodingValue) MarshalJSON() ([]byte, error) { panic("a bug in one session's data") }

func TestBus_AnEventThatPanicsFailsOnlyItsOwnSession(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	var badErr error
	others := make([]error, 20)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, badErr = bus.AppendDurable(ctx, Event{Type: EventUserMessage, SessionID: "s-bad", AppID: "a", UserID: "u",
			Message: &MessagePayload{Role: "user", Content: "hi", Extra: map[string]any{"x": explodingValue{}}}})
	}()
	for i := range others {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, others[i] = bus.AppendDurable(ctx, Event{Type: EventUserMessage, SessionID: fmt.Sprintf("s-ok-%d", i), AppID: "a", UserID: "u",
				Message: &MessagePayload{Role: "user", Content: "hello"}})
		}(i)
	}
	wg.Wait()

	if badErr == nil {
		t.Fatal("the session whose event cannot be written is told so, instead of waiting for ever")
	}
	for i, err := range others {
		if err != nil {
			t.Fatalf("session s-ok-%d is not affected by another session's bug: %v", i, err)
		}
	}
	if _, err := bus.AppendDurable(ctx, Event{Type: EventUserMessage, SessionID: "s-bad", AppID: "a", UserID: "u",
		Message: &MessagePayload{Role: "user", Content: "again"}}); err != nil {
		t.Fatalf("the store keeps working for the session that hit the bug: %v", err)
	}
}

func TestBus_SubscribeUser_DeliversEveryEventOfTheOwnersSessionsOnly(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()
	ctx := context.Background()
	for _, s := range []struct{ sid, user string }{{"a1", "alice"}, {"a2", "alice"}, {"b1", "bob"}} {
		if _, err := bus.Append(ctx, Event{Type: EventSessionStarted, SessionID: s.sid, UserID: s.user}); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var seen []string
	var wg sync.WaitGroup
	wg.Add(2)
	sub, err := bus.SubscribeUser("alice", func(ev Event) {
		mu.Lock()
		seen = append(seen, ev.SessionID)
		mu.Unlock()
		wg.Done()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()

	for _, sid := range []string{"b1", "a1", "a2"} {
		if _, err := bus.Append(ctx, makeUserMsg(sid, "events written without a user id")); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(seen, ",") != "a1,a2" {
		t.Fatalf("alice's subscription saw %v, want [a1 a2]", seen)
	}
}

func TestBus_SubscribeUser_RejectsEmptyUserAndNilCallback(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()
	if _, err := bus.SubscribeUser("", func(Event) {}); err == nil {
		t.Fatal("expected an error for an empty user")
	}
	if _, err := bus.SubscribeUser("alice", nil); err == nil {
		t.Fatal("expected an error for a nil callback")
	}
}

func TestBus_AnEventReachesOnlyItsOwnersSubscribers(t *testing.T) {
	bus, _, cleanup := startBus(t, t.TempDir())
	defer cleanup()
	ctx := context.Background()
	if _, err := bus.Append(ctx, Event{Type: EventSessionStarted, SessionID: "s", UserID: "user-0"}); err != nil {
		t.Fatal(err)
	}
	const users = 1000
	delivered := make(chan struct{}, 1)
	for i := 0; i < users; i++ {
		owner := i == 0
		sub, err := bus.SubscribeUser(fmt.Sprintf("user-%d", i), func(Event) {
			if owner {
				delivered <- struct{}{}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Cancel()
	}
	before := bus.Stats().NotifyTotal
	if _, err := bus.Append(ctx, makeUserMsg("s", "hello")); err != nil {
		t.Fatal(err)
	}
	<-delivered
	if pushed := bus.Stats().NotifyTotal - before; pushed != 1 {
		t.Fatalf("one event was queued for %d subscribers, want 1 (its owner's)", pushed)
	}
}
