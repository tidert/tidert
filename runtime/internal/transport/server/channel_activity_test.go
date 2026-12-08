package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func notificationKinds(t *testing.T, rt *fakeRealtime) []string {
	t.Helper()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	var kinds []string
	for _, e := range rt.emits {
		if !strings.HasPrefix(e.Room, "user:") {
			continue
		}
		raw, _ := json.Marshal(e.Data)
		for _, k := range []string{"turn_started", "turn_done", "channel_working", "channel_idle"} {
			if strings.Contains(string(raw), `"`+k+`"`) {
				kinds = append(kinds, k)
			}
		}
	}
	return kinds
}

func TestFanUserNotification_TurnStartedSkipsChannelMembers(t *testing.T) {
	rt := newFakeRealtime()
	b := NewSocketIOBridge(rt, nil, sessionstore.NewEnvelopeBuilder("inst", nil), sessionstore.Paths{}, NullAuth{}, nil)
	b.IsChannelMember = func(sid string) bool { return sid == "member" }

	b.fanUserNotification(&sessionstore.Event{Type: sessionstore.EventTurnStarted, SessionID: "solo", AppID: "chat", UserID: "u"})
	b.fanUserNotification(&sessionstore.Event{Type: sessionstore.EventTurnStarted, SessionID: "member", AppID: "fluxrt-code", UserID: "u"})
	b.fanUserNotification(&sessionstore.Event{Type: sessionstore.EventTurnEnded, SessionID: "member", AppID: "fluxrt-code", UserID: "u", Turn: &sessionstore.TurnPayload{Status: "done"}})

	got := notificationKinds(t, rt)
	if len(got) != 2 || got[0] != "turn_started" || got[1] != "turn_done" {
		t.Fatalf("turn_started for the normal session only, turn_done unchanged; got %v", got)
	}
}

func TestFanUserNotification_TurnStartedWithoutHook(t *testing.T) {
	rt := newFakeRealtime()
	b := NewSocketIOBridge(rt, nil, sessionstore.NewEnvelopeBuilder("inst", nil), sessionstore.Paths{}, NullAuth{}, nil)
	b.fanUserNotification(&sessionstore.Event{Type: sessionstore.EventTurnStarted, SessionID: "any", AppID: "chat", UserID: "u"})
	if got := notificationKinds(t, rt); len(got) != 1 || got[0] != "turn_started" {
		t.Fatalf("without the hook every turn start is signalled, got %v", got)
	}
}

type snapshotOnEmit struct {
	*fakeRealtime
	onEmit func(room string, data any)
}

func (s *snapshotOnEmit) Emit(ctx context.Context, namespace, room, event string, data any) error {
	s.onEmit(room, data)
	return s.fakeRealtime.Emit(ctx, namespace, room, event, data)
}

func TestChannelMirror_IdleArrivesAfterTheReplyIsInTheChannel(t *testing.T) {
	d := newChannelConnectorDaemon(t, nil)
	d.envelopeBuilder = sessionstore.NewEnvelopeBuilder("inst", nil)
	if _, err := d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventAssistantMessage, SessionID: "member-sess", AppID: "fluxrt-code", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "assistant", Content: "mirrored reply"},
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, _, _, ok := d.memberReplySince("member-sess", 0); ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	var idleSawReply, idleSeen bool
	d.rt = &snapshotOnEmit{fakeRealtime: newFakeRealtime(), onEmit: func(room string, data any) {
		raw, _ := json.Marshal(data)
		if room != "user:alice" || !strings.Contains(string(raw), `"channel_idle"`) {
			return
		}
		idleSeen = true
		st, err := d.sessionStore.State("chan-sess")
		if err != nil || st == nil {
			return
		}
		st.RLock()
		defer st.RUnlock()
		for _, m := range st.Messages {
			if m.Content == "mirrored reply" {
				idleSawReply = true
			}
		}
	}}

	d.channelMirrorMemberReply(context.Background(), "member-sess")
	if !idleSeen {
		t.Fatal("the member must be announced idle")
	}
	if !idleSawReply {
		t.Fatal("channel_idle must be sent once the reply is already in the channel, so a refetch on it sees the reply")
	}
}

func TestChannelMirror_CarriesTheAgentsImagesAndVideos(t *testing.T) {
	d := newChannelConnectorDaemon(t, nil)
	d.envelopeBuilder = sessionstore.NewEnvelopeBuilder("inst", nil)
	d.rt = newFakeRealtime()
	ctx := context.Background()
	for _, m := range []*sessionstore.MessagePayload{
		{Role: "assistant", Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeImage, Blob: &sessionstore.BlobRef{Hash: "aa11", Mime: "image/png"}}}},
		{Role: "assistant", Content: "here is the logo", Parts: []sessionstore.MessagePart{
			{Type: sessionstore.PartTypeText, Text: "here is the logo"},
			{Type: sessionstore.PartTypeVideo, URL: "https://cdn.example/clip.mp4"},
		}},
	} {
		if _, err := d.sessionStore.AppendDurable(ctx, sessionstore.Event{
			Type: sessionstore.EventAssistantMessage, SessionID: "member-sess", AppID: "fluxrt-code", UserID: "alice", Message: m,
		}); err != nil {
			t.Fatal(err)
		}
	}

	d.channelMirrorMemberReply(ctx, "member-sess")

	st, err := d.sessionStore.State("chan-sess")
	if err != nil || st == nil {
		t.Fatalf("channel state: %v", err)
	}
	st.RLock()
	defer st.RUnlock()
	last := st.Messages[len(st.Messages)-1]
	if last.Content != "here is the logo" {
		t.Fatalf("the reply text must be mirrored, got %q", last.Content)
	}
	if len(last.Parts) != 3 || last.Parts[0].Text != "here is the logo" || last.Parts[1].Blob == nil || last.Parts[1].Blob.Hash != "aa11" || last.Parts[2].URL != "https://cdn.example/clip.mp4" {
		t.Fatalf("the channel must get the reply text then the agent's media in order; got %+v", last.Parts)
	}
}

func TestChannelMirror_MediaOnlyReplyIsStillPosted(t *testing.T) {
	d := newChannelConnectorDaemon(t, nil)
	d.envelopeBuilder = sessionstore.NewEnvelopeBuilder("inst", nil)
	d.rt = newFakeRealtime()
	ctx := context.Background()
	if _, err := d.sessionStore.AppendDurable(ctx, sessionstore.Event{
		Type: sessionstore.EventAssistantMessage, SessionID: "member-sess", AppID: "fluxrt-code", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "assistant", Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeImage, Blob: &sessionstore.BlobRef{Hash: "bb22"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	st, _ := d.sessionStore.State("chan-sess")
	st.RLock()
	before := len(st.Messages)
	st.RUnlock()

	d.channelMirrorMemberReply(ctx, "member-sess")
	d.channelMirrorMemberReply(ctx, "member-sess")

	st.RLock()
	defer st.RUnlock()
	if got := len(st.Messages) - before; got != 1 {
		t.Fatalf("an image-only reply must be posted exactly once, got %d new messages", got)
	}
}

func TestChannelMirror_APassStaysOutOfTheChannelAndIsRecorded(t *testing.T) {
	d := newChannelConnectorDaemon(t, nil)
	d.envelopeBuilder = sessionstore.NewEnvelopeBuilder("inst", nil)
	rt := newFakeRealtime()
	d.rt = rt
	if _, err := d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventAssistantMessage, SessionID: "member-sess", AppID: "fluxrt-code", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "assistant", Content: "[[pass]] this is about design, not code"},
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, _, _, ok := d.memberReplySince("member-sess", 0); ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	d.channelMirrorMemberReply(context.Background(), "member-sess")

	if st, err := d.sessionStore.State("chan-sess"); err == nil && st != nil {
		st.RLock()
		for _, m := range st.Messages {
			if strings.Contains(m.Content, "[[pass]]") || strings.Contains(m.Content, "not code") {
				st.RUnlock()
				t.Fatalf("a pass must never reach the channel, found %q", m.Content)
			}
		}
		st.RUnlock()
	}
	var row models.ChannelMemberSession
	if err := d.gdb.First(&row, "member_session = ?", "member-sess").Error; err != nil {
		t.Fatal(err)
	}
	if row.PassedSeq == 0 || row.PassReason != "this is about design, not code" || row.LastPostedSeq != 0 {
		t.Fatalf("the decision is recorded with its reason and nothing counts as posted, got %+v", row)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	announced := false
	for _, e := range rt.emits {
		raw, _ := json.Marshal(e.Data)
		if e.Room == "session:chan-sess" && strings.Contains(string(raw), `"channel_pass"`) && strings.Contains(string(raw), "this is about design, not code") {
			announced = true
		}
	}
	if !announced {
		t.Fatal("the channel is told live who stayed quiet and why")
	}
}

func TestFanUserNotification_EachNotificationOfASessionHasItsOwnID(t *testing.T) {
	rt := newFakeRealtime()
	b := NewSocketIOBridge(rt, nil, sessionstore.NewEnvelopeBuilder("inst", nil), sessionstore.Paths{}, NullAuth{}, nil)
	b.fanUserNotification(&sessionstore.Event{Type: sessionstore.EventApprovalRequest, Seq: 10, SessionID: "member", AppID: "fluxrt-code", UserID: "u", Approval: &sessionstore.ApprovalPayload{Reason: "shell"}})
	b.fanUserNotification(&sessionstore.Event{Type: sessionstore.EventApprovalGranted, Seq: 11, SessionID: "member", AppID: "fluxrt-code", UserID: "u"})
	b.fanUserNotification(&sessionstore.Event{Type: sessionstore.EventApprovalRequest, Seq: 14, SessionID: "member", AppID: "fluxrt-code", UserID: "u", Approval: &sessionstore.ApprovalPayload{Reason: "shell"}})

	rt.mu.Lock()
	defer rt.mu.Unlock()
	seen := map[string]bool{}
	for _, e := range rt.emits {
		env, ok := e.Data.(sessionstore.SocketEnvelope)
		if !ok {
			t.Fatalf("unexpected payload %T", e.Data)
		}
		if seen[env.EventID] {
			t.Fatalf("a later notification reuses %q, so the page drops it as already seen", env.EventID)
		}
		seen[env.EventID] = true
	}
	if len(seen) != 3 {
		t.Fatalf("three notifications, three ids: %v", seen)
	}
}
