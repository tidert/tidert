package server

import (
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/voice"
)

func (d *Daemon) callRecorder(sid string, app *schema.VoiceBlock, rate int) (voice.Recorder, func(string)) {
	if app == nil || !app.RecordAudio || d.sessionStore == nil {
		return nil, nil
	}
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return nil, nil
	}
	st.RLock()
	workdir := strings.TrimSpace(st.Workdir)
	st.RUnlock()
	if workdir == "" {
		return nil, nil
	}
	path := filepath.Join(workdir, "recordings", "call-"+time.Now().Format("2006-01-02-150405")+".wav")
	rec, err := voice.NewWavRecorder(path, rate)
	if err != nil {
		slog.Warn("voice: recording unavailable", "session", sid, "err", err.Error())
		return nil, nil
	}
	return rec, func(saved string) {
		slog.Info("voice: call recorded", "session", sid, "file", saved)
	}
}
