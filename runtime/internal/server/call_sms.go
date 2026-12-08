package server

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/google/uuid"
)

var smsNumberRe = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

func normalizeSMSNumber(raw string) string {
	return strings.NewReplacer(" ", "", ".", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(raw))
}

func reportWantsEmail(channel string) bool {
	return channel == "" || channel == "email" || channel == "both"
}

func reportWantsSMS(channel string) bool { return channel == "sms" || channel == "both" }

const smsMaxSegments = 2

const gsmBasic = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"

const gsmExtended = "^{}\\[~]|€\f"

func smsUnits(s string) (int, bool) {
	units := 0
	for _, r := range s {
		switch {
		case strings.ContainsRune(gsmBasic, r):
			units++
		case strings.ContainsRune(gsmExtended, r):
			units += 2
		default:
			n := 0
			for _, c := range s {
				if c > 0xFFFF {
					n += 2
				} else {
					n++
				}
			}
			return n, false
		}
	}
	return units, true
}

func smsSegments(s string) int {
	n, gsm := smsUnits(s)
	single, multi := 160, 153
	if !gsm {
		single, multi = 70, 67
	}
	if n <= single {
		return 1
	}
	return (n + multi - 1) / multi
}

func smsClip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "..."
}

func callSMSBody(vars map[string]any) string {
	str := func(k string) string {
		v, _ := vars[k].(string)
		return strings.TrimSpace(v)
	}
	parts := []string{}
	if tag := str("tag"); tag != "" {
		parts = append(parts, tag)
	}
	if who := strings.TrimSpace(str("caller_name") + " " + strings.Trim(str("caller_phone"), "—")); who != "" {
		parts = append(parts, who)
	}
	head := strings.Join(parts, " - ")
	if urgent, _ := vars["urgency_prefix"].(string); strings.TrimSpace(urgent) != "" && head != "" {
		head = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(urgent), "·")) + " - " + head
	}
	lines := []string{}
	if head != "" {
		lines = append(lines, head)
	}
	fits := func(extra ...string) bool {
		return smsSegments(strings.Join(append(append([]string{}, lines...), extra...), "\n")) <= smsMaxSegments
	}
	if summary := str("summary"); summary != "" {
		for n := len([]rune(summary)); n > 0; n -= 10 {
			if candidate := smsClip(summary, n); fits(candidate) {
				lines = append(lines, candidate)
				break
			}
		}
	}
	if next := str("next_step"); next != "" && next != "—" {
		if candidate := "-> " + smsClip(next, 120); fits(candidate) {
			lines = append(lines, candidate)
		}
	}
	if u := str("call_url"); u != "" && fits(u) {
		lines = append(lines, u)
	}
	return strings.Join(lines, "\n")
}

func (d *Daemon) smsSender() string {
	if d.cfg != nil && strings.TrimSpace(d.cfg.Voice.SMSSender) != "" {
		return strings.TrimSpace(d.cfg.Voice.SMSSender)
	}
	return ""
}

func (d *Daemon) sendCallSMS(ctx context.Context, line *models.VoiceLine, call *models.VoiceCall, to, body string) {
	to = normalizeSMSNumber(to)
	if !smsNumberRe.MatchString(to) || strings.TrimSpace(body) == "" {
		return
	}
	carrier, err := carrierFor(line.Carrier)
	if err != nil || !carrier.Configured() {
		return
	}
	sms := &models.VoiceSMS{ID: uuid.NewString(), LineID: line.ID, UserID: line.UserID, CallID: call.ID, To: to, Body: body, CreatedAt: time.Now().UTC()}
	senders := []string{}
	if strings.TrimSpace(line.Number) != "" {
		senders = append(senders, line.Number)
	}
	if alpha := d.smsSender(); alpha != "" && alpha != line.Number {
		senders = append(senders, alpha)
	}
	for _, from := range senders {
		sms.From = from
		ref, sendErr := carrier.SendSMS(ctx, from, to, body)
		if sendErr == nil {
			sms.SID, sms.Status, sms.Error = ref, "sent", ""
			break
		}
		sms.Status, sms.Error = "failed", sendErr.Error()
		var ce *carrierError
		if !errors.As(sendErr, &ce) || !ce.refused() {
			break
		}
	}
	if sms.Status == "failed" {
		slog.Warn("voice: call report SMS failed", "line", line.ID, "err", sms.Error)
	}
	if d.gdb != nil {
		if err := d.gdb.WithContext(ctx).Create(sms).Error; err != nil {
			slog.Warn("voice: recording a call report SMS failed", "line", line.ID, "err", err.Error())
		}
	}
}
