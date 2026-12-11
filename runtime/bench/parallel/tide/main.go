package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/application/subagent"
	"github.com/tidert/tidert/runtime/internal/platform/config"
	"github.com/tidert/tidert/runtime/pkg/harness"
)

type worker struct {
	bus   *sessionstore.Bus
	steps int
	wait  time.Duration
	cpu   time.Duration
}

func (w worker) RunSubAgent(ctx context.Context, spec harness.SubAgentSpec) (harness.AgentResult, error) {
	child := spec.ParentSession + sessionstore.SubAgentSep + spec.RunID
	for _, ev := range []sessionstore.Event{
		{Type: sessionstore.EventSessionStarted},
		{Type: sessionstore.EventUserMessage, Message: &sessionstore.MessagePayload{Role: "user", Content: spec.Task}},
	} {
		ev.SessionID, ev.AppID, ev.UserID = child, spec.AppID, spec.UserID
		if _, err := w.bus.AppendDurable(ctx, ev); err != nil {
			return harness.AgentResult{}, err
		}
	}
	rec := harness.RecorderFromContext(ctx)
	for s := 0; s < w.steps; s++ {
		time.Sleep(w.wait)
		if rec != nil {
			rec.AddLLMCall(1000, 80)
			rec.AddToolCall("lookup")
		}
		burn(w.cpu)
	}
	return harness.AgentResult{RunID: spec.RunID, Status: "completed", Content: "done " + spec.RunID}, nil
}

func burn(d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
	}
}

func maxRSSKB() int64 {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return ru.Maxrss
}

func main() {
	agents := flag.Int("agents", 1000, "sub-agents started at once")
	steps := flag.Int("steps", 4, "model calls per sub-agent")
	wait := flag.Duration("wait", 250*time.Millisecond, "time each model call takes")
	cpu := flag.Duration("cpu", 0, "CPU work after each model call")
	cores := flag.Int("cores", runtime.NumCPU(), "cores the runtime may use")
	fsync := flag.String("fsync", "", "override the journal's fsync setting: true or false")
	flushEvery := flag.Duration("flush-interval", 0, "override the journal's flush interval")
	flag.Parse()
	runtime.GOMAXPROCS(*cores)

	dir, err := os.MkdirTemp("", "tide-parallel-")
	if err != nil {
		fail(err)
	}
	defer os.RemoveAll(dir)
	cfg := config.Defaults().Sessions
	if *fsync != "" {
		cfg.Fsync = *fsync == "true"
	}
	if *flushEvery > 0 {
		cfg.FlushInterval = *flushEvery
	}
	paths := sessionstore.NewPaths(dir)
	flusher, err := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths: paths, NumShards: cfg.NumShards, QueueCapPerShard: cfg.QueueCapPerShard,
		BatchMax: cfg.BatchMax, FlushInterval: cfg.FlushInterval, Fsync: cfg.Fsync,
		FDCachePerShard: cfg.FDCachePerShard, SyncParallel: cfg.SyncParallel, PerSidQuotaPct: cfg.PerSidQuotaPct,
	})
	if err != nil {
		fail(err)
	}
	if err := flusher.Start(); err != nil {
		fail(err)
	}
	bus, err := sessionstore.NewBus(sessionstore.BusConfig{
		Paths: paths, Flusher: flusher,
		SubscriberQueueSize: cfg.SubscriberQueueSize, SubscriberMaxSlowDrops: cfg.SubscriberMaxSlowDrops,
		MaxStatesInMemory: cfg.MaxStatesInMemory, StateIdleEvictAfter: cfg.StateIdleEvictAfter,
		EvictionInterval: cfg.EvictionInterval,
	})
	if err != nil {
		fail(err)
	}
	ctx := context.Background()
	if err := bus.Start(ctx); err != nil {
		fail(err)
	}

	mgr := subagent.New(nil)
	mgr.AttachRunner(worker{bus: bus, steps: *steps, wait: *wait, cpu: *cpu})
	mgr.AttachSink(bus)
	root := "bench-parallel"
	if _, err := bus.AppendDurable(ctx, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: root, UserID: "bench", AppID: "bench"}); err != nil {
		fail(err)
	}
	reqs := make([]subagent.SpawnRequest, *agents)
	for i := range reqs {
		reqs[i] = subagent.SpawnRequest{AppID: "bench", RootSession: root, UserID: "bench", AgentID: "worker", Task: fmt.Sprintf("item %d", i)}
	}

	rss0 := maxRSSKB()
	start := time.Now()
	ids, err := mgr.SpawnBatch(ctx, reqs)
	if err != nil {
		fail(err)
	}
	snaps, err := mgr.WaitAll(ctx, root, ids, time.Hour)
	if err != nil {
		fail(err)
	}
	wall := time.Since(start)
	done := 0
	for _, s := range snaps {
		if s.Status == "completed" {
			done++
		}
	}
	rss1 := maxRSSKB()

	stop, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	bus.Stop(stop)
	flusher.Stop(stop)

	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"runtime":          "tidert",
		"agents":           *agents,
		"steps":            *steps,
		"wait_ms":          wait.Milliseconds(),
		"cpu_ms":           float64(cpu.Microseconds()) / 1000,
		"cores":            *cores,
		"wall_s":           float64(wall.Milliseconds()) / 1000,
		"completed":        done,
		"rss_per_agent_kb": float64(rss1-rss0) / float64(*agents),
		"durable":          fmt.Sprintf("journal on disk, fsync=%v, %d shards, %d syncs at once", cfg.Fsync, cfg.NumShards, cfg.SyncParallel),
	})
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
