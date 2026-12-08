package telegram

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
)

// TestSendFile_Live exercises the REAL Telegram Bot API. It is skipped unless
// both env vars are set, so it never runs in CI:
//
//	TELEGRAM_TOKEN=<botfather token> TELEGRAM_CHAT=<your numeric chat id> \
//	  go test ./internal/application/background/adapter/telegram/ -run TestSendFile_Live -v
//
// Start a chat with your bot first so it may message you. The test sends an
// image (should arrive inline as a photo) and a text file (a document).
func TestSendFile_Live(t *testing.T) {
	token := os.Getenv("TELEGRAM_TOKEN")
	chat := os.Getenv("TELEGRAM_CHAT")
	if token == "" || chat == "" {
		t.Skip("set TELEGRAM_TOKEN and TELEGRAM_CHAT to run the live Telegram send test")
	}

	ad := New([]Provider{{Name: "test", Token: token}}, nil, nil)
	ref := map[string]any{"provider": "test", "chat_id": chat}
	ctx := context.Background()

	img := image.NewRGBA(image.Rect(0, 0, 320, 140))
	for x := 0; x < 320; x++ {
		for y := 0; y < 140; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8((y * 2) % 256), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	if err := ad.SendFile(ctx, ref, adapter.OutboundFile{
		Filename: "fluxrt-test.png", ContentType: "image/png",
		Data: buf.Bytes(), Caption: "FluxRT outbox test — image (inline photo)",
	}); err != nil {
		t.Fatalf("send photo: %v", err)
	}
	t.Log("photo sent — check your Telegram chat")

	if err := ad.SendFile(ctx, ref, adapter.OutboundFile{
		Filename: "report.txt", ContentType: "text/plain",
		Data:    []byte("Hello from FluxRT outbox delivery.\nThis is a test document.\n"),
		Caption: "FluxRT outbox test — document",
	}); err != nil {
		t.Fatalf("send document: %v", err)
	}
	t.Log("document sent — check your Telegram chat")
}
