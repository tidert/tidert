package server

import (
	"context"
	"strings"
	"testing"
)

func TestOwnerMediaKind_OnlyWhatTheChannelsPlayIsSentAsVideoOrAudio(t *testing.T) {
	for mime, want := range map[string]string{
		"image/jpeg": mediaPhoto, "video/mp4": mediaVideo, "video/quicktime": mediaFile, "video/webm": mediaFile,
		"audio/mpeg": mediaAudio, "audio/ogg; codecs=opus": mediaAudio, "audio/webm": mediaFile, "application/pdf": mediaFile,
	} {
		if got := ownerMediaKind(mime); got != want {
			t.Fatalf("%s is sent as %s, not %s", mime, want, got)
		}
	}
}

func TestSharedLocation_PlaceAndCoordinatesInEitherOrder(t *testing.T) {
	a := sharedLocation("[the customer shared a location: Pharmacie Riviera Cocody (5.35995, -3.96753)]")
	if a == nil || a["lat"] != 5.35995 || a["lng"] != -3.96753 || a["place"] != "Pharmacie Riviera Cocody" {
		t.Fatalf("place before the coordinates: %v", a)
	}
	b := sharedLocation("[the customer shared a location: (5.35995, -3.96753) Riviera 3]")
	if b == nil || b["place"] != "Riviera 3" {
		t.Fatalf("place after the coordinates: %v", b)
	}
	c := sharedLocation("[the customer shared a location: (5.35995, -3.96753)]")
	if c == nil || c["place"] != nil {
		t.Fatalf("no place, only the point: %v", c)
	}
	if sharedLocation("[the customer shared a location we could not read: ask them]") != nil || sharedLocation("[the customer shared a location: (95.1, 2.0)]") != nil {
		t.Fatal("no point without coordinates, nor out of the map")
	}
}

func TestToVoiceNote_GivesAnOggOpusFile(t *testing.T) {
	if ffmpegPath() == "" {
		t.Skip("ffmpeg is not installed here")
	}
	wav := make([]byte, 44+16000)
	copy(wav, "RIFF")
	copy(wav[8:], "WAVEfmt ")
	wav[16], wav[20], wav[22] = 16, 1, 1
	wav[24], wav[25] = 0x80, 0x3e
	wav[28], wav[29] = 0x00, 0x7d
	wav[32], wav[34] = 2, 16
	copy(wav[36:], "data")
	wav[40], wav[41] = 0x80, 0x3e
	out, err := toVoiceNote(context.Background(), wav)
	if err != nil || !strings.HasPrefix(string(out), "OggS") || !strings.Contains(string(out[:200]), "OpusHead") {
		t.Fatalf("a voice message becomes OGG with Opus inside: %v", err)
	}
}
