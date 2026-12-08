package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/runtime/internal/application/voice/realtime"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

const transferTool = "transfer_call"

func (d *Daemon) callSIDColumn() string {
	return d.gdb.NamingStrategy.ColumnName("", "CallSID")
}

func (d *Daemon) liveCarrierCall(ctx context.Context, sid string) (*models.VoiceCall, *models.VoiceLine, voiceCarrier) {
	if d.gdb == nil || sid == "" {
		return nil, nil, nil
	}
	var call models.VoiceCall
	if d.gdb.WithContext(ctx).Where("session_id = ? AND status = ? AND "+d.callSIDColumn()+" <> ''", sid, "in_progress").Order("started_at DESC").First(&call).Error != nil {
		return nil, nil, nil
	}
	var line models.VoiceLine
	if d.gdb.WithContext(ctx).First(&line, "id = ?", call.LineID).Error != nil {
		return nil, nil, nil
	}
	carrier, err := carrierFor(line.Carrier)
	if err != nil {
		return nil, nil, nil
	}
	return &call, &line, carrier
}

var transferNumberRe = regexp.MustCompile(`^\+?[0-9][0-9 .\-]{5,19}$`)

type whisperNote struct {
	text, language string
	expires        time.Time
}

var whisperNotes sync.Map

func storeWhisper(text, language string) string {
	id := uuid.NewString()
	whisperNotes.Store(id, whisperNote{text: text, language: language, expires: time.Now().Add(10 * time.Minute)})
	return id
}

func takeWhisper(id string) (whisperNote, bool) {
	v, ok := whisperNotes.Load(id)
	if !ok {
		return whisperNote{}, false
	}
	n := v.(whisperNote)
	if time.Now().After(n.expires) {
		whisperNotes.Delete(id)
		return whisperNote{}, false
	}
	return n, true
}

func (d *Daemon) transferActions(ctx context.Context, sid string, fallback map[string]string, publicBase string) []realtime.CallAction {
	call, line, carrier := d.liveCarrierCall(ctx, sid)
	if call == nil {
		return nil
	}
	app := d.appVoice(ctx, line.AppID)
	settings := effectiveVoiceSettings(line, app)
	destinations := settings.TransferTo
	if len(destinations) == 0 {
		destinations = fallback
	}
	if len(destinations) == 0 {
		return nil
	}
	language := lineLanguage(line, app)
	agent := line.Identity
	if who, err := d.identityOrNil(ctx, line.UserID, line.Identity); err == nil && who != nil && who.Name != "" {
		agent = who.Name
	}
	names := make([]string, 0, len(destinations))
	for name := range destinations {
		names = append(names, name)
	}
	sort.Strings(names)
	var chosen, summary string
	return []realtime.CallAction{{
		Spec: realtime.ToolSpec{
			Name: transferTool,
			Description: "Transfer the caller to a person when they ask for one or when you cannot help. Tell the caller who you are transferring them to first, in the same reply, then call this. " +
				"Give a one-sentence summary for the person who picks up: who is calling and what they need. Available: " + strings.Join(names, ", ") + ".",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"to":      map[string]any{"type": "string", "enum": names, "description": "Who to transfer the caller to."},
					"summary": map[string]any{"type": "string", "description": "One sentence for the person who picks up: who is calling and what they need."},
				},
				"required": []string{"to", "summary"},
			},
		},
		Check: func(argsJSON string) (string, error) {
			var args struct {
				To      string `json:"to"`
				Summary string `json:"summary"`
			}
			_ = json.Unmarshal([]byte(argsJSON), &args)
			if _, ok := destinations[args.To]; !ok {
				return "", fmt.Errorf("unknown destination %q, choose one of: %s", args.To, strings.Join(names, ", "))
			}
			chosen, summary = args.To, strings.TrimSpace(args.Summary)
			return `{"status":"transferring"}`, nil
		},
		Run: func() {
			tctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			spec := transferSpec{To: strings.NewReplacer(" ", "", ".", "", "-", "").Replace(destinations[chosen]), Language: language, Unanswered: settings.Unanswered}
			if base := d.whisperBase(publicBase); summary != "" && base != "" {
				text := strings.NewReplacer("{agent}", agent, "{summary}", summary).Replace(settings.Whisper)
				spec.WhisperURL = base + "/api/public/voice/" + carrier.ID() + "/whisper?id=" + storeWhisper(text, language)
			}
			if err := carrier.Transfer(tctx, call.CallSID, spec); err != nil {
				slog.Warn("voice: transfer failed", "call", call.ID, "to", chosen, "err", err.Error())
				return
			}
			slog.Info("voice: call transferred", "call", call.ID, "to", chosen, "whisper", spec.WhisperURL != "")
		},
	}}
}

// POST /api/public/voice/{carrier}/whisper?id=…
func (d *Daemon) voiceWhisper(w http.ResponseWriter, r *http.Request) {
	carrier, err := carrierFor(chi.URLParam(r, "carrier"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := carrier.Verify(r, d.voicePublicBase(r)+r.URL.RequestURI()); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	note, ok := takeWhisper(r.URL.Query().Get("id"))
	if !ok {
		writeTwiML(w, twiml{})
		return
	}
	writeTwiML(w, twiml{Say: &twimlSay{Language: twilioSayLanguage(note.language), Text: note.text}})
}

func (d *Daemon) whisperBase(requestBase string) string {
	if d.cfg != nil {
		if u := strings.TrimRight(strings.TrimSpace(d.cfg.Voice.PublicURL), "/"); u != "" {
			return u
		}
	}
	u, err := url.Parse(strings.TrimSpace(requestBase))
	if err != nil || u.Scheme != "https" {
		return ""
	}
	host := u.Hostname()
	if host == "localhost" || !strings.Contains(host, ".") {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
		return ""
	}
	return strings.TrimRight(requestBase, "/")
}
