package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func appendMsg(t *testing.T, d *Daemon, sid, app string, typ sessionstore.EventType, role, content string, extra map[string]any) uint64 {
	t.Helper()
	seq, err := d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
		Type: typ, SessionID: sid, AppID: app, UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: role, Content: content, Extra: extra},
	})
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

func quoteDaemon(t *testing.T) *Daemon {
	t.Helper()
	d := newChannelConnectorDaemon(t, nil)
	if err := d.gdb.AutoMigrate(&models.MessageQuote{}, &models.SessionIdentity{}, &models.AgentIdentity{}, &models.TeamMember{}); err != nil {
		t.Fatal(err)
	}
	d.envelopeBuilder = sessionstore.NewEnvelopeBuilder("inst", nil)
	d.rt = newFakeRealtime()
	return d
}

func TestQuotes_OnlyTheOwnerCanQuoteAndTheTextComesFromTheDaemon(t *testing.T) {
	d := quoteDaemon(t)
	human := appendMsg(t, d, "chan-sess", "channel-x", sessionstore.EventUserMessage, "user", "Prépare le devis pour Acme, 3 jours de dev", nil)
	agent := appendMsg(t, d, "chan-sess", "channel-x", sessionstore.EventUserMessage, "user", "Je m'en occupe, livraison lundi",
		map[string]any{sessionstore.AgentAuthorExtraKey: &sessionstore.AgentAuthor{Type: "agent", Handle: "@jade", App: "chat"}})
	direct := appendMsg(t, d, "solo-sess", "fluxrt-code", sessionstore.EventAssistantMessage, "assistant", "Le bug vient de utils.py ligne 12", nil)

	got := d.resolveQuotes(context.Background(), "alice", []quoteRef{
		{AppID: "channel-x", SessionID: "chan-sess", Seq: human},
		{SessionID: "chan-sess", Seq: agent},
		{SessionID: "solo-sess", Seq: direct},
		{SessionID: "chan-sess", Seq: human},
		{SessionID: "chan-sess", Seq: 99999},
		{AppID: "wrong-app", SessionID: "chan-sess", Seq: agent},
	})
	if len(got) != 3 {
		t.Fatalf("three real, distinct, well-addressed quotes resolve, got %d: %+v", len(got), got)
	}
	if got[0].AuthorKind != "human" || !strings.Contains(got[0].Text, "devis pour Acme") {
		t.Fatalf("a human message is quoted with its real text, got %+v", got[0])
	}
	if got[1].AuthorKind != "agent" || got[1].Handle != "jade" {
		t.Fatalf("an agent's channel message keeps its author, got %+v", got[1])
	}
	if got[2].AuthorKind != "agent" || got[2].Source != "direct" || !strings.Contains(got[2].Text, "utils.py") {
		t.Fatalf("an agent's answer in a direct conversation can be quoted, got %+v", got[2])
	}
	if others := d.resolveQuotes(context.Background(), "bob", []quoteRef{{SessionID: "chan-sess", Seq: human}}); len(others) != 0 {
		t.Fatalf("nobody can quote a conversation that is not theirs, got %+v", others)
	}

	ctx := quotesContext(got)
	for _, want := range []string{"[Quoted message from the user", "devis pour Acme", "(@jade)", "Je m'en occupe", "[End of quote]"} {
		if !strings.Contains(ctx, want) {
			t.Fatalf("the agent's context carries %q, got:\n%s", want, ctx)
		}
	}
}

func TestQuotes_AnAgentReferenceBecomesAQuoteInTheChannel(t *testing.T) {
	d := quoteDaemon(t)
	asked := appendMsg(t, d, "chan-sess", "channel-x", sessionstore.EventUserMessage, "user", "Il faut un devis pour Acme", nil)
	appendMsg(t, d, "member-sess", "fluxrt-code", sessionstore.EventAssistantMessage, "assistant",
		"@jade tu peux reprendre ceci ? [m:"+itoa(asked)+"]", nil)
	for i := 0; i < 200; i++ {
		if _, _, _, ok := d.memberReplySince("member-sess", 0); ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	d.channelMirrorMemberReply(context.Background(), "member-sess")

	res, err := sessionstore.ReadJSONL(d.sessionPaths.EventsFile("chan-sess"), sessionstore.JSONLBestEffort, "")
	if err != nil {
		t.Fatal(err)
	}
	last := res.Events[len(res.Events)-1]
	if last.Message == nil || strings.Contains(last.Message.Content, "[m:") || !strings.Contains(last.Message.Content, "tu peux reprendre ceci") {
		t.Fatalf("the reference token is removed from the visible text, got %+v", last.Message)
	}
	qs := quotesFromExtra(last.Message.Extra)
	if len(qs) != 1 || !strings.Contains(qs[0].Text, "devis pour Acme") {
		t.Fatalf("the referenced message travels as a quote card, got %+v", qs)
	}
}

func TestQuotes_ADirectConversationKeepsTheQuotedContext(t *testing.T) {
	d := quoteDaemon(t)
	src := appendMsg(t, d, "chan-sess", "channel-x", sessionstore.EventUserMessage, "user", "Budget validé : 12 000 euros", nil)
	qs := d.resolveQuotes(context.Background(), "alice", []quoteRef{{SessionID: "chan-sess", Seq: src}})
	d.rememberQuotes(context.Background(), "solo-sess", "alice", qs)
	brief, ok := d.channelBriefingForSession("solo-sess")
	if !ok || !strings.Contains(brief, "Budget validé : 12 000 euros") {
		t.Fatalf("the agent of a direct conversation receives what the user quoted, got %v %q", ok, brief)
	}
	if _, ok := d.channelBriefingForSession("member-sess"); ok {
		t.Log("member sessions keep their own channel briefing")
	}
}

func itoa(n uint64) string {
	return strings.TrimSpace(strings.Replace(strings.Repeat(" ", 0)+formatUint(n), " ", "", -1))
}

func formatUint(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestQuotes_AnOldMemberHandleIsQuotedUnderTheAgentsRealName(t *testing.T) {
	d := quoteDaemon(t)
	if err := d.gdb.Create(&models.AgentIdentity{
		ID: "id-jade", OwnerScope: "user:alice", Handle: "jade", Name: "Jade", AppID: "chat", IsDefault: true, CreatedBy: "alice",
	}).Error; err != nil {
		t.Fatal(err)
	}
	seq := appendMsg(t, d, "chan-sess", "channel-x", sessionstore.EventUserMessage, "user", "Bienvenue dans le channel",
		map[string]any{sessionstore.AgentAuthorExtraKey: &sessionstore.AgentAuthor{Type: "agent", Handle: "@chat", App: "chat"}})
	got := d.resolveQuotes(context.Background(), "alice", []quoteRef{{SessionID: "chan-sess", Seq: seq}})
	if len(got) != 1 || got[0].Handle != "jade" || got[0].Name != "Jade" {
		t.Fatalf("a message signed with an old member handle is quoted as the agent's identity, got %+v", got)
	}
}

func TestQuotedTurnMessage_AStreamedReplyIsQuotedByItsFinalMessage(t *testing.T) {
	msg := func(seq uint64, typ sessionstore.EventType, corr, text string) sessionstore.Event {
		ev := sessionstore.Event{Seq: seq, Type: typ, CorrelationID: corr}
		if text != "" {
			ev.Message = &sessionstore.MessagePayload{Content: text}
		}
		return ev
	}
	events := []sessionstore.Event{
		msg(3, sessionstore.EventUserMessage, "", "question"),
		msg(4, sessionstore.EventTurnStarted, "c1", ""),
		msg(86, sessionstore.EventAssistantDelta, "c1", ""),
		msg(120, sessionstore.EventAssistantMessage, "c1", "brouillon"),
		msg(130, sessionstore.EventAssistantMessage, "c1", "réponse finale"),
		msg(131, sessionstore.EventAssistantMessage, "c2", "autre tour"),
	}
	for _, seq := range []uint64{86, 4} {
		got := quotedTurnMessage(events, seq)
		if len(got) != 1 || got[0].Message.Content != "réponse finale" {
			t.Fatalf("seq %d → %+v", seq, got)
		}
	}
	if got := quotedTurnMessage(events, 3); len(got) != 1 || got[0].Message.Content != "question" {
		t.Fatalf("a message seq quotes itself, got %+v", got)
	}
	if got := quotedTurnMessage(events, 999); got != nil {
		t.Fatal("an unknown seq quotes nothing")
	}
}
