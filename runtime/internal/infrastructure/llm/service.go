package llm

import (
	"context"

	"google.golang.org/grpc"
)

type Service interface {
	Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
	ChatStream(ctx context.Context, req *ChatRequest, sink ChatStreamSink) error
	Embed(ctx context.Context, req *EmbedRequest) (*EmbedResponse, error)
	CountTokens(ctx context.Context, req *CountTokensRequest) (*CountTokensResponse, error)
	ListProviders(ctx context.Context, req *ListProvidersRequest) (*ListProvidersResponse, error)
	Speak(ctx context.Context, req *SpeechRequest, sink AudioSink) error
	Transcribe(ctx context.Context, req *TranscribeRequest, sink AudioSink) error
	// GenerateVideo is BYOK-only (see bifrost.Service.GenerateVideo) -
	// gateway-mode video generation stays on the older mediagen.Client HTTP
	// path, which the gateway fronts on its own.
	GenerateVideo(ctx context.Context, req *VideoRequest) (*VideoResponse, error)
}

type ChatStreamSink interface {
	Send(*ChatChunk) error
}

type AudioSink interface {
	Send(*AudioFrame) error
}

type CountTokensRequest struct {
	Provider string        `json:"provider"`
	Model    string        `json:"model"`
	Messages []ChatMessage `json:"messages"`
	APIKey   string        `json:"api_key,omitempty"`
	UserJWT  string        `json:"user_jwt,omitempty"`
}

type CountTokensResponse struct {
	Tokens uint64 `json:"tokens"`
	Model  string `json:"model"`
}

type ListProvidersRequest struct{}

const ServiceName = "fluxrt.llm.v1.LLMService"

const (
	MethodChat          = "Chat"
	MethodChatStream    = "ChatStream"
	MethodEmbed         = "Embed"
	MethodCountTokens   = "CountTokens"
	MethodListProviders = "ListProviders"
	MethodSpeak         = "Speak"
	MethodTranscribe    = "Transcribe"
	MethodGenerateVideo = "GenerateVideo"
)

func RegisterService(s *grpc.Server, impl Service) {
	s.RegisterService(&serviceDesc, impl)
}

var serviceDesc = grpc.ServiceDesc{
	ServiceName: ServiceName,
	HandlerType: (*Service)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: MethodChat, Handler: chatHandler},
		{MethodName: MethodEmbed, Handler: embedHandler},
		{MethodName: MethodCountTokens, Handler: countTokensHandler},
		{MethodName: MethodListProviders, Handler: listProvidersHandler},
		{MethodName: MethodGenerateVideo, Handler: generateVideoHandler},
	},
	Streams: []grpc.StreamDesc{
		{StreamName: MethodChatStream, Handler: chatStreamHandler, ServerStreams: true},
		{StreamName: MethodSpeak, Handler: speakHandler, ServerStreams: true},
		{StreamName: MethodTranscribe, Handler: transcribeHandler, ServerStreams: true},
	},
	Metadata: "internal/infrastructure/llm/service.go",
}

func chatHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(ChatRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).Chat(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodChat}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).Chat(ctx, req.(*ChatRequest))
	})
}

func embedHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(EmbedRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).Embed(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodEmbed}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).Embed(ctx, req.(*EmbedRequest))
	})
}

func generateVideoHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(VideoRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).GenerateVideo(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodGenerateVideo}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).GenerateVideo(ctx, req.(*VideoRequest))
	})
}

func countTokensHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(CountTokensRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).CountTokens(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodCountTokens}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).CountTokens(ctx, req.(*CountTokensRequest))
	})
}

func listProvidersHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(ListProvidersRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).ListProviders(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodListProviders}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).ListProviders(ctx, req.(*ListProvidersRequest))
	})
}

func chatStreamHandler(srv any, stream grpc.ServerStream) error {
	in := new(ChatRequest)
	if err := stream.RecvMsg(in); err != nil {
		return err
	}
	return srv.(Service).ChatStream(stream.Context(), in, &serverStreamSink{stream: stream})
}

type serverStreamSink struct{ stream grpc.ServerStream }

func (s *serverStreamSink) Send(c *ChatChunk) error { return s.stream.SendMsg(c) }

func speakHandler(srv any, stream grpc.ServerStream) error {
	in := new(SpeechRequest)
	if err := stream.RecvMsg(in); err != nil {
		return err
	}
	return srv.(Service).Speak(stream.Context(), in, &serverAudioSink{stream: stream})
}

func transcribeHandler(srv any, stream grpc.ServerStream) error {
	in := new(TranscribeRequest)
	if err := stream.RecvMsg(in); err != nil {
		return err
	}
	return srv.(Service).Transcribe(stream.Context(), in, &serverAudioSink{stream: stream})
}

type serverAudioSink struct{ stream grpc.ServerStream }

func (s *serverAudioSink) Send(f *AudioFrame) error { return s.stream.SendMsg(f) }
