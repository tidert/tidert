package server

import (
	"sync"
	"testing"
	"time"
)

func TestSettle_ABurstOfMessagesGetsOneAnswerOnTheLatest(t *testing.T) {
	t.Setenv("FLUXRT_CUSTOMER_SETTLE_MS", "60")
	var mu sync.Mutex
	var started []uint64
	start := func(seq uint64) { mu.Lock(); started = append(started, seq); mu.Unlock() }

	startTurnSettled("burst", 1, start)
	time.Sleep(20 * time.Millisecond)
	startTurnSettled("burst", 2, start)
	time.Sleep(20 * time.Millisecond)
	startTurnSettled("burst", 3, start)
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	if len(started) != 1 || started[0] != 3 {
		mu.Unlock()
		t.Fatalf("one turn for the burst, on its latest message: %v", started)
	}
	mu.Unlock()

	startTurnSettled("burst", 4, start)
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(started) != 2 || started[1] != 4 {
		t.Fatalf("a message after the burst gets its own answer: %v", started)
	}
}

func TestSettle_ACustomerWhoNeverStopsIsStillAnsweredInTime(t *testing.T) {
	t.Setenv("FLUXRT_CUSTOMER_SETTLE_MS", "3000")
	done := make(chan uint64, 1)
	startTurnSettled("chatty", 1, func(seq uint64) { done <- seq })
	e, _ := settling.Load("chatty")
	en := e.(*settleEntry)
	en.mu.Lock()
	en.first = time.Now().Add(-settleMax)
	en.mu.Unlock()
	startTurnSettled("chatty", 2, func(seq uint64) { done <- seq })
	select {
	case seq := <-done:
		if seq != 2 {
			t.Fatalf("the latest message is answered: %d", seq)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("past the longest wait, a new message no longer pushes the answer back")
	}
}

func TestSettle_NoWaitInTestsUnlessAsked(t *testing.T) {
	if customerSettle() != 0 {
		t.Fatal("tests answer at once")
	}
	t.Setenv("FLUXRT_CUSTOMER_SETTLE_MS", "0")
	ran := false
	startTurnSettled("now", 1, func(uint64) { ran = true })
	if !ran {
		t.Fatal("0 answers at once")
	}
}
