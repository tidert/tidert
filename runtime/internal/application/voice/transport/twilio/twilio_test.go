package twilio

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/fluxrt/fluxrt/runtime/internal/application/voice"
	"github.com/fluxrt/fluxrt/runtime/internal/application/voice/codec"
)

func startServer(t *testing.T) (*websocket.Conn, <-chan voice.Call, context.CancelFunc) {
	t.Helper()
	tr := New("127.0.0.1:0", "")
	ctx, cancel := context.WithCancel(context.Background())
	calls := make(chan voice.Call, 1)
	go func() {
		_ = tr.Serve(ctx, func(cctx context.Context, c voice.Call) {
			calls <- c
			<-cctx.Done()
		})
	}()

	deadline := time.Now().Add(2 * time.Second)
	for tr.Addr() == "127.0.0.1:0" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+tr.Addr()+"/stream", nil)
	if err != nil {
		cancel()
		t.Fatalf("dial: %v", err)
	}
	return conn, calls, cancel
}

func sendJSON(t *testing.T, c *websocket.Conn, v any) {
	t.Helper()
	if err := c.WriteJSON(v); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestTwilio_FullStream(t *testing.T) {
	conn, calls, cancel := startServer(t)
	defer cancel()
	defer conn.Close()

	sendJSON(t, conn, map[string]any{"event": "connected", "protocol": "Call"})
	sendJSON(t, conn, map[string]any{
		"event":     "start",
		"streamSid": "MZ123",
		"start":     map[string]any{"streamSid": "MZ123", "callSid": "CA456"},
	})

	var call voice.Call
	select {
	case call = <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("handler not invoked after start")
	}
	if call.ID() != "CA456" {
		t.Errorf("call id = %q, want CA456", call.ID())
	}

	want := []int16{0, 1000, -1000, 12000, -12000, 30000}
	sendJSON(t, conn, map[string]any{
		"event": "media",
		"media": map[string]any{"track": "inbound", "payload": base64.StdEncoding.EncodeToString(codec.MuLawEncodeAll(want))},
	})
	select {
	case f := <-call.In():
		if f.Rate != 8000 || len(f.Samples) != len(want) {
			t.Fatalf("frame shape: rate=%d n=%d", f.Rate, len(f.Samples))
		}
		for i := range want {
			d := int32(f.Samples[i]) - int32(want[i])
			if d < 0 {
				d = -d
			}
			if d > 1024 {
				t.Fatalf("sample %d: got %d want ≈%d", i, f.Samples[i], want[i])
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("inbound media not delivered")
	}

	call.Out() <- voice.Frame{Samples: []int16{500, -500, 0, 20000}, Rate: 8000}
	var out struct {
		Event     string `json:"event"`
		StreamSid string `json:"streamSid"`
		Media     struct {
			Payload string `json:"payload"`
		} `json:"media"`
	}
	if err := conn.ReadJSON(&out); err != nil {
		t.Fatalf("read outbound: %v", err)
	}
	if out.Event != "media" || out.StreamSid != "MZ123" || out.Media.Payload == "" {
		t.Fatalf("outbound media wrong: %+v", out)
	}
	raw, _ := base64.StdEncoding.DecodeString(out.Media.Payload)
	dec := codec.MuLawDecodeAll(raw)
	if len(dec) != 4 || dec[3] < 15000 {
		t.Fatalf("outbound payload decode wrong: %v", dec)
	}

	call.(voice.PlaybackClearer).ClearPlayback()
	var clr map[string]any
	if err := conn.ReadJSON(&clr); err != nil {
		t.Fatalf("read clear: %v", err)
	}
	if clr["event"] != "clear" || clr["streamSid"] != "MZ123" {
		t.Fatalf("clear event wrong: %v", clr)
	}

	sendJSON(t, conn, map[string]any{"event": "stop", "streamSid": "MZ123"})
	select {
	case _, ok := <-call.In():
		if ok {
			t.Fatal("In must close after stop")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("In not closed after stop")
	}
}

func TestTwilio_OutboundTrackIgnored(t *testing.T) {
	conn, calls, cancel := startServer(t)
	defer cancel()
	defer conn.Close()

	sendJSON(t, conn, map[string]any{"event": "start", "start": map[string]any{"streamSid": "MZ1", "callSid": "CA1"}})
	call := <-calls

	echo := base64.StdEncoding.EncodeToString(codec.MuLawEncodeAll([]int16{9000}))
	sendJSON(t, conn, map[string]any{"event": "media", "media": map[string]any{"track": "outbound", "payload": echo}})
	inb := base64.StdEncoding.EncodeToString(codec.MuLawEncodeAll([]int16{-7000}))
	sendJSON(t, conn, map[string]any{"event": "media", "media": map[string]any{"track": "inbound", "payload": inb}})

	select {
	case f := <-call.In():
		if f.Samples[0] > 0 {
			t.Fatalf("echo (outbound track) leaked into the engine: %v", f.Samples)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("inbound media not delivered")
	}
}

func TestTwilio_StopBeforeStart(t *testing.T) {
	conn, calls, cancel := startServer(t)
	defer cancel()
	defer conn.Close()

	sendJSON(t, conn, map[string]any{"event": "connected"})
	sendJSON(t, conn, map[string]any{"event": "stop"})
	select {
	case <-calls:
		t.Fatal("handler must not run without a start event")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestInboundEventDecode(t *testing.T) {
	raw := `{"event":"start","sequenceNumber":"1","start":{"streamSid":"MZ9","callSid":"CA9","mediaFormat":{"encoding":"audio/x-mulaw","sampleRate":8000,"channels":1}},"streamSid":"MZ9"}`
	var ev inboundEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Event != "start" || ev.Start.StreamSid != "MZ9" || ev.Start.CallSid != "CA9" {
		t.Fatalf("decode wrong: %+v", ev)
	}
}

func TestTwilio_TheLineAndTheCallerReachTheHandler(t *testing.T) {
	conn, calls, cancel := startServer(t)
	defer cancel()
	defer conn.Close()
	sendJSON(t, conn, map[string]any{"event": "start", "start": map[string]any{
		"streamSid": "MZ7", "callSid": "CA7",
		"customParameters": map[string]string{"line": "line-42", "from": "+33612345678"},
	}})
	select {
	case c := <-calls:
		pc, ok := c.(voice.ParamCall)
		if !ok || pc.Params()["line"] != "line-42" || c.Caller() != "+33612345678" || c.ID() != "CA7" {
			t.Fatalf("call: ok=%v params=%v caller=%s id=%s", ok, pc.Params(), c.Caller(), c.ID())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler not invoked")
	}
}
