package validate

import (
	"regexp"
	"slices"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

var (
	voiceVarRe   = regexp.MustCompile(`\{([a-z_]+)\}`)
	voicePhoneRe = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
)

func (v *validator) checkVoice() {
	vb := v.def.Voice
	m := mode(v.def)
	if vb == nil {
		return
	}
	if m != schema.ModeVoice {
		v.errf(diagnostic.CodeModeFieldMisuse, "voice", "voice: configures a phone agent and is only valid in mode: voice (current mode: %s)", m)
		return
	}
	if vb.Engine != "" && !slices.Contains(schema.VoiceEngines, vb.Engine) {
		v.errf(diagnostic.CodeBadEnum, "voice.engine", "voice.engine is one of %s", strings.Join(schema.VoiceEngines, ", "))
	}
	if vb.TurnDetection != "" && !slices.Contains(schema.VoiceTurnDetections, vb.TurnDetection) {
		v.errf(diagnostic.CodeBadEnum, "voice.turn_detection", "voice.turn_detection is one of %s", strings.Join(schema.VoiceTurnDetections, ", "))
	}
	if vb.Eagerness != "" && !slices.Contains(schema.VoiceEagerness, vb.Eagerness) {
		v.errf(diagnostic.CodeBadEnum, "voice.eagerness", "voice.eagerness is one of %s", strings.Join(schema.VoiceEagerness, ", "))
	}
	if vb.NoiseReduction != "" && !slices.Contains(schema.VoiceNoiseReductions, vb.NoiseReduction) {
		v.errf(diagnostic.CodeBadEnum, "voice.noise_reduction", "voice.noise_reduction is one of %s", strings.Join(schema.VoiceNoiseReductions, ", "))
	}
	if c := vb.ContextTokens; c != nil && *c != 0 && (*c < schema.VoiceContextMin || *c > schema.VoiceContextMax) {
		v.errf(diagnostic.CodeOutOfRange, "voice.context_tokens", "voice.context_tokens is 0 (no limit) or between %d and %d", schema.VoiceContextMin, schema.VoiceContextMax)
	}
	if vb.ToolWaitSeconds != 0 && (vb.ToolWaitSeconds < 1 || vb.ToolWaitSeconds > 60) {
		v.errf(diagnostic.CodeOutOfRange, "voice.tool_wait_seconds", "voice.tool_wait_seconds is between 1 and 60")
	}
	for name, number := range vb.TransferTo {
		if strings.TrimSpace(name) == "" || len([]rune(name)) > 60 {
			v.errf(diagnostic.CodeBadLength, "voice.transfer_to", "voice.transfer_to: each destination needs a name of at most 60 characters")
		}
		if !voicePhoneRe.MatchString(strings.ReplaceAll(number, " ", "")) {
			v.errf(diagnostic.CodeBadRegex, "voice.transfer_to."+name, "voice.transfer_to.%s: %q is not a phone number in international format (+33612345678)", name, number)
		}
	}
	if r := vb.RecallCalls; r != nil && (*r < 0 || *r > schema.VoiceRecallMax) {
		v.errf(diagnostic.CodeOutOfRange, "voice.recall_calls", "voice.recall_calls is between 0 and %d", schema.VoiceRecallMax)
	}
	if h := vb.HistoryMessages; h != nil && (*h < 0 || *h > schema.VoiceHistoryMax) {
		v.errf(diagnostic.CodeOutOfRange, "voice.history_messages", "voice.history_messages is between 0 and %d", schema.VoiceHistoryMax)
	}
	if vb.SilenceMs != 0 && (vb.SilenceMs < schema.VoiceSilenceMinMs || vb.SilenceMs > schema.VoiceSilenceMaxMs) {
		v.errf(diagnostic.CodeOutOfRange, "voice.silence_ms", "voice.silence_ms is between %d and %d milliseconds", schema.VoiceSilenceMinMs, schema.VoiceSilenceMaxMs)
	}
	text := []struct {
		path, value string
		max         int
	}{
		{"voice.instructions", vb.Instructions, 4000}, {"voice.opening", vb.Opening, 500}, {"voice.unavailable", vb.Unavailable, 500},
		{"voice.hold_message", vb.HoldMessage, 200}, {"voice.closing_message", vb.ClosingMessage, 500},
		{"voice.disclosure", vb.Disclosure, 300}, {"voice.recording_notice", vb.RecordingNotice, 300},
		{"voice.caller_label", vb.CallerLabel, 40}, {"voice.agent_label", vb.AgentLabel, 40},
	}
	if a := vb.AfterCall; a != nil {
		if a.Action != "" && !slices.Contains(schema.VoiceAfterCallActions, a.Action) {
			v.errf(diagnostic.CodeBadEnum, "voice.after_call.action", "voice.after_call.action is one of %s", strings.Join(schema.VoiceAfterCallActions, ", "))
		}
		text = append(text, struct {
			path, value string
			max         int
		}{"voice.after_call.title", a.Title, 200}, struct {
			path, value string
			max         int
		}{"voice.after_call.body", a.Body, 8000})
	}
	if r := vb.Record; r != nil {
		if strings.TrimSpace(r.Board) == "" {
			v.errf(diagnostic.CodeMissingRequired, "voice.record.board", "voice.record needs the name of the board to write to")
		}
		text = append(text, struct {
			path, value string
			max         int
		}{"voice.record.title", r.Title, 200})
		for k, val := range r.Fields {
			text = append(text, struct {
				path, value string
				max         int
			}{"voice.record.fields." + k, val, 2000})
		}
	}
	for _, t := range text {
		if len([]rune(t.value)) > t.max {
			v.errf(diagnostic.CodeBadLength, t.path, "%s is limited to %d characters", t.path, t.max)
		}
		for _, m := range voiceVarRe.FindAllStringSubmatch(t.value, -1) {
			if !slices.Contains(schema.VoiceCallVariables, m[1]) {
				v.errf(diagnostic.CodeBadPlaceholderSyntax, t.path, "%s: unknown variable {%s} (%s)", t.path, m[1], strings.Join(schema.VoiceCallVariables, ", "))
			}
		}
	}
}
