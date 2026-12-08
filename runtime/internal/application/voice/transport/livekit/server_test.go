//go:build livekit

package livekit

import (
	"testing"
	"time"

	"github.com/livekit/protocol/auth"
	lkproto "github.com/livekit/protocol/livekit"
)

func TestACallersTokenOpensOneRoomForOneCallerAndOnlyTheirMicrophone(t *testing.T) {
	srv := Server{URL: "wss://voice.example.test", APIKey: "key", APISecret: "a-secret-long-enough-for-hmac-signing"}
	tok, err := srv.Token(Grant{Room: "voice-abc", Identity: "eu_marie", TTL: time.Minute, Sources: []lkproto.TrackSource{lkproto.TrackSource_MICROPHONE}})
	if err != nil {
		t.Fatal(err)
	}
	v, err := auth.ParseAPIToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	claims, grants, err := v.Verify(srv.APISecret)
	if err != nil {
		t.Fatal(err)
	}
	if grants.Identity != "eu_marie" || grants.Video == nil || grants.Video.Room != "voice-abc" || !grants.Video.RoomJoin {
		t.Fatalf("the token must join that room as that caller: %+v", grants)
	}
	if grants.Video.RoomCreate || grants.Video.RoomAdmin || grants.Video.RoomList {
		t.Fatal("a caller never manages rooms")
	}
	if !grants.Video.GetCanPublish() || grants.Video.GetCanPublishData() {
		t.Fatal("a caller publishes audio, never data")
	}
	if len(grants.Video.CanPublishSources) != 1 || grants.Video.CanPublishSources[0] != "microphone" {
		t.Fatalf("only the microphone: %v", grants.Video.CanPublishSources)
	}
	if left := time.Until(claims.ExpiresAt.Time); left <= 0 || left > time.Minute+time.Second {
		t.Fatalf("the token is short-lived: %v", left)
	}
	if _, _, err := v.Verify("another-secret-of-the-same-length-xx"); err == nil {
		t.Fatal("a token signed with another secret is refused")
	}
}

func TestWithoutAServerNothingIsIssued(t *testing.T) {
	if _, err := (Server{}).Token(Grant{Room: "r", Identity: "u"}); err == nil {
		t.Fatal("an unconfigured server issues no token")
	}
	if _, err := (Server{URL: "wss://x", APIKey: "k", APISecret: "s"}).Token(Grant{Room: "r"}); err == nil {
		t.Fatal("a token always names its caller")
	}
}

func TestTheRoomAPIIsReachedOverHTTPS(t *testing.T) {
	for in, want := range map[string]string{
		"wss://voice.example.test":   "https://voice.example.test",
		"ws://127.0.0.1:7880/":       "http://127.0.0.1:7880",
		"https://voice.example.test": "https://voice.example.test",
	} {
		if got := (Server{URL: in}).apiURL(); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
}

func TestARedPacketGivesItsPrimaryOpusAndTheCopyOfThePreviousOne(t *testing.T) {
	previous := []byte{1, 2, 3}
	primary := []byte{9, 8, 7, 6}
	pkt := append([]byte{0x80 | 111, 0x03, 0xC0 | 0, byte(len(previous)), 111}, previous...)
	pkt = append(pkt, primary...)
	prev, prim, ok := redBlocks(pkt)
	if !ok || string(prev) != string(previous) || string(prim) != string(primary) {
		t.Fatalf("red: %v %v %v", prev, prim, ok)
	}
	if _, prim, ok := redBlocks(append([]byte{111}, primary...)); !ok || string(prim) != string(primary) {
		t.Fatal("a RED packet with no copy is its primary alone")
	}
	if _, _, ok := redBlocks([]byte{0x80 | 111, 0, 0, 50, 111, 1}); ok {
		t.Fatal("a block longer than the packet is refused")
	}
	if _, _, ok := redBlocks(nil); ok {
		t.Fatal("an empty packet is refused")
	}
}
