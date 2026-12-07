package server

import (
	"context"
	"runtime/debug"
	"time"
)

const quietBeforeRelease = 15 * time.Second

func releaseWhenQuiet(ctx context.Context, every time.Duration, activity func() uint64, release func()) {
	t := time.NewTicker(every)
	defer t.Stop()
	seen, released := activity(), activity()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now := activity()
			if now == seen && now != released {
				release()
				released = now
			}
			seen = now
		}
	}
}

func (d *Daemon) startMemoryRelease(ctx context.Context) {
	if d.sessionRunner == nil {
		return
	}
	go releaseWhenQuiet(ctx, quietBeforeRelease, d.sessionRunner.turnsEnded.Load, debug.FreeOSMemory)
}
