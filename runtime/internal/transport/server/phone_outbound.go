package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

const (
	outboundCallsPerHour = 20
	outboundSMSPerHour   = 30
	outboundSMSMaxRunes  = 300
)

type phoneBackend struct{ d *Daemon }

func (d *Daemon) outboundLine(ctx context.Context, userID, sessionID string) (*models.VoiceLine, error) {
	var lines []models.VoiceLine
	if err := d.gdb.WithContext(ctx).Where("user_id = ? AND enabled = ? AND number <> ''", userID, true).Order("created_at").Find(&lines).Error; err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, errors.New("the company has no phone line yet: the owner opens one in Settings → Phone, then calls and text messages go out from it")
	}
	if sessionID != "" {
		if id, _ := d.sessionAgent(ctx, sessionID); id != nil {
			for i := range lines {
				if lines[i].Identity == id.Handle || lines[i].Identity == id.ID {
					return &lines[i], nil
				}
			}
			for i := range lines {
				if lines[i].AppID == id.AppID {
					return &lines[i], nil
				}
			}
		}
	}
	return &lines[0], nil
}

func (d *Daemon) outboundCarrier(line *models.VoiceLine) (voiceCarrier, error) {
	carrier, err := carrierFor(line.Carrier)
	if err != nil || !carrier.Configured() {
		return nil, errors.New("phone calls are not configured on this server")
	}
	return carrier, nil
}

func (b phoneBackend) Call(ctx context.Context, userID, sessionID, to, name, purpose string) (map[string]any, error) {
	d := b.d
	number := normalizeSMSNumber(to)
	if !smsNumberRe.MatchString(number) {
		return nil, fmt.Errorf("%q is not a phone number in international format, e.g. +33612345678", to)
	}
	if err := d.customerOnlyTo(ctx, userID, sessionID, number); err != nil {
		return nil, err
	}
	line, err := d.outboundLine(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}
	if number == line.Number {
		return nil, errors.New("that is the company's own line")
	}
	carrier, err := d.outboundCarrier(line)
	if err != nil {
		return nil, err
	}
	var recent int64
	d.gdb.WithContext(ctx).Model(&models.VoiceDial{}).Where("user_id = ? AND created_at > ?", userID, time.Now().Add(-time.Hour)).Count(&recent)
	if recent >= outboundCallsPerHour {
		return nil, fmt.Errorf("%d calls were already placed this hour; wait before calling again", recent)
	}
	base := ""
	if d.cfg != nil {
		base = strings.TrimRight(d.cfg.Voice.PublicURL, "/")
	}
	if base == "" {
		return nil, errors.New("phone calls are not configured on this server")
	}
	asker := ""
	if id, _ := d.sessionAgent(ctx, sessionID); id != nil {
		asker = id.Name
	}
	dial := &models.VoiceDial{ID: uuid.NewString(), LineID: line.ID, UserID: userID, To: number, Name: clipRunes(strings.TrimSpace(name), 150),
		Purpose: clipRunes(strings.TrimSpace(purpose), 2000), Asker: asker, Status: "dialing", CreatedAt: time.Now().UTC()}
	if err := d.gdb.WithContext(ctx).Create(dial).Error; err != nil {
		return nil, err
	}
	ref, err := carrier.Dial(ctx, line.Number, number, base+"/api/public/voice/"+url.PathEscape(carrier.ID())+"/outgoing/"+url.PathEscape(dial.ID))
	if err != nil {
		d.gdb.WithContext(ctx).Model(dial).Updates(map[string]any{"status": "failed"})
		return nil, fmt.Errorf("the call could not be placed: %v", err)
	}
	d.gdb.WithContext(ctx).Model(dial).Updates(map[string]any{"call_sid": ref})
	return map[string]any{
		"status": "calling", "to": number, "from": line.Number, "call": dial.ID,
		"note": "the phone agent holds the call on its own; its summary and next step appear in the calls history when it ends",
	}, nil
}

func (b phoneBackend) SMS(ctx context.Context, userID, sessionID, to, text string) (map[string]any, error) {
	d := b.d
	number := normalizeSMSNumber(to)
	if !smsNumberRe.MatchString(number) {
		return nil, fmt.Errorf("%q is not a phone number in international format, e.g. +33612345678", to)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("the message is empty")
	}
	if len([]rune(text)) > outboundSMSMaxRunes {
		return nil, fmt.Errorf("the message is longer than %d characters: shorten it", outboundSMSMaxRunes)
	}
	if err := d.customerOnlyTo(ctx, userID, sessionID, number); err != nil {
		return nil, err
	}
	line, err := d.outboundLine(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}
	carrier, err := d.outboundCarrier(line)
	if err != nil {
		return nil, err
	}
	if !publicFormLimiter.allow("sms:"+userID, outboundSMSPerHour, time.Hour) {
		return nil, fmt.Errorf("%d text messages were already sent this hour; wait before sending more", outboundSMSPerHour)
	}
	ref, err := carrier.SendSMS(ctx, line.Number, number, text)
	if err != nil {
		return nil, fmt.Errorf("the message could not be sent: %v", err)
	}
	return map[string]any{"sent": true, "to": number, "from": line.Number, "ref": ref}, nil
}

func (d *Daemon) voiceOutgoing(w http.ResponseWriter, r *http.Request) {
	carrier, err := carrierFor(chi.URLParam(r, "carrier"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := carrier.Verify(r, d.voicePublicBase(r)+r.URL.RequestURI()); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	var dial models.VoiceDial
	if d.gdb == nil || d.gdb.WithContext(r.Context()).First(&dial, "id = ?", chi.URLParam(r, "dial_id")).Error != nil || dial.Status != "dialing" {
		carrier.Reject(w, "", "")
		return
	}
	var line models.VoiceLine
	if d.gdb.WithContext(r.Context()).First(&line, "id = ?", dial.LineID).Error != nil || !line.Enabled {
		carrier.Reject(w, "", "")
		return
	}
	if answered := strings.ToLower(r.PostFormValue("AnsweredBy")); strings.HasPrefix(answered, "machine") || answered == "fax" {
		d.gdb.WithContext(r.Context()).Model(&dial).Updates(map[string]any{"status": "voicemail"})
		carrier.Reject(w, "", "")
		return
	}
	stream := ""
	if d.cfg != nil {
		stream = strings.TrimSpace(d.cfg.Voice.StreamURL)
	}
	if stream == "" {
		carrier.Reject(w, "", "")
		return
	}
	d.gdb.WithContext(r.Context()).Model(&dial).Updates(map[string]any{"status": "answered"})
	carrier.Connect(w, stream, map[string]string{"line": line.ID, "from": dial.To, "dial": dial.ID})
}

func outboundCallContext(dial *models.VoiceDial) string {
	var b strings.Builder
	b.WriteString("THIS IS AN OUTGOING CALL: you called this person, they did not call you. ")
	if dial.Name != "" {
		b.WriteString("You are calling " + dial.Name + ". ")
	}
	b.WriteString("As soon as they pick up, greet them, say who you are and which company you call for, and give the reason in one sentence. ")
	b.WriteString("Purpose of the call: " + dial.Purpose + " ")
	if dial.Asker != "" {
		b.WriteString("(asked by " + dial.Asker + "). ")
	}
	b.WriteString("Stay on that purpose, keep it short, and never pretend to be a human. If it is the wrong person or they do not want to talk, apologise and end the call politely.")
	return b.String()
}
