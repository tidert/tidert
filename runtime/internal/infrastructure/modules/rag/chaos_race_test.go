package rag

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

type lockedBackend struct {
	mu sync.Mutex
	b  *fakeBackend
}

func newLockedBackend() *lockedBackend { return &lockedBackend{b: newFakeBackend()} }

func (l *lockedBackend) EnsureKB(ctx context.Context, kb string, dim int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.EnsureKB(ctx, kb, dim)
}
func (l *lockedBackend) DeleteKB(ctx context.Context, kb string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.DeleteKB(ctx, kb)
}
func (l *lockedBackend) ListKBs(ctx context.Context) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.ListKBs(ctx)
}
func (l *lockedBackend) CountKB(ctx context.Context, kb string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.CountKB(ctx, kb)
}
func (l *lockedBackend) KBInfo(ctx context.Context, kb string) (KBStats, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.KBInfo(ctx, kb)
}
func (l *lockedBackend) Upsert(ctx context.Context, kb string, docs []Document) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Upsert(ctx, kb, docs)
}
func (l *lockedBackend) Search(ctx context.Context, kb string, vec []float32, topK int, filter Filter) ([]SearchHit, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Search(ctx, kb, vec, topK, filter)
}
func (l *lockedBackend) DeleteByIDs(ctx context.Context, kb string, ids []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.DeleteByIDs(ctx, kb, ids)
}

func (l *lockedBackend) DeleteBySource(ctx context.Context, kb, source string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.DeleteBySource(ctx, kb, source)
}
func (l *lockedBackend) Scan(ctx context.Context, kb string) ([]Document, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Scan(ctx, kb)
}
func (l *lockedBackend) Close() error { return nil }

func TestChaos_ConcurrentIngestQuery_Race(t *testing.T) {
	cfg, _ := ParseConfig(map[string]any{
		"pipeline": map[string]any{"retrieval": "hybrid"},
	})
	eng := NewEngine(cfg, newLockedBackend(), fakeEmbedder{dim: 64}, nil)
	ctx := context.Background()

	if _, err := eng.Ingest(ctx, "kb", "seed alpha beta gamma delta epsilon", "seed"); err != nil {
		t.Fatalf("seed: %v", err)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})

	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			i := 0
			for {
				select {
				case <-stop:
					return
				default:
				}
				src := fmt.Sprintf("w%d-doc%d", w, i)
				_, _ = eng.Ingest(ctx, "kb",
					fmt.Sprintf("déploiement application serveur production %d alpha beta", i), src)
				i++
			}
		}(w)
	}

	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, _ = eng.Query(ctx, "kb", "comment déployer application serveur", 5)
			}
		}()
	}

	const iters = 400
	for i := 0; i < iters; i++ {
		_, _ = eng.Query(ctx, "kb", "alpha beta gamma", 3)
	}
	close(stop)
	wg.Wait()
	t.Log("if -race printed a WARNING: DATA RACE above, the kbIndex.docs map is concurrently read/written without synchronization (engine.go:42 write vs engine.go:265/309 read, both outside e.mu).")
}
