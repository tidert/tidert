package service_test

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/service"
)

type benchService struct{}

func (benchService) Invoke(_ context.Context, req *service.InvokeRequest) (*service.InvokeResponse, error) {
	return &service.InvokeResponse{Result: tool.Result{Success: true, Data: "ok"}, RequestID: req.RequestID}, nil
}

func (benchService) Manifests(context.Context, *service.ManifestsRequest) (*service.ManifestsResponse, error) {
	return &service.ManifestsResponse{}, nil
}

func benchRequest() *service.InvokeRequest {
	params, _ := json.Marshal(map[string]any{
		"command": "ls -la /var/log",
		"timeout": 30,
		"env":     map[string]string{"PATH": "/usr/bin:/bin"},
	})
	return &service.InvokeRequest{
		ModuleID: "shell", ToolName: "exec", Params: params,
		RequestID: "req-0123456789abcdef",
		AppID:     "app-1", SessionID: "sess-1", UserID: "user-1", AgentID: "agent-1",
	}
}

func invokeOnce(ctx context.Context, conn *grpc.ClientConn, req *service.InvokeRequest, out *service.InvokeResponse) error {
	return conn.Invoke(ctx, "/"+service.ServiceName+"/"+service.MethodInvoke, req, out,
		grpc.CallContentSubtype(service.CodecName))
}

func serveOn(b *testing.B, network, address string) (*grpc.ClientConn, func()) {
	b.Helper()
	lis, err := net.Listen(network, address)
	if err != nil {
		b.Skipf("listen %s %q unavailable on this platform: %v", network, address, err)
	}
	srv := grpc.NewServer()
	service.RegisterService(srv, benchService{})
	go func() { _ = srv.Serve(lis) }()

	target := lis.Addr().String()
	dialer := func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}
	conn, err := grpc.NewClient("passthrough:///bench",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(dialer),
	)
	if err != nil {
		srv.Stop()
		_ = lis.Close()
		b.Fatalf("new client: %v", err)
	}
	return conn, func() { _ = conn.Close(); srv.Stop() }
}

func benchRoundTrip(b *testing.B, conn *grpc.ClientConn) {
	req := benchRequest()
	ctx := context.Background()
	if err := invokeOnce(ctx, conn, req, new(service.InvokeResponse)); err != nil {
		b.Fatalf("warmup: %v", err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := invokeOnce(ctx, conn, req, new(service.InvokeResponse)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWorker_DirectInvoke(b *testing.B) {
	svc := benchService{}
	req := benchRequest()
	ctx := context.Background()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Invoke(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWorker_CodecRoundTrip(b *testing.B) {
	req := benchRequest()
	resp := &service.InvokeResponse{Result: tool.Result{Success: true, Data: "ok"}, RequestID: req.RequestID}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rb, err := json.Marshal(req)
		if err != nil {
			b.Fatal(err)
		}
		var r2 service.InvokeRequest
		if err := json.Unmarshal(rb, &r2); err != nil {
			b.Fatal(err)
		}
		sb, err := json.Marshal(resp)
		if err != nil {
			b.Fatal(err)
		}
		var s2 service.InvokeResponse
		if err := json.Unmarshal(sb, &s2); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWorker_TCP(b *testing.B) {
	conn, cleanup := serveOn(b, "tcp", "127.0.0.1:0")
	defer cleanup()
	benchRoundTrip(b, conn)
}

func BenchmarkWorker_UDS(b *testing.B) {
	sock := filepath.Join(b.TempDir(), "w.sock")
	conn, cleanup := serveOn(b, "unix", sock)
	defer cleanup()
	benchRoundTrip(b, conn)
}
