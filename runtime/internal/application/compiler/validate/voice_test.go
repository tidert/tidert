package validate

import (
	"slices"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func voiceApp(mode schema.Mode, vb *schema.VoiceBlock) *schema.AppDefinition {
	return &schema.AppDefinition{Runtime: &schema.RuntimeBlock{Mode: mode}, Voice: vb}
}

func TestVoice_TheBlockBelongsToVoiceApps(t *testing.T) {
	if paths := errPaths(runMode(voiceApp(schema.ModeVoice, &schema.VoiceBlock{Engine: "pipeline", ClosingMessage: "Au revoir."}))); slices.Contains(paths, "voice") || slices.Contains(paths, "voice.closing_message") {
		t.Fatalf("valid voice app rejected: %v", paths)
	}
	if paths := errPaths(runMode(voiceApp(schema.ModeConversation, &schema.VoiceBlock{}))); !slices.Contains(paths, "voice") {
		t.Fatalf("voice block outside voice mode: %v", paths)
	}
}

func TestVoice_EveryBadValueIsNamed(t *testing.T) {
	cases := map[string]*schema.VoiceBlock{
		"voice.engine":          {Engine: "telepathy"},
		"voice.eagerness":       {Eagerness: "impatient"},
		"voice.noise_reduction": {NoiseReduction: "loud"},
		"voice.closing_message": {ClosingMessage: strings.Repeat("a", 501)},
	}
	for want, vb := range cases {
		if paths := errPaths(runMode(voiceApp(schema.ModeVoice, vb))); !slices.Contains(paths, want) {
			t.Fatalf("%s not reported: %v", want, paths)
		}
	}
}
