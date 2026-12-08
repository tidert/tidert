package server

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

type callReport struct {
	CallerName string `json:"caller_name"`
	Summary    string `json:"summary"`
	NextStep   string `json:"next_step"`
	Urgent     bool   `json:"urgent"`
	Tag        string `json:"tag"`
}

var callReportRun = func(d *Daemon, line *models.VoiceLine, call *models.VoiceCall, s voiceSettings, vars map[string]string) {
	safego.Go("voice.callReport", func() { d.reportCall(line, call, s, vars) })
}

func (d *Daemon) reportCallLater(line *models.VoiceLine, call *models.VoiceCall, s voiceSettings, vars map[string]string) {
	if line == nil || call == nil || strings.TrimSpace(call.Transcript) == "" {
		return
	}
	callReportRun(d, line, call, s, vars)
}

func (d *Daemon) reportCall(line *models.VoiceLine, call *models.VoiceCall, s voiceSettings, vars map[string]string) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	channel := "email"
	if s.Report != nil && s.Report.Channel != "" {
		channel = s.Report.Channel
	}
	locale := UserLocale(line.UserID)
	if locale == "" {
		locale = lineLanguage(line, d.appVoice(ctx, line.AppID))
	}
	tags := lineReportTags(line)
	if len(tags) == 0 {
		if ex := voiceExamples(locale); ex.Report != nil {
			tags = ex.Report.Tags
		}
	}
	report, ok := d.summarizeCall(ctx, line, call, tags, locale)
	if !ok {
		report = callReport{Summary: clipRunes(call.Transcript, 600)}
		if len(tags) > 0 {
			report.Tag = tags[len(tags)-1]
		}
	}
	call.Summary, call.NextStep, call.Tag, call.Urgent = report.Summary, report.NextStep, report.Tag, report.Urgent
	if d.gdb != nil {
		d.gdb.WithContext(ctx).Model(&models.VoiceCall{}).Where("id = ?", call.ID).
			Updates(map[string]any{"summary": call.Summary, "next_step": call.NextStep, "tag": call.Tag, "urgent": call.Urgent})
	}
	d.noteCallOnCustomer(ctx, line, call)
	if !reportWantsEmail(channel) && !reportWantsSMS(channel) {
		return
	}
	reportVars := d.callReportVars(line, call, report, vars, locale)
	if reportWantsEmail(channel) {
		d.dispatchAuthEvent("call.summary", line.UserID, reportVars)
	}
	if reportWantsSMS(channel) && s.Report != nil {
		d.sendCallSMS(ctx, line, call, s.Report.SMSTo, callSMSBody(reportVars))
	}
}

func (d *Daemon) callReportVars(line *models.VoiceLine, call *models.VoiceCall, r callReport, vars map[string]string, locale string) map[string]any {
	caller := strings.TrimSpace(r.CallerName)
	if caller == "" {
		caller = vars["caller"]
	}
	number, dial := call.From, "tel:"+strings.ReplaceAll(call.From, " ", "")
	if strings.TrimSpace(number) == "" {
		number, dial = "—", ""
	}
	next := strings.TrimSpace(r.NextStep)
	if next == "" {
		next = "—"
	}
	web := d.webBase()
	loc := callTimezone(line)
	started := call.StartedAt.In(loc)
	agentName, agentHandle := d.callAgent(line, call, vars["agent"])
	callURL := web + "/workspace?c=" + url.QueryEscape(line.AppID) + "&session=" + url.QueryEscape(call.SessionID)
	if dial == "" {
		dial = callURL
	}
	return map[string]any{
		"caller_name":       caller,
		"caller_phone":      number,
		"line_number":       line.Number,
		"agent_name":        agentName,
		"agent_handle":      agentHandle,
		"caller_phone_link": dial,
		"call_date":         callDate(started, locale),
		"call_time":         started.Format("15:04"),
		"line_where":        callLineWhere(line.Number, locale),
		"duration":          callDuration(call, locale),
		"tag":               r.Tag,
		"urgency_prefix":    callUrgencyPrefix(r.Urgent),
		"summary":           r.Summary,
		"next_step":         next,
		"call_url":          callURL,
	}
}

func callUrgencyPrefix(urgent bool) string {
	if urgent {
		return "Urgent · "
	}
	return ""
}

func callReportPrompt(tags []string, locale string) string {
	lang := "the language whose code is " + locale
	if strings.TrimSpace(locale) == "" {
		lang = "English"
	}
	var b strings.Builder
	b.WriteString("You write the report of a phone call for the owner of the business that received it. ")
	b.WriteString("Reply with one JSON object only, no prose, no code fence: ")
	b.WriteString(`{"caller_name": "", "summary": "", "next_step": "", "urgent": false, "tag": ""}. `)
	b.WriteString("caller_name: the caller's name and company as said in the call, empty if unknown. ")
	b.WriteString("summary: two or three plain sentences on who called, why, and what was answered or agreed. ")
	b.WriteString("next_step: the one concrete thing the business must do now (call back, confirm, send a quote), or empty if nothing. ")
	b.WriteString("urgent: true only if the caller has a problem that cannot wait. ")
	if len(tags) > 0 {
		b.WriteString("tag: exactly one of " + strings.Join(quoteAll(tags), ", ") + ". ")
	} else {
		b.WriteString("tag: one or two words naming the kind of call. ")
	}
	b.WriteString("Write summary and next_step in " + lang + ". Never invent anything that was not said.")
	return b.String()
}

func quoteAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = `"` + s + `"`
	}
	return out
}

func parseCallReport(raw string, tags []string) (callReport, bool) {
	raw = strings.TrimSpace(stripInlineReasoning(raw))
	if i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}"); i >= 0 && j > i {
		raw = raw[i : j+1]
	}
	var r callReport
	if err := json.Unmarshal([]byte(raw), &r); err != nil || strings.TrimSpace(r.Summary) == "" {
		return callReport{}, false
	}
	r.Tag = strings.TrimSpace(r.Tag)
	if len(tags) > 0 {
		matched := ""
		for _, t := range tags {
			if strings.EqualFold(t, r.Tag) {
				matched = t
			}
		}
		if matched == "" {
			matched = tags[len(tags)-1]
		}
		r.Tag = matched
	}
	return r, true
}

func (d *Daemon) summarizeCall(ctx context.Context, line *models.VoiceLine, call *models.VoiceCall, tags []string, locale string) (callReport, bool) {
	if d.compactor == nil || d.compactor.llm == nil {
		return callReport{}, false
	}
	_, conversation, agentID, byok := d.compactor.resolveContextConfig(ctx, line.AppID, call.SessionID)
	ctx = llm.WithUserJWT(ctx, d.wakeJWT(ctx, line.UserID, ""))
	for _, brain := range d.titleBrains(conversation, byok) {
		if r, ok := d.askCallReport(ctx, line, call, agentID, brain, byok, tags, locale); ok {
			return r, true
		}
	}
	return callReport{}, false
}

func (d *Daemon) askCallReport(ctx context.Context, line *models.VoiceLine, call *models.VoiceCall, agentID string, brain schema.Brain, byok bool, tags []string, locale string) (callReport, bool) {
	var apiKey, baseURL string
	if byok {
		apiKey, baseURL = embeddedBrainAuth(brain)
		if d.compactor.credResolver != nil {
			if uk, ub, ok := d.compactor.credResolver.Lookup(ctx, line.UserID, brain.Provider); ok {
				apiKey = uk
				if ub != "" {
					baseURL = ub
				}
			}
		}
	}
	budget := summaryMinBudget
	resp, err := d.compactor.llm.Chat(ctx, &llm.ChatRequest{
		BYOK:          byok,
		Provider:      brain.Provider,
		Model:         brain.Model,
		APIKey:        apiKey,
		BaseURL:       baseURL,
		UserJWT:       llm.UserJWTFromContext(ctx),
		MaxTokens:     &budget,
		Messages:      []llm.ChatMessage{{Role: "system", Content: callReportPrompt(tags, locale)}, {Role: "user", Content: clipRunes(call.Transcript, 12000)}},
		AppID:         line.AppID,
		SessionID:     call.SessionID,
		UserID:        line.UserID,
		AgentID:       agentID,
		AgentRole:     "call_report",
		CorrelationID: "call-report:" + call.ID,
	})
	if err != nil || resp == nil {
		if d.logger != nil && err != nil {
			d.logger.Warn("voice: call report model call failed", "call", call.ID, "model", brain.Model, "err", err.Error())
		}
		return callReport{}, false
	}
	return parseCallReport(resp.Content, tags)
}

func lineReportTags(line *models.VoiceLine) []string {
	var own voiceSettings
	if line == nil || json.Unmarshal([]byte(line.Settings), &own) != nil || own.Report == nil {
		return nil
	}
	return own.Report.Tags
}

func callBaseLang(locale string) string {
	l := strings.ToLower(strings.TrimSpace(locale))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	return l
}

func callDate(t time.Time, locale string) string {
	switch callBaseLang(locale) {
	case "en", "":
		return t.Format("Jan 2, 2006")
	case "de", "ru":
		return t.Format("02.01.2006")
	case "ja", "zh", "ko":
		return t.Format("2006/01/02")
	default:
		return t.Format("02/01/2006")
	}
}

func callDuration(call *models.VoiceCall, locale string) string {
	end := time.Now().UTC()
	if call.EndedAt != nil {
		end = *call.EndedAt
	}
	secs := int(end.Sub(call.StartedAt).Round(time.Second).Seconds())
	if secs < 0 {
		secs = 0
	}
	minutes, seconds := "min", "s"
	switch lang := callBaseLang(locale); {
	case lang == "en" || lang == "":
		seconds = "sec"
	case lang != "fr":
		if w, ok := voiceLanguages[lang]; ok {
			minutes, seconds = w.minutes, w.seconds
		}
	}
	m, sec := secs/60, secs%60
	if m == 0 {
		return strconv.Itoa(sec) + " " + seconds
	}
	return strconv.Itoa(m) + " " + minutes + " " + strconv.Itoa(sec) + " " + seconds
}

func (d *Daemon) callAgent(line *models.VoiceLine, call *models.VoiceCall, name string) (string, string) {
	handle := strings.TrimPrefix(strings.TrimSpace(line.Identity), "@")
	if handle == "" || name == "" || name == line.Identity {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if id := d.speakerOfSession(ctx, line.UserID, call.SessionID, line.AppID); id != nil && id.Name != "" {
			return id.Name, strings.TrimPrefix(id.Handle, "@")
		}
	}
	if handle == "" {
		handle = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), " ", ""))
	}
	if name == "" {
		name = handle
	}
	return name, handle
}

var countryTimezones = map[string]string{
	"FR": "Europe/Paris", "BE": "Europe/Brussels", "CH": "Europe/Zurich", "LU": "Europe/Luxembourg",
	"DE": "Europe/Berlin", "ES": "Europe/Madrid", "IT": "Europe/Rome", "PT": "Europe/Lisbon",
	"GB": "Europe/London", "IE": "Europe/Dublin", "NL": "Europe/Amsterdam", "CA": "America/Toronto",
	"SN": "Africa/Dakar", "CI": "Africa/Abidjan", "CM": "Africa/Douala", "MA": "Africa/Casablanca",
}

func callTimezone(line *models.VoiceLine) *time.Location {
	name := UserTimezone(line.UserID)
	if name == "" {
		name = countryTimezones[strings.ToUpper(strings.TrimSpace(line.Country))]
	}
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.UTC
}

func callLineWhere(number, locale string) string {
	number = strings.TrimSpace(number)
	lang := callBaseLang(locale)
	onLine, testCall := "on ", "a test call"
	switch lang {
	case "fr":
		onLine, testCall = "sur le ", "à un appel de test"
	case "en", "":
	default:
		if w, ok := voiceLanguages[lang]; ok {
			onLine, testCall = w.onLine, w.testCall
		}
	}
	if number == "" {
		return testCall
	}
	return onLine + number
}
