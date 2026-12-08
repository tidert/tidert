package server

import (
	"errors"
	"os/exec"
	"sync"
)

const mediaVoice = "voice"

var errNoVoiceTool = errors.New("voice messages are not available on this server")

var ffmpegPath = sync.OnceValue(func() string {
	p, _ := exec.LookPath("ffmpeg")
	return p
})
