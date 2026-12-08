package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	neturl "net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/transport/serviceauth"

	"github.com/gorilla/websocket"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/daemonclient"
	"github.com/fluxrt/fluxrt/runtime/internal/application/voice"
	"github.com/fluxrt/fluxrt/runtime/internal/application/voice/transport/audiosocket"
	"github.com/fluxrt/fluxrt/runtime/internal/application/voice/transport/twilio"
)

const voiceContext = "You are on a live voice call. Reply in one or two short, spoken sentences. No markdown, no lists, no emojis."

type config struct {
	BaseURL       string
	Token         string
	AppID         string
	EntryAgent    string
	Transport     string
	AsteriskAddr  string
	TwilioAddr    string
	Rate          int
	Engine        string
	RealtimeModel string
	TurnDetection string
	Transcription string
	STTModel      string
	TTSModel      string
	TTSVoice      string
	Language      string
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config{
		BaseURL:       env("FLUXRT_VOICE_BASE_URL", "http://127.0.0.1:8000"),
		Token:         loadToken(),
		AppID:         os.Getenv("FLUXRT_VOICE_APP_ID"),
		EntryAgent:    os.Getenv("FLUXRT_VOICE_ENTRY_AGENT"),
		Transport:     env("FLUXRT_VOICE_TRANSPORT", "asterisk"),
		AsteriskAddr:  env("FLUXRT_VOICE_ASTERISK_ADDR", ":9092"),
		TwilioAddr:    env("FLUXRT_VOICE_TWILIO_ADDR", ":9093"),
		Rate:          atoiOr(os.Getenv("FLUXRT_VOICE_RATE"), 8000),
		Engine:        env("FLUXRT_VOICE_ENGINE", "pipeline"),
		RealtimeModel: os.Getenv("FLUXRT_VOICE_REALTIME_MODEL"),
		STTModel:      env("FLUXRT_VOICE_STT_MODEL", "whisper-1"),
		TTSModel:      env("FLUXRT_VOICE_TTS_MODEL", "tts-1"),
		TTSVoice:      os.Getenv("FLUXRT_VOICE_TTS_VOICE"),
		Language:      os.Getenv("FLUXRT_VOICE_LANGUAGE"),
	}
	if cfg.AppID == "" {
		log.Error("voice: FLUXRT_VOICE_APP_ID is required")
		os.Exit(1)
	}

	voiceTokens = serviceauth.FromEnv("", "FLUXRT_VOICE_TOKEN")
	client := daemonclient.New(cfg.BaseURL, cfg.Token, daemonclient.WithServiceToken(voiceTokens.Token))
	var transport voice.Transport
	var addr string
	switch strings.ToLower(cfg.Transport) {
	case "twilio":
		transport, addr = twilio.New(cfg.TwilioAddr, ""), cfg.TwilioAddr
	case "asterisk", "audiosocket", "":
		transport, addr = audiosocket.New(cfg.AsteriskAddr), cfg.AsteriskAddr
	default:
		log.Error("voice: unknown transport (asterisk|twilio)", "transport", cfg.Transport)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if httpAddr := env("FLUXRT_VOICE_HTTP_ADDR", ":9091"); httpAddr != "" && httpAddr != "off" {
		mux := http.NewServeMux()
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","transport":"` + strings.ToLower(cfg.Transport) + `"}`))
		})
		srv := &http.Server{Addr: httpAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		go func() { _ = srv.ListenAndServe() }()
		go func() { <-ctx.Done(); _ = srv.Close() }()
	}

	log.Info("voice: adapter serving", "transport", transport.Name(), "addr", addr,
		"app", cfg.AppID, "daemon", cfg.BaseURL, "rate", cfg.Rate, "engine", cfg.Engine)
	if err := transport.Serve(ctx, func(cctx context.Context, call voice.Call) {
		bridge(cctx, call, cfg, client, log)
	}); err != nil && ctx.Err() == nil {
		log.Error("voice: transport failed", "err", err.Error())
		os.Exit(1)
	}
}

func bridge(ctx context.Context, call voice.Call, cfg config, client *daemonclient.Client, log *slog.Logger) {
	if pc, ok := call.(voice.ParamCall); ok && pc.Params()["line"] != "" {
		bridgeLine(ctx, call, pc.Params(), cfg, log)
		return
	}
	sess, err := client.CreateSession(ctx, cfg.AppID, daemonclient.CreateSessionRequest{
		Context:    voiceContext,
		EntryAgent: cfg.EntryAgent,
	})
	if err != nil {
		log.Error("voice: create session", "err", err.Error())
		return
	}
	conn, _, err := (&websocket.Dialer{HandshakeTimeout: 10 * time.Second}).DialContext(ctx, wsURL(cfg, sess.SessionID), authHeader(cfg.token(ctx)))
	if err != nil {
		log.Error("voice: daemon ws dial", "session", sess.SessionID, "err", err.Error())
		return
	}
	defer conn.Close()
	log.Info("voice: call bridged", "call", call.ID(), "session", sess.SessionID)
	pump(ctx, call, conn, cfg.Rate)
}

type lineCall struct {
	CallID    string `json:"call_id"`
	SessionID string `json:"session_id"`
	UserID    string `json:"user_id"`
	AppID     string `json:"app_id"`
	Language  string `json:"language"`
	Voice     string `json:"voice"`
	Opening   string `json:"opening"`
	Engine    string `json:"engine"`
	STTModel  string `json:"stt_model"`
	TTSModel  string `json:"tts_model"`
	Realtime  string `json:"realtime_model"`
	Turns     string `json:"turn_detection"`
	Transcr   string `json:"transcription_model"`
	OpenCache string `json:"opening_cache"`
	Greeting  string `json:"greeting"`
}

func daemonPost(ctx context.Context, cfg config, path string, body any, out any) error {
	buf, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.BaseURL, "/")+path, bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := cfg.token(ctx); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func bridgeLine(ctx context.Context, call voice.Call, params map[string]string, cfg config, log *slog.Logger) {
	var lc lineCall
	if err := daemonPost(ctx, cfg, "/api/voice/lines/"+neturl.PathEscape(params["line"])+"/calls",
		map[string]string{"from": params["from"], "call_sid": call.ID(), "dial": params["dial"]}, &lc); err != nil {
		log.Error("voice: open line call", "line", params["line"], "err", err.Error())
		return
	}
	defer func() {
		ectx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := daemonPost(ectx, cfg, "/api/voice/calls/"+neturl.PathEscape(lc.CallID)+"/end", map[string]string{}, nil); err != nil {
			log.Warn("voice: close line call", "call", lc.CallID, "err", err.Error())
		}
	}()
	lineCfg := cfg
	lineCfg.AppID = lc.AppID
	if lc.Language != "" {
		lineCfg.Language = lc.Language
	}
	if lc.Voice != "" {
		lineCfg.TTSVoice = lc.Voice
	}
	for dst, v := range map[*string]string{&lineCfg.Engine: lc.Engine, &lineCfg.STTModel: lc.STTModel, &lineCfg.TTSModel: lc.TTSModel, &lineCfg.RealtimeModel: lc.Realtime,
		&lineCfg.TurnDetection: lc.Turns, &lineCfg.Transcription: lc.Transcr} {
		if v != "" {
			*dst = v
		}
	}
	header := authHeader(cfg.token(ctx))
	if header == nil {
		header = http.Header{}
	}
	header.Set("X-Act-As-User", lc.UserID)
	target := wsURL(lineCfg, lc.SessionID)
	if lc.Opening != "" {
		target += "&opening=" + neturl.QueryEscape(lc.Opening)
	}
	if lc.OpenCache != "" {
		target += "&opening_cache=" + neturl.QueryEscape(lc.OpenCache)
	}
	if lc.Greeting != "" {
		target += "&greeting=" + neturl.QueryEscape(lc.Greeting)
	}
	conn, _, err := (&websocket.Dialer{HandshakeTimeout: 10 * time.Second}).DialContext(ctx, target, header)
	if err != nil {
		log.Error("voice: daemon ws dial", "session", lc.SessionID, "err", err.Error())
		return
	}
	defer conn.Close()
	log.Info("voice: line call bridged", "call", call.ID(), "line", params["line"], "session", lc.SessionID)
	pump(ctx, call, conn, cfg.Rate)
}

func pump(ctx context.Context, call voice.Call, conn *websocket.Conn, rate int) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case f, ok := <-call.In():
				if !ok {
					return
				}
				if err := conn.WriteMessage(websocket.BinaryMessage, encodePCM16(f.Samples)); err != nil {
					return
				}
			}
		}
	}()
	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.BinaryMessage || len(data) < 2 {
			continue
		}
		select {
		case call.Out() <- voice.Frame{Samples: decodePCM16(data), Rate: rate}:
		case <-ctx.Done():
			return
		}
	}
}

func wsURL(cfg config, sessionID string) string {
	base := strings.Replace(strings.Replace(cfg.BaseURL, "https://", "wss://", 1), "http://", "ws://", 1)
	q := neturl.Values{}
	q.Set("rate", strconv.Itoa(cfg.Rate))
	if strings.EqualFold(cfg.Engine, "realtime") {
		q.Set("engine", "realtime")
		if cfg.RealtimeModel != "" {
			q.Set("realtime_model", cfg.RealtimeModel)
		}
		if cfg.EntryAgent != "" {
			q.Set("agent", cfg.EntryAgent)
		}
		if cfg.TTSVoice != "" {
			q.Set("tts_voice", cfg.TTSVoice)
		}
		if cfg.TurnDetection != "" {
			q.Set("turn_detection", cfg.TurnDetection)
		}
		if cfg.Transcription != "" {
			q.Set("transcription_model", cfg.Transcription)
		}
	} else {
		if cfg.STTModel != "" {
			q.Set("stt_model", cfg.STTModel)
		}
		if cfg.TTSModel != "" {
			q.Set("tts_model", cfg.TTSModel)
		}
		if cfg.TTSVoice != "" {
			q.Set("tts_voice", cfg.TTSVoice)
		}
		if cfg.Language != "" {
			q.Set("language", cfg.Language)
		}
	}
	return base + "/api/apps/" + neturl.PathEscape(cfg.AppID) + "/sessions/" + neturl.PathEscape(sessionID) + "/voice/audio?" + q.Encode()
}

func authHeader(token string) http.Header {
	if token == "" {
		return nil
	}
	return http.Header{"Authorization": {"Bearer " + token}}
}

func encodePCM16(s []int16) []byte {
	b := make([]byte, len(s)*2)
	for i, v := range s {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(v))
	}
	return b
}

func decodePCM16(b []byte) []int16 {
	n := len(b) / 2
	s := make([]int16, n)
	for i := range n {
		s[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return s
}

var voiceTokens *serviceauth.Source

func (c config) token(ctx context.Context) string {
	if voiceTokens != nil {
		if t := voiceTokens.Token(ctx); t != "" {
			return t
		}
	}
	return c.Token
}

func loadToken() string {
	if t := os.Getenv("FLUXRT_VOICE_TOKEN"); t != "" {
		return t
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(home, ".fluxrt", "credentials.json"))
	if err != nil {
		return ""
	}
	var creds struct {
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(data, &creds) != nil {
		return ""
	}
	return creds.AccessToken
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func atoiOr(s string, def int) int {
	if v, err := strconv.Atoi(s); err == nil && v > 0 {
		return v
	}
	return def
}
