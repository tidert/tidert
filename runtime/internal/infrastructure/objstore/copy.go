package objstore

import (
	"context"
	"errors"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
	"sync"
	"sync/atomic"
)

// CopyReport is what a Copy did.
type CopyReport struct {
	Seen, Copied, Skipped int64
	Bytes                 int64
	Failed                []string
}

// Copy moves a whole bucket to another store, object by object, with its type and cache rules: from R2 to our own
// servers, or back. An object already at the destination with the same size is left as it is, so a copy stopped
// halfway is run again; nothing is ever deleted from either side. Without apply it only counts.
func Copy(ctx context.Context, from, to Store, prefix string, workers int, apply bool) (*CopyReport, error) {
	if workers <= 0 {
		workers = 16
	}
	r := &CopyReport{}
	var mu sync.Mutex
	type item struct {
		key  string
		size int64
	}
	jobs := make(chan item, workers*4)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer safego.Recover("objstore.Copy")
			defer wg.Done()
			for it := range jobs {
				if err := copyOne(ctx, from, to, it.key, it.size, apply, r); err != nil {
					mu.Lock()
					r.Failed = append(r.Failed, it.key+": "+err.Error())
					mu.Unlock()
				}
			}
		}()
	}
	err := from.List(ctx, prefix, func(key string, size int64) error {
		atomic.AddInt64(&r.Seen, 1)
		select {
		case jobs <- item{key, size}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	close(jobs)
	wg.Wait()
	return r, err
}

func copyOne(ctx context.Context, from, to Store, key string, size int64, apply bool, r *CopyReport) error {
	if have, err := to.Head(ctx, key); err == nil && have.Size == size {
		atomic.AddInt64(&r.Skipped, 1)
		return nil
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if !apply {
		atomic.AddInt64(&r.Copied, 1)
		atomic.AddInt64(&r.Bytes, size)
		return nil
	}
	rc, info, err := from.Get(ctx, key)
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := to.Put(ctx, key, rc, info.Size, info.ContentType, info.CacheControl); err != nil {
		return err
	}
	atomic.AddInt64(&r.Copied, 1)
	atomic.AddInt64(&r.Bytes, info.Size)
	return nil
}
