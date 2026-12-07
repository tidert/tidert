// Package eventstream is a minimal Socket.IO (v4 protocol / Engine.IO 4) client
// used by the background service to CONSUME the daemon's existing /events push
// instead of polling. It speaks exactly the protocol the daemon's socket.io
// server already exposes (the same one the web client uses) - it adds a client,
// it changes nothing on the daemon.
//
// This file is the wire codec: encoding/decoding the handful of Engine.IO and
// Socket.IO packets we need. It has no I/O and is fully unit-tested.
package eventstream

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Engine.IO packet types - the first byte of a websocket text frame.
const (
	eioOpen    = '0'
	eioClose   = '1'
	eioPing    = '2'
	eioPong    = '3'
	eioMessage = '4'
)

// Socket.IO packet types - the first byte after the Engine.IO message ('4').
const (
	sioConnect      = '0'
	sioDisconnect   = '1'
	sioEvent        = '2'
	sioAck          = '3'
	sioConnectError = '4'
)

// openInfo is the Engine.IO handshake payload carried by the OPEN ('0') packet.
type openInfo struct {
	SID          string `json:"sid"`
	PingInterval int    `json:"pingInterval"` // ms between server pings
	PingTimeout  int    `json:"pingTimeout"`  // ms to answer / detect a dead link
	MaxPayload   int    `json:"maxPayload"`
}

// sioPacket is a decoded Socket.IO packet (the content of an Engine.IO message).
type sioPacket struct {
	typ       byte
	namespace string
	ackID     string
	data      json.RawMessage // array for EVENT, object for CONNECT / CONNECT_ERROR
}

// nsPrefix returns the on-wire namespace segment "<ns>," for a non-root
// namespace, or "" for the default namespace (which is omitted on the wire).
func nsPrefix(ns string) string {
	if ns == "" || ns == "/" {
		return ""
	}
	return ns + ","
}

// encodeConnect builds a Socket.IO CONNECT packet for a namespace with optional
// auth, e.g. `40/events,{"token":"x"}`. auth is sent as the handshake `auth`.
func encodeConnect(namespace string, auth any) (string, error) {
	var b strings.Builder
	b.WriteByte(eioMessage)
	b.WriteByte(sioConnect)
	b.WriteString(nsPrefix(namespace))
	if auth != nil {
		j, err := json.Marshal(auth)
		if err != nil {
			return "", err
		}
		b.Write(j)
	}
	return b.String(), nil
}

// encodeEvent builds a Socket.IO EVENT packet, e.g.
// `42/events,["join_session",{"session_id":"s"}]`.
func encodeEvent(namespace, name string, args ...any) (string, error) {
	payload := make([]any, 0, len(args)+1)
	payload = append(payload, name)
	payload = append(payload, args...)
	j, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteByte(eioMessage)
	b.WriteByte(sioEvent)
	b.WriteString(nsPrefix(namespace))
	b.Write(j)
	return b.String(), nil
}

// decodeSIO parses a Socket.IO packet - the content of an Engine.IO message with
// its leading '4' already stripped. It splits the type, optional namespace,
// optional ack id and the trailing JSON payload.
func decodeSIO(s string) (sioPacket, error) {
	if len(s) == 0 {
		return sioPacket{}, fmt.Errorf("empty socket.io packet")
	}
	p := sioPacket{typ: s[0]}
	rest := s[1:]
	// Namespace: begins with '/', runs up to the first ',' (or the whole rest
	// when the packet carries no payload, e.g. "1/events" for a disconnect).
	if strings.HasPrefix(rest, "/") {
		if i := strings.IndexByte(rest, ','); i >= 0 {
			p.namespace = rest[:i]
			rest = rest[i+1:]
		} else {
			p.namespace = rest
			rest = ""
		}
	}
	// Ack id: leading digits before the JSON payload.
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i > 0 {
		p.ackID = rest[:i]
		rest = rest[i:]
	}
	if len(rest) > 0 {
		p.data = json.RawMessage(rest)
	}
	return p, nil
}

// eventNameAndData splits an EVENT payload array `["name", data?]` into the event
// name and its first argument (raw). Extra arguments are ignored - our events
// carry a single envelope object.
func eventNameAndData(raw json.RawMessage) (string, json.RawMessage, error) {
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", nil, err
	}
	if len(parts) == 0 {
		return "", nil, fmt.Errorf("empty event array")
	}
	var name string
	if err := json.Unmarshal(parts[0], &name); err != nil {
		return "", nil, err
	}
	var data json.RawMessage
	if len(parts) > 1 {
		data = parts[1]
	}
	return name, data, nil
}
