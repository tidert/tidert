package voice

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestWavRecorder_CallerLeftAgentRightInTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "call.wav")
	r, err := NewWavRecorder(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	r.Caller(Frame{Samples: []int16{1, 1, 1, 1}})
	r.Agent(Frame{Samples: []int16{9, 9, 9, 9, 9, 9}})
	r.Caller(Frame{Samples: []int16{2, 2}})
	r.Cut()
	if _, err := r.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b[0:4]) != "RIFF" || binary.LittleEndian.Uint16(b[22:]) != 2 {
		t.Fatal("not a stereo wav")
	}
	frames := (len(b) - 44) / 4
	left := func(i int) int16 { return int16(binary.LittleEndian.Uint16(b[44+i*4:])) }
	right := func(i int) int16 { return int16(binary.LittleEndian.Uint16(b[44+i*4+2:])) }
	if frames != 10 || left(0) != 1 || left(4) != 2 || right(3) != 0 || right(4) != 9 || right(5) != 9 || right(6) != 0 {
		t.Fatalf("frames=%d left0=%d left4=%d right3=%d right4=%d right6=%d", frames, left(0), left(4), right(3), right(4), right(6))
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*.pcm"))
	if len(matches) != 0 {
		t.Fatalf("temporary tracks left behind: %v", matches)
	}
}
