package eventstream

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// writeWait bounds a single frame write. Without it a WriteMessage can block
	// forever on a full socket buffer while holding the write mutex, wedging every
	// Emit and every pong. On timeout we fail the write and let Run reconnect.
	writeWait = 10 * time.Second
	// handshakeWait bounds the initial Engine.IO OPEN read, so a peer that accepts
	// the socket but never speaks cannot hang the session goroutine forever.
	handshakeWait = 15 * time.Second
)

// DefaultNamespace is the daemon's session-event namespace (same one the web
// client uses).
const DefaultNamespace = "/events"

// EmitFunc sends a Socket.IO event on the connected namespace. It is safe to call
// from any goroutine and returns an error if the socket is not currently up.
type EmitFunc func(name string, args ...any) error

// Config configures a Client. A single Client is ONE connection bound to ONE
// user (the daemon authorizes session joins by owner), so callers hold one per
// active user.
type Config struct {
	// BaseURL is the daemon's HTTP(S) base URL; the ws(s):// socket.io URL is
	// derived from it.
	BaseURL string
	// Token returns the per-user JWT sent as the socket.io handshake auth. Called
	// on every (re)connect so an expiring token is refreshed transparently.
	Token func(ctx context.Context) (string, error)
	// Namespace to connect (defaults to DefaultNamespace).
	Namespace string
	// OnConnect fires after each successful (re)connect, handing back an emit func
	// so the caller can (re-)join sessions and replay from its watermark.
	//
	// CONTRACT: OnConnect and OnEvent run ON the single read-loop goroutine, which
	// is also what answers server pings. They MUST return promptly and MUST NOT
	// block (no unbuffered channel sends, no network calls, no locks held under
	// contention) - a blocked callback stops pings being answered and the server
	// drops the connection. Hand real work to a buffered queue / goroutine.
	OnConnect func(emit EmitFunc)
	// OnEvent fires for every received event: the event name and its first JSON
	// argument (our events carry a single envelope object). See the OnConnect
	// contract: it must not block.
	OnEvent func(name string, data json.RawMessage)
	Logger  *slog.Logger
}

// Client is a minimal Socket.IO client for the daemon's /events push. It only
// consumes events and emits a few control messages (join_session, replay); it
// never changes anything on the daemon.
type Client struct {
	cfg Config
	ns  string
	log *slog.Logger

	mu   sync.Mutex // guards conn and serialises writes (gorilla wants one writer)
	conn *websocket.Conn
}

// New builds a Client. It does not connect; call Run.
func New(cfg Config) *Client {
	ns := cfg.Namespace
	if ns == "" {
		ns = DefaultNamespace
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Client{cfg: cfg, ns: ns, log: log}
}

// Run connects and keeps the connection alive until ctx is cancelled. Between
// attempts it waits with exponential backoff plus jitter; the backoff resets only
// after a connection that stayed up long enough to be considered stable, so a
// flapping link can't spin in a tight reconnect loop.
func (c *Client) Run(ctx context.Context) {
	const (
		minBackoff  = time.Second
		maxBackoff  = 30 * time.Second
		stableAfter = 30 * time.Second // a connection living this long resets backoff
	)
	backoff := minBackoff
	for ctx.Err() == nil {
		start := time.Now()
		connected, err := c.session(ctx)
		if err != nil && ctx.Err() == nil {
			c.log.Warn("eventstream: session ended; reconnecting",
				"err", err.Error(), "backoff", backoff.String())
		}
		if connected && time.Since(start) >= stableAfter {
			backoff = minBackoff // a stable link dropped: reconnect promptly
		} else if backoff < maxBackoff {
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
		// Jitter (full jitter over [0, backoff]) so that N per-user clients waking
		// from one daemon restart don't reconnect in lockstep (thundering herd).
		wait := time.Duration(rand.Int63n(int64(backoff) + 1))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Emit sends a Socket.IO event on the namespace. Safe for concurrent use.
func (c *Client) Emit(name string, args ...any) error {
	pkt, err := encodeEvent(c.ns, name, args...)
	if err != nil {
		return err
	}
	return c.write(pkt)
}

// session runs one connection lifecycle. It returns whether the namespace was
// successfully connected (used to reset backoff) and the error that ended it.
func (c *Client) session(ctx context.Context) (connected bool, err error) {
	wsURL, err := c.socketURL()
	if err != nil {
		return false, err
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return false, fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()
	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.conn = nil
		c.mu.Unlock()
	}()

	// 1. Engine.IO OPEN handshake (bounded: a silent peer must not hang us).
	_ = conn.SetReadDeadline(time.Now().Add(handshakeWait))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		return false, fmt.Errorf("read open: %w", err)
	}
	if len(msg) == 0 || msg[0] != eioOpen {
		return false, fmt.Errorf("expected engine.io OPEN, got %q", firstByteOr(msg))
	}
	var info openInfo
	_ = json.Unmarshal(msg[1:], &info)
	readTimeout := time.Duration(info.PingInterval+info.PingTimeout) * time.Millisecond
	if readTimeout <= 0 {
		readTimeout = 60 * time.Second
	}

	// 2. Socket.IO CONNECT with the per-user auth token.
	token, err := c.token(ctx)
	if err != nil {
		return false, fmt.Errorf("token: %w", err)
	}
	connectPkt, err := encodeConnect(c.ns, map[string]any{"token": token})
	if err != nil {
		return false, err
	}
	if err := c.write(connectPkt); err != nil {
		return false, err
	}

	// 3. Read loop: answer pings, dispatch events, surface connect/disconnect.
	for {
		if ctx.Err() != nil {
			return connected, ctx.Err()
		}
		_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
		mt, data, rerr := conn.ReadMessage()
		if rerr != nil {
			return connected, rerr
		}
		if mt != websocket.TextMessage || len(data) == 0 {
			continue
		}
		switch data[0] {
		case eioPing:
			if werr := c.write(string(rune(eioPong))); werr != nil {
				return connected, werr
			}
		case eioClose:
			return connected, fmt.Errorf("engine.io closed by server")
		case eioMessage:
			pkt, derr := decodeSIO(string(data[1:]))
			if derr != nil {
				continue
			}
			if pkt.namespace != "" && pkt.namespace != c.ns {
				continue // an event on another namespace
			}
			switch pkt.typ {
			case sioConnect:
				connected = true
				if c.cfg.OnConnect != nil {
					c.cfg.OnConnect(c.Emit)
				}
			case sioConnectError:
				return connected, fmt.Errorf("socket.io connect rejected: %s", string(pkt.data))
			case sioEvent:
				name, arg, eerr := eventNameAndData(pkt.data)
				if eerr != nil {
					continue
				}
				if c.cfg.OnEvent != nil {
					c.cfg.OnEvent(name, arg)
				}
			case sioDisconnect:
				return connected, fmt.Errorf("namespace disconnected by server")
			}
		}
	}
}

func (c *Client) token(ctx context.Context) (string, error) {
	if c.cfg.Token == nil {
		return "", nil
	}
	return c.cfg.Token(ctx)
}

func (c *Client) write(s string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return fmt.Errorf("eventstream: not connected")
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return c.conn.WriteMessage(websocket.TextMessage, []byte(s))
}

func (c *Client) socketURL() (string, error) {
	u, err := url.Parse(strings.TrimRight(c.cfg.BaseURL, "/"))
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http", "":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	u.Path = "/socket.io/"
	q := u.Query()
	q.Set("EIO", "4")
	q.Set("transport", "websocket")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func firstByteOr(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return string(b[:1])
}
