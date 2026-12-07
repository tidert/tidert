package safehttp

import (
	"net"
	"testing"
)

func TestBlockedIP(t *testing.T) {
	cases := []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true},
		{"::1", true},
		{"10.0.0.1", true},
		{"192.168.1.1", true},
		{"172.16.0.1", true},
		{"169.254.1.1", true},
		{"100.64.0.1", true}, // CGNAT
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"2001:4860:4860::8888", false},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("parse %s", tc.ip)
		}
		got := BlockedIP(ip)
		if got != tc.blocked {
			t.Errorf("%s blocked=%v want %v", tc.ip, got, tc.blocked)
		}
	}
}

func TestBlockedIP_TheServersOwnPublicAddressIsNeverReached(t *testing.T) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !BlockedIP(n.IP) {
			t.Fatalf("a fetch could reach this machine through its own address %s", n.IP)
		}
	}
	if BlockedIP(net.ParseIP("8.8.8.8")) {
		t.Fatal("an outside address stays reachable")
	}
}
