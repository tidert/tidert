package realtime

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/voice"
)

type fakeConn struct {
	mu     sync.Mutex
	sent   []map[string]any
	events chan map[string]any
}

func (c *fakeConn) Send(ev map[string]any) error {
	c.mu.Lock()
	c.sent = append(c.sent, ev)
	c.mu.Unlock()
	return nil
}
func (c *fakeConn) Events() <-chan map[string]any { return c.events }
func (c *fakeConn) Close() error                  { return nil }

func (c *fakeConn) has(t *testing.T, typ string) bool {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.sent {
		if e["type"] == typ {
			return true
		}
	}
	return false
}

type fakeTools struct {
	specs    []ToolSpec
	mu       sync.Mutex
	executed string
}

func (t *fakeTools) Specs() []ToolSpec { return t.specs }
func (t *fakeTools) Execute(_ context.Context, _, name, _ string) (string, error) {
	t.mu.Lock()
	t.executed = name
	t.mu.Unlock()
	return `{"temp":21}`, nil
}

func waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.After(time.Second)
	for {
		if cond() {
			return
		}
		select {
		case <-deadline:
			t.Fatal(msg)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func TestRealtime_Brain(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 16)}
	tools := &fakeTools{specs: []ToolSpec{{Name: "get_weather", Description: "weather"}}}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, tools, "gpt-realtime", "alloy")
	eng.SetTurnDetection("local", Turns{})

	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 24000, Context: "spoken"})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	conn.mu.Lock()
	first := conn.sent[0]
	conn.mu.Unlock()
	if first["type"] != "session.update" {
		t.Fatalf("first event = %v", first["type"])
	}
	su := first["session"].(map[string]any)
	if su["turn_detection"] != nil {
		t.Fatal("turn_detection should be nil (our VAD drives turns)")
	}
	if _, ok := su["tools"]; !ok {
		t.Fatal("gated toolset not sent to the model")
	}

	gotFrame := make(chan struct{}, 1)
	gotSpeaking := make(chan struct{}, 1)
	go func() {
		for range sess.Out() {
			select {
			case gotFrame <- struct{}{}:
			default:
			}
		}
	}()
	go func() {
		for e := range sess.Events() {
			if e.Kind == voice.EvSpeakingStart {
				select {
				case gotSpeaking <- struct{}{}:
				default:
				}
			}
		}
	}()

	sess.Audio() <- voice.Frame{Samples: []int16{1, 2, 3}, Rate: 24000}
	waitFor(t, func() bool { return conn.has(t, "input_audio_buffer.append") }, "audio not appended")

	sess.Commit()
	waitFor(t, func() bool { return conn.has(t, "input_audio_buffer.commit") && conn.has(t, "response.create") }, "commit/response not sent")

	conn.events <- map[string]any{"type": "response.audio.delta", "delta": base64.StdEncoding.EncodeToString([]byte{0x10, 0x00})}
	waitFor(t, func() bool {
		select {
		case <-gotFrame:
			return true
		default:
			return false
		}
	}, "no outbound audio frame")
	waitFor(t, func() bool {
		select {
		case <-gotSpeaking:
			return true
		default:
			return false
		}
	}, "no EvSpeakingStart")

	conn.events <- map[string]any{"type": "response.function_call_arguments.done", "call_id": "c1", "name": "get_weather", "arguments": "{}"}
	waitFor(t, func() bool {
		tools.mu.Lock()
		defer tools.mu.Unlock()
		return tools.executed == "get_weather"
	}, "tool not executed through the gate")
	waitFor(t, func() bool { return conn.has(t, "conversation.item.create") }, "function_call_output not sent back")

	sess.Cancel()
	waitFor(t, func() bool { return conn.has(t, "response.cancel") }, "barge-in did not cancel the response")
}

func TestRealtime_ServerSideTurnsForTheLowestLatency(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 16)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "gpt-realtime-2.1-mini", "marin")
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000, Context: "spoken"})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	conn.mu.Lock()
	su := conn.sent[0]["session"].(map[string]any)
	conn.mu.Unlock()
	input := su["audio"].(map[string]any)["input"].(map[string]any)
	td, _ := input["turn_detection"].(map[string]any)
	if td["type"] != "semantic_vad" || td["interrupt_response"] != true || input["transcription"].(map[string]any)["model"] != "gpt-4o-mini-transcribe" {
		t.Fatalf("defaults: %v", input)
	}
	interrupted := make(chan struct{}, 1)
	go func() {
		for e := range sess.Events() {
			if e.Kind == voice.EvInterrupted {
				interrupted <- struct{}{}
			}
		}
	}()
	go func() {
		for range sess.Out() {
		}
	}()
	sess.Commit()
	sess.(voice.Sayer).Say("Cabinet Durand, bonjour.")
	waitFor(t, func() bool { return conn.has(t, "response.create") }, "opening not requested")
	if conn.has(t, "input_audio_buffer.commit") {
		t.Fatal("the server decides turns: no local commit")
	}
	conn.events <- map[string]any{"type": "input_audio_buffer.speech_started"}
	select {
	case <-interrupted:
	case <-time.After(time.Second):
		t.Fatal("the caller speaking must interrupt the agent's playback")
	}
}

func TestRealtime_PhoneCallsTalkTelephoneAudioOthers24kHz(t *testing.T) {
	format := func(rate int) (map[string]any, *fakeConn, voice.Session) {
		conn := &fakeConn{events: make(chan map[string]any, 4)}
		sess, err := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v").
			Session(context.Background(), voice.SessionOpts{SampleRate: rate})
		if err != nil {
			t.Fatal(err)
		}
		conn.mu.Lock()
		defer conn.mu.Unlock()
		return conn.sent[0]["session"].(map[string]any)["audio"].(map[string]any)["input"].(map[string]any)["format"].(map[string]any), conn, sess
	}
	web, _, s1 := format(16000)
	defer s1.Close()
	if web["type"] != "audio/pcm" || web["rate"] != upstreamRate {
		t.Fatalf("browser call format: %v", web)
	}
	phone, conn, s2 := format(8000)
	defer s2.Close()
	if phone["type"] != "audio/pcmu" {
		t.Fatalf("phone call format: %v", phone)
	}
	s2.Audio() <- voice.Frame{Samples: make([]int16, 160), Rate: 8000}
	waitFor(t, func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		for _, e := range conn.sent {
			if e["type"] == "input_audio_buffer.append" {
				b, _ := base64.StdEncoding.DecodeString(e["audio"].(string))
				return len(b) == 160
			}
		}
		return false
	}, "20 ms of phone audio must go up as 160 telephone bytes, without resampling")
}

func TestTurnDetection_FollowsTheAppSettings(t *testing.T) {
	sem := turnDetection("semantic", Turns{Eagerness: "medium"}).(map[string]any)
	if sem["type"] != "semantic_vad" || sem["eagerness"] != "medium" {
		t.Fatalf("semantic turns should use the configured eagerness, got %v", sem)
	}
	if def := turnDetection("", Turns{}).(map[string]any); def["eagerness"] != "high" {
		t.Fatalf("default eagerness should be high, got %v", def)
	}
	srv := turnDetection("server", Turns{SilenceMs: 650}).(map[string]any)
	if srv["type"] != "server_vad" || srv["silence_duration_ms"] != 650 {
		t.Fatalf("server turns should use the configured silence, got %v", srv)
	}
	if turnDetection("local", Turns{}) != nil {
		t.Fatal("local turns disable server-side detection")
	}
}

func TestRealtime_TellsTheCallerScreenWhatIsHappening(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 16)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v")
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() {
		for f := range sess.Out() {
			_ = f
		}
	}()
	for _, ev := range []map[string]any{
		{"type": "input_audio_buffer.speech_started"},
		{"type": "conversation.item.input_audio_transcription.delta", "item_id": "u1", "delta": "Vous êtes"},
		{"type": "input_audio_buffer.speech_stopped"},
		{"type": "conversation.item.input_audio_transcription.completed", "item_id": "u1", "transcript": "Vous êtes ouverts ?"},
		{"type": "response.function_call_arguments.done", "name": "agenda__book", "call_id": "c1", "arguments": "{}"},
		{"type": "response.done", "response": map[string]any{"status": "completed", "output": []any{map[string]any{"type": "function_call"}}}},
		{"type": "response.output_audio_transcript.delta", "item_id": "a1", "delta": "Oui"},
		{"type": "response.done", "response": map[string]any{"status": "completed"}},
	} {
		conn.events <- ev
	}
	var got []string
	deadline := time.After(time.Second)
	for len(got) < 7 {
		select {
		case e := <-sess.Events():
			if e.Kind != voice.EvLive {
				continue
			}
			s, _ := e.Data["state"].(string)
			if tool, _ := e.Data["tool"].(string); tool != "" {
				s += ":" + tool
			}
			if e.Data["type"] == "caption" {
				s = e.Data["role"].(string) + ":" + e.Data["text"].(string)
			}
			got = append(got, s)
		case <-deadline:
			t.Fatalf("missing live events, got %v", got)
		}
	}
	want := []string{"listening", "caller:Vous êtes", "thinking", "caller:Vous êtes ouverts ?", "tool:agenda__book", "agent:Oui", "listening"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("live events = %v, want %v", got, want)
		}
	}
}

func TestHearing_LanguageAndNoiseReductionReachTheModel(t *testing.T) {
	if c := transcriptionConfig("", "fr-FR", ""); c["language"] != "fr" || c["model"] != "gpt-4o-mini-transcribe" {
		t.Fatalf("the call language should pin the transcription, got %v", c)
	}
	if c := transcriptionConfig("", "fr", "  Consultation médicale au Cameroun.  "); c["prompt"] != "Consultation médicale au Cameroun." {
		t.Fatalf("the agent's hint guides the transcription: %v", c)
	}
	if _, ok := transcriptionConfig("", "fr", " ")["prompt"]; ok {
		t.Fatal("no hint, no prompt")
	}
	if _, ok := transcriptionConfig("", "", "")["language"]; ok {
		t.Fatal("no language means auto-detect")
	}
	if nr := noiseReduction("far_field").(map[string]any); nr["type"] != "far_field" {
		t.Fatalf("far_field expected, got %v", nr)
	}
	if nr := noiseReduction("").(map[string]any); nr["type"] != "near_field" {
		t.Fatalf("near_field is the default, got %v", nr)
	}
	if noiseReduction("off") != nil {
		t.Fatal("off disables noise reduction")
	}
}

func TestRealtime_EachReplyIsATurnOfTheSession(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 8)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v")
	var mu sync.Mutex
	var turns []string
	eng.SetTurnSink(func(id string, ended bool, status string) {
		mu.Lock()
		defer mu.Unlock()
		if ended {
			turns = append(turns, "end:"+id+":"+status)
		} else {
			turns = append(turns, "start:"+id)
		}
	})
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for range sess.Events() {
		}
	}()
	conn.events <- map[string]any{"type": "response.created", "response": map[string]any{"id": "r1"}}
	conn.events <- map[string]any{"type": "response.done", "response": map[string]any{"status": "cancelled"}}
	conn.events <- map[string]any{"type": "response.created", "response": map[string]any{"id": "r2"}}
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(turns) == 3 }, "turns not reported")
	_ = sess.Close()
	mu.Lock()
	defer mu.Unlock()
	want := []string{"start:r1", "end:r1:done", "start:r2", "end:r2:done"}
	if len(turns) != len(want) {
		t.Fatalf("turns = %v, want %v", turns, want)
	}
	for i := range want {
		if turns[i] != want[i] {
			t.Fatalf("turns = %v, want %v", turns, want)
		}
	}
}

func TestRealtime_AReplyIsRecordedAfterTheQuestionItAnswers(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 8)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v")
	var mu sync.Mutex
	var order []string
	eng.SetTranscriptSink(func(role, text string) {
		mu.Lock()
		order = append(order, role+":"+text)
		mu.Unlock()
	})
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() {
		for range sess.Events() {
		}
	}()
	conn.events <- map[string]any{"type": "input_audio_buffer.committed", "item_id": "u1"}
	conn.events <- map[string]any{"type": "response.output_audio_transcript.done", "transcript": "Oui, trente croissants."}
	conn.events <- map[string]any{"type": "conversation.item.input_audio_transcription.completed", "item_id": "u1", "transcript": "Vous vous souvenez ?"}
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(order) == 2 }, "transcripts not reported")
	mu.Lock()
	defer mu.Unlock()
	if order[0] != "user:Vous vous souvenez ?" || order[1] != "assistant:Oui, trente croissants." {
		t.Fatalf("order = %v", order)
	}
}

func TestRealtime_TheAgentHangsUpOnceItsGoodbyeIsHeard(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 8)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v")
	eng.AllowHangUp()
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() {
		for range sess.Out() {
		}
	}()
	hung := make(chan time.Time, 1)
	go func() {
		for e := range sess.Events() {
			if e.Kind == voice.EvHangup {
				hung <- time.Now()
			}
		}
	}()
	goodbye := base64.StdEncoding.EncodeToString(make([]byte, 24000*2/5))
	start := time.Now()
	conn.events <- map[string]any{"type": "response.created", "response": map[string]any{"id": "r1"}}
	conn.events <- map[string]any{"type": "response.output_audio.delta", "delta": goodbye}
	conn.events <- map[string]any{"type": "response.function_call_arguments.done", "name": "end_call", "call_id": "c1", "arguments": "{}"}
	conn.events <- map[string]any{"type": "response.done", "response": map[string]any{"status": "completed", "output": []any{map[string]any{"type": "function_call"}}}}
	select {
	case at := <-hung:
		if waited := at.Sub(start); waited < 400*time.Millisecond {
			t.Fatalf("hung up after %v, before the 400ms goodbye could be heard", waited)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the agent never hung up")
	}
	if conn.has(t, "response.create") {
		t.Fatal("ending the call must not ask the model for another reply")
	}
}

func TestRealtime_ARefusedCallActionLetsTheAgentExplain(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 8)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v")
	ran := false
	eng.AddCallAction(CallAction{
		Spec:  ToolSpec{Name: "transfer_call"},
		Check: func(string) (string, error) { return "", errors.New("unknown destination") },
		Run:   func() { ran = true },
	})
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() {
		for range sess.Events() {
		}
	}()
	conn.events <- map[string]any{"type": "response.function_call_arguments.done", "name": "transfer_call", "call_id": "c1", "arguments": `{"to":"nobody"}`}
	waitFor(t, func() bool { return conn.has(t, "response.create") }, "the agent was not asked to explain the refusal")
	if ran {
		t.Fatal("a refused action must not run")
	}
}

type slowTools struct{ release chan struct{} }

func (t *slowTools) Specs() []ToolSpec { return []ToolSpec{{Name: "agenda__book"}} }
func (t *slowTools) Execute(context.Context, string, string, string) (string, error) {
	<-t.release
	return `{"status":"done"}`, nil
}

func (c *fakeConn) outputs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, e := range c.sent {
		if e["type"] != "conversation.item.create" {
			continue
		}
		item := e["item"].(map[string]any)
		if item["type"] == "function_call_output" {
			out = append(out, item["output"].(string))
		}
		if item["role"] == "system" {
			out = append(out, "system")
		}
	}
	return out
}

func TestRealtime_ASlowToolNeverFreezesTheCall(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 8)}
	tools := &slowTools{release: make(chan struct{})}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, tools, "m", "v")
	eng.SetToolTiming(ToolTiming{HoldAfter: 50 * time.Millisecond, WaitAtMost: 200 * time.Millisecond, HoldPhrase: "Un instant."})
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() {
		for range sess.Events() {
		}
	}()
	conn.events <- map[string]any{"type": "response.function_call_arguments.done", "name": "agenda__book", "call_id": "c1", "arguments": "{}"}
	conn.events <- map[string]any{"type": "response.done", "response": map[string]any{"status": "completed"}}
	conn.events <- map[string]any{"type": "input_audio_buffer.speech_started"}
	waitFor(t, func() bool {
		o := conn.outputs()
		return len(o) >= 2 && o[0] == "system" && strings.Contains(o[1], "still_running")
	}, "the caller heard neither the hold phrase nor that the action continues after the call")
	close(tools.release)
	waitFor(t, func() bool {
		o := conn.outputs()
		return len(o) >= 3 && o[len(o)-1] == "system"
	}, "the late result was not passed on")
}

func TestRealtime_AClosingSessionEndsTheCallPolitely(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 8)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v")
	eng.SetClosingMessage("Merci de rappeler plus tard.")
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	hung := make(chan struct{}, 1)
	go func() {
		for e := range sess.Events() {
			if e.Kind == voice.EvHangup {
				hung <- struct{}{}
			}
		}
	}()
	conn.events <- map[string]any{"type": "error", "error": map[string]any{"type": "session_closing", "code": "quota_exceeded"}}
	waitFor(t, func() bool { return conn.has(t, "response.create") }, "the agent was not asked to say the closing message")
	select {
	case <-hung:
		t.Fatal("hung up before saying the closing message")
	case <-time.After(100 * time.Millisecond):
	}
	conn.events <- map[string]any{"type": "response.created", "response": map[string]any{"id": "r9"}}
	conn.events <- map[string]any{"type": "response.done", "response": map[string]any{"status": "completed"}}
	select {
	case <-hung:
	case <-time.After(2 * time.Second):
		t.Fatal("the call was not ended after the closing message")
	}
}

func TestRealtime_ADroppedConnectionIsRestoredWithTheCallSoFar(t *testing.T) {
	first := &fakeConn{events: make(chan map[string]any, 8)}
	second := &fakeConn{events: make(chan map[string]any, 8)}
	dials := 0
	var dialMu sync.Mutex
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) {
		dialMu.Lock()
		defer dialMu.Unlock()
		dials++
		if dials == 1 {
			return first, nil
		}
		return second, nil
	}, &fakeTools{}, "m", "v")
	eng.SetTranscriptSink(func(string, string) {})
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000, Context: "boulangerie"})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() {
		for range sess.Events() {
		}
	}()
	first.events <- map[string]any{"type": "conversation.item.input_audio_transcription.completed", "item_id": "u1", "transcript": "Trente croissants pour samedi"}
	waitFor(t, func() bool { return first.has(t, "session.update") }, "first session not configured")
	time.Sleep(50 * time.Millisecond)
	close(first.events)
	waitFor(t, func() bool { return second.has(t, "session.update") }, "the session was not reconfigured on the new connection")
	waitFor(t, func() bool {
		second.mu.Lock()
		defer second.mu.Unlock()
		for _, e := range second.sent {
			if item, ok := e["item"].(map[string]any); ok && item["role"] == "system" {
				text := item["content"].([]map[string]any)[0]["text"].(string)
				return strings.Contains(text, "Trente croissants pour samedi") && strings.Contains(text, "do not greet")
			}
		}
		return false
	}, "the agent was not given the call so far after reconnecting")
}

func TestRealtime_LongCallsKeepABoundedConversation(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 2)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v")
	eng.SetHearing(Hearing{ContextTokens: 16000})
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	conn.mu.Lock()
	defer conn.mu.Unlock()
	tr := conn.sent[0]["session"].(map[string]any)["truncation"].(map[string]any)
	if tr["type"] != "retention_ratio" || tr["token_limits"].(map[string]any)["post_instructions"] != 16000 {
		t.Fatalf("truncation = %v", tr)
	}
}

func TestRealtime_ARequiredNoticeIsNeverLeftOut(t *testing.T) {
	conn := &fakeConn{events: make(chan map[string]any, 8)}
	eng := New(func(context.Context, voice.SessionOpts) (Conn, error) { return conn, nil }, &fakeTools{}, "m", "v")
	eng.SetTranscriptSink(func(string, string) {})
	sess, err := eng.Session(context.Background(), voice.SessionOpts{SampleRate: 16000})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() {
		for range sess.Events() {
		}
	}()
	sess.(voice.Greeter).Greet("Boulangerie Martin, bonjour !", "Vous parlez avec un assistant virtuel.")
	conn.events <- map[string]any{"type": "response.created", "response": map[string]any{"id": "g"}}
	conn.events <- map[string]any{"type": "response.output_audio_transcript.done", "transcript": "Bonjour Monsieur Durand !"}
	conn.events <- map[string]any{"type": "response.done", "response": map[string]any{"status": "completed"}}
	waitFor(t, func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		for _, e := range conn.sent {
			if item, ok := e["item"].(map[string]any); ok && item["role"] == "system" {
				if text := item["content"].([]map[string]any)[0]["text"].(string); strings.HasPrefix(text, "Say exactly this") && strings.Contains(text, "assistant virtuel") {
					return true
				}
			}
		}
		return false
	}, "the missing notice was not said")
}
