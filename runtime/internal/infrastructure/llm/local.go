package llm

import (
	"context"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

type chatSink func(*ChatChunk) error

func (f chatSink) Send(c *ChatChunk) error { return f(c) }

type audioSink func(*AudioFrame) error

func (f audioSink) Send(a *AudioFrame) error { return f(a) }

func localStream[T any](ctx context.Context, size int, run func(sink func(T) error) error, failed func(error) T) <-chan T {
	out := make(chan T, size)
	go func() {
		defer safego.Recover("llm.localStream")
		defer close(out)
		err := run(func(v T) error {
			select {
			case out <- v:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		if err != nil && ctx.Err() == nil {
			select {
			case out <- failed(err):
			case <-ctx.Done():
			}
		}
	}()
	return out
}

func (c *Client) localTranscribeText(ctx context.Context, req *TranscribeRequest) (string, error) {
	var final, interim string
	err := c.local.Transcribe(ctx, req, audioSink(func(f *AudioFrame) error {
		switch f.Kind() {
		case FrameFinal:
			if final != "" {
				final += " "
			}
			final += f.Text()
		case FrameText:
			interim = f.Text()
		}
		return nil
	}))
	if err != nil {
		return "", err
	}
	if final != "" {
		return final, nil
	}
	return interim, nil
}
