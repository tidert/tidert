package processor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
	"github.com/tidert/tidert/runtime/internal/application/background/channels"
	"github.com/tidert/tidert/runtime/internal/application/background/daemonclient"
	"github.com/tidert/tidert/runtime/internal/application/background/store"
)

// runJobCapture drives one job like runJob but returns the Process error instead
// of failing on it - a turn that legitimately failed returns a (terminal) error.
func runJobCapture(t *testing.T, p *ChannelProcessor, st *store.Store, ev adapter.Event, spec TriggerSpec) error {
	t.Helper()
	trig := armTrigger(t, st, spec)
	intake := NewIntake(st, spec.AppID, spec.Provider, trig)
	if err := intake.Sink()(context.Background(), ev); err != nil {
		t.Fatalf("intake: %v", err)
	}
	jobs, err := st.Claim(context.Background(), 10, 30_000_000_000)
	if err != nil || len(jobs) == 0 {
		t.Fatalf("claim: %v n=%d", err, len(jobs))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var procErr error
	for _, j := range jobs {
		if e := p.Process(ctx, j); e != nil {
			procErr = e
		}
	}
	return procErr
}

// A reply-expecting turn that fails on quota must surface the real reason - not
// a misleading "timed out waiting for assistant reply" - AND tell the user in
// their channel, instead of leaving them with silence. This is the exact claw
// production bug, exercised end to end through the processor.
func TestIntegration_TurnErrorReachesChannelAndRecords(t *testing.T) {
	st := newStore(t)
	d := &scriptedDaemon{
		turnEndAfterHit: 1,
		streamEvents: []map[string]any{
			{"seq": 5, "type": "error", "payload": map[string]any{
				"message":  "Quota reached — upgrade your plan for more usage.",
				"code":     "insufficient_balance",
				"category": "billing",
			}},
		},
	}
	client := daemonclient.New(d.server(t).URL, "", daemonclient.WithPollInterval(2*time.Millisecond))
	ad := &prompterAdapter{}
	reg := adapter.NewRegistry()
	reg.Register(ad)
	p := New(st, client, reg, nil, discard())
	p.approvalPoll = 20 * time.Millisecond

	procErr := runJobCapture(t, p, st, adapter.Event{
		Provider: "tg", Adapter: "fake", DedupKey: "eq", Source: "chat1",
		ReplyRef: map[string]any{"chat": "chat1"},
	}, TriggerSpec{
		AppID: "demo", Provider: "tg", Adapter: "fake",
		Activation: channels.ActivationConfig{Agent: "main", Message: "hi",
			Session: channels.SessionPerEvent, Reply: channels.ReplyAuto},
	})

	// 1. the run fails with the REAL reason (ErrTurnFailed), not a reply-timeout.
	var tf *daemonclient.ErrTurnFailed
	if !errors.As(procErr, &tf) {
		t.Fatalf("expected ErrTurnFailed, got %T: %v", procErr, procErr)
	}
	if !strings.Contains(tf.Error(), "Quota reached") {
		t.Errorf("recorded run error must carry the real reason, got %q", tf.Error())
	}
	var rto *daemonclient.ErrReplyTimeout
	if errors.As(procErr, &rto) {
		t.Errorf("must NOT be a reply-timeout: %v", procErr)
	}

	// 2. the user was actually told in-channel.
	sent, _, _ := ad.snapshot()
	found := false
	for _, s := range sent {
		if strings.Contains(s, "Quota reached") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the user must receive the quota message in-channel, got %v", sent)
	}
}
