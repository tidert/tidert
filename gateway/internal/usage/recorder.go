package usage

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/metrics"
	"github.com/tidert/tidert/gateway/internal/safego"
)

// Recorder is the async DB writer for usage_events. The chat hot path
// fires-and-forgets a Record() call; a pool of background workers
// drains the queue and persists in batches of one (cheap because
// pgx pipelines them under the hood).
//
// Shutdown semantics: Record() during a graceful stop must NEVER
// panic. The previous implementation closed the queue chan inside
// Shutdown(), which races with concurrent Record() calls — sending
// on a closed channel panics. We now gate every send with a
// stopOnce flag and only close the channel AFTER all senders have
// observed it.
type Recorder struct {
	repo  *db.UsageRepo
	queue chan db.UsageEvent
	wg    sync.WaitGroup

	// stopped flips to true on Shutdown. Record checks it under closing's
	// read lock and Shutdown closes the queue under its write lock, so no
	// event is ever sent on a closed queue.
	stopped atomic.Bool
	closing sync.RWMutex

	// dropCount is bumped via atomic so Drops() is lock-free.
	dropCount atomic.Int64

	observers atomic.Pointer[[]func(db.UsageEvent)]
}

// Observe hands every recorded event to fn on the recorder's own workers,
// never on the request that made the call.
func (r *Recorder) Observe(fn func(db.UsageEvent)) {
	if r == nil || fn == nil {
		return
	}
	for {
		cur := r.observers.Load()
		next := []func(db.UsageEvent){fn}
		if cur != nil {
			next = append(append(make([]func(db.UsageEvent), 0, len(*cur)+1), *cur...), fn)
		}
		if r.observers.CompareAndSwap(cur, &next) {
			return
		}
	}
}

func NewRecorder(repo *db.UsageRepo, workers, queueSize int) *Recorder {
	if workers <= 0 {
		workers = 2
	}
	if queueSize <= 0 {
		queueSize = 1024
	}
	r := &Recorder{
		repo:  repo,
		queue: make(chan db.UsageEvent, queueSize),
	}
	if repo == nil {
		return r
	}
	for i := 0; i < workers; i++ {
		r.wg.Add(1)
		// Single-shot safego.Go (NOT GoForever): the worker holds a
		// wg.Done() in its defer, so a restart would dec the wg twice.
		safego.Go("usage.recorder.worker", r.worker)
	}
	return r
}

func (r *Recorder) Record(e db.UsageEvent) {
	if r == nil || r.repo == nil {
		return
	}
	// Gate the send: once Shutdown flipped this flag, no more sends
	// hit the channel. Any in-flight request that observes the flag
	// after it's set just drops its event (graceful degradation — the
	// process is going away anyway, the loss window is < 1 s).
	r.closing.RLock()
	defer r.closing.RUnlock()
	if r.stopped.Load() {
		r.recordDrop(e)
		return
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	select {
	case r.queue <- e:
	default:
		r.recordDrop(e)
	}
}

// recordDrop bumps the local counter, the Prometheus counter, and logs
// the drop. Previously only the local counter + log fired — the
// Prometheus metric was registered but never incremented, so the
// `tide_gateway_usage_events_dropped_total` series was always 0
// in Grafana even when the queue saturated under load.
func (r *Recorder) recordDrop(e db.UsageEvent) {
	r.dropCount.Add(1)
	metrics.UsageEventsDropped.Inc()
	log.Warn().Str("user", e.UserID).Msg("usage_event_dropped (queue full)")
}

// Shutdown stops taking events and returns once every queued event is
// written.
func (r *Recorder) Shutdown() {
	if r == nil || r.repo == nil {
		return
	}
	r.closing.Lock()
	if r.stopped.Swap(true) {
		r.closing.Unlock()
		return
	}
	close(r.queue)
	r.closing.Unlock()
	r.wg.Wait()
}

func (r *Recorder) Drops() int64 {
	return r.dropCount.Load()
}

// worker writes what is queued in batches: the first event waited for, then
// whatever else is already queued, up to db.MaxUsageBatch. It returns once the
// queue is closed and empty.
func (r *Recorder) worker() {
	defer r.wg.Done()
	batch := make([]db.UsageEvent, 0, db.MaxUsageBatch)
	for e := range r.queue {
		batch = append(batch[:0], e)
	gather:
		for len(batch) < db.MaxUsageBatch {
			select {
			case next, ok := <-r.queue:
				if !ok {
					break gather
				}
				batch = append(batch, next)
			default:
				break gather
			}
		}
		if fns := r.observers.Load(); fns != nil {
			for _, fn := range *fns {
				for _, ev := range batch {
					fn(ev)
				}
			}
		}
		r.write(batch)
	}
}

// write retries a failed batch, then writes its events one by one so a
// single bad row does not lose the others.
func (r *Recorder) write(batch []db.UsageEvent) {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(100<<attempt) * time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = r.repo.InsertBatch(ctx, batch)
		cancel()
		if err == nil {
			return
		}
	}
	log.Warn().Err(err).Int("events", len(batch)).Msg("usage batch insert failed; writing one by one")
	for _, e := range batch {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if ierr := r.repo.Insert(ctx, e); ierr != nil {
			r.dropCount.Add(1)
			metrics.UsageEventsDropped.Inc()
			log.Warn().Err(ierr).Str("user", e.UserID).Str("model", e.Model).Msg("usage_event insert failed")
		}
		cancel()
	}
}
