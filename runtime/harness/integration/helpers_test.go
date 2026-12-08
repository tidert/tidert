package integration_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

// Copies of the server package test helpers the moved tests use.

type fakeSummaryLLM struct {
	calls       int32
	reply       string
	err         error
	sleep       time.Duration
	panicOnCall bool
}

func (f *fakeSummaryLLM) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	atomic.AddInt32(&f.calls, 1)
	if f.panicOnCall {
		panic("CTX-8 VIOLATION: the summary LLM was called on the turn loop")
	}
	if f.sleep > 0 {
		select {
		case <-time.After(f.sleep):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return &llm.ChatResponse{Content: f.reply}, nil
}

func (f *fakeSummaryLLM) callCount() int32 { return atomic.LoadInt32(&f.calls) }

type fakeApps struct {
	appmgr.Manager
	app *appmgr.RuntimeApp
}

func (f *fakeApps) Get(context.Context, string) (*appmgr.RuntimeApp, error) { return f.app, nil }

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

const ctx8MessageTokens = 120000

func seedWithApp(t *testing.T, bus *sessionstore.Bus, sid, appID string, n int) {
	t.Helper()
	ctx := context.Background()
	var seqs []uint64
	for i := 1; i <= n; i++ {
		role := "user"
		if i%2 == 0 {
			role = "assistant"
		}
		seq, err := bus.AppendDurable(ctx, sessionstore.Event{
			Type:      sessionstore.EventUserMessage,
			SessionID: sid,
			AppID:     appID,
			Message:   &sessionstore.MessagePayload{Role: role, Content: fmt.Sprintf("message number %d body text", i)},
		})
		if err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
		seqs = append(seqs, seq)
	}
	for _, seq := range seqs {
		if _, err := bus.AppendDurable(ctx, sessionstore.Event{
			Type:      sessionstore.EventMessageTokens,
			SessionID: sid,
			MsgTokens: &sessionstore.MessageTokensPayload{Seq: seq, Tokens: ctx8MessageTokens},
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func injectPrepared(t *testing.T, bus *sessionstore.Bus, sid, summary string, coversSeq uint64) {
	t.Helper()
	if _, err := bus.AppendDurable(context.Background(), sessionstore.Event{
		Type:       sessionstore.EventContextSummaryPrepared,
		SessionID:  sid,
		CtxSummary: &sessionstore.ContextSummaryPayload{Summary: summary, CoversSeq: coversSeq},
	}); err != nil {
		t.Fatal(err)
	}
}

func newCompactorTestBus(t *testing.T) *sessionstore.Bus {
	t.Helper()
	paths := sessionstore.NewPaths(t.TempDir())
	flusher, err := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths: paths, NumShards: 2, QueueCapPerShard: 4096,
		BatchMax: 100, FlushInterval: 2 * time.Millisecond, Fsync: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := flusher.Start(); err != nil {
		t.Fatal(err)
	}
	bus, err := sessionstore.NewBus(sessionstore.BusConfig{
		Paths: paths, Flusher: flusher,
		EvictionInterval: time.Hour, StateIdleEvictAfter: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	})
	return bus
}

func mustSnap(t *testing.T, bus *sessionstore.Bus, sid string) sessionstore.SessionSnapshot {
	t.Helper()
	st, err := bus.State(sid)
	if err != nil {
		t.Fatal(err)
	}
	return st.Snapshot()
}

type fakeModule struct {
	mf domainmodule.Manifest
}

func newFakeModule(id string, tools ...tool.Spec) *fakeModule {
	return &fakeModule{mf: domainmodule.Manifest{
		ID:      id,
		Version: "1.0.0",
		Tools:   tools,
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux,
			domainmodule.PlatformMacOS,
			domainmodule.PlatformWindows,
		},
	}}
}

func (f *fakeModule) Manifest() domainmodule.Manifest            { return f.mf }
func (f *fakeModule) Init(context.Context, map[string]any) error { return nil }
func (f *fakeModule) Start(context.Context) error                { return nil }
func (f *fakeModule) Stop(context.Context) error                 { return nil }
func (f *fakeModule) Invoke(context.Context, string, []byte) (tool.Result, error) {
	return tool.Result{Success: true}, nil
}
