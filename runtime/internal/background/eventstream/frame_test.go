package eventstream

import (
	"encoding/json"
	"testing"
)

func TestEncodeConnect_WithAuth(t *testing.T) {
	got, err := encodeConnect("/events", map[string]any{"token": "jwt-x"})
	if err != nil {
		t.Fatal(err)
	}
	// 4 = engine.io message, 0 = socket.io CONNECT, /events, = namespace.
	want := `40/events,{"token":"jwt-x"}`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestEncodeConnect_DefaultNamespaceOmitsPrefix(t *testing.T) {
	got, err := encodeConnect("/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "40" {
		t.Fatalf("root connect should be %q, got %q", "40", got)
	}
}

func TestEncodeEvent(t *testing.T) {
	got, err := encodeEvent("/events", "join_session", map[string]any{"session_id": "s1", "app_id": "a1"})
	if err != nil {
		t.Fatal(err)
	}
	// Order of map keys is stable in encoding/json (sorted), so this is exact.
	want := `42/events,["join_session",{"app_id":"a1","session_id":"s1"}]`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestDecodeSIO_ServerEvent(t *testing.T) {
	// A server EVENT on /events: engine '4' already stripped by the caller.
	p, err := decodeSIO(`2/events,["event",{"type":"turn_ended","seq":9}]`)
	if err != nil {
		t.Fatal(err)
	}
	if p.typ != sioEvent {
		t.Fatalf("type: got %q want EVENT", p.typ)
	}
	if p.namespace != "/events" {
		t.Fatalf("namespace: got %q", p.namespace)
	}
	name, data, err := eventNameAndData(p.data)
	if err != nil {
		t.Fatal(err)
	}
	if name != "event" {
		t.Fatalf("event name: got %q", name)
	}
	var env struct {
		Type string `json:"type"`
		Seq  int    `json:"seq"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != "turn_ended" || env.Seq != 9 {
		t.Fatalf("envelope decoded wrong: %+v", env)
	}
}

func TestDecodeSIO_ConnectAck(t *testing.T) {
	p, err := decodeSIO(`0/events,{"sid":"abc123"}`)
	if err != nil {
		t.Fatal(err)
	}
	if p.typ != sioConnect || p.namespace != "/events" {
		t.Fatalf("connect ack parsed wrong: typ=%q ns=%q", p.typ, p.namespace)
	}
}

func TestDecodeSIO_ConnectError(t *testing.T) {
	p, err := decodeSIO(`4/events,{"message":"unauthorized"}`)
	if err != nil {
		t.Fatal(err)
	}
	if p.typ != sioConnectError {
		t.Fatalf("expected CONNECT_ERROR, got %q", p.typ)
	}
}

func TestDecodeSIO_EventWithAckID(t *testing.T) {
	p, err := decodeSIO(`2/events,7["event",{}]`)
	if err != nil {
		t.Fatal(err)
	}
	if p.typ != sioEvent || p.namespace != "/events" || p.ackID != "7" {
		t.Fatalf("ack id parse wrong: typ=%q ns=%q ack=%q", p.typ, p.namespace, p.ackID)
	}
	name, _, err := eventNameAndData(p.data)
	if err != nil || name != "event" {
		t.Fatalf("payload after ack id parsed wrong: name=%q err=%v", name, err)
	}
}

func TestDecodeSIO_DefaultNamespaceNoPrefix(t *testing.T) {
	p, err := decodeSIO(`2["ping",{}]`)
	if err != nil {
		t.Fatal(err)
	}
	if p.typ != sioEvent || p.namespace != "" {
		t.Fatalf("default-ns event parsed wrong: typ=%q ns=%q", p.typ, p.namespace)
	}
}

func TestDecodeSIO_DisconnectNoPayload(t *testing.T) {
	p, err := decodeSIO(`1/events`)
	if err != nil {
		t.Fatal(err)
	}
	if p.typ != sioDisconnect || p.namespace != "/events" || len(p.data) != 0 {
		t.Fatalf("disconnect parsed wrong: typ=%q ns=%q data=%q", p.typ, p.namespace, p.data)
	}
}
