package safeurl

import (
	"context"
	"net"
	"net/netip"
	"testing"
)

func TestValidateEndpoint_BlocksPrivateAndMetadata(t *testing.T) {
	t.Setenv(AllowLoopbackEnv, "")
	t.Setenv(AllowedPrivateHostsEnv, "")

	blocked := []string{
		"http://169.254.169.254/latest/meta-data/",
		"https://169.254.169.254/latest/meta-data/",
		"https://[::ffff:169.254.169.254]/latest/",
		"https://[64:ff9b::169.254.169.254]/latest/",
		"https://[64:ff9b::7f00:1]/v1",
		"https://127.0.0.1:8080/v1",
		"https://localhost/v1",
		"https://10.0.0.5/v1",
		"https://172.16.4.2/v1",
		"https://192.168.1.10/v1",
		"https://100.100.100.200/latest/meta-data/",
		"https://metadata.google.internal/computeMetadata/v1/",
		"https://service.internal/v1",
		"file:///etc/passwd",
		"https://user:pass@api.openai.com/v1",
	}
	for _, raw := range blocked {
		if err := ValidateEndpoint(raw, false); err == nil {
			t.Errorf("expected %q to be blocked", raw)
		}
	}

	if err := ValidateEndpoint("http://api.openai.com/v1", true); err == nil {
		t.Error("expected http:// to be rejected when requireHTTPS=true")
	}
	if err := ValidateEndpoint("https://api.openai.com/v1", true); err != nil {
		t.Errorf("expected public https endpoint to pass, got %v", err)
	}
}

func TestValidateEndpoint_HonoursExplicitPrivateAllowlist(t *testing.T) {
	t.Setenv(AllowLoopbackEnv, "")
	t.Setenv(AllowedPrivateHostsEnv, "vllm.internal,10.42.0.0/16")

	if err := ValidateEndpoint("http://vllm.internal:8000/v1", true); err != nil {
		t.Fatalf("expected allowlisted internal host to pass: %v", err)
	}
	if err := ValidateEndpoint("http://10.42.1.9:8000/v1", false); err != nil {
		t.Fatalf("expected allowlisted CIDR to pass: %v", err)
	}
	if err := ValidateEndpoint("http://10.99.1.9:8000/v1", false); err == nil {
		t.Fatal("expected non-allowlisted RFC1918 IP to remain blocked")
	}
	if !IsBlockedAddr(netip.MustParseAddr("64:ff9b::a63:109")) {
		t.Fatal("expected NAT64 non-allowlisted RFC1918 to be blocked")
	}
}

func servingLocally(t *testing.T, v bool) {
	t.Helper()
	before := servesLocally.Load()
	SetServesLocally(v)
	t.Cleanup(func() { SetServesLocally(before) })
}

func TestValidateEndpoint_AHostAndPortOpensThatPortOnly(t *testing.T) {
	servingLocally(t, true)
	t.Setenv(AllowLoopbackEnv, "")
	t.Setenv(AllowedPrivateHostsEnv, "127.0.0.1:11434,[::1]:11434,localhost:8080")

	for _, ok := range []string{"http://127.0.0.1:11434/v1", "http://[::1]:11434/v1", "http://LOCALHOST:8080/v1"} {
		if err := ValidateEndpoint(ok, false); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	for _, refused := range []string{"http://127.0.0.1:8000/v1", "http://127.0.0.1/v1", "http://127.0.0.2:11434/v1", "http://localhost:11434/v1", "http://10.0.0.1:11434/v1"} {
		if err := ValidateEndpoint(refused, false); err == nil {
			t.Fatalf("%s passed", refused)
		}
	}
}

func TestValidateEndpoint_AGatewayOpenToTheNetworkNeverOpensItsOwnMachine(t *testing.T) {
	servingLocally(t, false)
	t.Setenv(AllowLoopbackEnv, "")
	t.Setenv(AllowedPrivateHostsEnv, "127.0.0.1:11434,localhost:1234,[::1]:8080,10.42.0.7:8000")
	for _, refused := range []string{"http://127.0.0.1:11434/v1", "http://localhost:1234/v1", "http://[::1]:8080/v1"} {
		if err := ValidateEndpoint(refused, false); err == nil {
			t.Fatalf("%s passed on a gateway that does not listen on loopback", refused)
		}
	}
	if err := ValidateEndpoint("http://10.42.0.7:8000/v1", false); err != nil {
		t.Fatalf("a model server on the private network: %v", err)
	}
}

func TestTransport_DialsOnlyThePinnedPort(t *testing.T) {
	servingLocally(t, true)
	t.Setenv(AllowLoopbackEnv, "")
	open := func() (*net.TCPListener, string) {
		l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l, l.Addr().String()
	}
	_, pinned := open()
	_, other := open()
	t.Setenv(AllowedPrivateHostsEnv, pinned)
	dial := NewTransport().DialContext
	c, err := dial(context.Background(), "tcp", pinned)
	if err != nil {
		t.Fatalf("pinned port refused: %v", err)
	}
	_ = c.Close()
	if c, err := dial(context.Background(), "tcp", other); err == nil {
		_ = c.Close()
		t.Fatal("another port on the same address was dialled")
	}
}

func TestSameEndpointOrigin(t *testing.T) {
	if !SameEndpointOrigin("https://api.openai.com/v1", "https://api.openai.com/v2/models") {
		t.Fatal("same host + https should match")
	}
	if SameEndpointOrigin("https://api.openai.com/v1", "https://evil.example.com/v1") {
		t.Fatal("different host must not match")
	}
	if SameEndpointOrigin("https://api.openai.com/v1", "http://api.openai.com/v1") {
		t.Fatal("https to http downgrade must not match")
	}
	if SameEndpointOrigin("", "https://evil.example.com/v1") {
		t.Fatal("empty to custom host must not match")
	}
}

func TestAllowLoopback_CountsOnlyOnAGatewayListeningLocally(t *testing.T) {
	t.Setenv(AllowedPrivateHostsEnv, "")
	t.Setenv(AllowLoopbackEnv, "1")
	servingLocally(t, false)
	for _, refused := range []string{"http://127.0.0.1:11434/v1", "http://localhost:8000/v1", "http://[::1]:9000/v1"} {
		if err := ValidateEndpoint(refused, false); err == nil {
			t.Fatalf("%s passed on a gateway open to the network", refused)
		}
	}
	SetServesLocally(true)
	if err := ValidateEndpoint("http://127.0.0.1:11434/v1", false); err != nil {
		t.Fatalf("a gateway on loopback: %v", err)
	}
}
