package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

type refsChat struct {
	t      *testing.T
	d      *Daemon
	lineID string
	post   func(body string)
	mu     sync.Mutex
	sent   []map[string]any
	next   int
	refuse bool
}

func newRefsChat(t *testing.T) *refsChat {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.WhatsAppLine{}, &models.WhatsAppThread{}, &models.WhatsAppSeen{}, &models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	c := &refsChat{t: t, d: d}
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"display_phone_number":"+33 1 70 00 00 02","verified_name":"Maison"}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.mu.Lock()
		if c.refuse && body["type"] == "interactive" {
			c.mu.Unlock()
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":{"message":"interactive not allowed"}}`)
			return
		}
		c.sent = append(c.sent, body)
		c.next++
		n := c.next
		c.mu.Unlock()
		_, _ = io.WriteString(w, `{"messages":[{"id":"wamid.out`+string(rune('0'+n))+`"}]}`)
	}))
	t.Cleanup(meta.Close)
	t.Setenv("WHATSAPP_API_BASE", meta.URL)
	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Post("/api/whatsapp/lines", d.createWhatsAppLine)
	})
	h.mux.Post("/api/public/whatsapp/{line_id}", d.whatsappInbound)
	code, out := h.do(t, "POST", "/api/whatsapp/lines", "alice", map[string]any{"phone_number_id": "PN1", "access_token": "EAAtoken", "app_secret": "s3cret", "identity": "@sarah"})
	if code != 201 {
		t.Fatalf("line: %d %v", code, out)
	}
	c.lineID = out["id"].(string)
	c.post = func(body string) {
		mac := hmac.New(sha256.New, []byte("s3cret"))
		mac.Write([]byte(body))
		req := httptest.NewRequest("POST", "/api/public/whatsapp/"+c.lineID, strings.NewReader(body))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("webhook: %d", rec.Code)
		}
	}
	return c
}

func (c *refsChat) customerWrites(id, text, quoted string) {
	ctx := ""
	if quoted != "" {
		ctx = `,"context":{"from":"33612345678","id":"` + quoted + `"}`
	}
	c.post(`{"entry":[{"changes":[{"value":{"metadata":{"phone_number_id":"PN1"},"contacts":[{"wa_id":"33612345678","profile":{"name":"Léa"}}],"messages":[{"id":"` + id + `","from":"33612345678","type":"text","text":{"body":"` + text + `"}` + ctx + `}]}}]}]}`)
}

func (c *refsChat) session() string {
	var th models.WhatsAppThread
	for i := 0; i < 300; i++ {
		if c.d.gdb.Where("line_id = ?", c.lineID).Limit(1).Find(&th); th.ID != "" {
			return th.SessionID
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatal("no conversation")
	return ""
}

func (c *refsChat) messages(min int) []sessionstore.Message {
	sid := c.session()
	for i := 0; i < 300; i++ {
		if st, _ := c.d.sessionStore.State(sid); st != nil {
			st.RLock()
			out := append([]sessionstore.Message(nil), st.Messages...)
			st.RUnlock()
			if len(out) >= min {
				return out
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatalf("the session never got %d messages", min)
	return nil
}

func (c *refsChat) agentSays(text string) {
	ctxA, cancel := appendCtx(context.Background())
	defer cancel()
	if _, err := c.d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: c.session(), AppID: "chat", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "assistant", Content: text}}); err != nil {
		c.t.Fatal(err)
	}
	c.d.whatsappReplyAfterTurn(context.Background(), c.session())
}

func (c *refsChat) lastSent() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sent) == 0 {
		c.t.Fatal("nothing was sent")
	}
	return c.sent[len(c.sent)-1]
}

func (c *refsChat) notesWith(want string) string {
	notes := ""
	for i := 0; i < 300; i++ {
		if notes = notesOf(c.messages(1)); strings.Contains(notes, want) {
			return notes
		}
		time.Sleep(10 * time.Millisecond)
	}
	return notes
}

func notesOf(msgs []sessionstore.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		if m.Role == "user" && m.Internal {
			b.WriteString(m.Content + "\n")
		}
	}
	return b.String()
}

func TestChannelRefs_SwitchedOffNothingChanges(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_REFS", "")
	c := newRefsChat(t)
	c.customerWrites("wamid.in1", "Bonjour", "")
	msgs := c.messages(1)
	c.customerWrites("wamid.in2", "Et en taille M ?", "wamid.in1")
	msgs = c.messages(2)
	if notes := notesOf(msgs); strings.Contains(notes, "[#") {
		t.Fatalf("no number is added when the switch is off: %q", notes)
	}
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(m.Content, "#") {
			t.Fatalf("the customer's words reach the agent untouched: %q", m.Content)
		}
	}
	c.agentSays("Oui, nous l'avons en M.")
	if got := c.lastSent(); got["context"] != nil || fmtAny(got["text"]) != fmtAny(map[string]any{"preview_url": true, "body": "Oui, nous l'avons en M."}) {
		t.Fatalf("the reply goes out exactly as before: %v", got)
	}
	if brief, _ := c.d.channelBriefingForSession(c.session()); strings.Contains(brief, "MESSAGE NUMBERS") {
		t.Fatal("the agent gets no new rule when the switch is off")
	}
	time.Sleep(chanRefsFlushIn + 300*time.Millisecond)
	if _, err := os.Stat(c.d.chanRefsPath(c.session())); err == nil {
		t.Fatal("no file is written when the switch is off")
	}
}

func TestChannelRefs_TheAgentKnowsWhatTheCustomerQuotesAndCanQuoteBack(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_REFS", "on")
	c := newRefsChat(t)
	c.customerWrites("wamid.in1", "Vous avez des robes ?", "")
	c.notesWith("[#")
	msgs := c.messages(2)
	var first uint64
	for _, m := range msgs {
		if m.Role == "user" && m.Content == "Vous avez des robes ?" {
			first = m.Seq
		}
	}
	if first == 0 || !strings.Contains(notesOf(msgs), "[#"+seqStr(first)+"]") {
		t.Fatalf("each customer message gets its number in a note the customer never sees: %q", notesOf(msgs))
	}
	if brief, ok := c.d.channelBriefingForSession(c.session()); !ok || !strings.Contains(brief, "MESSAGE NUMBERS") || !strings.Contains(brief, "ONE CUSTOMER") {
		t.Fatalf("the agent learns the rule and keeps its customer context: %q", brief)
	}

	c.agentSays("Oui, la robe wax rouge à 15 000 F.")
	c.customerWrites("wamid.in2", "Elle existe en M ?", "wamid.out1")
	if notes := c.notesWith("replying to your"); !strings.Contains(notes, `replying to your message: "Oui, la robe wax rouge à 15 000 F."`) {
		t.Fatalf("a quote of the agent's own message tells it what was quoted: %q", notes)
	}

	c.customerWrites("wamid.in3", "Et le prix ?", "wamid.in1")
	if notes := c.notesWith("their own"); !strings.Contains(notes, "replying to their own message #"+seqStr(first)+`: "Vous avez des robes ?"`) {
		t.Fatalf("a quote of the customer's own message names it: %q", notes)
	}

	c.agentSays("↩#" + seqStr(first) + " Nous avons trois robes en ce moment.")
	got := c.lastSent()
	if fmtAny(got["context"]) != fmtAny(map[string]any{"message_id": "wamid.in1"}) {
		t.Fatalf("the agent's reply quotes the customer's message with WhatsApp's own id: %v", got)
	}
	if body := fmtAny(got["text"]); strings.Contains(body, "↩") || strings.Contains(body, "#") || !strings.Contains(body, "Nous avons trois robes") {
		t.Fatalf("the marker never reaches the customer: %v", body)
	}

	c.agentSays("↩#999999 Merci à vous.")
	got = c.lastSent()
	if got["context"] != nil || !strings.Contains(fmtAny(got["text"]), "Merci à vous.") || strings.Contains(fmtAny(got["text"]), "↩") {
		t.Fatalf("an unknown number sends the message plainly, never fails it: %v", got)
	}

	c.customerWrites("wamid.in4", "Ok", "wamid.unknown")
	if notes := c.notesWith("replying to an earlier message"); !strings.Contains(notes, "replying to an earlier message") {
		t.Fatalf("a quote of a message nobody recorded is still flagged: %q", notes)
	}
}

func TestChannelRefs_NumbersAreKeptOnDiskBesideTheSessionAndNeverCollide(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_REFS", "on")
	c := newRefsChat(t)
	for i, text := range []string{"Un", "Deux", "Trois"} {
		c.customerWrites("wamid.n"+seqStr(uint64(i)), text, "")
		c.messages(2 * (i + 1))
	}
	sid := c.session()
	path := c.d.chanRefsPath(sid)
	if filepath.Dir(path) != c.d.sessionPaths.SessionDir(sid) {
		t.Fatalf("the file lives in the session's own folder: %s", path)
	}
	var raw []byte
	for i := 0; i < 100; i++ {
		if raw, _ = os.ReadFile(path); len(raw) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var refs []chanRef
	if json.Unmarshal(raw, &refs) != nil || len(refs) != 3 {
		t.Fatalf("every message is saved: %s", raw)
	}
	seen := map[uint64]bool{}
	for _, r := range refs {
		if r.N == 0 || seen[r.N] || !strings.HasPrefix(r.ID, "wa:wamid.n") {
			t.Fatalf("each message has its own number and its WhatsApp id: %+v", refs)
		}
		seen[r.N] = true
	}
	chanRefBooks.Delete(sid)
	if r, ok := c.d.chanRefFind(sid, func(r chanRef) bool { return r.ID == "wa:wamid.n1" }); !ok || r.Sum != "Deux" {
		t.Fatalf("after a restart the numbers come back from the session's folder: %+v %v", r, ok)
	}
	c.customerWrites("wamid.n1", "Deux", "")
	if r, _ := c.d.chanRefFind(sid, func(r chanRef) bool { return r.ID == "wa:wamid.n1" }); !seen[r.N] {
		t.Fatal("a message Meta sends twice keeps its first number")
	}
}

func TestChannelRefs_ADiskThatCannotBeWrittenNeverStopsAMessage(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_REFS", "on")
	c := newRefsChat(t)
	c.customerWrites("wamid.d1", "Bonjour", "")
	c.messages(2)
	dir := c.d.sessionPaths.SessionDir(c.session())
	if err := os.WriteFile(filepath.Join(dir, chanRefsFilename+".blocked"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	c.agentSays("Bonjour Léa, que puis-je pour vous ?")
	if !strings.Contains(fmtAny(c.lastSent()["text"]), "que puis-je pour vous") {
		t.Fatal("the reply goes out even when its number cannot be saved")
	}
	c.d.chanRefsFlush(c.session(), c.d.chanRefBook(c.session()))
}

func seqStr(n uint64) string { return strconv.FormatUint(n, 10) }

func TestChannelRefs_TheOwnerNeverSeesNumbersOrMarkers(t *testing.T) {
	if got := withoutRefNotes("[#12]\n[the customer tapped a product]\n[#13 · replying to your message: \"Robe\"]"); got != "[the customer tapped a product]" {
		t.Fatalf("only the number notes leave the owner's view: %q", got)
	}
	if got := withoutRefNotes("[the customer sent a photo]"); got != "[the customer sent a photo]" {
		t.Fatalf("other notes stay as they were: %q", got)
	}
	if got := chanRefsVisible("↩#12 Oui, en M aussi."); got != "Oui, en M aussi." {
		t.Fatalf("the reply marker is hidden: %q", got)
	}
	if got := chanRefsVisible("Article #12 à 5 000 F"); got != "Article #12 à 5 000 F" {
		t.Fatalf("a plain number in a reply is never touched: %q", got)
	}
}
