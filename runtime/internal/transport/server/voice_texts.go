package server

import (
	"context"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func (d *Daemon) appVoice(ctx context.Context, appID string) *schema.VoiceBlock {
	if d.appMgr == nil || appID == "" {
		return nil
	}
	def, err := d.appMgr.GetManifest(ctx, appID)
	if err != nil || def == nil {
		return nil
	}
	return def.Voice
}

func voiceTextsFor(language string) voiceTexts {
	l := strings.ToLower(language)
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	if t, ok := voiceLanguages[l]; ok {
		return t
	}
	return voiceLanguages["en"]
}

func pickText(own, fallback string) string {
	if s := strings.TrimSpace(own); s != "" {
		return s
	}
	return fallback
}

func liveCallTexts(app *schema.VoiceBlock) (closing, notices string) {
	t := voiceTextsFor(app.Language)
	var parts []string
	if app.DisclosesAI() {
		parts = append(parts, pickText(app.Disclosure, t.disclosure))
	}
	if app.RecordAudio {
		parts = append(parts, pickText(app.RecordingNotice, t.recording))
	}
	return pickText(app.ClosingMessage, t.closing), strings.Join(parts, " ")
}
