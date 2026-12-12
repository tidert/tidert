package turn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/tidert/tidert/runtime/pkg/harness/errclass"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

type EventSink interface {
	AppendDurable(ctx context.Context, ev sessionstore.Event) (uint64, error)
}

type lazySink interface {
	Append(ctx context.Context, ev sessionstore.Event) (uint64, error)
}

func waitsForDisk(next Phase) bool {
	return next != PhaseLoading && next != PhaseRunning
}

type IDGen func() string

type Options struct {
	TraceParent string
	SessionID   string
	AppID       string
	AgentID     string
	UserID      string
	UserJWT     string
	Pool        *Pool
	Sink        EventSink
	IDGen       IDGen
	Logger      *slog.Logger
}

type Turn struct {
	TraceParent string
	ID          string
	StepID      string
	SegmentID   string
	SessionID   string
	AppID       string
	AgentID     string
	UserID      string
	UserJWT     string
	StartedAt   time.Time

	pool   *Pool
	token  *Token
	sink   EventSink
	logger *slog.Logger

	mu           sync.Mutex
	currentPhase Phase
	closed       bool
	repeats      map[string]repeatState
}

func New(opts Options) (*Turn, error) {
	if opts.SessionID == "" {
		return nil, errors.New("turn: SessionID required")
	}
	if opts.Pool == nil {
		return nil, errors.New("turn: Pool required")
	}
	if opts.Sink == nil {
		return nil, errors.New("turn: Sink required")
	}
	gen := opts.IDGen
	if gen == nil {
		return nil, errors.New("turn: IDGen required (production: uuid.NewString)")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Turn{
		ID:           gen(),
		SessionID:    opts.SessionID,
		AppID:        opts.AppID,
		AgentID:      opts.AgentID,
		TraceParent:  opts.TraceParent,
		UserID:       opts.UserID,
		UserJWT:      opts.UserJWT,
		pool:         opts.Pool,
		sink:         opts.Sink,
		logger:       logger.With(slog.String("turn_id", "")),
		currentPhase: PhasePending,
	}, nil
}

func (t *Turn) Start(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errors.New("turn: cannot Start after Close")
	}
	if t.token != nil {
		return errors.New("turn: Start called twice")
	}
	tok, err := t.pool.Acquire(ctx, t.AppID, t.UserID)
	if err != nil {
		return fmt.Errorf("turn: pool acquire: %w", err)
	}
	t.token = tok
	t.StartedAt = time.Now()
	t.logger = t.logger.With(slog.String("turn_id", t.ID),
		slog.String("session_id", t.SessionID), slog.String("app_id", t.AppID))

	ev := sessionstore.Event{
		Type:          sessionstore.EventTurnStarted,
		SessionID:     t.SessionID,
		AppID:         t.AppID,
		UserID:        t.UserID,
		CorrelationID: t.ID,
		Turn: &sessionstore.TurnPayload{
			TurnID:      t.ID,
			AgentID:     t.AgentID,
			TraceParent: t.TraceParent,
		},
	}
	if _, err := t.sink.AppendDurable(ctx, ev); err != nil {
		t.token.Release()
		t.token = nil
		return fmt.Errorf("turn: emit started: %w", err)
	}
	t.currentPhase = PhasePending
	t.logger.Debug("turn: started")
	return nil
}

func (t *Turn) TransitionTo(ctx context.Context, next Phase) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errors.New("turn: cannot TransitionTo after Close")
	}
	if t.token == nil {
		return errors.New("turn: TransitionTo before Start")
	}
	if err := Validate(t.currentPhase, next); err != nil {
		return err
	}
	ev := sessionstore.Event{
		Type:          sessionstore.EventTurnPhaseChanged,
		SessionID:     t.SessionID,
		AppID:         t.AppID,
		UserID:        t.UserID,
		CorrelationID: t.ID,
		Turn: &sessionstore.TurnPayload{
			TurnID:  t.ID,
			AgentID: t.AgentID,
			Phase:   string(next),
		},
	}
	var err error
	if lazy, ok := t.sink.(lazySink); ok && !waitsForDisk(next) {
		_, err = lazy.Append(ctx, ev)
	} else {
		_, err = t.sink.AppendDurable(ctx, ev)
	}
	if err != nil {
		return fmt.Errorf("turn: emit phase %q: %w", next, err)
	}
	t.currentPhase = next
	t.logger.Debug("turn: phase", slog.String("phase", string(next)))
	return nil
}

func (t *Turn) Phase() Phase {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.currentPhase
}

func (t *Turn) Corr() string {
	if t.SegmentID != "" {
		return t.SegmentID
	}
	return t.ID
}

func (t *Turn) CloseDone(ctx context.Context) error {
	return t.closeWith(ctx, PhaseDone, "done", "", "", "")
}

func (t *Turn) Fail(ctx context.Context, cause error) error {
	// Reason is what the user reads, so it stays the classified sentence.
	// Detail keeps the cause: turn_ended is the durable trace an operator has
	// when a background run failed overnight, and "try again" is not one.
	var info errclass.Info
	if cause != nil {
		info = errclass.Classify(cause)
		if info.Detail == "" {
			info.Detail = cause.Error()
		}
		info = errclass.ForAudience(info, t.UserID)
	}
	return t.closeWith(ctx, PhaseErrored, "errored", info.Error, info.Detail, info.Code)
}

func (t *Turn) Interrupt(ctx context.Context, reason string) error {
	return t.closeWith(ctx, PhaseInterrupted, "interrupted", reason, "", "")
}

func (t *Turn) closeWith(ctx context.Context, phase Phase, status, reason, detail, code string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	if t.token == nil {
		t.closed = true
		return nil
	}
	if !t.currentPhase.IsTerminal() {
		if err := Validate(t.currentPhase, phase); err != nil {
			t.releaseAndMark()
			return fmt.Errorf("turn: closeWith validate: %w", err)
		}
		t.currentPhase = phase
	}
	ev := sessionstore.Event{
		Type:          sessionstore.EventTurnEnded,
		SessionID:     t.SessionID,
		AppID:         t.AppID,
		UserID:        t.UserID,
		CorrelationID: t.ID,
		Turn: &sessionstore.TurnPayload{
			TurnID:  t.ID,
			AgentID: t.AgentID,
			Phase:   string(phase),
			Status:  status,
			Reason:  reason,
			Detail:  detail,
			Code:    code,
		},
	}
	emitErr := error(nil)
	if _, err := t.sink.AppendDurable(ctx, ev); err != nil {
		emitErr = fmt.Errorf("turn: emit ended: %w", err)
	}
	t.releaseAndMark()
	t.logger.Debug("turn: closed",
		slog.String("status", status),
		slog.Duration("duration", time.Since(t.StartedAt)))
	return emitErr
}

func (t *Turn) releaseAndMark() {
	if t.token != nil {
		t.token.Release()
		t.token = nil
	}
	t.closed = true
}
