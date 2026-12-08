package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestTurnRetryBackoff_Schedule(t *testing.T) {
	cases := []struct {
		n    int
		want time.Duration
	}{
		{0, 1 * time.Second},
		{1, 1 * time.Second},
		{2, 2 * time.Second},
		{3, 4 * time.Second},
		{4, 8 * time.Second},
		{5, 16 * time.Second},
		{6, 30 * time.Second},
		{7, 30 * time.Second},
		{10, 30 * time.Second},
	}
	for _, c := range cases {
		if got := turnRetryBackoff(c.n); got != c.want {
			t.Errorf("turnRetryBackoff(%d) = %v, want %v", c.n, got, c.want)
		}
	}
}

func TestTransientRetryable(t *testing.T) {
	t.Run("nil error", func(t *testing.T) {
		if transientRetryable(nil, nil) {
			t.Error("nil error must not be retryable")
		}
	})
	t.Run("context canceled", func(t *testing.T) {
		if transientRetryable(context.Canceled, nil) {
			t.Error("context.Canceled must not be retryable")
		}
	})
	t.Run("context deadline exceeded", func(t *testing.T) {
		if transientRetryable(context.DeadlineExceeded, nil) {
			t.Error("context.DeadlineExceeded must not be retryable")
		}
	})
	t.Run("partial content already streamed", func(t *testing.T) {
		err := errors.New("connection reset by peer")
		r := &llm.ChatResponse{Content: "some text already streamed"}
		if transientRetryable(err, r) {
			t.Error("an attempt that already produced content must not be retried")
		}
	})
	t.Run("network error with no content", func(t *testing.T) {
		err := errors.New("dial tcp: connection refused")
		if !transientRetryable(err, nil) {
			t.Error("a network error with no response yet must be retryable")
		}
	})
	t.Run("circuit breaker open falls through to classify default", func(t *testing.T) {
		err := errors.New("bifrost: circuit breaker open for provider openai")
		if !transientRetryable(err, nil) {
			t.Error("circuit breaker open must be retryable (errclass default case)")
		}
	})
	t.Run("empty response content still retryable", func(t *testing.T) {
		err := errors.New("stream: provider error")
		r := &llm.ChatResponse{Content: "   "}
		if !transientRetryable(err, r) {
			t.Error("whitespace-only content must not block retry")
		}
	})
}
