package server

import (
	"net/http"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type llmErrorInfo struct {
	HTTPStatus int
	Code       string
	Message    string
}

func classifyLLMError(err error) llmErrorInfo {
	out := llmErrorInfo{
		HTTPStatus: http.StatusBadGateway,
		Code:       "gateway_error",
		Message:    err.Error(),
	}
	st, ok := status.FromError(err)
	if !ok {
		return out
	}
	out.HTTPStatus = grpcCodeToHTTP(st.Code())
	if msg := st.Message(); msg != "" {
		out.Message = msg
	}
	for _, d := range st.Details() {
		info, ok := d.(*errdetails.ErrorInfo)
		if !ok {
			continue
		}
		if c := info.Metadata["upstream_code"]; c != "" {
			out.Code = c
		}
		if m := info.Metadata["message"]; m != "" {
			out.Message = m
		}
	}
	return out
}

func grpcCodeToHTTP(c codes.Code) int {
	switch c {
	case codes.OK:
		return http.StatusOK
	case codes.InvalidArgument:
		return http.StatusBadRequest
	case codes.Unauthenticated:
		return http.StatusUnauthorized
	case codes.PermissionDenied:
		return http.StatusForbidden
	case codes.FailedPrecondition:
		return http.StatusPaymentRequired
	case codes.NotFound:
		return http.StatusNotFound
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout
	case codes.ResourceExhausted:
		return http.StatusTooManyRequests
	case codes.Unimplemented:
		return http.StatusNotImplemented
	case codes.Unavailable:
		return http.StatusBadGateway
	case codes.Canceled:
		return 499
	default:
		return http.StatusBadGateway
	}
}

func (d *Daemon) writeLLMError(w http.ResponseWriter, err error) {
	info := classifyLLMError(err)
	writeJSON(w, info.HTTPStatus, map[string]any{
		"error":   info.Code,
		"message": info.Message,
	})
}
