package service

import (
	"context"

	"google.golang.org/grpc"
)

type Service interface {
	Invoke(ctx context.Context, req *InvokeRequest) (*InvokeResponse, error)
	Manifests(ctx context.Context, req *ManifestsRequest) (*ManifestsResponse, error)
}

const ServiceName = "fluxrt.module.v1.ModuleService"

const (
	MethodInvoke    = "Invoke"
	MethodManifests = "Manifests"
	MethodTools     = "Tools"
)

type ToolsProvider interface {
	Tools(ctx context.Context, req *ToolsRequest) (*ToolsResponse, error)
}

func RegisterService(s *grpc.Server, impl Service) {
	s.RegisterService(&serviceDesc, impl)
}

var serviceDesc = grpc.ServiceDesc{
	ServiceName: ServiceName,
	HandlerType: (*Service)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: MethodInvoke, Handler: invokeHandler},
		{MethodName: MethodManifests, Handler: manifestsHandler},
		{MethodName: MethodTools, Handler: toolsHandler},
	},
	Streams:  []grpc.StreamDesc{},
	Metadata: "internal/infrastructure/module/service/service.go",
}

func invokeHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(InvokeRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).Invoke(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodInvoke}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).Invoke(ctx, req.(*InvokeRequest))
	})
}

func manifestsHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(ManifestsRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(Service).Manifests(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodManifests}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return srv.(Service).Manifests(ctx, req.(*ManifestsRequest))
	})
}

func toolsHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(ToolsRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	tp, ok := srv.(ToolsProvider)
	if !ok {
		return &ToolsResponse{ModuleID: in.ModuleID}, nil
	}
	if interceptor == nil {
		return tp.Tools(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + ServiceName + "/" + MethodTools}
	return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
		return tp.Tools(ctx, req.(*ToolsRequest))
	})
}
