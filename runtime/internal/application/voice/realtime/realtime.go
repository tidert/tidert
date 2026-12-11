package realtime

import (
	"context"
	"encoding/base64"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/tidert/tidert/runtime/internal/application/voice"
	"github.com/tidert/tidert/runtime/internal/application/voice/codec"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
)

type Conn interface {
	Send(event map[string]any) error
	Events() <-chan map[string]any
	Close() error
}

type ToolSpec struct {
	Name        string
	Description string
	Parameters  map[string]any
}

type Tools interface {
	Specs() []ToolSpec
	Execute(ctx context.Context, callID, name, argsJSON string) (resultJSON string, err error)
}

type Engine struct {
	dial          func(ctx context.Context, opts voice.SessionOpts) (Conn, error)
	tools         Tools
	model         string
	voice         string
	transcripts   func(role, text string)
	turnSink      func(turnID string, ended bool, status string)
	turnDetection string
	turns         Turns
	transcription string
	hearing       Hearing
	actions       map[string]CallAction
	timing        ToolTiming
	closing       string
}

type Turns struct {
	Eagerness string
	SilenceMs int
}

type CallAction struct {
	Spec  ToolSpec
	Check func(argsJSON string) (resultJSON string, err error)
	Run   func()
}

const endCallTool = "end_call"

type ToolTiming struct {
	HoldAfter  time.Duration
	WaitAtMost time.Duration
	HoldPhrase string
}

type turnKey struct{}

func withTurn(ctx context.Context, turnID string) context.Context {
	return context.WithValue(ctx, turnKey{}, turnID)
}

func TurnIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(turnKey{}).(string)
	return id
}

type Hearing struct {
	Language       string
	Hint           string
	NoiseReduction string
	ContextTokens  int
}

func New(dial func(ctx context.Context, opts voice.SessionOpts) (Conn, error), tools Tools, model, ttsVoice string) *Engine {
	return &Engine{dial: dial, tools: tools, model: model, voice: ttsVoice}
}

func (e *Engine) SetTranscriptSink(fn func(role, text string)) { e.transcripts = fn }

func (e *Engine) SetTurnSink(fn func(turnID string, ended bool, status string)) { e.turnSink = fn }

func (e *Engine) SetTurnDetection(mode string, t Turns) { e.turnDetection, e.turns = mode, t }

func (e *Engine) SetTranscriptionModel(model string) { e.transcription = model }

func (e *Engine) SetHearing(h Hearing) { e.hearing = h }

func (e *Engine) SetToolTiming(t ToolTiming) { e.timing = t }

func (e *Engine) SetClosingMessage(text string) { e.closing = text }

func (e *Engine) AddCallAction(a CallAction) {
	if e.actions == nil {
		e.actions = map[string]CallAction{}
	}
	e.actions[a.Spec.Name] = a
}

func (e *Engine) AllowHangUp() {
	e.AddCallAction(CallAction{
		Spec: ToolSpec{
			Name:        endCallTool,
			Description: "End the call. Only once the conversation is over: say goodbye first, in the same reply, then call this. The line is closed once your last words have been heard.",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"reason": map[string]any{"type": "string", "description": "Why the call ends, in a few words."}}},
		},
	})
}

func (e *Engine) Session(ctx context.Context, opts voice.SessionOpts) (voice.Session, error) {
	dialStart := time.Now()
	conn, err := e.dial(ctx, opts)
	if err != nil {
		return nil, err
	}
	slog.Info("realtime latency: connected", "dial_ms", time.Since(dialStart).Milliseconds())
	sctx, cancel := context.WithCancel(ctx)
	s := &session{
		conn:        conn,
		tools:       e.tools,
		ctx:         sctx,
		cancel:      cancel,
		out:         make(chan voice.Frame, 256),
		events:      make(chan voice.Event, 64),
		rate:        opts.SampleRate,
		transcripts: e.transcripts,
		turnSink:    e.turnSink,
		actions:     e.actions,
		timing:      e.timing.withDefaults(),
		closing:     e.closing,
		serverTurns: e.turnDetection != "local",
	}
	s.setup = func() error {
		return s.configure(e.model, e.voice, opts.Context, turnDetection(e.turnDetection, e.turns), e.transcription, e.hearing)
	}
	s.redial = func() (Conn, error) { return e.dial(sctx, opts) }
	if err := s.setup(); err != nil {
		cancel()
		_ = conn.Close()
		return nil, err
	}
	safego.Go("realtime.loop", func() { s.loop() })
	return s, nil
}

type session struct {
	connMu sync.RWMutex
	conn   Conn
	tools  Tools
	setup  func() error
	redial func() (Conn, error)
	saidMu sync.Mutex
	said   []string
	resets int

	ctx         context.Context
	cancel      context.CancelFunc
	out         chan voice.Frame
	events      chan voice.Event
	rate        int
	transcripts func(role, text string)
	turnSink    func(turnID string, ended bool, status string)
	turnID      string
	serverTurns bool

	actions       map[string]CallAction
	timing        ToolTiming
	pendingAction func()

	respMu       sync.Mutex
	responding   bool
	wantResponse bool

	closing       string
	closingSaid   bool
	noticesOwed   string
	hangAfterNext bool
	respStart     time.Time
	respSamples   int

	chMu     sync.RWMutex
	chClosed bool

	order       sync.Mutex
	waitingUser map[string]bool
	heldReplies []string
	holdTimer   *time.Timer

	mu       sync.Mutex
	speaking bool
	marks    latencyMarks
	rec      *recording
	audioIn  chan voice.Frame
	closed   sync.Once
}

func turnDetection(mode string, t Turns) any {
	switch mode {
	case "local":
		return nil
	case "server":
		silence := t.SilenceMs
		if silence <= 0 {
			silence = 500
		}
		return map[string]any{"type": "server_vad", "threshold": 0.5, "prefix_padding_ms": 200, "silence_duration_ms": silence,
			"create_response": true, "interrupt_response": true}
	}
	eagerness := t.Eagerness
	if eagerness == "" {
		eagerness = "high"
	}
	return map[string]any{"type": "semantic_vad", "eagerness": eagerness, "create_response": true, "interrupt_response": true}
}

const (
	upstreamRate  = 24000
	telephoneRate = 8000
)

func (s *session) telephone() bool { return s.callRate() == telephoneRate }

func (s *session) encodeUpstream(samples []int16, from int) []byte {
	if s.telephone() {
		return codec.MuLawEncodeAll(resample(samples, from, telephoneRate))
	}
	return pcm16Bytes(resample(samples, from, upstreamRate))
}

func (s *session) decodeUpstream(b []byte) []int16 {
	if s.telephone() {
		return codec.MuLawDecodeAll(b)
	}
	return resample(bytesToPCM16(b), upstreamRate, s.callRate())
}

func resample(in []int16, from, to int) []int16 {
	if from <= 0 || to <= 0 || from == to || len(in) == 0 {
		return in
	}
	n := int(int64(len(in)) * int64(to) / int64(from))
	out := make([]int16, n)
	for i := range out {
		pos := float64(i) * float64(from) / float64(to)
		j := int(pos)
		if j >= len(in)-1 {
			out[i] = in[len(in)-1]
			continue
		}
		f := pos - float64(j)
		out[i] = int16(float64(in[j])*(1-f) + float64(in[j+1])*f)
	}
	return out
}

func (s *session) callRate() int {
	if s.rate <= 0 {
		return upstreamRate
	}
	return s.rate
}

func (s *session) configure(model, voice, instructions string, detection any, transcription string, hearing Hearing) error {
	format := map[string]any{"type": "audio/pcm", "rate": upstreamRate}
	if s.telephone() {
		format = map[string]any{"type": "audio/pcmu"}
	}

	sess := map[string]any{
		"type":              "realtime",
		"output_modalities": []string{"audio"},
		"instructions":      instructions,
		"audio": map[string]any{
			"input": map[string]any{
				"format":          format,
				"turn_detection":  detection,
				"transcription":   transcriptionConfig(transcription, hearing.Language, hearing.Hint),
				"noise_reduction": noiseReduction(hearing.NoiseReduction),
			},
			"output": map[string]any{
				"format": format,
				"voice":  voice,
			},
		},
	}

	_ = model
	if hearing.ContextTokens > 0 {
		sess["truncation"] = map[string]any{"type": "retention_ratio", "retention_ratio": 0.8,
			"token_limits": map[string]any{"post_instructions": hearing.ContextTokens}}
	}
	specs := s.tools.Specs()
	for _, a := range s.actions {
		specs = append(specs, a.Spec)
	}
	if len(specs) > 0 {
		sess["tools"] = toolDefs(specs)
	}
	slog.Info("realtime: session.update", "voice", voice, "tools", len(specs), "format", format["type"], "instructions_len", len(instructions))
	return s.send(map[string]any{"type": "session.update", "session": sess})
}

func (s *session) Audio() chan<- voice.Frame  { return s.audioSink() }
func (s *session) Out() <-chan voice.Frame    { return s.out }
func (s *session) Events() <-chan voice.Event { return s.events }

func (s *session) audioSink() chan<- voice.Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.audioIn != nil {
		return s.audioIn
	}
	s.audioIn = make(chan voice.Frame, 64)
	go func() {
		defer safego.Recover("realtime.audioSink")
		for {
			select {
			case <-s.ctx.Done():
				return
			case f := <-s.audioIn:
				from := f.Rate
				if from <= 0 {
					from = s.callRate()
				}
				_ = s.send(map[string]any{
					"type":  "input_audio_buffer.append",
					"audio": base64.StdEncoding.EncodeToString(s.encodeUpstream(f.Samples, from)),
				})
			}
		}
	}()
	return s.audioIn
}

func transcriptionConfig(model, language, hint string) map[string]any {
	cfg := map[string]any{"model": transcriptionModel(model)}
	if h := strings.TrimSpace(hint); h != "" {
		cfg["prompt"] = h
	}
	if l := strings.ToLower(strings.TrimSpace(language)); l != "" {
		if i := strings.IndexAny(l, "-_"); i > 0 {
			l = l[:i]
		}
		cfg["language"] = l
	}
	return cfg
}

func noiseReduction(mode string) any {
	switch mode {
	case "off":
		return nil
	case "far_field":
		return map[string]any{"type": "far_field"}
	}
	return map[string]any{"type": "near_field"}
}

func transcriptionModel(m string) string {
	if m == "" {
		return "gpt-4o-mini-transcribe"
	}
	return m
}

func (s *session) Commit() {
	if s.serverTurns {
		return
	}
	_ = s.send(map[string]any{"type": "input_audio_buffer.commit"})
	_ = s.send(map[string]any{"type": "response.create"})
}

func (s *session) Say(text string) {
	if text == "" {
		return
	}
	_ = s.send(map[string]any{"type": "response.create", "response": map[string]any{
		"instructions": "Say exactly this, word for word, and nothing else: " + text,
	}})
}

type recording struct {
	pcm  []int16
	done func([]int16)
}

func (s *session) SayRecorded(text string, done func(pcm []int16)) {
	if text == "" {
		return
	}
	s.mu.Lock()
	s.rec = &recording{done: done}
	s.mu.Unlock()
	s.Say(text)
}

func (s *session) Greet(usualOpening, notices string) {
	text := "The call has just been answered and this caller has called before (see their previous calls in your instructions). " +
		"Greet them personally in one or two short spoken sentences: name the business as you usually do, greet them by their name if you know it, " +
		"and if something from their last calls is still pending, ask whether they are calling about it. " +
		"Do not repeat the standard opening word for word; it only shows how the business answers: \"" + usualOpening + "\". " +
		"Never copy how earlier calls were greeted: what was said then may not be true now."
	if notices = strings.TrimSpace(notices); notices != "" {
		s.noticesOwed = notices
		text += " End your greeting with exactly this sentence: " + notices
	}
	s.systemNote(text)
	s.requestResponse()
}

func (s *session) checkNotices(said string) {
	owed := s.noticesOwed
	if owed == "" {
		return
	}
	s.noticesOwed = ""
	if strings.Contains(looseText(said), looseText(owed)) {
		return
	}
	slog.Info("realtime: the greeting left out a required notice, saying it now")
	s.systemNote("Say exactly this to the caller, and nothing else: " + owed)
	s.requestResponse()
}

func looseText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *session) NoteSaid(text string) {
	if text == "" {
		return
	}
	_ = s.send(map[string]any{"type": "conversation.item.create", "item": map[string]any{
		"type": "message", "role": "assistant",
		"content": []map[string]any{{"type": "output_text", "text": text}},
	}})
}

func (s *session) captureOpening(samples []int16) {
	s.mu.Lock()
	if s.rec != nil {
		s.rec.pcm = append(s.rec.pcm, samples...)
	}
	s.mu.Unlock()
}

func (s *session) finishOpening(completed bool) {
	s.mu.Lock()
	rec := s.rec
	s.rec = nil
	s.mu.Unlock()
	if rec != nil && completed && len(rec.pcm) > 0 && rec.done != nil {
		rec.done(rec.pcm)
	}
}

func (s *session) Cancel() {
	_ = s.send(map[string]any{"type": "response.cancel"})
	if !s.serverTurns {
		_ = s.send(map[string]any{"type": "input_audio_buffer.clear"})
	}
	s.setSpeaking(false)
}

func (s *session) Close() error {
	s.closed.Do(func() {
		s.releaseReplies(true)
		s.endTurn("done")
		s.cancel()
		_ = s.currentConn().Close()
		s.chMu.Lock()
		s.chClosed = true
		close(s.out)
		close(s.events)
		s.chMu.Unlock()
	})
	return nil
}

const maxReconnects = 3

func (s *session) send(ev map[string]any) error {
	s.connMu.RLock()
	c := s.conn
	s.connMu.RUnlock()
	return c.Send(ev)
}

func (s *session) currentConn() Conn {
	s.connMu.RLock()
	defer s.connMu.RUnlock()
	return s.conn
}

func (s *session) loop() {
	defer s.Close()
	for {
		select {
		case <-s.ctx.Done():
			return
		case ev, ok := <-s.currentConn().Events():
			if !ok {
				if !s.reconnect() {
					return
				}
				continue
			}
			s.handle(ev)
		}
	}
}

func (s *session) reconnect() bool {
	if s.ctx.Err() != nil || s.closingSaid || s.redial == nil || s.resets >= maxReconnects {
		return false
	}
	s.resets++
	conn, err := s.redial()
	if err != nil {
		slog.Warn("realtime: reconnect failed", "attempt", s.resets, "err", err.Error())
		return s.reconnect()
	}
	s.connMu.Lock()
	old := s.conn
	s.conn = conn
	s.connMu.Unlock()
	_ = old.Close()
	if err := s.setup(); err != nil {
		slog.Warn("realtime: reconfigure after reconnect failed", "err", err.Error())
		return false
	}
	s.pendingAction, s.hangAfterNext, s.turnID = nil, false, ""
	s.respMu.Lock()
	s.responding, s.wantResponse = false, false
	s.respMu.Unlock()
	note := "The line was briefly interrupted and has just been restored. Carry on the same call naturally: do not greet the caller again."
	s.saidMu.Lock()
	if len(s.said) > 0 {
		note += " What has been said so far in this call:\n" + strings.Join(s.said, "\n")
	}
	s.saidMu.Unlock()
	s.systemNote(note)
	slog.Info("realtime: reconnected after a dropped connection", "attempt", s.resets)
	return true
}

func (s *session) handle(ev map[string]any) {
	et := str(ev, "type")
	s.mark(et)
	switch et {

	case "response.output_audio.delta", "response.audio.delta":
		if b, err := base64.StdEncoding.DecodeString(str(ev, "delta")); err == nil && len(b) > 0 {
			s.setSpeaking(true)
			samples := s.decodeUpstream(b)
			if s.respStart.IsZero() {
				s.respStart = time.Now()
			}
			s.respSamples += len(samples)
			s.captureOpening(samples)
			s.emitFrame(voice.Frame{Samples: samples, Rate: s.callRate()})
		}
	case "response.output_audio.done", "response.audio.done", "response.cancelled":
		s.setSpeaking(false)
	case "conversation.item.input_audio_transcription.delta":
		if d := str(ev, "delta"); d != "" {
			s.live(map[string]any{"type": "caption", "role": "caller", "id": str(ev, "item_id"), "text": d, "final": false})
		}
	case "input_audio_buffer.committed":
		s.expectUser(str(ev, "item_id"))
	case "conversation.item.input_audio_transcription.failed":
		s.userHeard(str(ev, "item_id"), "")
	case "conversation.item.input_audio_transcription.completed":
		if t := str(ev, "transcript"); t == "" {
			s.userHeard(str(ev, "item_id"), "")
		} else {
			slog.Info("realtime: user transcript", "text", t)
			s.userHeard(str(ev, "item_id"), t)
			s.live(map[string]any{"type": "caption", "role": "caller", "id": str(ev, "item_id"), "text": t, "final": true})
			s.emit(voice.Event{Kind: voice.EvFinal, Text: t})
		}
	case "response.output_audio_transcript.delta", "response.audio_transcript.delta":
		if d := str(ev, "delta"); d != "" {
			s.live(map[string]any{"type": "caption", "role": "agent", "id": str(ev, "item_id"), "text": d, "final": false})
		}
	case "input_audio_buffer.speech_stopped":
		s.live(map[string]any{"type": "state", "state": "thinking"})
	case "response.output_audio_transcript.done", "response.audio_transcript.done":

		if t := str(ev, "transcript"); t != "" {
			s.checkNotices(t)
			s.agentSaid(t)
			s.live(map[string]any{"type": "caption", "role": "agent", "id": str(ev, "item_id"), "text": t, "final": true})
		}
	case "input_audio_buffer.speech_started":
		s.finishOpening(false)
		s.live(map[string]any{"type": "state", "state": "listening", "caller_speaking": true})
		if s.serverTurns {
			s.setSpeaking(false)
			s.emit(voice.Event{Kind: voice.EvInterrupted})
		}
	case "response.function_call_arguments.done":
		slog.Info("realtime: function call", "name", str(ev, "name"), "call_id", str(ev, "call_id"))
		s.live(map[string]any{"type": "state", "state": "tool", "tool": str(ev, "name")})
		s.handleFunctionCall(str(ev, "call_id"), str(ev, "name"), str(ev, "arguments"))
	case "response.created":
		s.respStart, s.respSamples = time.Time{}, 0
		if s.hangAfterNext {
			s.hangAfterNext = false
			s.pendingAction = func() { s.emit(voice.Event{Kind: voice.EvHangup}) }
		}
		s.setResponding(true)
		s.openTurn(ev)
	case "response.done":
		s.setResponding(false)
		acted := s.runPendingAction()
		resp, _ := ev["response"].(map[string]any)
		s.finishOpening(resp != nil && str(resp, "status") == "completed")
		s.setSpeaking(false)
		if acted || !s.awaitingTool(resp) {
			s.closeTurn(resp)
			s.live(map[string]any{"type": "state", "state": "listening"})
		}
		s.emit(voice.Event{Kind: voice.EvTurnDone})
	case "error", "response.failed":
		if e, _ := ev["error"].(map[string]any); e != nil && str(e, "type") == "session_closing" {
			slog.Info("realtime: the session is closing", "code", str(e, "code"))
			s.closeTheCall()
			return
		}
		s.setResponding(false)
		slog.Warn("realtime: provider error event", "type", et, "event", ev)
		s.emit(voice.Event{Kind: voice.EvError})
	default:

		slog.Debug("realtime: event", "type", et)
	}
}

func (s *session) handleFunctionCall(callID, name, argsJSON string) {
	if a, ok := s.actions[name]; ok {
		s.handleCallAction(callID, name, a, argsJSON)
		return
	}
	safego.Go("realtime.runTool", func() { s.runTool(callID, name, argsJSON, s.turnID) })
}

func (t ToolTiming) withDefaults() ToolTiming {
	if t.HoldAfter <= 0 {
		t.HoldAfter = 1500 * time.Millisecond
	}
	if t.WaitAtMost <= 0 {
		t.WaitAtMost = 8 * time.Second
	}
	return t
}

const stillRunning = `{"status":"still_running","note":"This action is not finished yet (it may be waiting for someone's approval). It carries on after the call. Tell the caller it will be confirmed later; do not promise the outcome."}`

func (s *session) runTool(callID, name, argsJSON, turnID string) {
	done := make(chan string, 1)
	go func() {
		defer safego.Recover("realtime.runTool")
		out, err := s.tools.Execute(withTurn(context.WithoutCancel(s.ctx), turnID), callID, name, argsJSON)
		if err != nil {
			out = `{"error":` + jsonString(err.Error()) + `}`
		}
		done <- out
	}()
	hold := time.NewTimer(s.timing.HoldAfter)
	defer hold.Stop()
	deadline := time.NewTimer(s.timing.WaitAtMost)
	defer deadline.Stop()
	for {
		select {
		case out := <-done:
			s.answerTool(callID, out)
			return
		case <-hold.C:
			s.sayHold()
		case <-deadline.C:
			s.answerTool(callID, stillRunning)
			select {
			case out := <-done:
				s.tellLateResult(name, out)
			case <-s.ctx.Done():
			}
			return
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *session) answerTool(callID, out string) {
	_ = s.send(map[string]any{
		"type": "conversation.item.create",
		"item": map[string]any{"type": "function_call_output", "call_id": callID, "output": out},
	})
	s.requestResponse()
}

func (s *session) sayHold() {
	s.respMu.Lock()
	busy := s.responding
	s.respMu.Unlock()
	if busy {
		return
	}
	text := "An action you started is taking a moment: tell the caller, in a few words, that you are checking and that it will only take a moment."
	if s.timing.HoldPhrase != "" {
		text = "An action you started is taking a moment. Say exactly this to the caller, and nothing else: " + s.timing.HoldPhrase
	}
	s.systemNote(text)
	s.requestResponse()
}

func (s *session) tellLateResult(name, out string) {
	s.systemNote("Update: the action " + name + " you started earlier has now finished. Result: " + out + ". If it matters to the caller, tell them briefly.")
	s.requestResponse()
}

func (s *session) closeTheCall() {
	if s.closingSaid {
		return
	}
	s.closingSaid = true
	if s.closing == "" {
		s.emit(voice.Event{Kind: voice.EvHangup})
		return
	}
	s.hangAfterNext = true
	s.systemNote("The call must end now. Say exactly this to the caller, and nothing else: " + s.closing)
	s.requestResponse()
}

func (s *session) systemNote(text string) {
	_ = s.send(map[string]any{"type": "conversation.item.create", "item": map[string]any{
		"type": "message", "role": "system",
		"content": []map[string]any{{"type": "input_text", "text": text}},
	}})
}

func (s *session) setResponding(on bool) {
	s.respMu.Lock()
	s.responding = on
	want := !on && s.wantResponse
	if want {
		s.wantResponse = false
	}
	s.respMu.Unlock()
	if want {
		_ = s.send(map[string]any{"type": "response.create"})
	}
}

func (s *session) requestResponse() {
	s.respMu.Lock()
	if s.responding {
		s.wantResponse = true
		s.respMu.Unlock()
		return
	}
	s.responding = true
	s.respMu.Unlock()
	_ = s.send(map[string]any{"type": "response.create"})
}

func (s *session) handleCallAction(callID, name string, a CallAction, argsJSON string) {
	out, err := `{"status":"ok"}`, error(nil)
	if a.Check != nil {
		out, err = a.Check(argsJSON)
	}
	if err != nil {
		out = `{"error":` + jsonString(err.Error()) + `}`
	}
	_ = s.send(map[string]any{
		"type": "conversation.item.create",
		"item": map[string]any{"type": "function_call_output", "call_id": callID, "output": out},
	})
	if err != nil {
		s.requestResponse()
		return
	}
	slog.Info("realtime: call action", "name", name)
	run := a.Run
	if name == endCallTool {
		run = func() { s.emit(voice.Event{Kind: voice.EvHangup}) }
	}
	s.pendingAction = run
}

const actionMargin = 400 * time.Millisecond

func (s *session) runPendingAction() bool {
	run := s.pendingAction
	if run == nil {
		return false
	}
	s.pendingAction = nil
	wait := actionMargin
	if !s.respStart.IsZero() && s.callRate() > 0 {
		heard := s.respStart.Add(time.Duration(s.respSamples) * time.Second / time.Duration(s.callRate()))
		if left := time.Until(heard); left > 0 {
			wait += left
		}
	}
	go func() {
		defer safego.Recover("realtime.runPendingAction")
		select {
		case <-time.After(wait):
			run()
		case <-s.ctx.Done():
		}
	}()
	return true
}

func (s *session) openTurn(ev map[string]any) {
	if s.turnSink == nil {
		return
	}
	resp, _ := ev["response"].(map[string]any)
	id := str(resp, "id")
	if id == "" {
		id = str(ev, "event_id")
	}
	s.mu.Lock()
	if s.turnID != "" {
		s.mu.Unlock()
		return
	}
	s.turnID = id
	s.mu.Unlock()
	s.turnSink(id, false, "")
}

func (s *session) closeTurn(resp map[string]any) {
	status := "done"
	if str(resp, "status") == "failed" {
		status = "errored"
	}
	s.endTurn(status)
}

func (s *session) endTurn(status string) {
	if s.turnSink == nil {
		return
	}
	s.mu.Lock()
	id := s.turnID
	s.turnID = ""
	s.mu.Unlock()
	if id != "" {
		s.turnSink(id, true, status)
	}
}

func (s *session) live(msg map[string]any) {
	s.emit(voice.Event{Kind: voice.EvLive, Data: msg})
}

func (s *session) awaitingTool(resp map[string]any) bool {
	items, _ := resp["output"].([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && str(m, "type") == "function_call" {
			return true
		}
	}
	return false
}

func (s *session) emitFrame(f voice.Frame) {
	s.chMu.RLock()
	defer s.chMu.RUnlock()
	if s.chClosed {
		return
	}
	select {
	case s.out <- f:
	case <-s.ctx.Done():
	}
}

func (s *session) emit(e voice.Event) {
	s.chMu.RLock()
	defer s.chMu.RUnlock()
	if s.chClosed {
		return
	}
	select {
	case s.events <- e:
	case <-s.ctx.Done():
	}
}

const replyHoldMax = 4 * time.Second

func (s *session) expectUser(itemID string) {
	if itemID == "" {
		return
	}
	s.order.Lock()
	if s.waitingUser == nil {
		s.waitingUser = map[string]bool{}
	}
	s.waitingUser[itemID] = true
	s.order.Unlock()
}

func (s *session) userHeard(itemID, text string) {
	s.order.Lock()
	delete(s.waitingUser, itemID)
	s.order.Unlock()
	if text != "" {
		s.reportTranscript("user", text)
	}
	s.releaseReplies(false)
}

func (s *session) agentSaid(text string) {
	s.order.Lock()
	if len(s.waitingUser) == 0 && len(s.heldReplies) == 0 {
		s.order.Unlock()
		s.reportTranscript("assistant", text)
		return
	}
	s.heldReplies = append(s.heldReplies, text)
	if s.holdTimer == nil {
		s.holdTimer = time.AfterFunc(replyHoldMax, func() { s.releaseReplies(true) })
	}
	s.order.Unlock()
}

func (s *session) releaseReplies(force bool) {
	s.order.Lock()
	if !force && len(s.waitingUser) > 0 {
		s.order.Unlock()
		return
	}
	if force {
		s.waitingUser = nil
	}
	held := s.heldReplies
	s.heldReplies = nil
	if s.holdTimer != nil {
		s.holdTimer.Stop()
		s.holdTimer = nil
	}
	s.order.Unlock()
	for _, t := range held {
		s.reportTranscript("assistant", t)
	}
}

const saidKept = 40

func (s *session) reportTranscript(role, text string) {
	who := "Caller"
	if role == "assistant" {
		who = "You"
	}
	s.saidMu.Lock()
	s.said = append(s.said, who+": "+text)
	if len(s.said) > saidKept {
		s.said = s.said[len(s.said)-saidKept:]
	}
	s.saidMu.Unlock()
	if s.transcripts != nil && text != "" {
		s.transcripts(role, text)
	}
}

func (s *session) setSpeaking(on bool) {
	s.mu.Lock()
	was := s.speaking
	s.speaking = on
	s.mu.Unlock()
	if on && !was {
		s.emit(voice.Event{Kind: voice.EvSpeakingStart})
	} else if !on && was {
		s.emit(voice.Event{Kind: voice.EvSpeakingStop})
	}
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func pcm16Bytes(s []int16) []byte {
	b := make([]byte, len(s)*2)
	for i, v := range s {
		b[2*i] = byte(v)
		b[2*i+1] = byte(v >> 8)
	}
	return b
}

func bytesToPCM16(b []byte) []int16 {
	n := len(b) / 2
	s := make([]int16, n)
	for i := range n {
		s[i] = int16(b[2*i]) | int16(b[2*i+1])<<8
	}
	return s
}

func toolDefs(specs []ToolSpec) []map[string]any {
	out := make([]map[string]any, 0, len(specs))
	for _, t := range specs {
		params := t.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"type":        "function",
			"name":        t.Name,
			"description": t.Description,
			"parameters":  params,
		})
	}
	return out
}

func jsonString(s string) string {
	b := make([]byte, 0, len(s)+2)
	b = append(b, '"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b = append(b, '\\', byte(r))
		case '\n':
			b = append(b, '\\', 'n')
		case '\t':
			b = append(b, '\\', 't')
		case '\r':
			b = append(b, '\\', 'r')
		default:
			if r < 0x20 {
				continue
			}
			b = append(b, string(r)...)
		}
	}
	b = append(b, '"')
	return string(b)
}

var _ voice.Engine = (*Engine)(nil)

type latencyMarks struct {
	opened       time.Time
	speechStop   time.Time
	respCreated  time.Time
	firstAudio   bool
	firstOpening bool
}

func (s *session) mark(et string) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	m := &s.marks
	switch et {
	case "session.created":
		m.opened = now
	case "input_audio_buffer.speech_stopped":
		m.speechStop, m.respCreated, m.firstAudio = now, time.Time{}, false
	case "response.created":
		if m.respCreated.IsZero() {
			m.respCreated = now
		}
	case "response.output_audio.delta", "response.audio.delta":
		if !m.speechStop.IsZero() && !m.firstAudio {
			m.firstAudio = true
			var created int64 = -1
			if !m.respCreated.IsZero() {
				created = m.respCreated.Sub(m.speechStop).Milliseconds()
			}
			slog.Info("realtime latency: reply", "speech_stopped_to_response_ms", created, "speech_stopped_to_first_audio_ms", now.Sub(m.speechStop).Milliseconds())
		} else if m.speechStop.IsZero() && !m.firstOpening && !m.opened.IsZero() {
			m.firstOpening = true
			slog.Info("realtime latency: opening", "session_to_first_audio_ms", now.Sub(m.opened).Milliseconds())
		}
	}
}
