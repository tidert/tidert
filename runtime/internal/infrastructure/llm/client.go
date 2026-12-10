package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

func htrace(format string, args ...any) {
	if os.Getenv("FLUXRT_LLM_TRACE") == "" {
		return
	}
	fmt.Fprintf(os.Stderr, "[llm-trace] "+format+"\n", args...)
}

type Client struct {
	local   Service
	mgr     *worker.Manager
	kind    worker.Kind
	log     *slog.Logger
	retries int
	timeout time.Duration

	AppOriginOf func(appID string) string
}

func (c *Client) originOf(appID, set string) string {
	if set != "" || appID == "" || c.AppOriginOf == nil {
		return set
	}
	return c.AppOriginOf(appID)
}

type ClientConfig struct {
	Local   Service
	Manager *worker.Manager
	Kind    worker.Kind
	Retries int
	Timeout time.Duration
	Logger  *slog.Logger
}

func NewClient(cfg ClientConfig) (*Client, error) {
	if cfg.Manager == nil && cfg.Local == nil {
		return nil, errors.New("llm: client manager or local service required")
	}
	if cfg.Kind == "" {
		cfg.Kind = "llm"
	}
	if cfg.Retries < 0 {
		cfg.Retries = 0
	}
	if cfg.Retries == 0 {
		cfg.Retries = 1
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 60 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Client{
		local: cfg.Local,
		mgr:   cfg.Manager, kind: cfg.Kind, log: cfg.Logger,
		retries: cfg.Retries, timeout: cfg.Timeout,
	}, nil
}

func (c *Client) Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error) {
	if req == nil {
		return nil, errors.New("llm: nil request")
	}
	req.AppOrigin = c.originOf(req.AppID, req.AppOrigin)
	ctx, cancel := c.withTimeout(ctx, req.Timeout)
	defer cancel()
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(retryBackoff(attempt)):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		req.UserJWT = FreshJWT(req.UserJWT)
		var out *ChatResponse
		var err error
		if c.local != nil {
			out, err = c.local.Chat(ctx, req)
		} else {
			var conn worker.Conn
			if conn, err = c.mgr.Pick(ctx, c.kind); err != nil {
				lastErr = err
				if !isRetryable(err) {
					return nil, err
				}
				continue
			}
			out = new(ChatResponse)
			err = conn.GRPC().Invoke(ctx,
				"/"+ServiceName+"/"+MethodChat,
				req, out,
				grpc.CallContentSubtype(CodecName),
			)
		}
		if err == nil {
			return out, nil
		}
		lastErr = err
		if !isRetryable(err) {
			return nil, err
		}
		c.log.Debug("llm.Chat retry",
			slog.Int("attempt", attempt+1),
			slog.String("err", err.Error()))
	}
	return nil, fmt.Errorf("llm: chat failed after %d attempts: %w", c.retries+1, lastErr)
}

// GenerateVideo is BYOK-only (see internal/infrastructure/llm/bifrost.Service.GenerateVideo
// and harness/internal/runtime/engine.go's generateMedia). Video
// generation polls the provider for minutes, not seconds - a request-level
// timeout override is expected here, matching bifrost's own
// videoPollTimeout, rather than the short default tuned for chat calls.
func (c *Client) GenerateVideo(ctx context.Context, req *VideoRequest) (*VideoResponse, error) {
	if req == nil {
		return nil, errors.New("llm: nil request")
	}
	req.AppOrigin = c.originOf(req.AppID, req.AppOrigin)
	req.UserJWT = FreshJWT(req.UserJWT)
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if c.local != nil {
		return c.local.GenerateVideo(ctx, req)
	}
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return nil, err
	}
	out := new(VideoResponse)
	if err := conn.GRPC().Invoke(ctx,
		"/"+ServiceName+"/"+MethodGenerateVideo,
		req, out,
		grpc.CallContentSubtype(CodecName),
	); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) ChatStream(ctx context.Context, req *ChatRequest) (<-chan *ChatChunk, error) {
	if req == nil {
		return nil, errors.New("llm: nil request")
	}
	req.AppOrigin = c.originOf(req.AppID, req.AppOrigin)
	req.UserJWT = FreshJWT(req.UserJWT)
	if c.local != nil {
		return localStream(ctx, 32, func(sink func(*ChatChunk) error) error {
			return c.local.ChatStream(ctx, req, chatSink(sink))
		}, func(err error) *ChatChunk { return &ChatChunk{Error: err.Error()} }), nil
	}
	htrace("CLIENT ChatStream Pick...")
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return nil, err
	}
	htrace("CLIENT Pick ok, NewStream...")

	desc := &grpc.StreamDesc{StreamName: MethodChatStream, ServerStreams: true}
	stream, err := conn.GRPC().NewStream(ctx, desc,
		"/"+ServiceName+"/"+MethodChatStream,
		grpc.CallContentSubtype(CodecName),
	)
	if err != nil {
		return nil, fmt.Errorf("llm: stream open: %w", err)
	}
	htrace("CLIENT NewStream ok, SendMsg...")
	if err := stream.SendMsg(req); err != nil {
		return nil, fmt.Errorf("llm: stream send: %w", err)
	}
	htrace("CLIENT SendMsg ok")
	if err := stream.CloseSend(); err != nil {
		return nil, fmt.Errorf("llm: stream close-send: %w", err)
	}

	out := make(chan *ChatChunk, 32)
	go func() {
		defer safego.Recover("llm.ChatStream")
		defer close(out)
		for {
			chunk := new(ChatChunk)
			err := stream.RecvMsg(chunk)
			if err == io.EOF {
				return
			}
			if err != nil {
				select {
				case out <- &ChatChunk{Error: err.Error()}:
				case <-ctx.Done():
				}
				return
			}
			select {
			case out <- chunk:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func (c *Client) Speak(ctx context.Context, req *SpeechRequest) (<-chan *AudioFrame, error) {
	if req == nil {
		return nil, errors.New("llm: nil request")
	}
	req.UserJWT = FreshJWT(req.UserJWT)
	if c.local != nil {
		return localStream(ctx, 64, func(sink func(*AudioFrame) error) error {
			return c.local.Speak(ctx, req, audioSink(sink))
		}, func(err error) *AudioFrame { return ErrorFrame(err.Error()) }), nil
	}
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return nil, err
	}
	desc := &grpc.StreamDesc{StreamName: MethodSpeak, ServerStreams: true}
	stream, err := conn.GRPC().NewStream(ctx, desc,
		"/"+ServiceName+"/"+MethodSpeak,
		grpc.CallContentSubtype(AudioCodecName),
	)
	if err != nil {
		return nil, fmt.Errorf("llm: speak open: %w", err)
	}
	if err := stream.SendMsg(req); err != nil {
		return nil, fmt.Errorf("llm: speak send: %w", err)
	}
	if err := stream.CloseSend(); err != nil {
		return nil, fmt.Errorf("llm: speak close-send: %w", err)
	}
	out := make(chan *AudioFrame, 64)
	go func() {
		defer safego.Recover("llm.Speak")
		defer close(out)
		for {
			f := new(AudioFrame)
			err := stream.RecvMsg(f)
			if err == io.EOF {
				return
			}
			if err != nil {
				select {
				case out <- ErrorFrame(err.Error()):
				case <-ctx.Done():
				}
				return
			}
			select {
			case out <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func (c *Client) Transcribe(ctx context.Context, req *TranscribeRequest) (<-chan *AudioFrame, error) {
	if req == nil {
		return nil, errors.New("llm: nil request")
	}
	req.UserJWT = FreshJWT(req.UserJWT)
	if c.local != nil {
		return localStream(ctx, 16, func(sink func(*AudioFrame) error) error {
			return c.local.Transcribe(ctx, req, audioSink(sink))
		}, func(err error) *AudioFrame { return ErrorFrame(err.Error()) }), nil
	}
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return nil, err
	}
	desc := &grpc.StreamDesc{StreamName: MethodTranscribe, ServerStreams: true}
	stream, err := conn.GRPC().NewStream(ctx, desc,
		"/"+ServiceName+"/"+MethodTranscribe,
		grpc.CallContentSubtype(AudioCodecName),
	)
	if err != nil {
		return nil, fmt.Errorf("llm: transcribe open: %w", err)
	}
	if err := stream.SendMsg(req); err != nil {
		return nil, fmt.Errorf("llm: transcribe send: %w", err)
	}
	if err := stream.CloseSend(); err != nil {
		return nil, fmt.Errorf("llm: transcribe close-send: %w", err)
	}
	out := make(chan *AudioFrame, 16)
	go func() {
		defer safego.Recover("llm.Transcribe")
		defer close(out)
		for {
			f := new(AudioFrame)
			err := stream.RecvMsg(f)
			if err == io.EOF {
				return
			}
			if err != nil {
				select {
				case out <- ErrorFrame(err.Error()):
				case <-ctx.Done():
				}
				return
			}
			select {
			case out <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func (c *Client) TranscribeText(ctx context.Context, req *TranscribeRequest) (string, error) {
	if req == nil {
		return "", errors.New("llm: nil request")
	}
	req.UserJWT = FreshJWT(req.UserJWT)
	if c.local != nil {
		return c.localTranscribeText(ctx, req)
	}
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return "", err
	}
	desc := &grpc.StreamDesc{StreamName: MethodTranscribe, ServerStreams: true}
	stream, err := conn.GRPC().NewStream(ctx, desc,
		"/"+ServiceName+"/"+MethodTranscribe,
		grpc.CallContentSubtype(AudioCodecName),
	)
	if err != nil {
		return "", fmt.Errorf("llm: transcribe open: %w", err)
	}
	if err := stream.SendMsg(req); err != nil {
		return "", fmt.Errorf("llm: transcribe send: %w", err)
	}
	if err := stream.CloseSend(); err != nil {
		return "", fmt.Errorf("llm: transcribe close-send: %w", err)
	}
	var final, interim string
	for {
		f := new(AudioFrame)
		err := stream.RecvMsg(f)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch f.Kind() {
		case FrameFinal:
			if final != "" {
				final += " "
			}
			final += f.Text()
		case FrameText:
			interim = f.Text()
		}
	}
	if final != "" {
		return final, nil
	}
	return interim, nil
}

func (c *Client) Embed(ctx context.Context, req *EmbedRequest) (*EmbedResponse, error) {
	if req == nil {
		return nil, errors.New("llm: nil request")
	}
	req.UserJWT = FreshJWT(req.UserJWT)
	ctx, cancel := c.withTimeout(ctx, req.Timeout)
	defer cancel()
	if c.local != nil {
		return c.local.Embed(ctx, req)
	}
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return nil, err
	}
	out := new(EmbedResponse)
	err = conn.GRPC().Invoke(ctx,
		"/"+ServiceName+"/"+MethodEmbed,
		req, out,
		grpc.CallContentSubtype(CodecName),
	)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) CountTokens(ctx context.Context, req *CountTokensRequest) (*CountTokensResponse, error) {
	if req == nil {
		return nil, errors.New("llm: nil request")
	}
	req.UserJWT = FreshJWT(req.UserJWT)
	ctx, cancel := c.withTimeout(ctx, 0)
	defer cancel()
	if c.local != nil {
		return c.local.CountTokens(ctx, req)
	}
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return nil, err
	}
	out := new(CountTokensResponse)
	err = conn.GRPC().Invoke(ctx,
		"/"+ServiceName+"/"+MethodCountTokens,
		req, out,
		grpc.CallContentSubtype(CodecName),
	)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) ListProviders(ctx context.Context) (*ListProvidersResponse, error) {
	ctx, cancel := c.withTimeout(ctx, 0)
	defer cancel()
	if c.local != nil {
		return c.local.ListProviders(ctx, new(ListProvidersRequest))
	}
	conn, err := c.mgr.Pick(ctx, c.kind)
	if err != nil {
		return nil, err
	}
	out := new(ListProvidersResponse)
	err = conn.GRPC().Invoke(ctx,
		"/"+ServiceName+"/"+MethodListProviders,
		new(ListProvidersRequest), out,
		grpc.CallContentSubtype(CodecName),
	)
	if err != nil {
		return nil, err
	}
	return out, nil
}

type Stats struct {
	WorkerPool worker.PoolStats
}

func (c *Client) Stats() Stats {
	if c.mgr == nil {
		return Stats{}
	}
	st := c.mgr.Stats()
	return Stats{WorkerPool: st.Pools[c.kind]}
}

func (c *Client) withTimeout(ctx context.Context, override time.Duration) (context.Context, context.CancelFunc) {
	if override > 0 {
		return context.WithTimeout(ctx, override)
	}
	return context.WithTimeout(ctx, c.timeout)
}

func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, worker.ErrNoHealthyWorker) {
		return true
	}
	if s, ok := status.FromError(err); ok {
		switch s.Code() {
		case codes.Unavailable,
			codes.DeadlineExceeded,
			codes.Aborted:
			return true
		case codes.ResourceExhausted:
			return upstreamCodeOf(s) != "quota_exceeded"
		}
	}
	return false
}

func upstreamCodeOf(s *status.Status) string {
	for _, d := range s.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.Metadata["upstream_code"]
		}
	}
	return ""
}

func retryBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 5 {
		shift = 5
	}
	d := 200 * time.Millisecond << shift
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}
