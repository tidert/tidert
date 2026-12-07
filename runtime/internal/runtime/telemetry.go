package runtime

import "context"

type Recorder interface {
	AddLLMCall(promptTokens, completionTokens int)
	AddToolCall(toolName string)
}

type recorderKey struct{}

func WithRecorder(ctx context.Context, r Recorder) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, recorderKey{}, r)
}

func RecorderFromContext(ctx context.Context) Recorder {
	r, _ := ctx.Value(recorderKey{}).(Recorder)
	return r
}
