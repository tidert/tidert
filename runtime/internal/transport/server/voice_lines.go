package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/brand"
)

type afterCallSpec struct {
	Action   string `json:"action,omitempty"`
	Title    string `json:"title,omitempty"`
	Body     string `json:"body,omitempty"`
	Assignee string `json:"assignee,omitempty"`
	Board    string `json:"board,omitempty"`
}

type callRecordSpec struct {
	Board  string            `json:"board"`
	Title  string            `json:"title,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

type voiceSettings struct {
	Instructions string            `json:"instructions,omitempty"`
	Opening      string            `json:"opening,omitempty"`
	Unavailable  string            `json:"unavailable,omitempty"`
	Closing      string            `json:"closing,omitempty"`
	Disclosure   string            `json:"disclosure,omitempty"`
	Recording    string            `json:"recording,omitempty"`
	CallerLabel  string            `json:"caller_label,omitempty"`
	AgentLabel   string            `json:"agent_label,omitempty"`
	AfterCall    *afterCallSpec    `json:"after_call,omitempty"`
	Record       *callRecordSpec   `json:"record,omitempty"`
	Report       *callReportSpec   `json:"report,omitempty"`
	TransferTo   map[string]string `json:"transfer_to,omitempty"`
	Whisper      string            `json:"transfer_whisper,omitempty"`
	Unanswered   string            `json:"transfer_unanswered,omitempty"`
}

type callReportSpec struct {
	Channel string   `json:"channel,omitempty"`
	SMSTo   string   `json:"sms_to,omitempty"`
	Tags    []string `json:"tags,omitempty"`
}

var voiceSettingsExamples = map[string]voiceSettings{
	"en": {
		Instructions: "You are answering a live phone call for the business you work for. Speak in short, natural sentences, one idea at a time. Understand what the caller needs, answer with the company information you know without making anything up, and when you cannot solve it, take a clear message: name, number, request and best time to call back, then tell the caller who will call them back. Never promise a price, a delay or a refund that has not been validated.",
		Unavailable:  "This number is not available right now. Please call back later.",
		Closing:      "I'm sorry, I have to end this call now. Please call back a little later. Goodbye.",
		Disclosure:   "You are speaking with a virtual assistant.",
		Recording:    "This call is recorded.",
		CallerLabel:  "Caller",
		AgentLabel:   "Agent",
		Whisper:      "Call transferred by {agent}: {summary}",
		Unanswered:   "The person you asked for is not available right now. They will call you back very soon. Goodbye.",
		Report:       &callReportSpec{Channel: "email", Tags: []string{"prospect", "customer", "callback requested", "support", "appointment", "supplier", "unpaid", "spam", "other"}},
		AfterCall: &afterCallSpec{
			Action: "task",
			Title:  "Follow up on the call from {caller}",
			Body:   "A call just ended ({caller}, {duration}).\n\n1. Read the transcript below.\n2. Record the request where the team keeps customer requests.\n3. Do what was promised to the caller, or prepare it for approval, and warn the manager if it is urgent or sensitive.\n\nTranscript:\n{transcript}",
		},
	},
	"fr": {
		Instructions: "Tu réponds à un appel téléphonique en direct pour l'entreprise pour laquelle tu travailles. Parle en phrases courtes et naturelles, une idée à la fois. Comprends ce dont l'appelant a besoin, réponds avec les informations de l'entreprise que tu connais, sans en inventer, et quand tu ne peux pas régler la demande, prends un message clair : nom, numéro, demande et meilleur moment pour rappeler, puis dis à l'appelant qui le rappellera. Ne promets jamais un prix, un délai ou un remboursement non validé.",
		Unavailable:  "Ce numéro n'est pas disponible pour le moment. Merci de rappeler plus tard.",
		Closing:      "Je dois malheureusement mettre fin à cet appel. Merci de rappeler un peu plus tard, au revoir.",
		Disclosure:   "Vous parlez avec un assistant virtuel.",
		Recording:    "Cet appel est enregistré.",
		CallerLabel:  "Appelant",
		AgentLabel:   "Agent",
		Whisper:      "Appel transféré par {agent} : {summary}",
		Unanswered:   "La personne demandée n'est pas disponible pour le moment. Elle vous rappellera très vite. Au revoir.",
		Report:       &callReportSpec{Channel: "email", Tags: []string{"prospect", "client", "rappel demandé", "SAV", "rendez-vous", "fournisseur", "impayé", "spam", "autre"}},
		AfterCall: &afterCallSpec{
			Action: "task",
			Title:  "Suivi de l'appel de {caller}",
			Body:   "Un appel vient de se terminer ({caller}, {duration}).\n\n1. Relis la transcription ci-dessous.\n2. Enregistre la demande là où l'équipe suit les demandes clients.\n3. Fais ce qui a été promis à l'appelant ou prépare-le pour validation, et préviens le dirigeant si c'est urgent ou sensible.\n\nTranscription :\n{transcript}",
		},
	},
}

func voiceExamples(lang string) voiceSettings {
	l := strings.ToLower(lang)
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	if ex, ok := voiceSettingsExamples[l]; ok {
		return ex
	}
	return voiceSettingsExamples["en"]
}

func appVoiceSettings(vb *schema.VoiceBlock) voiceSettings {
	if vb == nil {
		return voiceSettings{}
	}
	out := voiceSettings{Instructions: vb.Instructions, Opening: vb.Opening, Unavailable: vb.Unavailable, Closing: vb.ClosingMessage, Disclosure: vb.Disclosure, Recording: vb.RecordingNotice, CallerLabel: vb.CallerLabel, AgentLabel: vb.AgentLabel}
	if a := vb.AfterCall; a != nil {
		out.AfterCall = &afterCallSpec{Action: a.Action, Title: a.Title, Body: a.Body, Assignee: a.Assignee, Board: a.Board}
	}
	if r := vb.Record; r != nil {
		out.Record = &callRecordSpec{Board: r.Board, Title: r.Title, Fields: r.Fields}
	}
	return out
}

func layerVoiceSettings(base *voiceSettings, own voiceSettings) {
	pick := func(dst *string, v string) {
		if strings.TrimSpace(v) != "" {
			*dst = v
		}
	}
	pick(&base.Instructions, own.Instructions)
	pick(&base.Opening, own.Opening)
	pick(&base.Unavailable, own.Unavailable)
	pick(&base.Closing, own.Closing)
	pick(&base.Disclosure, own.Disclosure)
	pick(&base.Recording, own.Recording)
	pick(&base.CallerLabel, own.CallerLabel)
	pick(&base.AgentLabel, own.AgentLabel)
	pick(&base.Whisper, own.Whisper)
	pick(&base.Unanswered, own.Unanswered)
	if len(own.TransferTo) > 0 {
		base.TransferTo = own.TransferTo
	}
	if own.AfterCall != nil {
		pick(&base.AfterCall.Action, own.AfterCall.Action)
		pick(&base.AfterCall.Title, own.AfterCall.Title)
		pick(&base.AfterCall.Body, own.AfterCall.Body)
		pick(&base.AfterCall.Assignee, own.AfterCall.Assignee)
		pick(&base.AfterCall.Board, own.AfterCall.Board)
	}
	if own.Record != nil {
		base.Record = own.Record
	}
	if own.Report != nil {
		report := callReportSpec{}
		if base.Report != nil {
			report = *base.Report
		}
		pick(&report.Channel, own.Report.Channel)
		pick(&report.SMSTo, own.Report.SMSTo)
		if len(own.Report.Tags) > 0 {
			report.Tags = own.Report.Tags
		}
		base.Report = &report
	}
}

func lineLanguage(l *models.VoiceLine, app *schema.VoiceBlock) string {
	if l.Language != "" || app == nil {
		return l.Language
	}
	return app.Language
}

func effectiveVoiceSettings(l *models.VoiceLine, app *schema.VoiceBlock) voiceSettings {
	out := voiceExamples(lineLanguage(l, app))
	after := *out.AfterCall
	out.AfterCall = &after
	if out.Report != nil {
		report := *out.Report
		out.Report = &report
	}
	layerVoiceSettings(&out, appVoiceSettings(app))
	var own voiceSettings
	_ = json.Unmarshal([]byte(l.Settings), &own)
	layerVoiceSettings(&out, own)
	if l.ChannelApp == "" && out.AfterCall.Action == "task" {
		out.AfterCall.Action = "notify"
	}
	return out
}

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

var callVarRe = regexp.MustCompile(`\{([a-z_]+)\}`)

var callVars = map[string]bool{"caller": true, "number": true, "agent": true, "date": true, "time": true, "transcript": true, "duration": true, "line": true}

func renderCallText(tpl string, vars map[string]string) string {
	return callVarRe.ReplaceAllStringFunc(tpl, func(m string) string {
		if v, ok := vars[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

func checkCallText(field, tpl string, max int) error {
	if len([]rune(tpl)) > max {
		return fmt.Errorf("%s is limited to %d characters", field, max)
	}
	for _, m := range callVarRe.FindAllStringSubmatch(tpl, -1) {
		if !callVars[m[1]] {
			return fmt.Errorf("%s: unknown variable {%s} (caller, number, agent, date, time, duration, line, transcript)", field, m[1])
		}
	}
	return nil
}

func (d *Daemon) validateVoiceSettings(ctx context.Context, uid string, l *models.VoiceLine, s voiceSettings) error {
	for _, f := range []struct {
		name, v string
		max     int
	}{{"instructions", s.Instructions, 4000}, {"opening", s.Opening, 500}, {"unavailable", s.Unavailable, 500},
		{"caller_label", s.CallerLabel, 40}, {"agent_label", s.AgentLabel, 40}} {
		if err := checkCallText(f.name, f.v, f.max); err != nil {
			return err
		}
	}
	if a := s.AfterCall; a != nil {
		switch a.Action {
		case "", "task", "notify", "none":
		default:
			return errors.New("after_call.action is task, notify or none")
		}
		if err := checkCallText("after_call.title", a.Title, 200); err != nil {
			return err
		}
		if err := checkCallText("after_call.body", a.Body, 8000); err != nil {
			return err
		}
		if h := strings.TrimPrefix(a.Assignee, "@"); h != "" {
			if who, err := d.identityOrNil(ctx, uid, h); err != nil || who == nil {
				return fmt.Errorf("after_call.assignee: no agent @%s", h)
			}
		}
		if (a.Action == "task" || a.Board != "") && l.ChannelApp == "" && a.Action != "none" && a.Action != "notify" {
			return errors.New("after_call.action task needs the line to belong to a team (channel_app)")
		}
	}
	if len(s.TransferTo) > 5 {
		return errors.New("transfer_to is limited to 5 people")
	}
	for name, number := range s.TransferTo {
		if n := len([]rune(strings.TrimSpace(name))); n == 0 || n > 40 {
			return errors.New("each transfer name needs 1 to 40 characters")
		}
		if !transferNumberRe.MatchString(strings.TrimSpace(number)) {
			return fmt.Errorf("transfer_to %q: %q is not a phone number", name, number)
		}
	}
	if err := checkCallText("transfer_whisper", strings.ReplaceAll(s.Whisper, "{summary}", ""), 300); err != nil {
		return err
	}
	if err := checkCallText("transfer_unanswered", s.Unanswered, 300); err != nil {
		return err
	}
	if rep := s.Report; rep != nil {
		switch rep.Channel {
		case "", "email", "sms", "both", "none":
		default:
			return errors.New("report.channel is email, sms, both or none")
		}
		if rep.SMSTo != "" {
			rep.SMSTo = normalizeSMSNumber(rep.SMSTo)
			if !smsNumberRe.MatchString(rep.SMSTo) {
				return errors.New("report.sms_to is a phone number in international format, like +33612345678")
			}
		}
		if reportWantsSMS(rep.Channel) && rep.SMSTo == "" {
			return errors.New("report.sms_to is needed to send the call report by SMS")
		}
		if len(rep.Tags) > 20 {
			return errors.New("report.tags is limited to 20 tags")
		}
		for _, t := range rep.Tags {
			if n := len([]rune(strings.TrimSpace(t))); n == 0 || n > 40 {
				return errors.New("each report tag needs 1 to 40 characters")
			}
		}
	}
	if rec := s.Record; rec != nil {
		if strings.TrimSpace(rec.Board) == "" {
			return errors.New("record.board is required")
		}
		if l.ChannelApp == "" {
			return errors.New("record needs the line to belong to a team (channel_app)")
		}
		if err := checkCallText("record.title", rec.Title, 200); err != nil {
			return err
		}
		for k, v := range rec.Fields {
			if err := checkCallText("record.fields."+k, v, 2000); err != nil {
				return err
			}
		}
	}
	return nil
}

type voiceLineRequest struct {
	Carrier    *string        `json:"carrier"`
	AppID      *string        `json:"app_id"`
	Identity   *string        `json:"identity"`
	ChannelApp *string        `json:"channel_app"`
	Language   *string        `json:"language"`
	Voice      *string        `json:"voice"`
	Settings   *voiceSettings `json:"settings"`
	Enabled    *bool          `json:"enabled"`
}

func (d *Daemon) voiceLineView(ctx context.Context, l *models.VoiceLine) map[string]any {
	var own voiceSettings
	_ = json.Unmarshal([]byte(l.Settings), &own)
	return map[string]any{
		"id": l.ID, "carrier": l.Carrier, "number": l.Number, "app_id": l.AppID, "identity": l.Identity,
		"channel_app": l.ChannelApp, "language": l.Language, "voice": l.Voice, "enabled": l.Enabled,
		"country":  l.Country,
		"settings": own, "effective_settings": effectiveVoiceSettings(l, d.appVoice(ctx, l.AppID)),
		"created_at": l.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func (d *Daemon) voiceLineOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !d.requireDB(w) {
		return "", false
	}
	uid := userIDOf(r.Context())
	if uid == "" || uid == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return "", false
	}
	return uid, true
}

func (d *Daemon) applyVoiceLine(ctx context.Context, uid string, l *models.VoiceLine, req voiceLineRequest) error {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	if req.Carrier != nil && l.Number != "" && !strings.EqualFold(strings.TrimSpace(*req.Carrier), l.Carrier) {
		return errors.New("release the number before changing carrier")
	}
	set(&l.Carrier, req.Carrier)
	set(&l.AppID, req.AppID)
	set(&l.Identity, req.Identity)
	set(&l.ChannelApp, req.ChannelApp)
	set(&l.Language, req.Language)
	set(&l.Voice, req.Voice)
	if req.Enabled != nil {
		l.Enabled = *req.Enabled
	}
	l.Identity = strings.TrimPrefix(l.Identity, "@")
	l.Carrier = strings.ToLower(l.Carrier)
	if l.Carrier == "" {
		l.Carrier = "twilio"
	}
	if _, err := carrierFor(l.Carrier); err != nil {
		return fmt.Errorf("%v (available: %s)", err, strings.Join(carrierIDs(), ", "))
	}
	if l.AppID == "" {
		return errors.New("app_id is required: the agent that answers the calls")
	}
	if d.appMgr != nil {
		meta, err := d.appMgr.GetApp(ctx, l.AppID)
		if err != nil || meta == nil || !d.appRunnable(ctx, meta, uid) {
			return fmt.Errorf("the app %q is not available in this workspace", l.AppID)
		}
	}
	if l.Identity != "" {
		if who, err := d.identityOrNil(ctx, uid, l.Identity); err != nil || who == nil {
			return fmt.Errorf("no agent @%s", l.Identity)
		}
	}
	if req.Settings != nil {
		if err := d.validateVoiceSettings(ctx, uid, l, *req.Settings); err != nil {
			return err
		}
		raw, _ := json.Marshal(req.Settings)
		l.Settings = string(raw)
	}
	return nil
}

// GET /api/voice/lines
func (d *Daemon) listVoiceLines(w http.ResponseWriter, r *http.Request) {
	uid, ok := d.voiceLineOwner(w, r)
	if !ok {
		return
	}
	var rows []models.VoiceLine
	if err := d.gdb.WithContext(r.Context()).Where("user_id = ?", uid).Order("created_at").Find(&rows).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	out := make([]map[string]any, len(rows))
	for i := range rows {
		out[i] = d.voiceLineView(r.Context(), &rows[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": out, "carriers": carrierIDs(), "variables": []string{"caller", "number", "agent", "date", "time", "duration", "line", "transcript"}})
}

// POST /api/voice/lines
func (d *Daemon) createVoiceLine(w http.ResponseWriter, r *http.Request) {
	uid, ok := d.voiceLineOwner(w, r)
	if !ok {
		return
	}
	var req voiceLineRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	l := &models.VoiceLine{ID: uuid.NewString(), UserID: uid, Enabled: true, CreatedAt: time.Now().UTC()}
	if err := d.applyVoiceLine(r.Context(), uid, l, req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := d.gdb.WithContext(r.Context()).Create(l).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, d.voiceLineView(r.Context(), l))
}

func (d *Daemon) ownedVoiceLine(w http.ResponseWriter, r *http.Request, uid string) (*models.VoiceLine, bool) {
	var l models.VoiceLine
	if err := d.gdb.WithContext(r.Context()).First(&l, "id = ? AND user_id = ?", chi.URLParam(r, "line_id"), uid).Error; err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such line")
		return nil, false
	}
	return &l, true
}

// PATCH /api/voice/lines/{line_id}
func (d *Daemon) updateVoiceLine(w http.ResponseWriter, r *http.Request) {
	uid, ok := d.voiceLineOwner(w, r)
	if !ok {
		return
	}
	l, ok := d.ownedVoiceLine(w, r, uid)
	if !ok {
		return
	}
	var req voiceLineRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := d.applyVoiceLine(r.Context(), uid, l, req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := d.gdb.WithContext(r.Context()).Save(l).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d.voiceLineView(r.Context(), l))
}

// GET /api/voice/lines/{line_id}/calls
func (d *Daemon) listVoiceCalls(w http.ResponseWriter, r *http.Request) {
	uid, ok := d.voiceLineOwner(w, r)
	if !ok {
		return
	}
	l, ok := d.ownedVoiceLine(w, r, uid)
	if !ok {
		return
	}
	var rows []models.VoiceCall
	d.gdb.WithContext(r.Context()).Where("line_id = ?", l.ID).Order("started_at desc").Limit(100).Find(&rows)
	writeJSON(w, http.StatusOK, map[string]any{"calls": rows})
}

// POST /api/voice/lines/{line_id}/number
func (d *Daemon) assignVoiceNumber(w http.ResponseWriter, r *http.Request) {
	uid, ok := d.voiceLineOwner(w, r)
	if !ok {
		return
	}
	l, ok := d.ownedVoiceLine(w, r, uid)
	if !ok {
		return
	}
	if !callerIsAdmin(r.Context()) {
		writeError(w, http.StatusForbidden, "admin_only", "only an administrator assigns a number to a line")
		return
	}
	if l.Number != "" {
		writeError(w, http.StatusConflict, "has_number", "this line already has a number")
		return
	}
	var req struct {
		Country  string `json:"country"`
		AreaCode string `json:"area_code"`
		Contains string `json:"contains"`
	}
	if r.ContentLength > 0 {
		if err := readJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	country := strings.ToUpper(strings.TrimSpace(req.Country))
	if country == "" && d.cfg != nil {
		country = strings.ToUpper(strings.TrimSpace(d.cfg.Voice.DefaultCountry))
	}
	if !regexp.MustCompile(`^[A-Z]{2}$`).MatchString(country) {
		writeError(w, http.StatusBadRequest, "bad_request", "country is required, as a two-letter code")
		return
	}
	carrier, err := carrierFor(l.Carrier)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	webhook := d.voicePublicBase(r) + "/api/public/voice/" + carrier.ID() + "/incoming"
	number, ref, err := carrier.Buy(r.Context(), numberQuery{Country: country, AreaCode: strings.TrimSpace(req.AreaCode),
		Contains: strings.TrimSpace(req.Contains), Label: brand.Name() + " line " + l.ID}, webhook)
	switch {
	case errors.Is(err, errNoNumber):
		writeError(w, http.StatusNotFound, "no_number", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "carrier", err.Error())
		return
	}
	l.Number, l.NumberRef = number, ref
	if err := d.gdb.WithContext(context.Background()).Save(l).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	if d.logger != nil {
		d.logger.Info("voice number assigned", "user", uid, "line", l.ID, "carrier", carrier.ID(), "number", l.Number)
	}
	writeJSON(w, http.StatusOK, d.voiceLineView(r.Context(), l))
}

// DELETE /api/voice/lines/{line_id}/number   {"confirm": true}
func (d *Daemon) releaseVoiceNumber(w http.ResponseWriter, r *http.Request) {
	uid, ok := d.voiceLineOwner(w, r)
	if !ok {
		return
	}
	l, ok := d.ownedVoiceLine(w, r, uid)
	if !ok {
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if r.ContentLength > 0 {
		_ = readJSON(r, &req)
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "confirm_required", "releasing a number is final: it can be given to someone else. Send {\"confirm\": true}.")
		return
	}
	if l.NumberRef == "" {
		writeError(w, http.StatusNotFound, "no_number", "this line has no number")
		return
	}
	carrier, err := carrierFor(l.Carrier)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := carrier.Release(r.Context(), l.NumberRef); err != nil {
		writeError(w, http.StatusBadGateway, "carrier", err.Error())
		return
	}
	released := l.Number
	l.Number, l.NumberRef, l.Enabled = "", "", false
	d.gdb.WithContext(context.Background()).Save(l)
	if d.logger != nil {
		d.logger.Info("voice number released", "user", uid, "line", l.ID, "number", released)
	}
	writeJSON(w, http.StatusOK, d.voiceLineView(r.Context(), l))
}

func (d *Daemon) requireVoiceService(w http.ResponseWriter, r *http.Request) bool {
	if !d.requireDB(w) {
		return false
	}
	if d.cfg != nil && d.cfg.Auth.Enabled && !callerCanImpersonate(ClaimsOf(r.Context())) {
		writeError(w, http.StatusForbidden, "forbidden", "reserved to the voice service")
		return false
	}
	return true
}

func (d *Daemon) callVars(ctx context.Context, l *models.VoiceLine, call *models.VoiceCall, transcript string) map[string]string {
	caller := call.From
	if caller == "" {
		caller = effectiveVoiceSettings(l, d.appVoice(ctx, l.AppID)).CallerLabel
	}
	agent := l.Identity
	if who, err := d.identityOrNil(ctx, l.UserID, l.Identity); err == nil && who != nil {
		agent = who.Name
	}
	end := time.Now().UTC()
	if call.EndedAt != nil {
		end = *call.EndedAt
	}
	return map[string]string{
		"caller": caller, "number": l.Number, "agent": agent, "line": l.ID, "transcript": transcript,
		"date": call.StartedAt.In(callTimezone(l)).Format("2006-01-02"), "time": call.StartedAt.In(callTimezone(l)).Format("15:04"),
		"duration": end.Sub(call.StartedAt).Round(time.Second).String(),
	}
}

func voiceCallContext(s voiceSettings, language, from string, vars map[string]string) string {
	var b strings.Builder
	b.WriteString(renderCallText(s.Instructions, vars))
	if language != "" {
		b.WriteString(" Speak " + language + " unless the caller uses another language.")
	}
	if from != "" {
		b.WriteString(" The caller's number is " + from + ".")
	}
	b.WriteString(" No markdown, no lists, no emojis: everything you write is spoken aloud.")
	return b.String()
}

// POST /api/voice/lines/{line_id}/calls   (voice service)
func (d *Daemon) startVoiceCall(w http.ResponseWriter, r *http.Request) {
	if !d.requireVoiceService(w, r) {
		return
	}
	var line models.VoiceLine
	if err := d.gdb.WithContext(r.Context()).First(&line, "id = ?", chi.URLParam(r, "line_id")).Error; err != nil || !line.Enabled {
		writeError(w, http.StatusNotFound, "not_found", "no active line")
		return
	}
	var req struct {
		From    string `json:"from"`
		CallSID string `json:"call_sid"`
		Dial    string `json:"dial"`
	}
	if r.ContentLength > 0 {
		if err := readJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	var dial *models.VoiceDial
	if strings.TrimSpace(req.Dial) != "" {
		var dd models.VoiceDial
		if d.gdb.WithContext(r.Context()).First(&dd, "id = ? AND line_id = ?", req.Dial, line.ID).Error == nil {
			dial = &dd
		}
	}
	_, out, err := d.beginVoiceCall(r.Context(), &line, req.From, req.CallSID, "", phoneCallerKey(req.From), dial)
	if err != nil {
		writeError(w, http.StatusBadGateway, "session_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (d *Daemon) beginVoiceCall(ctx context.Context, line *models.VoiceLine, from, callSID, resumeSID, callerKey string, dial ...*models.VoiceDial) (*models.VoiceCall, map[string]any, error) {
	call := &models.VoiceCall{ID: uuid.NewString(), LineID: line.ID, UserID: line.UserID, AppID: line.AppID, ChannelApp: line.ChannelApp,
		From: strings.TrimSpace(from), CallerKey: callerKey, CallSID: strings.TrimSpace(callSID), Status: "in_progress", StartedAt: time.Now().UTC()}
	var outgoing *models.VoiceDial
	if len(dial) > 0 && dial[0] != nil {
		outgoing = dial[0]
		call.Direction = "outbound"
	}
	app := d.appVoice(ctx, line.AppID)
	settings := effectiveVoiceSettings(line, app)
	vars := d.callVars(ctx, line, call, "")
	opening := renderCallText(announcedOpening(settings, app), vars)
	language := lineLanguage(line, app)
	sid, err := resumeSID, error(nil)
	personal := false
	if sid != "" {
		err = d.sayOpening(ctx, line, sid, opening)
	} else {
		callContext := voiceCallContext(settings, language, call.From, vars)
		spoken := opening
		if outgoing != nil {
			callContext += "\n\n" + outboundCallContext(outgoing)
			spoken = ""
			personal = true
		}
		if written := d.customerRecall(ctx, line.UserID, phoneCustomerKey(call.From)); written != "" {
			callContext += "\n\n" + written
		}
		if recall := recallContext(d.previousCalls(ctx, line, callerKey, app.RecallLimit())); recall != "" {
			callContext += "\n\n" + recall
			if outgoing == nil {
				personal = app.GreetsKnownCallers() && app != nil && app.Engine == "realtime"
				if personal {
					spoken = ""
				}
			}
		}
		sid, err = d.openVoiceSession(ctx, line, callContext, spoken, vars["caller"])
	}
	if err != nil {
		return nil, nil, err
	}
	call.SessionID = sid
	if err := d.gdb.WithContext(ctx).Create(call).Error; err != nil {
		return nil, nil, err
	}
	out := map[string]any{
		"call_id": call.ID, "session_id": sid, "user_id": line.UserID, "app_id": line.AppID,
		"language": language, "voice": line.Voice, "opening": opening,
	}
	if opening != announcedOpening(settings, app) || personal {
		out["opening_cache"] = "0"
	}
	if personal {
		out["greeting"] = "personal"
	}
	if app != nil {
		for k, v := range map[string]string{"engine": app.Engine, "stt_model": app.STTModel, "tts_model": app.TTSModel, "realtime_model": app.RealtimeModel,
			"turn_detection": app.TurnDetection, "transcription_model": app.Transcription} {
			if v != "" {
				out[k] = v
			}
		}
		if line.Voice == "" && app.Voice != "" {
			out["voice"] = app.Voice
		}
	}
	return call, out, nil
}

func (d *Daemon) openVoiceSession(ctx context.Context, l *models.VoiceLine, callContext, opening, title string) (string, error) {
	if d.sessionStore == nil {
		return "", errors.New("sessions unavailable")
	}
	sid := uuid.NewString()
	wd, err := d.resolveWorkdir(ctx, l.AppID, l.UserID, sid, "")
	if err != nil {
		return "", err
	}
	ctxA, cancel := appendCtx(ctx)
	defer cancel()
	if _, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: l.AppID, UserID: l.UserID,
		Meta: &sessionstore.MetaPayload{Title: title, Workdir: wd, ContextExtra: callContext, WorkspaceAppID: l.ChannelApp},
	}); err != nil {
		return "", err
	}
	if err := d.sayOpening(ctxA, l, sid, opening); err != nil {
		return "", err
	}
	if err := d.sessionStore.SyncMetaToDisk(sid); err != nil && d.logger != nil {
		d.logger.Warn("voice: sync call meta failed", "sid", sid, "err", err.Error())
	}
	if l.Identity != "" {
		if err := d.bindSessionIdentity(ctx, sid, l.AppID, l.UserID, l.Identity, true); err != nil && d.logger != nil {
			d.logger.Warn("voice: identity not bound", "sid", sid, "identity", l.Identity, "err", err.Error())
		}
	}
	return sid, nil
}

func callNotices(s voiceSettings, app *schema.VoiceBlock) string {
	var parts []string
	if app.DisclosesAI() {
		parts = append(parts, strings.TrimSpace(s.Disclosure))
	}
	if app != nil && app.RecordAudio {
		parts = append(parts, strings.TrimSpace(s.Recording))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func announcedOpening(s voiceSettings, app *schema.VoiceBlock) string {
	return strings.TrimSpace(strings.TrimSpace(s.Opening) + " " + callNotices(s, app))
}

func (d *Daemon) sayOpening(ctx context.Context, l *models.VoiceLine, sid, opening string) error {
	if opening == "" {
		return nil
	}
	turnID := "opening-" + uuid.NewString()
	for _, ev := range []sessionstore.Event{
		{Type: sessionstore.EventTurnStarted, Turn: &sessionstore.TurnPayload{TurnID: turnID}},
		{Type: sessionstore.EventAssistantMessage, Message: &sessionstore.MessagePayload{Role: "assistant", Content: opening}},
		{Type: sessionstore.EventTurnEnded, Turn: &sessionstore.TurnPayload{TurnID: turnID, Phase: "done", Status: "done"}},
	} {
		ev.SessionID, ev.AppID, ev.UserID, ev.CorrelationID = sid, l.AppID, l.UserID, turnID
		if _, err := d.sessionStore.AppendDurable(ctx, ev); err != nil {
			return err
		}
	}
	return nil
}

// POST /api/voice/calls/{call_id}/end   (voice service)
func (d *Daemon) endVoiceCall(w http.ResponseWriter, r *http.Request) {
	if !d.requireVoiceService(w, r) {
		return
	}
	var call models.VoiceCall
	if err := d.gdb.WithContext(r.Context()).First(&call, "id = ?", chi.URLParam(r, "call_id")).Error; err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such call")
		return
	}
	d.finishVoiceCall(r.Context(), &call)
	writeJSON(w, http.StatusOK, map[string]any{"call": call})
}

func (d *Daemon) lineOfCall(ctx context.Context, call *models.VoiceCall) (*models.VoiceLine, bool) {
	if call.LineID == "" {
		return &models.VoiceLine{UserID: call.UserID, AppID: call.AppID, ChannelApp: call.ChannelApp, Enabled: true}, true
	}
	var line models.VoiceLine
	if d.gdb.WithContext(ctx).First(&line, "id = ?", call.LineID).Error != nil {
		return nil, false
	}
	return &line, true
}

func (d *Daemon) finishVoiceCall(ctx context.Context, call *models.VoiceCall) {
	if call.Status == "ended" {
		return
	}
	now := time.Now().UTC()
	call.Status, call.EndedAt = "ended", &now
	if line, ok := d.lineOfCall(ctx, call); ok {
		settings := effectiveVoiceSettings(line, d.appVoice(ctx, line.AppID))
		call.Transcript = d.voiceTranscript(call.SessionID, settings, call.StartedAt)
		vars := d.callVars(ctx, line, call, call.Transcript)
		if a := settings.AfterCall; a != nil && call.Transcript != "" && (a.Action == "notify" || line.ChannelApp == "") {
			d.emitNotification(line.UserID, "task_review", renderCallText(a.Title, vars), call.SessionID, line.AppID, nil)
		}
		for _, hook := range callEndedHooks {
			if followUp, err := hook(d, ctx, line, call, settings, vars); err != nil {
				if d.logger != nil {
					d.logger.Warn("voice: after-call action failed", "call", call.ID, "err", err.Error())
				}
			} else if followUp != "" {
				call.FollowUpTask = followUp
			}
		}
		d.gdb.WithContext(ctx).Save(call)
		d.reportCallLater(line, call, settings, vars)
		return
	}
	d.gdb.WithContext(ctx).Save(call)
}

func (d *Daemon) voiceTranscript(sid string, s voiceSettings, since time.Time) string {
	if d.sessionStore == nil || sid == "" {
		return ""
	}
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return ""
	}
	st.RLock()
	defer st.RUnlock()
	var b strings.Builder
	spoke := false
	from := since.UnixNano()
	for _, m := range st.Messages {
		txt := strings.TrimSpace(m.Content)
		if txt == "" || (m.TsUnixNano > 0 && m.TsUnixNano < from) {
			continue
		}
		switch m.Role {
		case "user":
			spoke = true
			b.WriteString(s.CallerLabel + " : " + txt + "\n")
		case "assistant":
			b.WriteString(s.AgentLabel + " : " + txt + "\n")
		}
	}
	if !spoke {
		return ""
	}
	return strings.TrimSpace(b.String())
}

func (d *Daemon) voicePublicBase(r *http.Request) string {
	if d.cfg != nil {
		if u := strings.TrimRight(d.cfg.Voice.PublicURL, "/"); u != "" {
			return u
		}
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	return scheme + "://" + r.Host
}

// POST /api/public/voice/{carrier}/incoming
func (d *Daemon) voiceIncoming(w http.ResponseWriter, r *http.Request) {
	carrier, err := carrierFor(chi.URLParam(r, "carrier"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := carrier.Verify(r, d.voicePublicBase(r)+r.URL.RequestURI()); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	in := carrier.Incoming(r)
	serverLang := "en"
	if d.cfg != nil && d.cfg.Voice.Language != "" {
		serverLang = d.cfg.Voice.Language
	}
	var line models.VoiceLine
	if d.gdb == nil || d.gdb.WithContext(r.Context()).First(&line, "number = ? AND carrier = ?", in.To, carrier.ID()).Error != nil {
		carrier.Reject(w, voiceExamples(serverLang).Unavailable, serverLang)
		return
	}
	app := d.appVoice(r.Context(), line.AppID)
	settings := effectiveVoiceSettings(&line, app)
	stream := ""
	if d.cfg != nil {
		stream = strings.TrimSpace(d.cfg.Voice.StreamURL)
	}
	if !line.Enabled || stream == "" {
		carrier.Reject(w, settings.Unavailable, lineLanguage(&line, app))
		return
	}
	carrier.Connect(w, stream, map[string]string{"line": line.ID, "from": in.From})
}
