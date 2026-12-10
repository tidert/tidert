package runner

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/store"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

type Processor interface {
	Process(ctx context.Context, job store.Job) error
}

type Retryable struct {
	Err   error
	After time.Duration
}

func (r *Retryable) Error() string { return r.Err.Error() }
func (r *Retryable) Unwrap() error { return r.Err }

func Retry(err error, after time.Duration) error { return &Retryable{Err: err, After: after} }

type Options struct {
	Workers  int
	LeaseTTL time.Duration
	PollMin  time.Duration
	PollMax  time.Duration
	Logger   *slog.Logger
}

func (o *Options) withDefaults() {
	if o.Workers <= 0 {
		o.Workers = 8
	}
	if o.LeaseTTL <= 0 {
		// Must cover short turns; heartbeat extends for WaitForReply (~5m).
		o.LeaseTTL = 120 * time.Second
	}
	if o.PollMin <= 0 {
		o.PollMin = 100 * time.Millisecond
	}
	if o.PollMax <= 0 {
		o.PollMax = 2 * time.Second
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
}

type Pool struct {
	store *store.Store
	proc  Processor
	opt   Options

	processed atomic.Int64
	completed atomic.Int64
	retried   atomic.Int64
	failed    atomic.Int64
}

func New(st *store.Store, proc Processor, opt Options) *Pool {
	opt.withDefaults()
	return &Pool{store: st, proc: proc, opt: opt}
}

type Stats struct {
	Processed int64 `json:"processed"`
	Completed int64 `json:"completed"`
	Retried   int64 `json:"retried"`
	Failed    int64 `json:"failed"`
	Workers   int   `json:"workers"`
}

func (p *Pool) Stats() Stats {
	return Stats{
		Processed: p.processed.Load(),
		Completed: p.completed.Load(),
		Retried:   p.retried.Load(),
		Failed:    p.failed.Load(),
		Workers:   p.opt.Workers,
	}
}

func (p *Pool) Run(ctx context.Context) {
	jobs := make(chan store.Job)
	var wg sync.WaitGroup
	for i := 0; i < p.opt.Workers; i++ {
		wg.Add(1)
		go func() {
			defer safego.Recover("runner.Run")
			defer wg.Done()
			for j := range jobs {
				safego.Run("bgpool.job", func() { p.handle(ctx, j) })
			}
		}()
	}

	backoff := p.opt.PollMin
	for {
		if ctx.Err() != nil {
			break
		}
		batch, err := p.store.Claim(ctx, p.opt.Workers, p.opt.LeaseTTL)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			p.opt.Logger.Warn("background: claim failed", "err", err.Error())
			if !sleep(ctx, backoff) {
				break
			}
			backoff = grow(backoff, p.opt.PollMax)
			continue
		}
		if len(batch) == 0 {
			if !sleep(ctx, backoff) {
				break
			}
			backoff = grow(backoff, p.opt.PollMax)
			continue
		}
		backoff = p.opt.PollMin
		for _, j := range batch {
			select {
			case jobs <- j:
			case <-ctx.Done():
				close(jobs)
				wg.Wait()
				return
			}
		}
	}
	close(jobs)
	wg.Wait()
}

func (p *Pool) handle(ctx context.Context, j store.Job) {
	p.processed.Add(1)

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	safego.Go("runner.heartbeat", func() { p.heartbeat(hbCtx, j.ID, j.ClaimToken) })

	err := p.safeProcess(ctx, j)
	hbCancel()

	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	switch {
	case err == nil:
		if e := p.store.Complete(wctx, j.ID, j.ClaimToken); e != nil {
			if errors.Is(e, store.ErrLeaseLost) {
				p.opt.Logger.Warn("background: complete skipped (lease lost — another worker may own the job)", "job", j.ID)
			} else {
				p.opt.Logger.Warn("background: complete failed", "job", j.ID, "err", e.Error())
			}
			return
		}
		p.completed.Add(1)
	default:
		var rt *Retryable
		if errors.As(err, &rt) {
			// Log the retry itself (not just a Fail error): a rate-limited /
			// transient model error re-queues silently, so an app "runs" while
			// every tick keeps failing and no one can tell. This surfaces it —
			// which attempt, why, and when it'll try again — without changing the
			// retry behaviour at all.
			p.opt.Logger.Warn("background: run failed, will retry",
				"job", j.ID, "attempt", j.Attempts+1, "retry_in", rt.After.String(), "reason", rt.Error())
			if e := p.store.Fail(wctx, j.ID, rt.Error(), rt.After, j.ClaimToken); e != nil {
				if !errors.Is(e, store.ErrLeaseLost) {
					p.opt.Logger.Warn("background: fail(retry) failed", "job", j.ID, "err", e.Error())
				}
			} else {
				p.retried.Add(1)
			}
		} else {
			if e := p.store.Fail(wctx, j.ID, err.Error(), 0, j.ClaimToken); e != nil {
				if !errors.Is(e, store.ErrLeaseLost) {
					p.opt.Logger.Warn("background: fail(terminal) failed", "job", j.ID, "err", e.Error())
				}
			} else {
				p.failed.Add(1)
			}
		}
	}
}

// heartbeat renews the job lease while Process runs so WaitForReply (up to
// ~5m) is not reclaimed after the default 60s TTL — reclaim would PostMessage
// again and duplicate HubSpot/Slack side effects.
func (p *Pool) heartbeat(ctx context.Context, jobID, claimToken string) {
	if claimToken == "" || p.opt.LeaseTTL <= 0 {
		return
	}
	interval := p.opt.LeaseTTL / 3
	if interval < 50*time.Millisecond {
		interval = 50 * time.Millisecond
	}
	if interval > 20*time.Second {
		interval = 20 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			err := p.store.ExtendLease(wctx, jobID, claimToken, p.opt.LeaseTTL)
			cancel()
			if err != nil {
				if errors.Is(err, store.ErrLeaseLost) {
					p.opt.Logger.Warn("background: lease lost during process", "job", jobID)
					return
				}
				p.opt.Logger.Warn("background: extend lease failed", "job", jobID, "err", err.Error())
			}
		}
	}
}

func (p *Pool) safeProcess(ctx context.Context, j store.Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			p.opt.Logger.Error("background: processor panicked", "job", j.ID, "panic", r)
			err = Retry(errors.New("processor panic"), 5*time.Second)
		}
	}()
	return p.proc.Process(ctx, j)
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func grow(d, max time.Duration) time.Duration {
	d *= 2
	if d > max {
		return max
	}
	return d
}
