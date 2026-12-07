package routes

import (
	"bytes"
	"encoding/json"
	"io"
	"sync"
)

// sseBufferPool recycles the byte buffers used for SSE chunk emission.
// At 5K req/s × 50 chunks/req = 250K allocations/s without the pool —
// each buffer holds the rendered "data: {...}\n\n" line. Pre-sized for
// a typical assistant token (~64-256 bytes); the pool grows naturally
// for outliers and the runtime reclaims oversized buffers via GC.
var sseBufferPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 512)
		return bytes.NewBuffer(b)
	},
}

// writeSSEEvent writes one Server-Sent-Event line ("data: {...}\n\n")
// to w, encoding `payload` as JSON in place. The rendered line is
// built in a pooled bytes.Buffer and ships in ONE Write call instead
// of the three fmt.Fprintf would emit. json.Marshal still allocates
// the JSON byte slice; pooling the prefix/suffix buffer cuts the
// remaining alloc pressure roughly in half compared to fmt.Fprintf.
func writeSSEEvent(w io.Writer, payload any) error {
	buf := sseBufferPool.Get().(*bytes.Buffer)
	defer func() {
		buf.Reset()
		sseBufferPool.Put(buf)
	}()

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	buf.Grow(len(payloadBytes) + 9) // "data: " + payload + "\n\n"
	buf.WriteString("data: ")
	buf.Write(payloadBytes)
	buf.WriteString("\n\n")
	_, err = w.Write(buf.Bytes())
	return err
}

// writeSSELiteral emits a raw SSE line whose body is not JSON (e.g.
// "[DONE]"). Same single-write contract.
func writeSSELiteral(w io.Writer, body string) error {
	buf := sseBufferPool.Get().(*bytes.Buffer)
	defer func() {
		buf.Reset()
		sseBufferPool.Put(buf)
	}()
	buf.WriteString("data: ")
	buf.WriteString(body)
	buf.WriteString("\n\n")
	_, err := w.Write(buf.Bytes())
	return err
}
