package http

import (
	nethttp "net/http"
	"net/http/httptest"
	"testing"
)

func projectCORSServer(projectOrigins ...string) *Server {
	allowed := map[string]bool{}
	for _, o := range projectOrigins {
		allowed[o] = true
	}
	s := New(Options{
		CORSOrigins:   []string{"https://tidert.dev", "http://localhost:3000"},
		ProjectOrigin: func(o string) bool { return allowed[o] },
	}, nil)
	s.Router().Get("/ping", func(w nethttp.ResponseWriter, _ *nethttp.Request) { w.WriteHeader(nethttp.StatusOK) })
	return s
}

func TestProjectCORS_ProjectOriginAdmittedWithoutCredentials(t *testing.T) {
	s := projectCORSServer("https://app.client.fr")
	for _, method := range []string{nethttp.MethodGet, nethttp.MethodOptions} {
		rec := corsRequest(s, method, "https://app.client.fr")
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.client.fr" {
			t.Errorf("%s project origin: Allow-Origin=%q", method, got)
		}
		if got := rec.Header().Get("Access-Control-Allow-Credentials"); got == "true" {
			t.Errorf("%s project origin must not get credentials", method)
		}
	}
}

func TestProjectCORS_StaticOriginsUnchangedEvenIfAProjectClaimsThem(t *testing.T) {
	s := projectCORSServer("https://tidert.dev")
	for _, origin := range []string{"https://tidert.dev", "http://localhost:3000"} {
		for _, method := range []string{nethttp.MethodGet, nethttp.MethodOptions} {
			rec := corsRequest(s, method, origin)
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
				t.Errorf("%s %s: Allow-Origin=%q", method, origin, got)
			}
			if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
				t.Errorf("%s %s lost its credentials: %q", method, origin, got)
			}
		}
	}
}

func TestProjectCORS_UnknownOriginStillRefused(t *testing.T) {
	s := projectCORSServer("https://app.client.fr")
	for _, method := range []string{nethttp.MethodGet, nethttp.MethodOptions} {
		if got := corsRequest(s, method, "https://evil.example").Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("%s unknown origin: Allow-Origin=%q", method, got)
		}
	}
}

func TestStaticOriginAllowed_MirrorsTheLibrary(t *testing.T) {
	cases := []struct {
		list   []string
		origin string
		want   bool
	}{
		{nil, "https://any.site", true},
		{[]string{"*"}, "https://any.site", true},
		{[]string{"https://tidert.dev"}, "https://TIDERT.dev", true},
		{[]string{"https://tidert.dev"}, "https://tidert.dev.evil", false},
		{[]string{"https://*.tidert.dev"}, "https://app.tidert.dev", true},
		{[]string{"https://*.tidert.dev"}, "https://tidert.dev", false},
		{[]string{"https://*.tidert.dev"}, "https://evil.com/.tidert.dev", true},
	}
	for _, c := range cases {
		if got := staticOriginAllowed(c.list, c.origin); got != c.want {
			t.Errorf("staticOriginAllowed(%v, %q)=%v want %v", c.list, c.origin, got, c.want)
		}
	}
	// Same verdict as the library itself on a real request.
	lib := New(Options{CORSOrigins: []string{"https://*.tidert.dev", "https://tidert.dev"}}, nil)
	lib.Router().Get("/ping", func(w nethttp.ResponseWriter, _ *nethttp.Request) {})
	for _, o := range []string{"https://app.tidert.dev", "https://tidert.dev", "https://evil.example", "https://tidert.dev.evil"} {
		req := httptest.NewRequest(nethttp.MethodGet, "/ping", nil)
		req.Header.Set("Origin", o)
		rec := httptest.NewRecorder()
		lib.Router().ServeHTTP(rec, req)
		libSays := rec.Header().Get("Access-Control-Allow-Origin") != ""
		if mine := staticOriginAllowed([]string{"https://*.tidert.dev", "https://tidert.dev"}, o); mine != libSays {
			t.Errorf("%s: mirror=%v library=%v", o, mine, libSays)
		}
	}
}
