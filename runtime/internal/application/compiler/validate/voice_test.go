package validate

import (
	"slices"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func voiceApp(mode schema.Mode, vb *schema.VoiceBlock) *schema.AppDefinition {
	return &schema.AppDefinition{Runtime: &schema.RuntimeBlock{Mode: mode}, Voice: vb}
}

func TestVoice_TheBlockBelongsToVoiceApps(t *testing.T) {
	if paths := errPaths(runMode(voiceApp(schema.ModeVoice, &schema.VoiceBlock{Engine: "pipeline", Opening: "Bonjour, {agent} à votre écoute."}))); slices.Contains(paths, "voice") || slices.Contains(paths, "voice.opening") {
		t.Fatalf("valid voice app rejected: %v", paths)
	}
	if paths := errPaths(runMode(voiceApp(schema.ModeConversation, &schema.VoiceBlock{}))); !slices.Contains(paths, "voice") {
		t.Fatalf("voice block outside voice mode: %v", paths)
	}
}

func TestVoice_EveryBadValueIsNamed(t *testing.T) {
	cases := map[string]*schema.VoiceBlock{
		"voice.engine":              {Engine: "telepathy"},
		"voice.opening":             {Opening: "Hello {nickname}"},
		"voice.after_call.action":   {AfterCall: &schema.VoiceAfterCall{Action: "email"}},
		"voice.record.board":        {Record: &schema.VoiceRecord{}},
		"voice.record.fields.X":     {Record: &schema.VoiceRecord{Board: "Calls", Fields: map[string]string{"X": "{secret}"}}},
		"voice.transfer_to.Accueil": {TransferTo: map[string]string{"Accueil": "06 12 34 56 78"}},
		"voice.eagerness":           {Eagerness: "impatient"},
		"voice.noise_reduction":     {NoiseReduction: "loud"},
	}
	for want, vb := range cases {
		if paths := errPaths(runMode(voiceApp(schema.ModeVoice, vb))); !slices.Contains(paths, want) {
			t.Fatalf("%s not reported: %v", want, paths)
		}
	}
}

func TestVoice_TransferDestinationsInInternationalFormatAreAccepted(t *testing.T) {
	vb := &schema.VoiceBlock{TransferTo: map[string]string{"Accueil": "+33 6 12 34 56 78"}}
	if paths := errPaths(runMode(voiceApp(schema.ModeVoice, vb))); slices.Contains(paths, "voice.transfer_to.Accueil") {
		t.Fatalf("valid destination rejected: %v", paths)
	}
}
