package sessionstore

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestShard_AnEventNobodyWaitsForIsWrittenAfterTheInterval(t *testing.T) {
	paths := NewPaths(t.TempDir())
	f, err := NewDiskFlusher(DiskFlusherConfig{Paths: paths, NumShards: 2, BatchMax: 100, FlushInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Stop(context.Background()) })

	for round, sid := range []string{"first", "second"} {
		start := time.Now()
		if err := f.Enqueue(Event{Seq: 1, Type: EventUserMessage, SessionID: sid, Message: &MessagePayload{Role: "user", Content: "hi"}}); err != nil {
			t.Fatal(err)
		}
		for {
			if b, _ := os.ReadFile(paths.EventsFile(sid)); len(b) > 0 {
				break
			}
			if time.Since(start) > 2*time.Second {
				t.Fatalf("round %d: the event was never written", round)
			}
			time.Sleep(2 * time.Millisecond)
		}
		if waited := time.Since(start); waited < 15*time.Millisecond {
			t.Fatalf("round %d: written after %v, before the interval", round, waited)
		}
		time.Sleep(60 * time.Millisecond)
	}
}
