package bifrost

import (
	"context"
	"encoding/base64"
	"testing"

	schemas "github.com/maximhq/bifrost/core/schemas"

	"github.com/tidert/tidert/runtime/internal/infrastructure/llm"
)

func TestVideoOutputsToParts_PrefersInlineURL(t *testing.T) {
	s := &Service{}
	url := "https://example.com/video.mp4"
	parts, err := s.videoOutputsToParts(context.Background(), schemas.OpenAI, "job-1", []schemas.VideoOutput{
		{Type: "url", URL: &url, ContentType: "video/mp4"},
	})
	if err != nil {
		t.Fatalf("videoOutputsToParts: %v", err)
	}
	if len(parts) != 1 || parts[0].Type != llm.ContentTypeVideo || parts[0].URL != url {
		t.Fatalf("parts = %+v, want one video part with the inline URL", parts)
	}
}

func TestVideoOutputsToParts_DecodesInlineBase64(t *testing.T) {
	s := &Service{}
	raw := []byte("fake-mp4-bytes")
	b64 := base64.StdEncoding.EncodeToString(raw)
	parts, err := s.videoOutputsToParts(context.Background(), schemas.OpenAI, "job-1", []schemas.VideoOutput{
		{Type: "base64", Base64Data: &b64, ContentType: "video/mp4"},
	})
	if err != nil {
		t.Fatalf("videoOutputsToParts: %v", err)
	}
	if len(parts) != 1 || string(parts[0].Data) != string(raw) {
		t.Fatalf("parts = %+v, want decoded base64 bytes", parts)
	}
}

func TestVideoOutputsToParts_EmptyOutputsWithoutClientReturnsError(t *testing.T) {
	s := &Service{} // nil client - the download fallback must fail cleanly, not panic
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("videoOutputsToParts panicked on nil client fallback: %v", r)
		}
	}()
	_, err := s.videoOutputsToParts(context.Background(), schemas.OpenAI, "job-1", nil)
	if err == nil {
		t.Fatal("want an error when there is nothing inline and no real client to fall back to")
	}
}
