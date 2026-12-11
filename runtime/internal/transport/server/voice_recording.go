package server

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/voice"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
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
		if d.gdb == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var call models.VoiceCall
		if d.gdb.WithContext(ctx).Where("session_id = ?", sid).Order("started_at DESC").First(&call).Error == nil {
			d.gdb.WithContext(ctx).Model(&call).Update("recording", saved)
		}
		slog.Info("voice: call recorded", "session", sid, "file", saved)
	}
}
