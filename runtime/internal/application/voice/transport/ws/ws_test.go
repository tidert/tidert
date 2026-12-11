package ws

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tidert/tidert/runtime/internal/application/voice"
)

func TestWSTransport_Roundtrip(t *testing.T) {
	gotCall := make(chan voice.Call, 1)
	srv := httptest.NewServer(Handler(func(ctx context.Context, c voice.Call) {
		gotCall <- c
		<-ctx.Done()
	}))
	defer srv.Close()

	url := strings.Replace(srv.URL, "http", "ws", 1) + "?rate=16000&id=call-1"
	cli, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer cli.Close()

	var call voice.Call
	select {
	case call = <-gotCall:
	case <-time.After(time.Second):
		t.Fatal("handler never received the call")
	}
	if call.ID() != "call-1" {
		t.Fatalf("id = %q", call.ID())
	}

	pcm := make([]byte, 4)
	binary.LittleEndian.PutUint16(pcm[0:], uint16(int16(111)))
	binary.LittleEndian.PutUint16(pcm[2:], uint16(int16(222)))
	if err := cli.WriteMessage(websocket.BinaryMessage, pcm); err != nil {
		t.Fatalf("client write: %v", err)
	}
	select {
	case f := <-call.In():
		if f.Rate != 16000 || len(f.Samples) != 2 || f.Samples[0] != 111 || f.Samples[1] != 222 {
			t.Fatalf("inbound frame = %+v", f)
		}
	case <-time.After(time.Second):
		t.Fatal("Call.In never received the frame")
	}

	call.Out() <- voice.Frame{Samples: []int16{333, -333}, Rate: 16000}
	_ = cli.SetReadDeadline(timeNow().Add(time.Second))
	mt, data, err := cli.ReadMessage()
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if mt != websocket.BinaryMessage || len(data) != 4 {
		t.Fatalf("outbound = type %d len %d", mt, len(data))
	}
	if int16(binary.LittleEndian.Uint16(data[0:])) != 333 || int16(binary.LittleEndian.Uint16(data[2:])) != -333 {
		t.Fatalf("outbound samples wrong: %v", data)
	}
}

func TestWSTransport_HangupClosesIn(t *testing.T) {
	gotCall := make(chan voice.Call, 1)
	srv := httptest.NewServer(Handler(func(ctx context.Context, c voice.Call) {
		gotCall <- c
		<-ctx.Done()
	}))
	defer srv.Close()

	url := strings.Replace(srv.URL, "http", "ws", 1)
	cli, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	call := <-gotCall
	_ = cli.Close()

	select {
	case _, ok := <-call.In():
		if ok {

			for ok {
				_, ok = <-call.In()
			}
		}
	case <-time.After(time.Second):
		t.Fatal("Call.In not closed after client hangup")
	}
}

var _ = http.MethodGet

func timeNow() time.Time { return time.Now() }
