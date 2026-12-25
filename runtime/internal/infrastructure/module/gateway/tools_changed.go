package gateway

import (
	"context"

	"google.golang.org/grpc"

	"github.com/tidert/tidert/runtime/internal/infrastructure/module/service"
)

const toolsChangedMethod = "/tide.module.v1.RuntimeService/ToolsChanged"

// ToolsChanged says that the tools a module offers to one user of an app are no longer the same.
type ToolsChanged struct {
	AppID  string `json:"app_id"`
	UserID string `json:"user_id"`
}

type toolsChangedReply struct{}

type runtimeService interface {
	toolsChanged(ToolsChanged)
}

type toolsChangedFunc func(ToolsChanged)

func (f toolsChangedFunc) toolsChanged(c ToolsChanged) { f(c) }

var runtimeServiceDesc = grpc.ServiceDesc{
	ServiceName: "tide.module.v1.RuntimeService",
	HandlerType: (*runtimeService)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "ToolsChanged",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(ToolsChanged)
			if err := dec(in); err != nil {
				return nil, err
			}
			tell := func(_ context.Context, req any) (any, error) {
				srv.(runtimeService).toolsChanged(*req.(*ToolsChanged))
				return &toolsChangedReply{}, nil
			}
			if interceptor == nil {
				return tell(ctx, in)
			}
			return interceptor(ctx, in, &grpc.UnaryServerInfo{Server: srv, FullMethod: toolsChangedMethod}, tell)
		},
	}},
}

// TellToolsChanged is how a worker reports the change to the runtime.
func TellToolsChanged(ctx context.Context, cc *grpc.ClientConn, c ToolsChanged) error {
	return cc.Invoke(ctx, toolsChangedMethod, &c, new(toolsChangedReply), grpc.CallContentSubtype(service.CodecName))
}
