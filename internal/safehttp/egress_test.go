package safehttp

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDialContext_TheCloudNeverReachesInternalAddressesButADesktopStillDoes(t *testing.T) {
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer local.Close()
	get := func(url string) error {
		c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DialContext: DialContext()}}
		resp, err := c.Get(url)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}

	t.Setenv(EgressGuardEnv, "")
	if err := get(local.URL); err != nil {
		t.Fatalf("on a desktop a local MCP server keeps working: %v", err)
	}

	t.Setenv(EgressGuardEnv, "1")
	for _, url := range []string{local.URL, "http://169.254.169.254/hetzner/v1/metadata", "http://10.0.0.1/", "http://[::1]:1/"} {
		err := get(url)
		if err == nil || !errors.Is(err, ErrBlockedHost) {
			t.Errorf("in the cloud %s must be refused by the guard, got %v", url, err)
		}
	}
}

func TestDialContext_AnOperatorNamedHostIsReachedOnThePrivateNetworkAndNothingElseIs(t *testing.T) {
	get := func(rt http.RoundTripper, url string) error {
		c := &http.Client{Timeout: 500 * time.Millisecond, Transport: rt}
		resp, err := c.Get(url)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	mcp := func() http.RoundTripper { return &http.Transport{DialContext: DialContext()} }
	t.Setenv(EgressGuardEnv, "1")
	t.Setenv(PrivateHostsEnv, " 10.0.0.1 , DESK.internal")

	if err := get(mcp(), "http://10.0.0.1:9/"); errors.Is(err, ErrBlockedHost) {
		t.Fatalf("a host the operator named is reached on the private network: %v", err)
	}
	if err := get(mcp(), "http://10.0.0.2:9/"); !errors.Is(err, ErrBlockedHost) {
		t.Fatalf("a private host nobody named stays refused, got %v", err)
	}
	if err := get(Transport(false), "http://10.0.0.1:9/"); !errors.Is(err, ErrBlockedHost) {
		t.Fatalf("the agents' own HTTP tools never reach the private network, got %v", err)
	}

	for _, c := range []struct {
		host string
		ip   string
		ok   bool
	}{
		{"desk.internal", "10.1.2.3", true},
		{"desk.internal", "fd12::1", true},
		{"Desk.Internal", "100.64.0.9", true},
		{"elsewhere.internal", "10.1.2.3", false},
		{"desk.internal", "127.0.0.1", false},
		{"desk.internal", "::1", false},
		{"desk.internal", "169.254.169.254", false},
		{"desk.internal", "fe80::1", false},
		{"desk.internal", "0.0.0.0", false},
	} {
		if got := privateHostPermitted(privateHosts(), c.host, net.ParseIP(c.ip)); got != c.ok {
			t.Errorf("%s at %s: permitted %v, want %v", c.host, c.ip, got, c.ok)
		}
	}
}
