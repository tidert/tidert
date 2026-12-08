package twilio

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"

	"github.com/fluxrt/fluxrt/runtime/internal/application/voice"
	"github.com/fluxrt/fluxrt/runtime/internal/application/voice/codec"
)

const sampleRate = 8000

type Transport struct {
	addr string
	path string

	mu sync.Mutex
	ln net.Listener
}

func New(addr, path string) *Transport { return &Transport{addr: addr, path: path} }

func (t *Transport) Name() string { return "twilio" }

func (t *Transport) Addr() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ln != nil {
		return t.ln.Addr().String()
	}
	return t.addr
}

func (t *Transport) Serve(ctx context.Context, handler voice.CallHandler) error {
	ln, err := net.Listen("tcp", t.addr)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.ln = ln
	t.mu.Unlock()

	up := websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin:     func(*http.Request) bool { return true },
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if t.path != "" && r.URL.Path != t.path {
			http.NotFound(w, r)
			return
		}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		t.serveStream(ctx, conn, handler)
	})}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	if err := srv.Serve(ln); err != nil && ctx.Err() == nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

type inboundEvent struct {
	Event string `json:"event"`
	Start *struct {
		StreamSid        string            `json:"streamSid"`
		CallSid          string            `json:"callSid"`
		CustomParameters map[string]string `json:"customParameters"`
	} `json:"start"`
	Media *struct {
		Track   string `json:"track"`
		Payload string `json:"payload"`
	} `json:"media"`
	StreamSid string `json:"streamSid"`
}

func (t *Transport) serveStream(ctx context.Context, conn *websocket.Conn, handler voice.CallHandler) {
	defer conn.Close()
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()

	c := &call{
		conn:   conn,
		in:     make(chan voice.Frame, 64),
		cancel: cancel,
	}

	for c.sid == "" {
		var ev inboundEvent
		if err := conn.ReadJSON(&ev); err != nil {
			return
		}
		switch ev.Event {
		case "start":
			if ev.Start != nil {
				c.sid = ev.Start.StreamSid
				c.callSid = ev.Start.CallSid
				c.params = ev.Start.CustomParameters
			}
			if c.sid == "" {
				c.sid = ev.StreamSid
			}
		case "stop":
			return
		}
	}

	go c.readLoop(cctx)
	handler(cctx, c)
	_ = c.Close()
}

type call struct {
	conn    *websocket.Conn
	sid     string
	callSid string
	params  map[string]string
	in      chan voice.Frame
	cancel  context.CancelFunc

	wmu       sync.Mutex
	out       chan voice.Frame
	outOnce   sync.Once
	inOnce    sync.Once
	closeOnce sync.Once
}

func (c *call) ID() string {
	if c.callSid != "" {
		return c.callSid
	}
	return c.sid
}
func (c *call) Caller() string {
	if from := c.params["from"]; from != "" {
		return from
	}
	return c.callSid
}

func (c *call) Params() map[string]string { return c.params }
func (c *call) In() <-chan voice.Frame    { return c.in }

func (c *call) Out() chan<- voice.Frame {
	c.outOnce.Do(func() {
		c.out = make(chan voice.Frame, 256)
		go func() {
			for f := range c.out {
				payload := base64.StdEncoding.EncodeToString(codec.MuLawEncodeAll(f.Samples))
				if err := c.writeJSON(map[string]any{
					"event":     "media",
					"streamSid": c.sid,
					"media":     map[string]any{"payload": payload},
				}); err != nil {
					c.cancel()
					return
				}
			}
		}()
	})
	return c.out
}

func (c *call) ClearPlayback() {
	_ = c.writeJSON(map[string]any{"event": "clear", "streamSid": c.sid})
}

func (c *call) Hangup() error {
	c.cancel()
	return c.Close()
}

func (c *call) Close() error {
	c.closeOnce.Do(func() {
		c.cancel()
		_ = c.conn.Close()
	})
	return nil
}

func (c *call) readLoop(ctx context.Context) {
	defer c.inOnce.Do(func() { close(c.in) })
	defer c.cancel()
	for {
		var ev inboundEvent
		if err := c.conn.ReadJSON(&ev); err != nil {
			return
		}
		switch ev.Event {
		case "media":
			if ev.Media == nil || ev.Media.Payload == "" {
				continue
			}

			if ev.Media.Track == "outbound" {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(ev.Media.Payload)
			if err != nil || len(raw) == 0 {
				continue
			}
			select {
			case c.in <- voice.Frame{Samples: codec.MuLawDecodeAll(raw), Rate: sampleRate}:
			case <-ctx.Done():
				return
			}
		case "stop":
			return
		}
	}
}

func (c *call) writeJSON(v any) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.conn.WriteMessage(websocket.TextMessage, b)
}

var (
	_ voice.Call            = (*call)(nil)
	_ voice.PlaybackClearer = (*call)(nil)
	_ voice.Transport       = (*Transport)(nil)
)
