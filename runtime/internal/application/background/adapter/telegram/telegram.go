package telegram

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
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
)

const defaultAPIBase = "https://api.telegram.org"

// Telegram can deliver files (photos/documents) back to the chat.
var _ adapter.FileSender = (*Adapter)(nil)

const firstArmFreshWindow = 90 * time.Second

type Provider struct {
	AppID     string
	Name      string
	Token     string
	CursorKey string
	Interval  time.Duration
	APIBase   string
}

type CursorStore interface {
	Cursor(ctx context.Context, key string) string
	SetCursor(ctx context.Context, key, value string) error
}

type Adapter struct {
	mu     sync.RWMutex
	byName map[string]Provider
	order  []Provider
	armed  map[string]context.CancelFunc
	ctx    context.Context
	sink   adapter.Sink

	cursors CursorStore
	hc      *http.Client
	log     *slog.Logger

	// One poll loop per bot token: Telegram answers 409 "terminated by other
	// getUpdates" when two loops poll the same token, so if two tenants configure
	// the same bot we keep only the first and skip the rest. tokenOwner maps a
	// token to the provider that holds it; nameToken maps a provider name to its
	// current token (to release it on re-arm/disarm). Guarded by mu.
	tokenOwner map[string]string
	nameToken  map[string]string

	pmu     sync.Mutex
	prompts map[string]*pendingPrompt
}

type pendingPrompt struct {
	options []adapter.PromptOption
	result  chan promptHit
}

type promptHit struct {
	optionIdx int
	userID    string
}

func New(providers []Provider, cursors CursorStore, log *slog.Logger) *Adapter {
	if log == nil {
		log = slog.Default()
	}
	a := &Adapter{
		byName:     map[string]Provider{},
		armed:      map[string]context.CancelFunc{},
		cursors:    cursors,
		hc:         &http.Client{Timeout: 60 * time.Second},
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
		if p.Interval <= 0 {
			p.Interval = time.Second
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
// "{{env.x}}" placeholder - arming either would spawn a poll loop that can only
// ever 404.
func validBotToken(t string) bool {
	t = strings.TrimSpace(t)
	return t != "" && !strings.Contains(t, "{{")
}

// claimToken validates p.Token and enforces one poll loop per bot token. It
// returns false (logging why) when the provider must NOT be armed: a missing/
// unresolved token, or a token already polled by a different provider. The caller
// must hold a.mu (New runs before any goroutine, so it is safe there too).
func (a *Adapter) claimToken(p Provider) bool {
	if !validBotToken(p.Token) {
		a.log.Warn("background: telegram provider not armed (missing/unresolved token)", "provider", p.Name)
		return false
	}
	if owner, ok := a.tokenOwner[p.Token]; ok && owner != p.Name {
		a.log.Warn("background: telegram token already polled by another provider; skipping duplicate",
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

func (a *Adapter) Name() string { return "telegram" }

func (a *Adapter) Start(ctx context.Context, sink adapter.Sink) error {
	a.mu.Lock()
	a.ctx, a.sink = ctx, sink
	for _, p := range a.order {
		if _, ok := a.armed[p.Name]; !ok {
			pctx, cancel := context.WithCancel(ctx)
			a.armed[p.Name] = cancel
			safego.Go("telegram.loop", func() { a.loop(pctx, p, sink) })
		}
	}
	a.mu.Unlock()
	<-ctx.Done()
	return nil
}

func (a *Adapter) Arm(p Provider) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("telegram: provider has no name")
	}
	if p.APIBase == "" {
		p.APIBase = defaultAPIBase
	}
	if p.Interval <= 0 {
		p.Interval = time.Second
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
		// Re-arming a provider that's already running must restart its poll
		// loop, not just update the config map: loop/pollOnce take Provider
		// by value, captured once at the original `go a.loop(...)` call, so
		// a fixed token/interval saved after that point was silently never
		// picked up - the old goroutine just kept polling forever with
		// whatever was current when it first spawned (e.g. an invalid
		// placeholder token, 404ing every second with no way to recover
		// short of a full process restart).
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
		safego.Go("telegram.loop", func() { a.loop(pctx, p, sink) })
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

// maxPollBackoff caps how far a failing provider backs off. A dead or invalid
// bot token (404/401) would otherwise re-poll every Interval forever, hammering
// Telegram and flooding the journal (~2 req/s each). We climb exponentially on
// failure, jump straight to the ceiling on a permanent auth error, and reset on
// the first success.
const maxPollBackoff = 5 * time.Minute

func (a *Adapter) loop(ctx context.Context, p Provider, sink adapter.Sink) {
	base := p.Interval
	if base <= 0 {
		base = time.Second
	}
	backoff := base
	fails := 0
	for {
		if ctx.Err() != nil {
			return
		}
		err := a.pollOnce(ctx, p, sink)
		wait := base
		if err != nil {
			fails++
			if permanentErr(err) {
				backoff = maxPollBackoff
			} else {
				backoff *= 2
				if backoff > maxPollBackoff {
					backoff = maxPollBackoff
				}
			}
			wait = backoff
			// Log once per failure streak, then stay quiet until recovery so a
			// dead token can never flood the log.
			if fails == 1 {
				a.log.Warn("background: telegram getUpdates failing; backing off",
					"provider", p.Name, "err", err.Error(), "backoff", backoff.String())
			}
		} else {
			if fails > 0 {
				a.log.Info("background: telegram poll recovered", "provider", p.Name, "after_failures", fails)
			}
			fails = 0
			backoff = base
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// permanentErr reports whether an error can never succeed on retry with the same
// config - an invalid/deleted bot token (Telegram answers 401 or 404). Such a
// provider backs off to the ceiling instead of retrying at the normal cadence.
func permanentErr(err error) bool {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.status == http.StatusUnauthorized || ae.status == http.StatusNotFound
	}
	return false
}

func (a *Adapter) pollOnce(ctx context.Context, p Provider, sink adapter.Sink) (err error) {
	defer safego.RecoverErr("telegram.pollOnce", &err)
	offset := 0
	cur := a.cursors.Cursor(ctx, p.CursorKey)
	firstArm := cur == ""
	if !firstArm {
		offset, _ = strconv.Atoi(cur)
	}
	updates, err := a.getUpdates(ctx, p, offset)
	if err != nil {
		return err
	}
	if len(updates) > 0 {
		a.log.Info("background: telegram poll", "provider", p.Name, "updates", len(updates), "first_arm", firstArm, "offset", offset)
	}
	maxID := offset - 1
	for _, u := range updates {
		if u.UpdateID > maxID {
			maxID = u.UpdateID
		}
		if u.CallbackQuery != nil {
			a.onCallback(ctx, p, u.CallbackQuery)
			continue
		}
		if u.Message.Chat.ID == 0 {
			continue
		}
		if firstArm && !recent(u.Message.Date) {
			a.log.Info("background: telegram skip backlog", "provider", p.Name, "update", u.UpdateID, "date", u.Message.Date)
			continue
		}
		chat := strconv.FormatInt(u.Message.Chat.ID, 10)
		a.log.Info("background: telegram intake", "provider", p.Name, "update", u.UpdateID, "chat", chat, "text", truncate(u.Message.Text, 40))
		if err := sink(ctx, adapter.Event{
			AppID:    p.AppID,
			Provider: p.Name,
			Adapter:  "telegram",
			DedupKey: p.Name + ":" + strconv.Itoa(u.UpdateID),
			Source:   chat,
			Message:  u.Message.Text,
			Payload:  u.raw,
			ReplyRef: map[string]any{"chat_id": chat, "provider": p.Name},
		}); err != nil {
			a.log.Warn("background: telegram intake failed", "provider", p.Name, "err", err.Error())
		}
	}
	if maxID >= offset {
		_ = a.cursors.SetCursor(ctx, p.CursorKey, strconv.Itoa(maxID+1))
	}
	return nil
}

const maxMessageChars = 4096

func (a *Adapter) Send(ctx context.Context, replyRef map[string]any, text string) error {
	name, _ := replyRef["provider"].(string)
	a.mu.RLock()
	p, ok := a.byName[name]
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("telegram: no provider %q for reply", name)
	}
	chat, _ := replyRef["chat_id"].(string)
	if chat == "" {
		return fmt.Errorf("telegram: no chat_id in reply handle")
	}
	for _, chunk := range chunkText(text, maxMessageChars) {
		// Converted per chunk, after splitting - never before: converting
		// the whole reply first and then chunking the HTML risks cutting a
		// chunk in the middle of a tag, which Telegram rejects outright.
		// Splitting the raw Markdown first means a formatting span that
		// straddles a chunk boundary just fails to match (its closing
		// delimiter is in the other chunk) and passes through as literal
		// characters - a minor cosmetic miss, never a broken send.
		if err := a.sendOne(ctx, p, chat, toTelegramHTML(chunk), "HTML"); err != nil {
			// Telegram fails the ENTIRE send on any HTML it can't parse -
			// an edge case this converter didn't anticipate must still
			// reach the user, just unformatted, rather than silently
			// vanish. Same reliability guarantee the adapter had before
			// this file existed, formatting is additive on top of it.
			if err2 := a.sendOne(ctx, p, chat, chunk, ""); err2 != nil {
				return err2
			}
		}
	}
	return nil
}

// SendFile delivers a file to the chat as a photo (images) or a document
// (everything else), via Telegram's multipart upload. Additive: satisfies the
// optional adapter.FileSender capability; the text Send path is untouched.
func (a *Adapter) SendFile(ctx context.Context, replyRef map[string]any, f adapter.OutboundFile) error {
	name, _ := replyRef["provider"].(string)
	a.mu.RLock()
	p, ok := a.byName[name]
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("telegram: no provider %q for file send", name)
	}
	chat, _ := replyRef["chat_id"].(string)
	if chat == "" {
		return fmt.Errorf("telegram: no chat_id in reply handle")
	}
	filename := strings.TrimSpace(f.Filename)
	if filename == "" {
		filename = "file"
	}
	// Photos render inline in the chat; anything else goes as a document so it
	// arrives intact (Telegram re-encodes/limits photos).
	method, field := "sendDocument", "document"
	if strings.HasPrefix(strings.ToLower(f.ContentType), "image/") && !strings.Contains(strings.ToLower(f.ContentType), "svg") {
		method, field = "sendPhoto", "photo"
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("chat_id", chat)
	if capt := strings.TrimSpace(f.Caption); capt != "" {
		_ = mw.WriteField("caption", truncate(capt, 1024))
	}
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		return err
	}
	if _, err := fw.Write(f.Data); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}

	endpoint := p.APIBase + "/bot" + url.PathEscape(p.Token) + "/" + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: %s: %s", method, redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		// A photo can be rejected (too large, unsupported dimensions) where a
		// document succeeds — retry once as a document before giving up.
		if method == "sendPhoto" {
			return a.SendFile(ctx, replyRef, adapter.OutboundFile{
				Filename: filename, ContentType: "application/octet-stream", Data: f.Data, Caption: f.Caption,
			})
		}
		return fmt.Errorf("telegram: %s %d: %s", method, resp.StatusCode, raw)
	}
	return nil
}

func (a *Adapter) sendOne(ctx context.Context, p Provider, chat, text, parseMode string) error {
	payload := map[string]any{"chat_id": chat, "text": text}
	if parseMode != "" {
		payload["parse_mode"] = parseMode
	}
	body, _ := json.Marshal(payload)
	endpoint := p.APIBase + "/bot" + url.PathEscape(p.Token) + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: sendMessage: %s", redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("telegram: sendMessage %d: %s", resp.StatusCode, raw)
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

func (a *Adapter) Typing(ctx context.Context, replyRef map[string]any) error {
	name, _ := replyRef["provider"].(string)
	a.mu.RLock()
	p, ok := a.byName[name]
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("telegram: no provider %q for typing", name)
	}
	chat, _ := replyRef["chat_id"].(string)
	if chat == "" {
		return fmt.Errorf("telegram: no chat_id in reply handle")
	}
	body, _ := json.Marshal(map[string]any{"chat_id": chat, "action": "typing"})
	endpoint := p.APIBase + "/bot" + url.PathEscape(p.Token) + "/sendChatAction"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: sendChatAction: %s", redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<14))
	return nil
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func redact(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "***")
}

func (a *Adapter) Prompt(ctx context.Context, req adapter.PromptRequest) (adapter.PromptResponse, error) {
	name, _ := req.ReplyRef["provider"].(string)
	a.mu.RLock()
	p, ok := a.byName[name]
	a.mu.RUnlock()
	if !ok {
		return adapter.PromptResponse{}, fmt.Errorf("telegram: no provider %q for prompt", name)
	}
	chat, _ := req.ReplyRef["chat_id"].(string)
	if chat == "" {
		return adapter.PromptResponse{}, fmt.Errorf("telegram: no chat_id for prompt")
	}
	if len(req.Options) == 0 {
		return adapter.PromptResponse{}, fmt.Errorf("telegram: free-text prompt unsupported")
	}
	nonce, err := newNonce()
	if err != nil {
		return adapter.PromptResponse{}, err
	}
	pp := &pendingPrompt{options: req.Options, result: make(chan promptHit, 1)}
	a.pmu.Lock()
	a.prompts[nonce] = pp
	a.pmu.Unlock()
	defer func() {
		a.pmu.Lock()
		delete(a.prompts, nonce)
		a.pmu.Unlock()
	}()

	msgID, err := a.postPrompt(ctx, p, chat, promptText(req), nonce, req.Options)
	if err != nil {
		return adapter.PromptResponse{}, err
	}

	select {
	case hit := <-pp.result:
		if hit.optionIdx >= 0 && hit.optionIdx < len(req.Options) {
			return adapter.PromptResponse{OptionID: req.Options[hit.optionIdx].ID, UserID: hit.userID}, nil
		}
		return adapter.PromptResponse{UserID: hit.userID}, nil
	case <-ctx.Done():
		a.expirePrompt(p, chat, msgID)
		return adapter.PromptResponse{}, ctx.Err()
	}
}

func (a *Adapter) postPrompt(ctx context.Context, p Provider, chat, text, nonce string, opts []adapter.PromptOption) (int, error) {
	out, err := a.callJSON(ctx, p, "sendMessage", map[string]any{
		"chat_id":      chat,
		"text":         text,
		"reply_markup": map[string]any{"inline_keyboard": keyboard(nonce, opts)},
	})
	if err != nil {
		return 0, err
	}
	var r struct {
		Result struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	_ = json.Unmarshal(out, &r)
	return r.Result.MessageID, nil
}

func keyboard(nonce string, opts []adapter.PromptOption) [][]map[string]any {
	var rows [][]map[string]any
	var row []map[string]any
	for i, o := range opts {
		row = append(row, map[string]any{
			"text":          truncate(o.Label, 60),
			"callback_data": "a:" + nonce + ":" + strconv.Itoa(i),
		})
		if len(row) == 3 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

func (a *Adapter) onCallback(ctx context.Context, p Provider, cb *callbackQuery) {
	_, _ = a.callJSON(ctx, p, "answerCallbackQuery", map[string]any{"callback_query_id": cb.ID})
	nonce, rest, ok := parseCB(cb.Data)
	if !ok {
		return
	}
	idx, err := strconv.Atoi(rest)
	if err != nil {
		return
	}
	userID := strconv.FormatInt(cb.From.ID, 10)
	pp := a.takeHit(nonce, promptHit{optionIdx: idx, userID: userID})
	verdict := "⏰ Expiré"
	if pp != nil && idx >= 0 && idx < len(pp.options) {
		verdict = pp.options[idx].Label + " — " + userID
	}
	a.editPrompt(ctx, p, cb.Message.Chat.ID, cb.Message.MessageID, verdict)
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

func (a *Adapter) editPrompt(ctx context.Context, p Provider, chatID int64, msgID int, text string) {
	a.callJSON(ctx, p, "editMessageText", map[string]any{
		"chat_id":      chatID,
		"message_id":   msgID,
		"text":         text,
		"reply_markup": map[string]any{"inline_keyboard": [][]any{}},
	})
}

func (a *Adapter) expirePrompt(p Provider, chat string, msgID int) {
	if msgID == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	chatID, _ := strconv.ParseInt(chat, 10, 64)
	a.editPrompt(ctx, p, chatID, msgID, "⏰ Demande expirée.")
}

func (a *Adapter) callJSON(ctx context.Context, p Provider, method string, body map[string]any) ([]byte, error) {
	raw, _ := json.Marshal(body)
	endpoint := p.APIBase + "/bot" + url.PathEscape(p.Token) + "/" + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("telegram: %s: %s", method, redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("telegram: %s %d: %s", method, resp.StatusCode, out)
	}
	return out, nil
}

func promptText(req adapter.PromptRequest) string {
	t := req.Title
	if req.Body != "" {
		if t != "" {
			t += "\n"
		}
		t += req.Body
	}
	if t == "" {
		t = "Décision requise."
	}
	return truncate(t, 4000)
}

func parseCB(s string) (nonce, rest string, ok bool) {
	parts := strings.SplitN(s, ":", 3)
	if len(parts) != 3 || parts[0] != "a" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

func newNonce() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

var _ adapter.Prompter = (*Adapter)(nil)

type update struct {
	UpdateID int `json:"update_id"`
	Message  struct {
		MessageID int    `json:"message_id"`
		Text      string `json:"text"`
		Date      int64  `json:"date"`
		Chat      struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	} `json:"message"`
	CallbackQuery *callbackQuery `json:"callback_query"`
	raw           map[string]any
}

type callbackQuery struct {
	ID   string `json:"id"`
	Data string `json:"data"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Message struct {
		MessageID int `json:"message_id"`
		Chat      struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	} `json:"message"`
}

func recent(unixSecs int64) bool {
	return unixSecs > 0 && time.Since(time.Unix(unixSecs, 0)) <= firstArmFreshWindow
}

// apiError carries the HTTP status of a failed Telegram Bot API call so the
// poll loop can tell a permanent auth failure (401/404) from a transient one.
type apiError struct {
	status int
	body   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("telegram getUpdates %d: %s", e.status, e.body)
}

func (a *Adapter) getUpdates(ctx context.Context, p Provider, offset int) ([]update, error) {
	q := url.Values{}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	q.Set("timeout", "0")
	q.Set("limit", "100")
	endpoint := p.APIBase + "/bot" + url.PathEscape(p.Token) + "/getUpdates?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("getUpdates: %s", redact(err.Error(), p.Token))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, &apiError{status: resp.StatusCode, body: string(raw)}
	}
	var env struct {
		OK     bool              `json:"ok"`
		Result []json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if !env.OK {
		return nil, fmt.Errorf("telegram getUpdates: ok=false")
	}
	out := make([]update, 0, len(env.Result))
	for _, r := range env.Result {
		var u update
		if json.Unmarshal(r, &u) != nil {
			continue
		}
		_ = json.Unmarshal(r, &u.raw)
		out = append(out, u)
	}
	return out, nil
}
