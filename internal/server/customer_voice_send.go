package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const mediaVoice = "voice"

var errNoVoiceTool = errors.New("voice messages are not available on this server")

var ffmpegPath = sync.OnceValue(func() string {
	p, _ := exec.LookPath("ffmpeg")
	return p
})

func toVoiceNote(ctx context.Context, data []byte) ([]byte, error) {
	bin := ffmpegPath()
	if bin == "" {
		return nil, errNoVoiceTool
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-i", "pipe:0", "-vn", "-ac", "1", "-ar", "48000",
		"-c:a", "libopus", "-b:a", "32k", "-application", "voip", "-f", "ogg", "pipe:1")
	cmd.Stdin = bytes.NewReader(data)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("voice conversion failed: %v %s", err, cut(strings.TrimSpace(stderr.String()), 200))
	}
	if out.Len() == 0 || out.Len() > ownerMediaMax {
		return nil, errors.New("voice conversion gave no usable audio")
	}
	return out.Bytes(), nil
}
