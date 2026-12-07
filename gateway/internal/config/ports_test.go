package config

import (
	"net/url"
	"strings"
	"testing"

	modalconfig "github.com/fluxrt/fluxrt/gateway/internal/modal/config"
)

func TestDefaults_TheGatewayNeverProxiesMediaToItself(t *testing.T) {
	for _, k := range []string{"FLUXRT_GATEWAY_ADDR", "FLUXRT_GATEWAY_MODAL_PROXY_URL", "FLUXRT_MODAL_ADDR"} {
		t.Setenv(k, "")
	}
	c := Load()
	m := modalconfig.Load()
	u, err := url.Parse(c.ModalProxyURL)
	if err != nil {
		t.Fatal(err)
	}
	gw := c.ListenAddr[strings.LastIndex(c.ListenAddr, ":")+1:]
	if u.Port() == gw {
		t.Fatalf("the gateway listens on %s and sends media to %s: itself", c.ListenAddr, c.ModalProxyURL)
	}
	if u.Port() != m.ListenAddr[strings.LastIndex(m.ListenAddr, ":")+1:] {
		t.Fatalf("media goes to %s but the media service listens on %s", c.ModalProxyURL, m.ListenAddr)
	}
	if gw != "8002" {
		t.Fatalf("the image's healthcheck probes 8002, the gateway listens on %s", c.ListenAddr)
	}
}
