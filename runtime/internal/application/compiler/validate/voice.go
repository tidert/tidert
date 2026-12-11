package validate

import (
	"slices"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

func (v *validator) checkVoice() {
	vb := v.def.Voice
	m := mode(v.def)
	if vb == nil {
		return
	}
	if m != schema.ModeVoice {
		v.errf(diagnostic.CodeModeFieldMisuse, "voice", "voice: configures a voice agent and is only valid in mode: voice (current mode: %s)", m)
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
	if h := vb.HistoryMessages; h != nil && (*h < 0 || *h > schema.VoiceHistoryMax) {
		v.errf(diagnostic.CodeOutOfRange, "voice.history_messages", "voice.history_messages is between 0 and %d", schema.VoiceHistoryMax)
	}
	if vb.SilenceMs != 0 && (vb.SilenceMs < schema.VoiceSilenceMinMs || vb.SilenceMs > schema.VoiceSilenceMaxMs) {
		v.errf(diagnostic.CodeOutOfRange, "voice.silence_ms", "voice.silence_ms is between %d and %d milliseconds", schema.VoiceSilenceMinMs, schema.VoiceSilenceMaxMs)
	}
	for _, t := range []struct {
		path, value string
		max         int
	}{
		{"voice.hold_message", vb.HoldMessage, 200}, {"voice.closing_message", vb.ClosingMessage, 500},
		{"voice.disclosure", vb.Disclosure, 300}, {"voice.recording_notice", vb.RecordingNotice, 300},
	} {
		if len([]rune(t.value)) > t.max {
			v.errf(diagnostic.CodeBadLength, t.path, "%s is limited to %d characters", t.path, t.max)
		}
	}
}
