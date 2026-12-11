package voice

import (
	"context"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
	"sync/atomic"
)

type Orchestrator struct {
	Engine   Engine
	NewVAD   func() VAD
	Openings OpeningAudio
}

func NewOrchestrator(engine Engine) *Orchestrator {
	return &Orchestrator{Engine: engine, NewVAD: func() VAD { return NewEnergyVAD() }}
}

type PlaybackClearer interface {
	ClearPlayback()
}

func (o *Orchestrator) Handle(ctx context.Context, call Call, opts SessionOpts) error {
	if opts.Recorder != nil {
		defer func() {
			if path, err := opts.Recorder.Close(); err == nil && opts.OnRecorded != nil {
				opts.OnRecorded(path)
			}
		}()
	}
	record := func(f Frame, agent bool) {
		if opts.Recorder == nil {
			return
		}
		if agent {
			opts.Recorder.Agent(f)
		} else {
			opts.Recorder.Caller(f)
		}
	}
	cut := func() {
		if opts.Recorder != nil {
			opts.Recorder.Cut()
		}
	}
	var cached []int16
	if opts.Opening != "" && opts.OpeningKey != "" && o.Openings != nil {
		cached, _ = o.Openings.Load(opts.OpeningKey)
	}
	if len(cached) > 0 {
		record(Frame{Samples: cached, Rate: opts.SampleRate}, true)
		safego.Go("voice.playFrames", func() { playFrames(ctx, call, cached, opts.SampleRate) })
		if n, ok := call.(LiveNotifier); ok {
			n.Notify(map[string]any{"type": "caption", "role": "agent", "id": "opening", "text": opts.Opening, "final": true})
		}
	}
	sess, err := o.Engine.Session(ctx, opts)
	if err != nil {
		return err
	}
	defer sess.Close()
	o.speakOpening(sess, opts, len(cached) > 0)

	vad := o.NewVAD()

	var agentSpeaking atomic.Bool
	go func() {
		defer safego.Recover("voice.Handle")
		for e := range sess.Events() {
			switch e.Kind {
			case EvSpeakingStart:
				agentSpeaking.Store(true)
			case EvSpeakingStop:
				agentSpeaking.Store(false)
			case EvHangup:
				if n, ok := call.(LiveNotifier); ok {
					n.Notify(map[string]any{"type": "hangup"})
				}
				_ = call.Hangup()
			case EvLive:
				if n, ok := call.(LiveNotifier); ok && e.Data != nil {
					n.Notify(e.Data)
				}
			case EvInterrupted:
				agentSpeaking.Store(false)
				cut()
				if pc, ok := call.(PlaybackClearer); ok {
					pc.ClearPlayback()
				}
			}
		}
	}()

	go func() {
		defer safego.Recover("voice.Handle")
		for f := range sess.Out() {
			record(f, true)
			select {
			case call.Out() <- f:
			case <-ctx.Done():
				return
			}
		}
	}()

	prevSpeech := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case f, ok := <-call.In():
			if !ok {
				return nil
			}
			record(f, false)
			select {
			case sess.Audio() <- f:
			case <-ctx.Done():
				return ctx.Err()
			}
			speech, endpoint := vad.Push(f)
			if speech && !prevSpeech && agentSpeaking.Load() {
				sess.Cancel()
				cut()
				if pc, ok := call.(PlaybackClearer); ok {
					pc.ClearPlayback()
				}
			}
			prevSpeech = speech
			if endpoint {
				sess.Commit()
			}
		}
	}
}

func (o *Orchestrator) speakOpening(sess Session, opts SessionOpts, played bool) {
	if opts.Opening == "" {
		return
	}
	if g, ok := sess.(Greeter); ok && opts.Personal {
		g.Greet(opts.Opening, opts.Notices)
		return
	}
	if played {
		if n, ok := sess.(SaidNoter); ok {
			n.NoteSaid(opts.Opening)
		}
		return
	}
	if r, ok := sess.(RecordingSayer); ok && opts.OpeningKey != "" && o.Openings != nil {
		key := opts.OpeningKey
		r.SayRecorded(opts.Opening, func(pcm []int16) { o.Openings.Store(key, pcm) })
		return
	}
	if sayer, ok := sess.(Sayer); ok {
		sayer.Say(opts.Opening)
	}
}

func playFrames(ctx context.Context, call Call, pcm []int16, rate int) {
	if rate <= 0 {
		rate = 8000
	}
	chunk := max(rate/10, 1)
	for i := 0; i < len(pcm); i += chunk {
		f := Frame{Samples: pcm[i:min(i+chunk, len(pcm))], Rate: rate}
		select {
		case call.Out() <- f:
		case <-ctx.Done():
			return
		}
	}
}
