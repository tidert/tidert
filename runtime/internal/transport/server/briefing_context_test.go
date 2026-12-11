package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/identity"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestDirectBriefing_KeepsTheSessionsOwnContext(t *testing.T) {
	h := newIdentitiesHarness(t)
	if code, out := h.do(t, "POST", "/api/identities", "alice", map[string]any{"handle": "sarah", "name": "Sarah", "title": "Chargée de relation client", "app_id": "chat"}); code != http.StatusCreated {
		t.Fatalf("recruit: %d %v", code, out)
	}
	_, sess := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{"context": "Answer the phone for Boulangerie Martin. Speak French."})
	sid, _ := sess["session_id"].(string)
	if sid == "" {
		t.Fatalf("session: %v", sess)
	}
	if err := h.daemon.bindSessionIdentity(context.Background(), sid, "chat", "alice", "sarah", true); err != nil {
		t.Fatal(err)
	}
	got, ok := h.daemon.channelBriefingForSession(sid)
	if !ok {
		t.Fatal("a session bound to an identity gets its briefing")
	}
	if !strings.Contains(got, "You are Sarah (@sarah)") {
		t.Fatalf("the persona is there: %s", got)
	}
	if !strings.Contains(got, "Answer the phone for Boulangerie Martin. Speak French.") {
		t.Fatalf("the context the session was opened with is kept, not replaced by the persona: %s", got)
	}
}

func TestIdentityVars_TheMissionAndTheCompanyReachTheAgent(t *testing.T) {
	h := newIdentitiesHarness(t)
	if err := h.daemon.gdb.AutoMigrate(&models.VoiceCall{}); err != nil {
		t.Fatal(err)
	}
	code, out := h.do(t, "POST", "/api/identities", "alice", map[string]any{"handle": "sarah", "name": "Sarah", "title": "Standardiste", "app_id": "chat"})
	if code != http.StatusCreated {
		t.Fatalf("recruit: %d %v", code, out)
	}
	id, _ := out["id"].(string)
	if id == "" {
		id, _ = out["identity"].(map[string]any)["id"].(string)
	}
	mission := "Accueillir chaque appel, prendre les commandes de gâteaux et fixer les retraits."
	if code, out := h.do(t, "PATCH", "/api/identities/"+id, "alice", map[string]any{"mission": mission}); code != http.StatusOK {
		t.Fatalf("set mission: %d %v", code, out)
	}
	if err := identity.New(h.daemon.gdb).SetCompanyAnswers(context.Background(), "alice", identity.UserScope("alice"), `{"company_name":{"label":"Nom","value":"Boulangerie Martin"}}`); err != nil {
		t.Fatal(err)
	}
	_, sess := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	sid, _ := sess["session_id"].(string)
	if err := h.daemon.bindSessionIdentity(context.Background(), sid, "chat", "alice", "sarah", true); err != nil {
		t.Fatal(err)
	}

	company, agent := h.daemon.identityVarsForSession(sid)
	if company["company_name"] != "Boulangerie Martin" || agent["name"] != "Sarah" || agent["mission"] != mission {
		t.Fatalf("variables: company=%v agent=%v", company, agent)
	}
	newMission := "Prendre les commandes de gâteaux, rien d'autre."
	if code, out := h.do(t, "PATCH", "/api/identities/"+id, "alice", map[string]any{"mission": newMission}); code != http.StatusOK {
		t.Fatalf("change mission: %d %v", code, out)
	}
	if _, agent := h.daemon.identityVarsForSession(sid); agent["mission"] != newMission {
		t.Fatalf("a changed mission is seen on the very next turn despite the cache: %v", agent["mission"])
	}
	if err := identity.New(h.daemon.gdb).SetCompanyAnswers(context.Background(), "alice", identity.UserScope("alice"), `{"company_name":{"label":"Nom","value":"Pâtisserie Martin"}}`); err != nil {
		t.Fatal(err)
	}
	if company, _ := h.daemon.identityVarsForSession(sid); company["company_name"] != "Pâtisserie Martin" {
		t.Fatalf("a changed company profile is seen on the very next turn: %v", company)
	}
	if err := identity.New(h.daemon.gdb).SetCompanyAnswers(context.Background(), "bob", identity.UserScope("bob"), `{"company_name":{"label":"Nom","value":"Garage Bob"}}`); err == nil {
		if company, _ := h.daemon.identityVarsForSession(sid); company["company_name"] != "Pâtisserie Martin" {
			t.Fatalf("another company's change does not touch this one: %v", company)
		}
	}
	if c, a := h.daemon.identityVarsForSession("no-such-session"); c != nil || a != nil {
		t.Fatalf("a session with no agent has no business variables: %v %v", c, a)
	}

	brief, _ := h.daemon.channelBriefingForSession(sid)
	if !strings.Contains(brief, "Your mission in this business") || !strings.Contains(brief, newMission) || !strings.Contains(brief, "Pâtisserie Martin") || !strings.Contains(brief, "talking one-to-one") {
		t.Fatalf("the mission set by the company leads the briefing: %s", brief)
	}

	if err := h.daemon.gdb.Create(&models.VoiceCall{ID: "call-1", LineID: "line-1", UserID: "alice", AppID: "chat", SessionID: sid, Status: "in_progress", StartedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	phone, _ := h.daemon.channelBriefingForSession(sid)
	if !strings.Contains(phone, "answering a phone call on behalf of the business") || strings.Contains(phone, "talking one-to-one") {
		t.Fatalf("on the phone the agent knows the caller is not its owner: %s", phone)
	}
}

func TestQuestionDefault_ReadsLikeAnAnswer(t *testing.T) {
	opts := []schema.JobOption{{Value: "warm", Label: "Chaleureux et proche"}, {Value: "linkedin", Label: "LinkedIn"}, {Value: "instagram", Label: "Instagram"}}
	for _, c := range []struct {
		q    schema.JobQuestion
		want string
	}{
		{schema.JobQuestion{Default: "warm", Options: opts}, "Chaleureux et proche"},
		{schema.JobQuestion{Default: []any{"linkedin", "instagram"}, Options: opts}, "LinkedIn, Instagram"},
		{schema.JobQuestion{Default: 3}, "3"},
		{schema.JobQuestion{Default: true}, "yes"},
		{schema.JobQuestion{}, ""},
	} {
		if got := questionDefault(c.q); got != c.want {
			t.Fatalf("%v: %q, want %q", c.q.Default, got, c.want)
		}
	}
}

func TestIdentityVars_ABusinessesPublicChatVisitorTalksToTheBusinessesOwnAgent(t *testing.T) {
	h := newIdentitiesHarness(t)
	if code, out := h.do(t, "POST", "/api/identities", "alice", map[string]any{"handle": "ava", "name": "Ava", "title": "Conseillère", "app_id": "chat"}); code != http.StatusCreated {
		t.Fatalf("recruit: %d %v", code, out)
	}
	if err := identity.New(h.daemon.gdb).SetCompanyAnswers(context.Background(), "alice", identity.UserScope("alice"), `{"company_name":{"label":"Nom","value":"Maquis Chez Awa"}}`); err != nil {
		t.Fatal(err)
	}
	start := func(user string) string {
		sid := "s-" + strings.ReplaceAll(user, ":", "-")
		ctxA, cancel := appendCtx(context.Background())
		defer cancel()
		if _, err := h.daemon.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: "chat", UserID: user, Meta: &sessionstore.MetaPayload{Title: "t"}}); err != nil {
			t.Fatal(err)
		}
		return sid
	}
	sid := start(embedUserPrefix + "visitor-1")
	if c, _ := h.daemon.identityVarsForSession(sid); c != nil {
		t.Fatalf("an unknown visitor gets no business: %v", c)
	}
	rememberEmbedUser(&embedUser{User: embedUserPrefix + "visitor-1", Owner: "alice", App: "chat", Key: "k1"})
	h.daemon.identityVars.Delete(sid)
	company, agent := h.daemon.identityVarsForSession(sid)
	if company["company_name"] != "Maquis Chez Awa" || agent["name"] != "Ava" || agent["audience"] != "customer" {
		t.Fatalf("the visitor talks to the business's own agent, as a customer: company=%v agent=%v", company, agent)
	}
	if agent["on_web"] != true {
		t.Fatalf("a visitor of the business's page sees products as cards from their links: %v", agent)
	}
	if ownerOf(embedUserPrefix+"visitor-1") != "alice" || ownerOf("alice") != "alice" {
		t.Fatal("the business's tools act on the owner's business for its visitors, and on nobody else's")
	}
	if err := identity.New(h.daemon.gdb).SetCompanyAnswers(context.Background(), "carol", identity.UserScope("carol"), `{"company_name":{"label":"Nom","value":"Maison Carol"}}`); err != nil {
		t.Fatal(err)
	}
	rememberEmbedUser(&embedUser{User: embedUserPrefix + "visitor-3", Owner: "carol", App: "chat", Key: "k3"})
	if company, agent := h.daemon.identityVarsForSession(start(embedUserPrefix + "visitor-3")); company["company_name"] != "Maison Carol" || agent["audience"] != "customer" {
		t.Fatalf("a business whose agent has no named identity still gives its sheet to its visitors: %v %v", company, agent)
	}
	rememberEmbedUser(&embedUser{User: embedUserPrefix + "visitor-2", Owner: "alice", App: "other-app", Key: "k2"})
	if c, _ := h.daemon.identityVarsForSession(start(embedUserPrefix + "visitor-2")); c != nil {
		t.Fatalf("a visitor of another agent never gets this business: %v", c)
	}
}

func TestIdentityVars_ACustomerOnWhatsAppOrMessengerTalksToTheBusinessesOwnAgentToo(t *testing.T) {
	h := newIdentitiesHarness(t)
	if code, out := h.do(t, "POST", "/api/identities", "alice", map[string]any{"handle": "mia", "name": "Mia", "title": "Conseillère", "app_id": "chat"}); code != http.StatusCreated {
		t.Fatalf("recruit: %d %v", code, out)
	}
	if err := identity.New(h.daemon.gdb).SetCompanyAnswers(context.Background(), "alice", identity.UserScope("alice"), `{"company_name":{"label":"Nom","value":"Diallo Pizza"}}`); err != nil {
		t.Fatal(err)
	}
	if err := h.daemon.gdb.AutoMigrate(&models.Customer{}); err != nil {
		t.Fatal(err)
	}
	sid, err := h.daemon.customerSession(context.Background(), "alice", "chat", "", "+2250707070707", "Joseph", "+2250707070707", "messenger", "")
	if err != nil {
		t.Fatal(err)
	}
	company, agent := h.daemon.identityVarsForSession(sid)
	if company["company_name"] != "Diallo Pizza" || agent["name"] != "Mia" || agent["audience"] != "customer" {
		t.Fatalf("a customer of a page or line bound to no agent still meets the business's own agent, who knows the business: company=%v agent=%v", company, agent)
	}
	if agent["on_web"] != nil {
		t.Fatalf("on Messenger or WhatsApp a link shows nothing: the agent shows products with their photos: %v", agent)
	}
	ctxA, cancel := appendCtx(context.Background())
	defer cancel()
	if _, err := h.daemon.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: "own-chat", AppID: "chat", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: "t"}}); err != nil {
		t.Fatal(err)
	}
	if _, agent := h.daemon.identityVarsForSession("own-chat"); agent["audience"] == "customer" {
		t.Fatal("the owner's own chat is never taken for a customer")
	}
}
