package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConnectorsList_PassesTheSearchToTheHubWithTheCallerIdentity(t *testing.T) {
	var got string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"connectors":[],"next_cursor":null}`))
	}))
	defer hub.Close()
	t.Setenv("FLUXRT_CONNECTORS_URL", hub.URL)
	t.Setenv("FLUXRT_CONNECTORS_SECRET", "s")
	d := &Daemon{}

	for path, want := range map[string]string{
		"/api/connectors?app_id=a1":                                 "app_id=a1&user_id=alice",
		"/api/connectors?app_id=a1&q=word+press&cursor=30&limit=20": "app_id=a1&cursor=30&limit=20&q=word+press&user_id=alice",
		"/api/connectors?app_id=a1&q=":                              "app_id=a1&q=&user_id=alice",
		"/api/connectors?app_id=a1&q=&category=data":                "app_id=a1&category=data&q=&user_id=alice",
		"/api/connectors?app_id=a1&user_id=mallory&q=x":             "app_id=a1&q=x&user_id=alice",
	} {
		req := httptest.NewRequest("GET", path, nil)
		req = req.WithContext(withUserID(req.Context(), "alice"))
		rec := httptest.NewRecorder()
		d.connectorsList(rec, req)
		if rec.Code != 200 || got != want {
			t.Errorf("%s -> %d %q, want %q", path, rec.Code, got, want)
		}
	}
}
