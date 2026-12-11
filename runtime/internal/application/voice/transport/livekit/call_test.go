//go:build livekit

package livekit

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"sync/atomic"
	"testing"
	"time"

	lkproto "github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"gopkg.in/hraban/opus.v2"

	"github.com/tidert/tidert/runtime/internal/application/voice"
)

func liveServer(t *testing.T) Server {
	url := os.Getenv("LIVEKIT_TEST_URL")
	if url == "" {
		t.Skip("LIVEKIT_TEST_URL not set")
	}
	return Server{URL: url, APIKey: os.Getenv("LIVEKIT_TEST_KEY"), APISecret: os.Getenv("LIVEKIT_TEST_SECRET")}
}

func tone(n, rate int, phase *float64) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(8000 * math.Sin(*phase))
		*phase += 2 * math.Pi * 440 / float64(rate)
	}
	return out
}

func loud(s []int16) bool {
	var sum float64
	for _, v := range s {
		sum += float64(v) * float64(v)
	}
	return len(s) > 0 && math.Sqrt(sum/float64(len(s))) > 1000
}

func TestACallerAndTheAgentHearEachOtherOverARoomAndTheCallEndsWhenTheCallerLeaves(t *testing.T) {
	srv := liveServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	room := newRoomName(t)
	if err := srv.CreateRoom(ctx, RoomSpec{Name: room, MaxParticipants: 2, EmptyTimeout: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.DeleteRoom(context.Background(), room) }()

	call, err := Join(ctx, srv, JoinOptions{Room: room, Caller: "eu_patient", Rate: 16000, Bitrate: 24000, JoinWithin: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()

	var heardAgent atomic.Bool
	captions := make(chan map[string]any, 4)
	cb := lksdk.NewRoomCallback()
	cb.OnTrackSubscribed = func(track *webrtc.TrackRemote, _ *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
		if rp.Identity() != AgentIdentity {
			return
		}
		go func() {
			dec, _ := opus.NewDecoder(48000, 1)
			pcm := make([]int16, 48000*120/1000)
			for {
				pkt, _, err := track.ReadRTP()
				if err != nil {
					return
				}
				if n, err := dec.Decode(pkt.Payload, pcm); err == nil && loud(pcm[:n]) {
					heardAgent.Store(true)
				}
			}
		}()
	}
	cb.OnDataPacket = func(p lksdk.DataPacket, params lksdk.DataReceiveParams) {
		if params.Topic != DataTopic {
			return
		}
		if u, ok := p.(*lksdk.UserDataPacket); ok {
			var m map[string]any
			if json.Unmarshal(u.Payload, &m) == nil {
				captions <- m
			}
		}
	}
	token, err := srv.Token(Grant{Room: room, Identity: "eu_patient", TTL: time.Minute, Sources: []lkproto.TrackSource{lkproto.TrackSource_MICROPHONE}})
	if err != nil {
		t.Fatal(err)
	}
	patient, err := lksdk.ConnectToRoomWithToken(srv.URL, token, cb, lksdk.WithAutoSubscribe(true))
	if err != nil {
		t.Fatal(err)
	}
	mic, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "mic", "patient")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := patient.LocalParticipant.PublishTrack(mic, &lksdk.TrackPublicationOptions{Name: "mic", Source: lkproto.TrackSource_MICROPHONE}); err != nil {
		t.Fatal(err)
	}
	go func() {
		enc, _ := opus.NewEncoder(48000, 1, opus.AppVoIP)
		buf := make([]byte, 1500)
		var phase float64
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			n, err := enc.Encode(tone(960, 48000, &phase), buf)
			if err != nil {
				continue
			}
			_ = mic.WriteSample(media.Sample{Data: append([]byte(nil), buf[:n]...), Duration: 20 * time.Millisecond})
		}
	}()

	select {
	case <-call.Joined():
	case <-ctx.Done():
		t.Fatal("the agent never saw the caller's microphone")
	}
	heard := false
	for !heard {
		select {
		case f, ok := <-call.In():
			if !ok {
				t.Fatal("the call ended before the agent heard the caller")
			}
			if f.Rate != 16000 {
				t.Fatalf("frames come at the call's rate: %d", f.Rate)
			}
			heard = loud(f.Samples)
		case <-ctx.Done():
			t.Fatal("the agent never heard the caller")
		}
	}

	var phase float64
	for range 50 {
		call.Out() <- voice.Frame{Samples: tone(320, 16000, &phase), Rate: 16000}
	}
	call.Notify(map[string]any{"type": "caption", "role": "agent", "text": "Bonjour"})
	select {
	case m := <-captions:
		if m["type"] != "caption" || m["text"] != "Bonjour" {
			t.Fatalf("the caption reaches the caller as sent: %v", m)
		}
	case <-ctx.Done():
		t.Fatal("the caller never got the caption")
	}
	deadline := time.Now().Add(10 * time.Second)
	for !heardAgent.Load() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !heardAgent.Load() {
		t.Fatal("the caller never heard the agent")
	}

	patient.Disconnect()
	select {
	case <-call.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("the call stays open after the caller left")
	}
	for range call.In() {
	}
}

func TestAnAgentAloneInTheRoomGivesUpWhenNobodyComes(t *testing.T) {
	srv := liveServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	room := newRoomName(t)
	if err := srv.CreateRoom(ctx, RoomSpec{Name: room, MaxParticipants: 2, EmptyTimeout: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.DeleteRoom(context.Background(), room) }()
	call, err := Join(ctx, srv, JoinOptions{Room: room, Caller: "eu_nobody", JoinWithin: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-call.Done():
	case <-ctx.Done():
		t.Fatal("the agent waits forever for a caller who never comes")
	}
}

func newRoomName(t *testing.T) string {
	return "test-" + time.Now().Format("150405.000000")
}
