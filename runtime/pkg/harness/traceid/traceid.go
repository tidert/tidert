package traceid

import (
	"crypto/sha256"
	"encoding/hex"
)

type Context struct {
	Trace     [16]byte
	Span      [8]byte
	Parent    [8]byte
	HasParent bool
}

func Of(sessionID, turnID, inherited string) (Context, bool) {
	var c Context
	if sessionID == "" || turnID == "" {
		return c, false
	}
	sum := sha256.Sum256([]byte("turn\x00" + sessionID + "\x00" + turnID))
	copy(c.Trace[:], sum[:16])
	copy(c.Span[:], sum[16:24])
	if trace, parent, ok := Parse(inherited); ok {
		c.Trace, c.Parent, c.HasParent = trace, parent, true
	}
	return c, true
}

func TraceParent(sessionID, turnID, inherited string) string {
	c, ok := Of(sessionID, turnID, inherited)
	if !ok {
		return ""
	}
	return "00-" + hex.EncodeToString(c.Trace[:]) + "-" + hex.EncodeToString(c.Span[:]) + "-01"
}

func Parse(v string) (trace [16]byte, parent [8]byte, ok bool) {
	if len(v) != 55 || v[0:3] != "00-" || v[35] != '-' || v[52] != '-' {
		return trace, parent, false
	}
	if _, err := hex.Decode(trace[:], []byte(v[3:35])); err != nil {
		return trace, parent, false
	}
	if _, err := hex.Decode(parent[:], []byte(v[36:52])); err != nil {
		return trace, parent, false
	}
	return trace, parent, trace != [16]byte{} && parent != [8]byte{}
}
