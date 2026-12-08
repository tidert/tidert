package llm_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

func TestClient_ATurnOutlivingTheUsersTokenSendsARenewedOne(t *testing.T) {
	prev := llm.FreshUserJWT
	t.Cleanup(func() { llm.FreshUserJWT = prev })
	llm.FreshUserJWT = func(tok string) string {
		if tok == "expiring" {
			return "renewed"
		}
		return tok
	}
	m := worker.NewManager(slog.New(slog.NewTextHandler(io.Discard, nil)))
	_ = m.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.Stop(ctx)
	})
	client, _ := llm.NewClient(llm.ClientConfig{Manager: m, Retries: 0})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	chat := &llm.ChatRequest{Provider: "openai", Model: "m", UserJWT: "expiring"}
	_, _ = client.ChatStream(ctx, chat)
	if chat.UserJWT != "renewed" {
		t.Fatalf("a streamed chat goes out with the renewed token: %q", chat.UserJWT)
	}
	voice := &llm.TranscribeRequest{UserJWT: "expiring"}
	_, _ = client.TranscribeText(ctx, voice)
	if voice.UserJWT != "renewed" {
		t.Fatalf("a voice note too: %q", voice.UserJWT)
	}
	embed := &llm.EmbedRequest{UserJWT: "still-good"}
	_, _ = client.Embed(ctx, embed)
	if embed.UserJWT != "still-good" {
		t.Fatalf("a token still valid is kept: %q", embed.UserJWT)
	}
}
