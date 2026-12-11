package server

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/llm"
	"github.com/tidert/tidert/runtime/internal/platform/config"
)

type titleLLM struct {
	mu      sync.Mutex
	models  []string
	prompts []string
	fail    map[string]bool
	reply   string
}

func (f *titleLLM) Chat(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.models = append(f.models, req.Model)
	f.prompts = append(f.prompts, req.Messages[len(req.Messages)-1].Content)
	if f.fail[req.Model] {
		return nil, errors.New("model unavailable")
	}
	return &llm.ChatResponse{Content: f.reply}, nil
}

func (f *titleLLM) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.models...)
}

func seedExchange(t *testing.T, bus *sessionstore.Bus, sid, title, user, reply string) {
	t.Helper()
	ctx := context.Background()
	events := []sessionstore.Event{
		{Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: "app1", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: title}},
		{Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "app1", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "user", Content: user}},
		{Type: sessionstore.EventAssistantMessage, SessionID: sid, AppID: "app1", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "assistant", Content: reply}},
	}
	for _, ev := range events {
		if _, err := bus.AppendDurable(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
}

func titleOf(t *testing.T, bus *sessionstore.Bus, sid string) string {
	t.Helper()
	st, err := bus.State(sid)
	if err != nil {
		t.Fatal(err)
	}
	st.RLock()
	defer st.RUnlock()
	return st.Title
}

func runTitler(t *testing.T, d *Daemon, sid string) string {
	t.Helper()
	d.titleSessionAfterTurn(sid, "jwt")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, busy := sessionTitling.Load(sid); !busy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return titleOf(t, d.sessionStore, sid)
}

func titlerDaemon(bus *sessionstore.Bus, model chatLLM, titleModel string) *Daemon {
	cfg := &config.Config{}
	if titleModel != "" {
		cfg.Runtime.TitleProvider, cfg.Runtime.TitleModel = "openai", titleModel
	}
	return &Daemon{cfg: cfg, sessionStore: bus, compactor: newContextCompactor(bus, appsWithBrain(), model, discardLog()), logger: discardLog()}
}

func TestSessionTitle_WrittenOnceFromTheConversationModel(t *testing.T) {
	bus := newCompactorTestBus(t)
	model := &titleLLM{reply: "  \"Devis rénovation cuisine · M. Martin.\"\nextra line"}
	d := titlerDaemon(bus, model, "")
	seedExchange(t, bus, "s1", "", "Prépare un devis pour refaire la cuisine de M. Martin", "Voici le devis.")

	if got := runTitler(t, d, "s1"); got != "Devis rénovation cuisine · M. Martin" {
		t.Fatalf("title = %q", got)
	}
	if got := runTitler(t, d, "s1"); got != "Devis rénovation cuisine · M. Martin" || len(model.calls()) != 1 {
		t.Fatalf("a titled conversation must never be renamed nor cost another call, got %q after %d calls", got, len(model.calls()))
	}
}

func TestSessionTitle_UsesTheTitleModelThenFallsBackToTheConversationModel(t *testing.T) {
	bus := newCompactorTestBus(t)
	model := &titleLLM{reply: "Relance impayés septembre", fail: map[string]bool{"small-1": true}}
	d := titlerDaemon(bus, model, "small-1")
	seedExchange(t, bus, "s2", "", "Relance les clients qui n'ont pas payé en septembre", "C'est fait.")

	if got := runTitler(t, d, "s2"); got != "Relance impayés septembre" {
		t.Fatalf("title = %q", got)
	}
	if calls := model.calls(); len(calls) != 2 || calls[0] != "small-1" || calls[1] != "fake-1" {
		t.Fatalf("want the title model first then the conversation model, got %v", calls)
	}
}

func TestSessionTitle_OwnKeysNeverGoThroughTheTitleModel(t *testing.T) {
	d := &Daemon{cfg: &config.Config{}}
	d.cfg.Runtime.TitleProvider, d.cfg.Runtime.TitleModel = "openai", "small-1"
	conversation := schema.Brain{Provider: "anthropic", Model: "own-model"}
	if brains := d.titleBrains(conversation, true); len(brains) != 1 || brains[0].Model != "own-model" {
		t.Fatalf("a conversation on the user's own key must be titled with that key, got %v", brains)
	}
	if brains := d.titleBrains(conversation, false); len(brains) != 2 || brains[0].Model != "small-1" {
		t.Fatalf("title model must come first, got %v", brains)
	}
}

func TestSessionTitle_FirstMessageOnlyAfterRepeatedFailures(t *testing.T) {
	bus := newCompactorTestBus(t)
	d := titlerDaemon(bus, &titleLLM{fail: map[string]bool{"fake-1": true}}, "")
	seedExchange(t, bus, "s3", "", "Relance   les clients\nqui n'ont pas payé", "C'est fait.")

	if got := runTitler(t, d, "s3"); got != "" {
		t.Fatalf("one failure must leave room for a real title next turn, got %q", got)
	}
	if got := runTitler(t, d, "s3"); got != "Relance les clients qui n'ont pas payé" {
		t.Fatalf("title = %q, want the first message after repeated failures", got)
	}
}

func TestSessionTitle_NeverReplacesAnExistingTitle(t *testing.T) {
	bus := newCompactorTestBus(t)
	model := &titleLLM{reply: "Autre chose"}
	d := titlerDaemon(bus, model, "")
	seedExchange(t, bus, "s4", "Mon titre", "Bonjour", "Bonjour !")

	if got := runTitler(t, d, "s4"); got != "Mon titre" || len(model.calls()) != 0 {
		t.Fatalf("an existing title must stay and cost nothing, got %q after %d calls", got, len(model.calls()))
	}
}

func TestSessionTitlePrompt_CarriesWhatWasDoneWhereAndTheNeighbours(t *testing.T) {
	calls := map[string]*sessionstore.ToolCallState{
		"b": {Name: "send_email", StartedSeq: 5, Arguments: map[string]any{"to": "martin@example.com"}},
		"a": {Name: "write_file", StartedSeq: 3, Arguments: map[string]any{"path": "devis-martin.pdf"}},
		"c": {Name: "broken", StartedSeq: 4, Error: "boom"},
	}
	in := sessionTitleInput{firstUser: "Fais le devis", firstReply: "C'est prêt", actions: titleActions(calls)}
	prompt := sessionTitlePrompt(in, "Compta", []string{"Devis cuisine · Dupont"})
	for _, want := range []string{"Place: Compta", "write_file path=devis-martin.pdf", "send_email to=martin@example.com", "Devis cuisine · Dupont"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt is missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "broken") {
		t.Error("failed actions must not describe the conversation")
	}
	if strings.Index(prompt, "write_file") > strings.Index(prompt, "send_email") {
		t.Error("actions must keep the order they happened in")
	}
}

func TestCleanSessionTitle(t *testing.T) {
	cases := map[string]string{
		"# Titre : Plan marketing Q4":     "Plan marketing Q4",
		"**Recrutement d'un comptable**.": "Recrutement d'un comptable",
		"":                                "",
	}
	for in, want := range cases {
		if got := cleanSessionTitle(in); got != want {
			t.Errorf("cleanSessionTitle(%q) = %q, want %q", in, got, want)
		}
	}
	long := cleanSessionTitle(strings.Repeat("mot ", 40))
	if n := len([]rune(long)); n > sessionTitleRunes {
		t.Errorf("title must be cut at %d runes, got %d", sessionTitleRunes, n)
	}
}

func titlerDaemonWithTitles(bus *sessionstore.Bus, model chatLLM, titles *bool) *Daemon {
	d := titlerDaemon(bus, model, "")
	d.appMgr = &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{"app1": {Definition: &schema.AppDefinition{Runtime: &schema.RuntimeBlock{SessionTitles: titles}}}}}
	return d
}

func TestSessionTitle_AnAppThatTurnsTitlesOffCostsNoCallAndGetsNoTitle(t *testing.T) {
	bus := newCompactorTestBus(t)
	model := &titleLLM{reply: "Devis cuisine"}
	off := false
	d := titlerDaemonWithTitles(bus, model, &off)
	seedExchange(t, bus, "s1", "", "Prépare un devis pour la cuisine", "Voici le devis.")

	for range sessionTitleAttempts + 1 {
		if got := runTitler(t, d, "s1"); got != "" {
			t.Fatalf("titles are off for this app, got title %q", got)
		}
	}
	if calls := model.calls(); len(calls) != 0 {
		t.Fatalf("titles are off for this app, got %d model calls", len(calls))
	}
}

func TestSessionTitle_AnAppThatSaysNothingOrTurnsTitlesOnKeepsThem(t *testing.T) {
	on := true
	for name, titles := range map[string]*bool{"unset": nil, "on": &on} {
		t.Run(name, func(t *testing.T) {
			bus := newCompactorTestBus(t)
			model := &titleLLM{reply: "Devis cuisine"}
			d := titlerDaemonWithTitles(bus, model, titles)
			seedExchange(t, bus, "s1", "", "Prépare un devis pour la cuisine", "Voici le devis.")
			if got := runTitler(t, d, "s1"); got != "Devis cuisine" {
				t.Fatalf("title = %q", got)
			}
		})
	}
}

func TestSessionTitle_HonoursTheAppsMessageFilters(t *testing.T) {
	filters := &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{"app1": {Definition: &schema.AppDefinition{Runtime: &schema.RuntimeBlock{Middleware: []schema.MiddlewareEntry{
		{Name: "content_filter", Config: map[string]any{"block_patterns": []any{"(?i)credit card number"}}},
		{Name: "mask_secrets"},
	}}}}}}

	bus := newCompactorTestBus(t)
	model := &titleLLM{reply: "Carte"}
	d := titlerDaemon(bus, model, "")
	d.appMgr = filters
	seedExchange(t, bus, "s1", "", "Here is my credit card number 4242 4242", "I can't help with card numbers.")
	if got := runTitler(t, d, "s1"); got != "" || len(model.calls()) != 0 {
		t.Fatalf("a message the app blocks reached the title model: title %q after %d calls", got, len(model.calls()))
	}

	model2 := &titleLLM{reply: "Renommer le projet"}
	d2 := titlerDaemon(bus, model2, "")
	d2.appMgr = filters
	seedExchange(t, bus, "s2", "", "my password is hunter2, rename the project", "Done.")
	if got := runTitler(t, d2, "s2"); got == "" {
		t.Fatal("an allowed message must still get a title")
	}
	for _, p := range model2.prompts {
		if strings.Contains(p, "hunter2") {
			t.Fatalf("a secret mask_secrets hides reached the title model: %q", p)
		}
	}
}
