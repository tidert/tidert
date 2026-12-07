// Package openairealtime implements modal.RealtimeProvider against
// OpenAI's Realtime WebSocket API (gpt-4o-realtime-preview and friends).
//
// Wire format
// ===========
//
// Upstream URL: wss://api.openai.com/v1/realtime?model={model}
// Auth: Authorization: Bearer <key>  +  OpenAI-Beta: realtime=v1
// Subprotocol: realtime
// Wire: text frames carrying JSON events on the OpenAI Realtime schema
//
//	(session.update, input_audio_buffer.append, response.create,
//	 response.audio.delta, response.done, …).
//
// We deliberately do NOT parse or transform the events here — the
// handler proxies them verbatim between the client and the upstream
// and only peeks at well-known event types (response.done) to update
// accounting. The OpenAI schema is large and evolves; a transparent
// proxy stays future-proof.
//
// Why this lives in its own package
// =================================
//
// The shared `openai` package already implements TTS + DALL-E against
// REST endpoints with a long-lived http.Client. Realtime needs a
// totally different connection lifecycle (WebSocket Dial, ctx-bound
// session, idle ping/pong, close codes) so we keep it separate. Both
// packages happily live side by side and target api.openai.com from
// different methods.
package openairealtime

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"

	"github.com/fluxrt/fluxrt/gateway/internal/modal"
)

const (
	defaultBaseWS = "wss://api.openai.com/v1/realtime"
)

type Provider struct {
	// BaseURL override — empty = OpenAI default. Set when the operator
	// fronts an Azure-hosted Realtime deployment or a corporate proxy.
	BaseURL string
}

func New(baseURL string) *Provider {
	return &Provider{BaseURL: baseURL}
}

// Open dials the upstream WebSocket and returns a wrapped session
// the handler can ferry frames in both directions through.
func (p *Provider) Open(ctx context.Context, modelRealID, apiKey string, opts modal.RealtimeOpenOptions) (modal.RealtimeSession, error) {
	if apiKey == "" {
		return nil, errors.New("openairealtime: missing api key")
	}
	if modelRealID == "" {
		return nil, errors.New("openairealtime: missing model")
	}

	// Upstream precedence: per-credential base_url (DB, hot-reloadable
	// from the dashboard) > process-wide override (env) > OpenAI.
	base := opts.BaseURL
	if base == "" {
		base = p.BaseURL
	}
	if base == "" {
		base = defaultBaseWS
	}
	base = realtimeWSURL(base)
	// OpenAI accepts the model as a query param; we append it ourselves
	// so callers that didn't include it still get a working session.
	u := base
	if strings.Contains(u, "?") {
		u += "&"
	} else {
		u += "?"
	}
	u += "model=" + modelRealID

	hdrs := http.Header{}
	hdrs.Set("Authorization", "Bearer "+apiKey)
	// NOTE: As of GA (June 2026), OpenAI Realtime no longer accepts the
	// `OpenAI-Beta: realtime=v1` header — it now returns
	// `beta_api_shape_disabled` with the message "Please use /v1/realtime
	// for the GA API." The beta header was removed accordingly.
	// Forward selected non-auth headers from the original client
	// request (e.g. OpenAI-Project, OpenAI-Org-Id, X-Request-Id) so
	// audit / billing on OpenAI's side keeps working when the gateway
	// fronts a multi-org account.
	for k, v := range opts.ClientHeaders {
		// Filter the only headers we KNOW are auth — anything else is
		// either harmless metadata or already redacted upstream.
		lk := strings.ToLower(k)
		if lk == "authorization" || lk == "cookie" {
			continue
		}
		hdrs.Set(k, v)
	}

	dialCtx, cancel := context.WithCancel(ctx)
	conn, resp, err := websocket.Dial(dialCtx, u, &websocket.DialOptions{
		HTTPHeader: hdrs,
		// OpenAI signals subprotocol via the URL + headers; declaring
		// "realtime" here is rejected as not-a-protocol by their server.
		// Leave Subprotocols empty.
	})
	if err != nil {
		cancel()
		body := ""
		if resp != nil {
			body = resp.Status
		}
		return nil, &UpstreamError{Status: statusOr(resp), Body: "openai realtime dial failed: " + err.Error() + " " + body}
	}
	// Lift the default 32 KB read limit — Realtime audio_delta frames
	// can be ~120 KB at peak (mono pcm16 @ 24kHz for a 1-second chunk).
	conn.SetReadLimit(1 << 22) // 4 MiB
	return &session{conn: conn, cancel: cancel}, nil
}

// realtimeWSURL normalizes an operator-supplied base URL into a
// dialable Realtime WebSocket URL. Dashboard rows are usually entered
// as the provider's HTTP base ("http://127.0.0.1:8000/v1" — same value
// the chat path uses), so we convert the scheme and complete the path:
//
//	http://host          → ws://host/v1/realtime
//	https://host/v1      → wss://host/v1/realtime
//	ws://host/v1/realtime → unchanged
//
// Anything unparseable is returned as-is and fails at Dial with the
// upstream error surfaced to the client.
func realtimeWSURL(base string) string {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return base
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	path := strings.TrimRight(u.Path, "/")
	switch {
	case strings.HasSuffix(path, "/realtime"):
		// already a realtime endpoint
	case strings.HasSuffix(path, "/v1"):
		path += "/realtime"
	default:
		path += "/v1/realtime"
	}
	u.Path = path
	return u.String()
}

type session struct {
	conn   *websocket.Conn
	cancel context.CancelFunc
}

func (s *session) Read(ctx context.Context) (modal.RealtimeFrame, error) {
	msgType, data, err := s.conn.Read(ctx)
	if err != nil {
		return modal.RealtimeFrame{}, err
	}
	return modal.RealtimeFrame{
		IsText: msgType == websocket.MessageText,
		Data:   data,
	}, nil
}

func (s *session) Write(ctx context.Context, frame modal.RealtimeFrame) error {
	mt := websocket.MessageText
	if !frame.IsText {
		mt = websocket.MessageBinary
	}
	return s.conn.Write(ctx, mt, frame.Data)
}

func (s *session) Close(reason string) error {
	defer s.cancel()
	// 1000 = normal closure; OpenAI accepts up to 1006 too.
	code := websocket.StatusNormalClosure
	if reason == "" {
		reason = "client disconnected"
	}
	return s.conn.Close(code, reason)
}

// ── Errors ────────────────────────────────────────────────────────

type UpstreamError struct {
	Status int
	Body   string
}

func (e *UpstreamError) Error() string        { return e.Body }
func (e *UpstreamError) UpstreamStatus() int  { return e.Status }
func (e *UpstreamError) UpstreamBody() string { return e.Body }

func statusOr(r *http.Response) int {
	if r == nil {
		return 0
	}
	return r.StatusCode
}
