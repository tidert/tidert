package ratelimit

import (
	"strconv"
	"testing"
	"time"
)

func TestLimiter_TheIdleSweepRunsAtMostOncePerInterval(t *testing.T) {
	l := New(1000, 1000)
	for i := 0; i < 20000; i++ {
		l.Allow("u" + strconv.Itoa(i))
	}
	time.Sleep(50 * time.Millisecond)
	if n := l.sweeps.Load(); n > 1 {
		t.Fatalf("20000 requests swept the whole map %d times", n)
	}
}

func TestLimiter_IdleUsersAreForgotten(t *testing.T) {
	l := New(10, 10)
	l.maxAge = time.Millisecond
	l.Allow("old")
	time.Sleep(5 * time.Millisecond)
	l.gc(time.Now())
	if l.Size() != 0 {
		t.Fatal("an idle user stays in memory")
	}
}
