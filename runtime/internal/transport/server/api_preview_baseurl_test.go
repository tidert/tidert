package server

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

func TestPreviewBaseURL_UsesPublicBaseURLWhenConfigured(t *testing.T) {
	d := &Daemon{
		cfg: &config.Config{
			Server: config.Server{
				Host:          "127.0.0.1",
				Port:          8000,
				PublicBaseURL: "https://api.tidert.dev/",
			},
		},
	}
	if got := d.previewBaseURL(); got != "https://api.tidert.dev" {
		t.Fatalf("previewBaseURL() = %q, want %q", got, "https://api.tidert.dev")
	}
}

func TestPreviewBaseURL_FallsBackToBindAddress(t *testing.T) {
	d := &Daemon{
		cfg: &config.Config{
			Server: config.Server{
				Host: "127.0.0.1",
				Port: 8000,
			},
		},
	}
	if got := d.previewBaseURL(); got != "http://127.0.0.1:8000" {
		t.Fatalf("previewBaseURL() = %q, want %q", got, "http://127.0.0.1:8000")
	}
}
