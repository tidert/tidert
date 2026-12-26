package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/gateway/internal/audit"
	"github.com/tidert/tidert/gateway/internal/auth"
)

const auditBodyPeek = 1 << 20

func Audit(rec *audit.Recorder, prefixes []string, trustProxyHeaders bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if rec == nil || len(prefixes) == 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isMutation(r.Method) || !audited(r.URL.Path, prefixes) {
				next.ServeHTTP(w, r)
				return
			}
			started := time.Now()
			fields := bodyFields(r)
			ctx, slot := auth.WithSlot(r.Context())
			sr := &statusRecorder{ResponseWriter: w}
			r = r.WithContext(ctx)
			defer func() {
				status := sr.status
				if status == 0 {
					status = http.StatusOK
				}
				if v := recover(); v != nil {
					status = http.StatusInternalServerError
					defer panic(v)
				}
				route := ""
				var params *chi.RouteParams
				if rc := chi.RouteContext(r.Context()); rc != nil {
					route = rc.RoutePattern()
					params = &rc.URLParams
				}
				e := audit.Entry{
					At:        started,
					Method:    r.Method,
					Route:     route,
					Path:      r.URL.Path,
					Fields:    fields,
					Status:    status,
					Duration:  time.Since(started).Nanoseconds(),
					IP:        clientIP(r, trustProxyHeaders),
					UserAgent: r.UserAgent(),
				}
				e.TargetKind, e.TargetID = target(route, r.URL.Path, params)
				if p := slot.Principal(); p != nil {
					e.ActorID, e.ActorEmail, e.ActorKind = p.UserID, p.Email, p.TokenType
				} else if p, ok := auth.FromContext(r.Context()); ok {
					e.ActorID, e.ActorEmail, e.ActorKind = p.UserID, p.Email, p.TokenType
				}
				rec.Record(e)
			}()
			next.ServeHTTP(sr, r)
		})
	}
}

func audited(path string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func bodyFields(r *http.Request) []string {
	if r.Body == nil || r.Body == http.NoBody || !strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "json") {
		return nil
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, auditBodyPeek))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(buf), r.Body), r.Body}
	if err != nil || len(buf) == 0 || len(buf) >= auditBodyPeek {
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(buf, &obj) != nil {
		return nil
	}
	out := make([]string, 0, len(obj))
	for k := range obj {
		if len(k) <= 64 {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

func target(route, path string, params *chi.RouteParams) (kind, id string) {
	pattern := route
	if pattern == "" {
		pattern = path
	}
	var parts []string
	for _, seg := range strings.Split(strings.Trim(pattern, "/"), "/") {
		if seg == "" || seg == "*" {
			continue
		}
		if strings.HasPrefix(seg, "{") {
			break
		}
		parts = append(parts, seg)
	}
	for len(parts) > 0 && (parts[0] == "admin" || parts[0] == "v1" || parts[0] == "internal") {
		parts = parts[1:]
	}
	if len(parts) > 2 {
		parts = parts[:2]
	}
	kind = strings.Join(parts, "/")
	if params != nil {
		for i := len(params.Values) - 1; i >= 0; i-- {
			if i < len(params.Keys) && params.Keys[i] != "*" && params.Values[i] != "" {
				id = params.Values[i]
				break
			}
		}
	}
	return kind, id
}
