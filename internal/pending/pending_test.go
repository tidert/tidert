package pending

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestAnswerReachesTheWaiter(t *testing.T) {
	r := New[string]()
	c := r.Arm("1")
	go func() {
		time.Sleep(10 * time.Millisecond)
		r.Resolve("1", "the page")
	}()
	got, err := c.Wait(context.Background(), time.Second)
	if err != nil || got != "the page" {
		t.Fatalf("got %q, %v", got, err)
	}
	if r.Waiting() != 0 {
		t.Errorf("%d calls leaked", r.Waiting())
	}
}

func TestAnAnswerThatArrivesFirstIsNotLost(t *testing.T) {
	// The far side can reply before the sender has even returned. A registry
	// that only learns of the call afterwards drops that answer and then waits
	// for one that will never come again.
	r := New[int]()
	c := r.Arm("1")
	r.Resolve("1", 42)
	got, err := c.Wait(context.Background(), time.Second)
	if err != nil || got != 42 {
		t.Fatalf("got %d, %v", got, err)
	}
}

func TestTimeoutIsToldApartFromFailure(t *testing.T) {
	r := New[string]()
	c := r.Arm("1")
	_, err := c.Wait(context.Background(), 20*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	// A timed-out call must not hold its slot for ever.
	if r.Waiting() != 0 {
		t.Errorf("%d calls leaked after timing out", r.Waiting())
	}
	// And answering it late must say plainly that nobody was there.
	if r.Resolve("1", "late") {
		t.Error("a late answer was reported as delivered")
	}
}

func TestErrorsTravelBack(t *testing.T) {
	r := New[string]()
	c := r.Arm("1")
	boom := errors.New("the element was not there")
	go r.Fail("1", boom)
	_, err := c.Wait(context.Background(), time.Second)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

func TestCancellingTheContextReleasesTheCall(t *testing.T) {
	r := New[string]()
	c := r.Arm("1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Wait(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if r.Waiting() != 0 {
		t.Errorf("%d calls leaked", r.Waiting())
	}
}

func TestClosingReleasesEveryoneAtOnce(t *testing.T) {
	// A session that ends must not leave an agent blocked on a page that no
	// longer exists.
	r := New[string]()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		c := r.Arm(string(rune('a' + i)))
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Wait(context.Background(), 5*time.Second); !errors.Is(err, ErrGone) {
				t.Errorf("err = %v, want ErrGone", err)
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	r.Close()
	wg.Wait()
	if d := time.Since(start); d > time.Second {
		t.Errorf("closing took %v — the waiters were left to their own deadlines", d)
	}
	// Arming after the close must fail immediately, not hang.
	if _, err := r.Arm("z").Wait(context.Background(), 5*time.Second); !errors.Is(err, ErrGone) {
		t.Errorf("arming after close gave %v", err)
	}
}

func TestConcurrentCallsDoNotCrossAnswers(t *testing.T) {
	r := New[string]()
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		id := string(rune('A'+i%26)) + string(rune('0'+i/26))
		c := r.Arm(id)
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			got, err := c.Wait(context.Background(), 2*time.Second)
			if err != nil {
				t.Errorf("%s: %v", id, err)
				return
			}
			if got != "answer-"+id {
				t.Errorf("%s received %q — answers crossed", id, got)
			}
		}(id)
		go r.Resolve(id, "answer-"+id)
	}
	wg.Wait()
	if r.Waiting() != 0 {
		t.Errorf("%d calls leaked", r.Waiting())
	}
}
