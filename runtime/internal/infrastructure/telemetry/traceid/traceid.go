package traceid

import (
	"crypto/sha256"
	"encoding/hex"
)

func Turn(sessionID, turnID string) (trace [16]byte, span [8]byte, ok bool) {
	if sessionID == "" || turnID == "" {
		return trace, span, false
	}
	sum := sha256.Sum256([]byte("turn\x00" + sessionID + "\x00" + turnID))
	copy(trace[:], sum[:16])
	copy(span[:], sum[16:24])
	return trace, span, true
}

func TraceParent(sessionID, turnID string) string {
	trace, span, ok := Turn(sessionID, turnID)
	if !ok {
		return ""
	}
	return "00-" + hex.EncodeToString(trace[:]) + "-" + hex.EncodeToString(span[:]) + "-01"
}
