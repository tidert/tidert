package voice

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"sync"
)

type Recorder interface {
	Caller(f Frame)
	Agent(f Frame)
	Cut()
	Close() (path string, err error)
}

type WavRecorder struct {
	path   string
	rate   int
	caller *os.File
	agent  *os.File

	mu          sync.Mutex
	heard       int64
	agentCursor int64
	agentEnd    int64
	closed      bool
}

func NewWavRecorder(path string, rate int) (*WavRecorder, error) {
	if rate <= 0 {
		rate = 8000
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	caller, err := os.CreateTemp(filepath.Dir(path), ".caller-*.pcm")
	if err != nil {
		return nil, err
	}
	agent, err := os.CreateTemp(filepath.Dir(path), ".agent-*.pcm")
	if err != nil {
		_ = caller.Close()
		_ = os.Remove(caller.Name())
		return nil, err
	}
	return &WavRecorder{path: path, rate: rate, caller: caller, agent: agent}, nil
}

func (r *WavRecorder) Caller(f Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || len(f.Samples) == 0 {
		return
	}
	_, _ = r.caller.WriteAt(pcmBytes(f.Samples), r.heard*2)
	r.heard += int64(len(f.Samples))
}

func (r *WavRecorder) Agent(f Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || len(f.Samples) == 0 {
		return
	}
	r.agentCursor = max(r.agentCursor, r.heard)
	_, _ = r.agent.WriteAt(pcmBytes(f.Samples), r.agentCursor*2)
	r.agentCursor += int64(len(f.Samples))
	r.agentEnd = max(r.agentEnd, r.agentCursor)
}

func (r *WavRecorder) Cut() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.agentCursor <= r.heard {
		return
	}
	_, _ = r.agent.WriteAt(make([]byte, (r.agentCursor-r.heard)*2), r.heard*2)
	r.agentCursor = r.heard
}

func (r *WavRecorder) Close() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return r.path, nil
	}
	r.closed = true
	defer func() {
		_ = r.caller.Close()
		_ = r.agent.Close()
		_ = os.Remove(r.caller.Name())
		_ = os.Remove(r.agent.Name())
	}()
	frames := max(r.heard, r.agentEnd)
	out, err := os.Create(r.path)
	if err != nil {
		return "", err
	}
	defer out.Close()
	if err := writeWavHeader(out, r.rate, frames); err != nil {
		return "", err
	}
	const chunk = 4096
	left := make([]byte, chunk*2)
	right := make([]byte, chunk*2)
	mixed := make([]byte, chunk*4)
	for pos := int64(0); pos < frames; pos += chunk {
		n := min(int64(chunk), frames-pos)
		clear(left)
		clear(right)
		if _, err := r.caller.ReadAt(left[:n*2], pos*2); err != nil && err != io.EOF {
			return "", err
		}
		if _, err := r.agent.ReadAt(right[:n*2], pos*2); err != nil && err != io.EOF {
			return "", err
		}
		for i := int64(0); i < n; i++ {
			copy(mixed[i*4:], left[i*2:i*2+2])
			copy(mixed[i*4+2:], right[i*2:i*2+2])
		}
		if _, err := out.Write(mixed[:n*4]); err != nil {
			return "", err
		}
	}
	return r.path, nil
}

func pcmBytes(s []int16) []byte {
	b := make([]byte, len(s)*2)
	for i, v := range s {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(v))
	}
	return b
}

func writeWavHeader(w io.Writer, rate int, frames int64) error {
	const channels, bits = 2, 16
	data := uint32(frames * channels * bits / 8)
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], 36+data)
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1)
	binary.LittleEndian.PutUint16(h[22:], channels)
	binary.LittleEndian.PutUint32(h[24:], uint32(rate))
	binary.LittleEndian.PutUint32(h[28:], uint32(rate*channels*bits/8))
	binary.LittleEndian.PutUint16(h[32:], channels*bits/8)
	binary.LittleEndian.PutUint16(h[34:], bits)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], data)
	_, err := w.Write(h)
	return err
}
