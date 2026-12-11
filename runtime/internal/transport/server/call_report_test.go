package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func init() {
	callReportRun = func(d *Daemon, line *models.VoiceLine, call *models.VoiceCall, s voiceSettings, vars map[string]string) {
		d.reportCall(line, call, s, vars)
	}
}

func TestParseCallReport_KeepsTheTagInTheLineList(t *testing.T) {
	tags := []string{"prospect", "SAV", "autre"}
	r, ok := parseCallReport("```json\n{\"caller_name\":\"Martin Durand\",\"summary\":\"Demande de devis.\",\"next_step\":\"Rappeler mardi\",\"urgent\":true,\"tag\":\"sav\"}\n```", tags)
	if !ok || r.Tag != "SAV" || !r.Urgent || r.CallerName != "Martin Durand" {
		t.Fatalf("got %+v ok=%v", r, ok)
	}
	r, ok = parseCallReport(`{"summary":"Appel sans suite.","tag":"inconnu"}`, tags)
	if !ok || r.Tag != "autre" {
		t.Fatalf("an unknown tag falls back to the last one, got %+v", r)
	}
	if _, ok := parseCallReport("pas du json", tags); ok {
		t.Fatal("a reply that is not JSON must be rejected")
	}
	if _, ok := parseCallReport(`{"summary":""}`, tags); ok {
		t.Fatal("an empty summary must be rejected")
	}
}

func TestCallReportSettings_LineOverridesTheLanguageDefaults(t *testing.T) {
	line := &models.VoiceLine{Language: "fr-FR"}
	s := effectiveVoiceSettings(line, nil)
	if s.Report == nil || s.Report.Channel != "email" || len(s.Report.Tags) == 0 || s.Report.Tags[0] != "prospect" {
		t.Fatalf("french defaults, got %+v", s.Report)
	}
	own, _ := json.Marshal(voiceSettings{Report: &callReportSpec{Channel: "none"}})
	line.Settings = string(own)
	s = effectiveVoiceSettings(line, nil)
	if s.Report.Channel != "none" || len(s.Report.Tags) == 0 {
		t.Fatalf("the line turns the e-mail off and keeps the tags, got %+v", s.Report)
	}
	if voiceExamples("fr").Report.Channel != "email" {
		t.Fatal("changing a line must never touch the shared defaults")
	}
}

func TestCallReportPrompt_ListsTheTagsAndTheLanguage(t *testing.T) {
	p := callReportPrompt([]string{"prospect", "SAV"}, "fr")
	if !strings.Contains(p, `"prospect", "SAV"`) || !strings.Contains(p, "the language whose code is fr") {
		t.Fatal(p)
	}
}

func TestValidateVoiceSettings_Report(t *testing.T) {
	d := &Daemon{}
	l := &models.VoiceLine{}
	if err := d.validateVoiceSettings(nil, "u", l, voiceSettings{Report: &callReportSpec{Channel: "sms"}}); err == nil {
		t.Fatal("an unknown channel must be refused")
	}
	if err := d.validateVoiceSettings(nil, "u", l, voiceSettings{Report: &callReportSpec{Channel: "email", Tags: []string{""}}}); err == nil {
		t.Fatal("an empty tag must be refused")
	}
	if err := d.validateVoiceSettings(nil, "u", l, voiceSettings{Report: &callReportSpec{Channel: "none", Tags: []string{"prospect"}}}); err != nil {
		t.Fatal(err)
	}
}

func TestCallReportFormats_DateAndDurationReadNaturally(t *testing.T) {
	start := time.Date(2026, 9, 27, 11, 12, 0, 0, time.UTC)
	end := start.Add(134 * time.Second)
	call := &models.VoiceCall{StartedAt: start, EndedAt: &end}
	if got := callDate(start, "fr-FR"); got != "27/09/2026" {
		t.Fatal(got)
	}
	if got := callDuration(call, "fr"); got != "2 min 14 s" {
		t.Fatal(got)
	}
	short := start.Add(40 * time.Second)
	if got := callDuration(&models.VoiceCall{StartedAt: start, EndedAt: &short}, "en"); got != "40 sec" {
		t.Fatal(got)
	}
}

func TestCallReport_TimeIsTheOwnersAndTheLineIsNamedOrATestCall(t *testing.T) {
	userTimezones.Store("owner-tz", "Europe/Paris")
	defer userTimezones.Delete("owner-tz")
	start := time.Date(2026, 9, 27, 9, 59, 0, 0, time.UTC)
	if got := start.In(callTimezone(&models.VoiceLine{UserID: "owner-tz"})).Format("15:04"); got != "11:59" {
		t.Fatalf("the owner's own clock, got %s", got)
	}
	if got := start.In(callTimezone(&models.VoiceLine{UserID: "nobody", Country: "fr"})).Format("15:04"); got != "11:59" {
		t.Fatalf("the line's country when the owner's zone is unknown, got %s", got)
	}
	if got := start.In(callTimezone(&models.VoiceLine{UserID: "nobody"})).Format("15:04"); got != "09:59" {
		t.Fatalf("UTC as the last resort, got %s", got)
	}
	if got := callLineWhere("+33 4 12 34 56 78", "fr"); got != "sur le +33 4 12 34 56 78" {
		t.Fatal(got)
	}
	if got := callLineWhere("", "fr-FR"); got != "à un appel de test" {
		t.Fatal(got)
	}
	if got := callLineWhere("", "en"); got != "a test call" {
		t.Fatal(got)
	}
}

func TestCallReport_ALineWithoutIdentityStillNamesItsAgent(t *testing.T) {
	name, handle := (&Daemon{}).callAgent(&models.VoiceLine{Identity: "rosa"}, &models.VoiceCall{}, "Rosa")
	if name != "Rosa" || handle != "rosa" {
		t.Fatalf("got %q %q", name, handle)
	}
}

func TestCallReport_EveryAppLanguageGetsItsOwnWords(t *testing.T) {
	for _, lang := range []string{"en", "fr", "es", "de", "it", "pt", "ru", "ja", "ko", "zh-CN", "ar"} {
		ex := voiceExamples(lang)
		if ex.Unavailable == "" || ex.Whisper == "" || ex.Unanswered == "" || ex.Report == nil || len(ex.Report.Tags) == 0 || ex.AfterCall == nil {
			t.Errorf("%s: missing defaults %+v", lang, ex)
		}
		if lang != "en" && ex.Unavailable == voiceExamples("en").Unavailable {
			t.Errorf("%s speaks English to its callers", lang)
		}
		if lang != "en" && callLineWhere("", lang) == "a test call" {
			t.Errorf("%s: test call label left in English", lang)
		}
	}
	if !strings.Contains(callReportPrompt(nil, "de-DE"), "the language whose code is de-DE") {
		t.Fatal("the summary follows any owner's language")
	}
	start := time.Date(2026, 9, 27, 11, 12, 0, 0, time.UTC)
	end := start.Add(134 * time.Second)
	if got := callDuration(&models.VoiceCall{StartedAt: start, EndedAt: &end}, "de"); got != "2 Min. 14 Sek." {
		t.Fatal(got)
	}
	if got := callDate(start, "de"); got != "27.09.2026" {
		t.Fatal(got)
	}
	if got := callLineWhere("+49 30 123", "de"); got != "unter +49 30 123" {
		t.Fatal(got)
	}
}
