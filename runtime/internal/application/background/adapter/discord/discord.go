package discord

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

const (
	defaultAPIBase    = "https://discord.com/api/v10"
	defaultGatewayURL = "wss://gateway.discord.gg/?v=10&encoding=json"

	defaultIntents = (1 << 15) | (1 << 9) | (1 << 12)

	opDispatch  = 0
	opHeartbeat = 1
	opReconnect = 7
	opInvalid   = 9
	opHello     = 10
)

// Discord can deliver files (attachments) back to the channel.
var _ adapter.FileSender = (*Adapter)(nil)

type Provider struct {
	AppID      string
	Name       string
	Token      string
	Intents    int
	APIBase    string
	GatewayURL string
}

type Adapter struct {
	mu     sync.RWMutex
	byName map[string]Provider
	order  []Provider
	armed  map[string]context.CancelFunc
	ctx    context.Context
	sink   adapter.Sink

	hc  *http.Client
	log *slog.Logger

	// One gateway session per bot token: two sessions on the same token both
	// receive every event (double-processing) and waste a connection, so if two
	// tenants configure the same bot we keep the first and skip the rest.
	// tokenOwner maps a token to its provider; nameToken maps a name to its
	// current token (to release on re-arm/disarm). Guarded by mu.
	tokenOwner map[string]string
	nameToken  map[string]string

	pmu     sync.Mutex
	prompts map[string]*pendingPrompt
}

type pendingPrompt struct {
	options         []adapter.PromptOption
	textLabel       string
	textPlaceholder string
	multiline       bool
	result          chan promptHit
}

type promptHit struct {
	optionIdx int
	text      string
	userID    string
}

func New(providers []Provider, log *slog.Logger) *Adapter {
	if log == nil {
		log = slog.Default()
	}
	a := &Adapter{
		byName:     map[string]Provider{},
		armed:      map[string]context.CancelFunc{},
		hc:         &http.Client{Timeout: 30 * time.Second},
		log:        log,
		prompts:    map[string]*pendingPrompt{},
		tokenOwner: map[string]string{},
		nameToken:  map[string]string{},
	}
	for i := range providers {
		p := providers[i]
		if p.APIBase == "" {
			p.APIBase = defaultAPIBase
		}
		if p.GatewayURL == "" {
			p.GatewayURL = defaultGatewayURL
		}
		if p.Intents == 0 {
			p.Intents = defaultIntents
		}
		if !a.claimToken(p) {
			continue
		}
		a.byName[p.Name] = p
		a.order = append(a.order, p)
	}
	return a
}

// validBotToken rejects an empty token and an unresolved "{{secret.x}}" /
// "{{env.x}}" placeholder - arming either would open a gateway session that can
// only ever be rejected.
func validBotToken(t string) bool {
	t = strings.TrimSpace(t)
	return t != "" && !strings.Contains(t, "{{")
}

// claimToken validates p.Token and enforces one gateway session per bot token.
// It returns false (logging why) when the provider must NOT be armed: a missing/
// unresolved token, or a token already held by a different provider. The caller
// must hold a.mu (New runs before any goroutine, so it is safe there too).
func (a *Adapter) claimToken(p Provider) bool {
	if !validBotToken(p.Token) {
		a.log.Warn("background: discord provider not armed (missing/unresolved token)", "provider", p.Name)
		return false
	}
	if owner, ok := a.tokenOwner[p.Token]; ok && owner != p.Name {
		a.log.Warn("background: discord token already used by another provider; skipping duplicate",
			"provider", p.Name, "held_by", owner)
		return false
	}
	if old, ok := a.nameToken[p.Name]; ok && old != p.Token {
		delete(a.tokenOwner, old)
	}
	a.tokenOwner[p.Token] = p.Name
	a.nameToken[p.Name] = p.Token
	return true
}

func (a *Adapter) Name() string { return "discord" }

func (a *Adapter) Start(ctx context.Context, sink adapter.Sink) error {
	a.mu.Lock()
	a.ctx, a.sink = ctx, sink
	for _, p := range a.order {
		if _, ok := a.armed[p.Name]; !ok {
			pctx, cancel := context.WithCancel(ctx)
			a.armed[p.Name] = cancel
			safego.Go("discord.runProvider", func() { a.runProvider(pctx, p, sink) })
		}
	}
	a.mu.Unlock()
	<-ctx.Done()
	return nil
}

func (a *Adapter) Arm(p Provider) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("discord: provider has no name")
	}
	if p.APIBase == "" {
		p.APIBase = defaultAPIBase
	}
	if p.GatewayURL == "" {
		p.GatewayURL = defaultGatewayURL
	}
	if p.Intents == 0 {
		p.Intents = defaultIntents
	}
	a.mu.Lock()
	if !a.claimToken(p) {
		a.mu.Unlock()
		return nil
	}
	if _, exists := a.byName[p.Name]; exists {
		for i := range a.order {
			if a.order[i].Name == p.Name {
				a.order[i] = p
				break
			}
		}
	} else {
		a.order = append(a.order, p)
	}
	a.byName[p.Name] = p
	baseCtx, sink := a.ctx, a.sink
	spawn := false
	var pctx context.Context
	if baseCtx != nil && sink != nil {
		// Re-arming an already-running provider must restart its goroutine,
		// not just update the config map: runProvider takes Provider by
		// value, captured once at the original `go a.runProvider(...)` call,
		// so a token/intents change saved after that point was silently
		// never picked up - the old goroutine kept running forever with
		// whatever was current when it first spawned. Same fix as
		// telegram.Adapter.Arm.
		if oldCancel, ok := a.armed[p.Name]; ok {
			oldCancel()
		}
		var cancel context.CancelFunc
		pctx, cancel = context.WithCancel(baseCtx)
		a.armed[p.Name] = cancel
		spawn = true
	}
	a.mu.Unlock()
	if spawn {
		safego.Go("discord.runProvider", func() { a.runProvider(pctx, p, sink) })
	}
	return nil
}

func (a *Adapter) Disarm(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cancel, ok := a.armed[name]
	if !ok {
		return false
	}
	cancel()
	delete(a.armed, name)
	for i := range a.order {
		if a.order[i].Name == name {
			a.order = append(a.order[:i], a.order[i+1:]...)
			break
		}
	}
	delete(a.byName, name)
	if tok, ok := a.nameToken[name]; ok {
		delete(a.tokenOwner, tok)
		delete(a.nameToken, name)
	}
	return true
}

// permanentCloseBackoff is how long a provider waits after a permanent gateway
// rejection (invalid token / disallowed intents). Retrying such a config every
// 30s can never succeed - it just floods the log and hammers the gateway - so we
// back off hard and log it once until it recovers or is re-armed.
const permanentCloseBackoff = 15 * time.Minute

func (a *Adapter) runProvider(ctx context.Context, p Provider, sink adapter.Sink) {
	backoff := time.Second
	permLogged := false
	for ctx.Err() == nil {
		if err := a.session(ctx, p, sink); err != nil && ctx.Err() == nil {
			if permanentClose(err) {
				// Invalid token / disallowed intents: never self-heals on retry.
				if !permLogged {
					a.log.Warn("background: discord auth rejected; backing off",
						"provider", p.Name, "err", err.Error(), "backoff", permanentCloseBackoff.String())
					permLogged = true
				}
				backoff = permanentCloseBackoff
			} else {
				permLogged = false
				a.log.Warn("background: discord session ended", "provider", p.Name, "err", err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// permanentClose reports whether a gateway close code is a permanent config
// rejection (auth failure, invalid/disallowed intents, unsupported version) that
// cannot succeed on retry without a config change.
func permanentClose(err error) bool {
	var ce *websocket.CloseError
	if errors.As(err, &ce) {
		switch ce.Code {
		case 4004, 4010, 4011, 4012, 4013, 4014:
			return true
		}
	}
	return false
}

func (a *Adapter) session(ctx context.Context, p Provider, sink adapter.Sink) (err error) {
	defer safego.RecoverErr("discord.session", &err)
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, p.GatewayURL, nil)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()

	var (
		mu      sync.Mutex
		lastSeq *int
	)
	send := func(v any) error {
		mu.Lock()
		defer mu.Unlock()
		return conn.WriteJSON(v)
	}
	seq := func() *int {
		mu.Lock()
		defer mu.Unlock()
		return lastSeq
	}

	var hello struct {
		Op int `json:"op"`
		D  struct {
			HeartbeatInterval int `json:"heartbeat_interval"`
		} `json:"d"`
	}
	if err := conn.ReadJSON(&hello); err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	if hello.Op != opHello || hello.D.HeartbeatInterval <= 0 {
		return fmt.Errorf("expected HELLO, got op %d", hello.Op)
	}

	if err := send(map[string]any{
		"op": 2,
		"d": map[string]any{
			"token":      p.Token,
			"intents":    p.Intents,
			"properties": map[string]any{"os": "linux", "browser": "fluxrt", "device": "fluxrt"},
		},
	}); err != nil {
		return fmt.Errorf("identify: %w", err)
	}

	hbCtx, cancelHB := context.WithCancel(ctx)
	defer cancelHB()
	go func() {
		defer safego.Recover("discord.session")
		t := time.NewTicker(time.Duration(hello.D.HeartbeatInterval) * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-t.C:
				_ = send(map[string]any{"op": opHeartbeat, "d": seq()})
			}
		}
	}()

	a.log.Info("background: discord connected", "provider", p.Name)

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var msg struct {
			Op int             `json:"op"`
			S  *int            `json:"s"`
			T  string          `json:"t"`
			D  json.RawMessage `json:"d"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			return err
		}
		if msg.S != nil {
			mu.Lock()
			lastSeq = msg.S
			mu.Unlock()
		}
		switch msg.Op {
		case opHeartbeat:
			_ = send(map[string]any{"op": opHeartbeat, "d": seq()})
		case opReconnect, opInvalid:
			return fmt.Errorf("gateway requested reconnect (op %d)", msg.Op)
		case opDispatch:
			switch msg.T {
			case "MESSAGE_CREATE":
				a.onMessage(ctx, p, msg.D, sink)
			case "INTERACTION_CREATE":
				a.onInteraction(ctx, p, msg.D)
			}
		}
	}
}

func (a *Adapter) onMessage(ctx context.Context, p Provider, raw json.RawMessage, sink adapter.Sink) {
	var m struct {
		ID        string `json:"id"`
		ChannelID string `json:"channel_id"`
		Content   string `json:"content"`
		Author    struct {
			ID  string `json:"id"`
			Bot bool   `json:"bot"`
		} `json:"author"`
		Attachments []struct {
			Filename    string `json:"filename"`
			ContentType string `json:"content_type"`
			Size        int64  `json:"size"`
			URL         string `json:"url"`
		} `json:"attachments"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Author.Bot {
		return
	}
	atts := make([]adapter.Attachment, 0, len(m.Attachments))
	for _, at := range m.Attachments {
		if at.URL == "" {
			continue
		}
		atts = append(atts, adapter.Attachment{
			Filename:    at.Filename,
			ContentType: at.ContentType,
			Size:        at.Size,
			Ref:         map[string]any{"url": at.URL},
		})
	}
	if m.Content == "" && len(atts) == 0 {
		return
	}
	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	if err := sink(ctx, adapter.Event{
		AppID:       p.AppID,
		Provider:    p.Name,
		Adapter:     "discord",
		DedupKey:    p.Name + ":" + m.ID,
		Source:      m.ChannelID,
		Message:     m.Content,
		Payload:     payload,
		Attachments: atts,
		ReplyRef:    map[string]any{"channel_id": m.ChannelID, "provider": p.Name},
	}); err != nil {
		a.log.Warn("background: discord intake failed", "provider", p.Name, "err", err.Error())
	}
}

func (a *Adapter) FetchMedia(ctx context.Context, att adapter.Attachment) ([]byte, string, error) {
	rawURL, _ := att.Ref["url"].(string)
	if rawURL == "" {
		return nil, "", fmt.Errorf("discord: attachment has no url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("discord: fetch media %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, "", err
	}
	mime := att.ContentType
	if mime == "" {
		mime = resp.Header.Get("Content-Type")
	}
	return data, mime, nil
}

const maxMessageChars = 2000

func (a *Adapter) Send(ctx context.Context, replyRef map[string]any, text string) error {
	name, _ := replyRef["provider"].(string)
	a.mu.RLock()
	p, ok := a.byName[name]
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("discord: no provider %q for reply", name)
	}
	channel, _ := replyRef["channel_id"].(string)
	if channel == "" {
		return fmt.Errorf("discord: no channel_id in reply handle")
	}
	for _, chunk := range chunkText(text, maxMessageChars) {
		if err := a.postOne(ctx, p, channel, chunk); err != nil {
			return err
		}
	}
	return nil
}

// SendFile uploads a file to the channel via Discord's multipart message API.
// Additive: satisfies the optional adapter.FileSender capability; the text Send
// path is untouched. (Discord's default bot upload limit is 25 MB — larger files
// are rejected by the API and surface as an error.)
func (a *Adapter) SendFile(ctx context.Context, replyRef map[string]any, f adapter.OutboundFile) error {
	name, _ := replyRef["provider"].(string)
	a.mu.RLock()
	p, ok := a.byName[name]
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("discord: no provider %q for file send", name)
	}
	channel, _ := replyRef["channel_id"].(string)
	if channel == "" {
		return fmt.Errorf("discord: no channel_id in reply handle")
	}
	filename := strings.TrimSpace(f.Filename)
	if filename == "" {
		filename = "file"
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if capt := strings.TrimSpace(f.Caption); capt != "" {
		payload, _ := json.Marshal(map[string]any{"content": clip(capt, maxMessageChars)})
		_ = mw.WriteField("payload_json", string(payload))
	}
	fw, err := mw.CreateFormFile("files[0]", filename)
	if err != nil {
		return err
	}
	if _, err := fw.Write(f.Data); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}

	endpoint := p.APIBase + "/channels/" + channel + "/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bot "+p.Token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("discord: sendFile: %s", redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("discord: sendFile %d: %s", resp.StatusCode, raw)
	}
	return nil
}

func (a *Adapter) Typing(ctx context.Context, replyRef map[string]any) error {
	name, _ := replyRef["provider"].(string)
	a.mu.RLock()
	p, ok := a.byName[name]
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("discord: no provider %q", name)
	}
	channel, _ := replyRef["channel_id"].(string)
	if channel == "" {
		return fmt.Errorf("discord: no channel_id")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.APIBase+"/channels/"+channel+"/typing", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bot "+p.Token)
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("discord: typing: %s", redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<14))
	return nil
}

func (a *Adapter) postOne(ctx context.Context, p Provider, channel, content string) error {
	body, _ := json.Marshal(map[string]any{"content": content})
	endpoint := p.APIBase + "/channels/" + channel + "/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bot "+p.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("discord: sendMessage: %s", redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("discord: sendMessage %d: %s", resp.StatusCode, raw)
	}
	return nil
}

func chunkText(s string, max int) []string {
	if max <= 0 {
		max = maxMessageChars
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) == 0 {
		return nil
	}
	var out []string
	for len(r) > 0 {
		if len(r) <= max {
			out = append(out, string(r))
			break
		}
		cut := max
		for i := max - 1; i > max/2; i-- {
			if r[i] == '\n' || r[i] == ' ' {
				cut = i
				break
			}
		}
		out = append(out, strings.TrimRight(string(r[:cut]), " \n"))
		for cut < len(r) && (r[cut] == '\n' || r[cut] == ' ') {
			cut++
		}
		r = r[cut:]
	}
	return out
}

func redact(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "***")
}

const (
	compActionRow = 1
	compButton    = 2
	compTextInput = 4

	respUpdateMessage = 7
	respModal         = 9

	btnPrimary   = 1
	btnSecondary = 2
	btnDanger    = 4

	itComponent = 3
	itModal     = 5
)

func (a *Adapter) Prompt(ctx context.Context, req adapter.PromptRequest) (adapter.PromptResponse, error) {
	name, _ := req.ReplyRef["provider"].(string)
	a.mu.RLock()
	p, ok := a.byName[name]
	a.mu.RUnlock()
	if !ok {
		return adapter.PromptResponse{}, fmt.Errorf("discord: no provider %q for prompt", name)
	}
	channel, _ := req.ReplyRef["channel_id"].(string)
	if channel == "" {
		return adapter.PromptResponse{}, fmt.Errorf("discord: no channel_id for prompt")
	}
	nonce, err := newNonce()
	if err != nil {
		return adapter.PromptResponse{}, err
	}

	pp := &pendingPrompt{
		options:         req.Options,
		textLabel:       req.TextLabel,
		textPlaceholder: req.TextPlaceholder,
		multiline:       req.Multiline,
		result:          make(chan promptHit, 1),
	}
	a.pmu.Lock()
	a.prompts[nonce] = pp
	a.pmu.Unlock()
	defer func() {
		a.pmu.Lock()
		delete(a.prompts, nonce)
		a.pmu.Unlock()
	}()

	msgID, err := a.postPrompt(ctx, p, channel, req, nonce)
	if err != nil {
		return adapter.PromptResponse{}, err
	}

	select {
	case hit := <-pp.result:
		if hit.optionIdx >= 0 && hit.optionIdx < len(req.Options) {
			return adapter.PromptResponse{OptionID: req.Options[hit.optionIdx].ID, UserID: hit.userID}, nil
		}
		return adapter.PromptResponse{Text: hit.text, UserID: hit.userID}, nil
	case <-ctx.Done():
		a.expirePrompt(p, channel, msgID)
		return adapter.PromptResponse{}, ctx.Err()
	}
}

func (a *Adapter) postPrompt(ctx context.Context, p Provider, channel string, req adapter.PromptRequest, nonce string) (string, error) {
	content := req.Title
	if req.Body != "" {
		if content != "" {
			content += "\n"
		}
		content += req.Body
	}
	body, _ := json.Marshal(map[string]any{
		"content":    clip(content, maxMessageChars),
		"components": promptComponents(req, nonce),
	})
	endpoint := p.APIBase + "/channels/" + channel + "/messages"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Authorization", "Bot "+p.Token)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("discord: postPrompt: %s", redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("discord: postPrompt %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.ID, nil
}

func promptComponents(req adapter.PromptRequest, nonce string) []any {
	var buttons []any
	for i, opt := range req.Options {
		buttons = append(buttons, map[string]any{
			"type":      compButton,
			"style":     styleToDiscord(opt.Style),
			"label":     clip(opt.Label, 80),
			"custom_id": "a:" + nonce + ":" + strconv.Itoa(i),
		})
	}
	if req.AllowText {
		label := req.TextLabel
		if label == "" {
			label = "Répondre"
		}
		buttons = append(buttons, map[string]any{
			"type":      compButton,
			"style":     btnSecondary,
			"label":     clip("✏️ "+label, 80),
			"custom_id": "a:" + nonce + ":t",
		})
	}
	if len(buttons) == 0 {
		return nil
	}
	var rows []any
	for i := 0; i < len(buttons); i += 5 {
		end := min(i+5, len(buttons))
		rows = append(rows, map[string]any{"type": compActionRow, "components": buttons[i:end]})
		if len(rows) == 5 {
			break
		}
	}
	return rows
}

func (a *Adapter) onInteraction(ctx context.Context, p Provider, raw json.RawMessage) {
	var it struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		Type  int    `json:"type"`
		Data  struct {
			CustomID   string `json:"custom_id"`
			Components []struct {
				Components []struct {
					CustomID string `json:"custom_id"`
					Value    string `json:"value"`
				} `json:"components"`
			} `json:"components"`
		} `json:"data"`
		Member struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"member"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if json.Unmarshal(raw, &it) != nil {
		return
	}
	userID := it.Member.User.ID
	if userID == "" {
		userID = it.User.ID
	}

	switch it.Type {
	case itComponent:
		nonce, rest, ok := parseCustomID(it.Data.CustomID, "a")
		if !ok {
			return
		}
		if rest == "t" {
			a.respondModal(ctx, p, it.ID, it.Token, nonce)
			return
		}
		idx, err := strconv.Atoi(rest)
		if err != nil {
			return
		}
		pp := a.takeHit(nonce, promptHit{optionIdx: idx, userID: userID})
		verdict := "Enregistré"
		if pp != nil && idx >= 0 && idx < len(pp.options) {
			verdict = pp.options[idx].Label
		}
		a.ackUpdate(ctx, p, it.ID, it.Token, "**"+verdict+"** — <@"+userID+">", pp == nil)
	case itModal:
		nonce, _, ok := parseCustomID(it.Data.CustomID, "m")
		if !ok {
			return
		}
		answer := ""
		for _, row := range it.Data.Components {
			for _, c := range row.Components {
				if c.CustomID == "answer" {
					answer = c.Value
				}
			}
		}
		pp := a.takeHit(nonce, promptHit{optionIdx: -1, text: answer, userID: userID})
		a.ackUpdate(ctx, p, it.ID, it.Token, "✅ Réponse enregistrée — <@"+userID+">", pp == nil)
	}
}

func (a *Adapter) takeHit(nonce string, hit promptHit) *pendingPrompt {
	a.pmu.Lock()
	pp := a.prompts[nonce]
	a.pmu.Unlock()
	if pp == nil {
		return nil
	}
	select {
	case pp.result <- hit:
	default:
	}
	return pp
}

func (a *Adapter) ackUpdate(ctx context.Context, p Provider, id, token, content string, expired bool) {
	if expired {
		content = "⏰ Cette demande a expiré."
	}
	a.interactionCallback(ctx, p, id, token, map[string]any{
		"type": respUpdateMessage,
		"data": map[string]any{"content": clip(content, maxMessageChars), "components": []any{}},
	})
}

func (a *Adapter) respondModal(ctx context.Context, p Provider, id, token, nonce string) {
	label, placeholder, style := "Réponse", "", 1
	a.pmu.Lock()
	pp := a.prompts[nonce]
	a.pmu.Unlock()
	if pp != nil {
		if pp.textLabel != "" {
			label = pp.textLabel
		}
		placeholder = pp.textPlaceholder
		if pp.multiline {
			style = 2
		}
	}
	input := map[string]any{
		"type":      compTextInput,
		"custom_id": "answer",
		"style":     style,
		"label":     clip(label, 45),
		"required":  true,
	}
	if placeholder != "" {
		input["placeholder"] = clip(placeholder, 100)
	}
	a.interactionCallback(ctx, p, id, token, map[string]any{
		"type": respModal,
		"data": map[string]any{
			"custom_id":  "m:" + nonce,
			"title":      "Votre réponse",
			"components": []any{map[string]any{"type": compActionRow, "components": []any{input}}},
		},
	})
}

func (a *Adapter) interactionCallback(ctx context.Context, p Provider, id, token string, payload map[string]any) {
	body, _ := json.Marshal(payload)
	endpoint := p.APIBase + "/interactions/" + id + "/" + token + "/callback"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		a.log.Warn("background: discord interaction ack failed", "err", redact(err.Error(), p.Token))
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<14))
}

func (a *Adapter) expirePrompt(p Provider, channel, msgID string) {
	if msgID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"content": "⏰ Demande expirée.", "components": []any{}})
	endpoint := p.APIBase + "/channels/" + channel + "/messages/" + msgID
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bot "+p.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<14))
}

func parseCustomID(s, prefix string) (nonce, rest string, ok bool) {
	parts := strings.SplitN(s, ":", 3)
	if len(parts) < 2 || parts[0] != prefix {
		return "", "", false
	}
	if len(parts) == 3 {
		rest = parts[2]
	}
	return parts[1], rest, true
}

func styleToDiscord(style string) int {
	switch style {
	case "danger":
		return btnDanger
	case "secondary":
		return btnSecondary
	default:
		return btnPrimary
	}
}

func newNonce() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func clip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}
