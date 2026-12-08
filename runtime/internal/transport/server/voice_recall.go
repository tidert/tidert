package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

const recallChars = 10000

func phoneCallerKey(from string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(from) {
		if r == '+' && b.Len() == 0 || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	if b.Len() < 3 {
		return ""
	}
	return "tel:" + b.String()
}

func userCallerKey(uid string) string {
	if uid == "" || uid == "anonymous" {
		return ""
	}
	return "user:" + uid
}

func (d *Daemon) previousCalls(ctx context.Context, line *models.VoiceLine, callerKey string, limit int) []models.VoiceCall {
	if d.gdb == nil || callerKey == "" || limit <= 0 {
		return nil
	}
	var calls []models.VoiceCall
	d.gdb.WithContext(ctx).
		Where("user_id = ? AND app_id = ? AND caller_key = ? AND status = ? AND transcript <> ''", line.UserID, line.AppID, callerKey, "ended").
		Order("started_at DESC").Limit(limit).Find(&calls)
	return calls
}

func recallContext(calls []models.VoiceCall) string {
	if len(calls) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# This caller has called before\nThey have called %d time(s) before. Their latest calls are below, newest first. Treat them as someone you already know: use their name if they gave it, follow up on anything left pending, and never read these notes out.", len(calls))
	budget := recallChars
	for _, c := range calls {
		if budget <= 0 {
			break
		}
		t := strings.TrimSpace(c.Transcript)
		if len(t) > budget {
			t = "…" + t[len(t)-budget:]
		}
		budget -= len(t)
		when := c.StartedAt.Local().Format("2006-01-02 15:04")
		if c.EndedAt != nil {
			when += fmt.Sprintf(" (%s)", c.EndedAt.Sub(c.StartedAt).Round(1e9))
		}
		b.WriteString("\n\n## Call on " + when + "\n" + t)
	}
	return b.String()
}
