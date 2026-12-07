package server

import (
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// A customer often writes in bursts: two photos, then « c'est combien ? », a few seconds apart. The agent used to
// start on the first message and answer again for the next ones (52 double replies in 14 days, two greetings for two
// photos). The turn now starts once the burst settles: a few seconds after the last message, never more than
// settleMax after the first, and answers them all at once.
const (
	settleDefault = 3 * time.Second
	settleMax     = 10 * time.Second
)

type settleEntry struct {
	mu    sync.Mutex
	timer *time.Timer
	first time.Time
	seq   uint64
	fired bool
}

var settling sync.Map

// customerSettle is the wait after a customer's message, FLUXRT_CUSTOMER_SETTLE_MS when set (0 answers at once);
// none in tests, which expect the turn at once.
func customerSettle() time.Duration {
	if v := os.Getenv("FLUXRT_CUSTOMER_SETTLE_MS"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms >= 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	if testing.Testing() {
		return 0
	}
	return settleDefault
}

// startTurnSettled starts the agent's turn for a conversation once its customer stopped writing for a moment, with
// the latest message's seq. A message arriving in the wait pushes the start back, up to settleMax from the first.
func startTurnSettled(sid string, seq uint64, start func(seq uint64)) {
	wait := customerSettle()
	if wait <= 0 {
		start(seq)
		return
	}
	for {
		fresh := &settleEntry{first: time.Now(), seq: seq}
		v, loaded := settling.LoadOrStore(sid, fresh)
		e := v.(*settleEntry)
		e.mu.Lock()
		if e.fired {
			e.mu.Unlock()
			settling.CompareAndDelete(sid, e)
			continue
		}
		if seq > e.seq {
			e.seq = seq
		}
		if !loaded {
			e.timer = time.AfterFunc(wait, func() {
				e.mu.Lock()
				e.fired = true
				s := e.seq
				e.mu.Unlock()
				settling.CompareAndDelete(sid, e)
				start(s)
			})
		} else if time.Since(e.first)+wait <= settleMax {
			e.timer.Reset(wait)
		}
		e.mu.Unlock()
		return
	}
}
