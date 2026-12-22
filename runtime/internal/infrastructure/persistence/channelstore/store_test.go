package channelstore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	cq "github.com/tidert/tidert/runtime/internal/application/background/channelqueue"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "queue.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sql.Close() })
	q, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func in(chat, key string) cq.NewItem {
	return cq.NewItem{Direction: cq.Inbound, Instance: "one", Chat: chat, Key: key, Payload: []byte(key)}
}

func claim(t *testing.T, q *Store, d cq.Direction, lease time.Duration) []cq.Item {
	t.Helper()
	items, err := q.Claim(context.Background(), d, 10, lease)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestAMessageDeliveredTwiceIsStoredOnce(t *testing.T) {
	t.Parallel()
	q, ctx := newStore(t), context.Background()
	if n, err := q.Add(ctx, in("a", "1"), in("a", "2")); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := q.Add(ctx, in("a", "2"), in("a", "3")); n != 1 || err != nil {
		t.Fatal(n, err)
	}
}

func TestOneChatIsHandledInOrderAndChatsInParallel(t *testing.T) {
	t.Parallel()
	q, ctx := newStore(t), context.Background()
	if _, err := q.Add(ctx, in("a", "a1"), in("a", "a2"), in("b", "b1")); err != nil {
		t.Fatal(err)
	}
	first := claim(t, q, cq.Inbound, time.Minute)
	if len(first) != 2 || string(first[0].Payload) != "a1" || string(first[1].Payload) != "b1" {
		t.Fatalf("claimed %v", first)
	}
	if more := claim(t, q, cq.Inbound, time.Minute); len(more) != 0 {
		t.Fatalf("a2 was claimed while a1 runs: %v", more)
	}
	if err := q.Retry(ctx, first[0], time.Hour, "the model is down"); err != nil {
		t.Fatal(err)
	}
	if more := claim(t, q, cq.Inbound, time.Minute); len(more) != 0 {
		t.Fatalf("a2 went before a1, which is waiting: %v", more)
	}
}

func TestAWorkerThatDiedIsReplacedAndCannotAnswerAnymore(t *testing.T) {
	t.Parallel()
	q, ctx := newStore(t), context.Background()
	if _, err := q.Add(ctx, in("a", "a1")); err != nil {
		t.Fatal(err)
	}
	dead := claim(t, q, cq.Inbound, time.Millisecond)[0]
	time.Sleep(5 * time.Millisecond)
	alive := claim(t, q, cq.Inbound, time.Minute)
	if len(alive) != 1 || alive[0].Attempts != 2 {
		t.Fatalf("not taken over: %v", alive)
	}
	answer := cq.NewItem{Direction: cq.Outbound, Instance: "one", Chat: "a", Key: "a1:0", Payload: []byte("hi")}
	if err := q.Finish(ctx, dead, answer); !errors.Is(err, cq.ErrLeaseLost) {
		t.Fatalf("the replaced worker finished: %v", err)
	}
	if out := claim(t, q, cq.Outbound, time.Minute); len(out) != 0 {
		t.Fatalf("the replaced worker's answer was stored: %v", out)
	}
	if err := q.Finish(ctx, alive[0], answer); err != nil {
		t.Fatal(err)
	}
	if out := claim(t, q, cq.Outbound, time.Minute); len(out) != 1 {
		t.Fatalf("answers: %v", out)
	}
}

func TestAFailedMessageFreesItsChat(t *testing.T) {
	t.Parallel()
	q, ctx := newStore(t), context.Background()
	if _, err := q.Add(ctx, in("a", "a1"), in("a", "a2")); err != nil {
		t.Fatal(err)
	}
	if err := q.Fail(ctx, claim(t, q, cq.Inbound, time.Minute)[0], "no"); err != nil {
		t.Fatal(err)
	}
	if next := claim(t, q, cq.Inbound, time.Minute); len(next) != 1 || string(next[0].Payload) != "a2" {
		t.Fatalf("next: %v", next)
	}
}

func TestManyWorkersHandleEveryMessageOnceAndInOrder(t *testing.T) {
	t.Parallel()
	q, ctx := newStore(t), context.Background()
	const chats, each = 5, 8
	for i := range each {
		for c := range chats {
			if _, err := q.Add(ctx, in(fmt.Sprint(c), fmt.Sprintf("%d-%d", c, i))); err != nil {
				t.Fatal(err)
			}
		}
	}
	var mu sync.Mutex
	seen, total := map[string][]string{}, 0
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				items, err := q.Claim(ctx, cq.Inbound, 3, time.Minute)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				for _, it := range items {
					seen[it.Chat] = append(seen[it.Chat], string(it.Payload))
					total++
				}
				finished := total >= chats*each
				mu.Unlock()
				for _, it := range items {
					if err := q.Finish(ctx, it); err != nil {
						t.Error(err)
					}
				}
				if finished {
					return
				}
			}
		}()
	}
	wg.Wait()
	if total != chats*each {
		t.Fatalf("handled %d, want %d", total, chats*each)
	}
	for chat, got := range seen {
		for i, payload := range got {
			if payload != fmt.Sprintf("%s-%d", chat, i) {
				t.Errorf("%s out of order: %v", chat, got)
				break
			}
		}
	}
}
