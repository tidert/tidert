package tokenizer

import (
	"context"

	"google.golang.org/grpc"
)

type Service interface {
	Count(ctx context.Context, req *CountRequest) (*CountResponse, error)
	CountConversation(ctx context.Context, req *CountConversationRequest) (*CountConversationResponse, error)
	Info(ctx context.Context, req *InfoRequest) (*InfoResponse, error)
}

const ServiceName = "fluxrt.tokenizer.v1.TokenizerService"

const (
	MethodCount             = "Count"
	MethodCountConversation = "CountConversation"
	MethodInfo              = "Info"
)

const CodecName = "json+tokenizer"

const Kind = "tokenizer"

func RegisterService(s *grpc.Server, impl Service) {
	s.RegisterService(&serviceDesc, impl)
}

var serviceDesc = grpc.ServiceDesc{
	ServiceName: ServiceName,
	HandlerType: (*Service)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: MethodCount, Handler: countHandler},
		{MethodName: MethodCountConversation, Handler: countConversationHandler},
		{MethodName: MethodInfo, Handler: infoHandler},
	},
	Metadata: "internal/infrastructure/tokenizer/service.go",
}

func countHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(CountRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).Count(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodCount}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).Count(ctx, req.(*CountRequest))
	})
}

func countConversationHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(CountConversationRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).CountConversation(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodCountConversation}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).CountConversation(ctx, req.(*CountConversationRequest))
	})
}

func infoHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(InfoRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).Info(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodInfo}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).Info(ctx, req.(*InfoRequest))
	})
}
