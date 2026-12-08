package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

type recordingDesk struct {
	paused, refuses, blocked bool
	held, notices            []string
}

func (f *recordingDesk) Paused(context.Context, string) bool { return f.paused }
func (f *recordingDesk) Held(_, _, sessionID, _, text string) {
	f.held = append(f.held, sessionID+":"+text)
}
func (f *recordingDesk) Refuses(context.Context, string, string, string, string) bool {
	return f.refuses
}
func (f *recordingDesk) Blocked(context.Context, string) bool { return f.blocked }
func (f *recordingDesk) Notice(_, _, sessionID, kind string, params map[string]string) {
	f.notices = append(f.notices, kind+":"+sessionID+":"+params["contact"])
}
func (f *recordingDesk) OwnerWrites(w http.ResponseWriter, _ *http.Request, _, _, _ string) {
	w.WriteHeader(http.StatusAccepted)
}

func TestContactDesk_WithoutOneTheAgentAnswersEveryContactAndNobodyIsTold(t *testing.T) {
	d := &Daemon{}
	ctx := t.Context()
	if d.deskPaused(ctx, "s1") || d.deskRefuses(ctx, "alice", "ava", "s1", "hello") || d.deskBlocked(ctx, "s1") {
		t.Fatal("without a desk no conversation is paused, refused or blocked")
	}
	d.deskHeld("alice", "ava", "s1", "Awa", "hello")
	d.deskNotice("alice", "ava", "s1", NoticeMessageFailed, nil)
}

func TestContactDesk_WithoutOneTheOwnerCannotWriteAsTheContact(t *testing.T) {
	d := &Daemon{}
	rec := httptest.NewRecorder()
	d.ownerWritesToContact(rec, httptest.NewRequest(http.MethodPost, "/", nil), "alice", "s1", "I'll handle it")
	if rec.Code != http.StatusConflict {
		t.Fatalf("a message of the owner in a contact's conversation is refused without a desk: %d", rec.Code)
	}
	desk := &recordingDesk{}
	d.desk = desk
	rec = httptest.NewRecorder()
	d.ownerWritesToContact(rec, httptest.NewRequest(http.MethodPost, "/", nil), "alice", "s1", "I'll handle it")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("with a desk, the desk answers: %d", rec.Code)
	}
}

func TestContactDesk_ItPausesRefusesAndBlocksWhatItSays(t *testing.T) {
	desk := &recordingDesk{paused: true, refuses: true, blocked: true}
	d := &Daemon{desk: desk}
	ctx := t.Context()
	if !d.deskPaused(ctx, "s1") || !d.deskRefuses(ctx, "alice", "ava", "s1", "hello") || !d.deskBlocked(ctx, "s1") {
		t.Fatal("the desk's answers are followed")
	}
	if d.deskPaused(ctx, "") {
		t.Fatal("a message with no conversation is never paused")
	}
	d.deskHeld("alice", "ava", "s1", "Awa", "hello")
	if len(desk.held) != 1 || desk.held[0] != "s1:hello" {
		t.Fatalf("a message sent while paused reaches the desk: %v", desk.held)
	}
}

func TestContactDesk_AFloodingContactIsSlowedAndTheDeskTold(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	desk := &recordingDesk{}
	d.desk = desk
	t.Setenv("FLUXRT_CUSTOMER_MESSAGES_PER_HOUR", "3")
	ok := 0
	for i := 0; i < 6; i++ {
		if d.customerMayWrite("alice", "ava", "s-flood", "whatsapp", "225070000001", "Spam") {
			ok++
		}
	}
	if ok != 3 {
		t.Fatalf("a contact gets answers up to the hourly limit, then the agent pauses for them: %d answered", ok)
	}
	if !d.customerMayWrite("alice", "ava", "s-other", "whatsapp", "225070000002", "Awa") {
		t.Fatal("another contact is never slowed by someone else's flood")
	}
	if len(desk.notices) == 0 || desk.notices[0] != NoticeContactFlood+":s-flood:Spam" {
		t.Fatalf("the desk is told about the flooding conversation: %v", desk.notices)
	}
}
