package discovery

import (
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/background/channels"
)

func TestWiredAdaptersAreActuallyWired(t *testing.T) {
	for _, adapter := range channels.WiredAdapters {
		t.Run(adapter, func(t *testing.T) {
			plan := BuildPlan([]AppChannels{{
				AppID: "probe",
				Config: channels.ModuleConfig{
					Providers: map[string]channels.ProviderConfig{
						"p": {
							Adapter:    adapter,
							Config:     map[string]any{"schedule": "* * * * *", "inbound_path": "/hook", "url": "https://example.test/feed"},
							Activation: channels.ActivationConfig{Agent: "main"},
						},
					},
				},
			}}, nil, nil)
			for _, w := range plan.Warnings {
				if strings.Contains(w, "not wired") {
					t.Fatalf("the compiler accepts %q but BuildPlan drops it: %s", adapter, w)
				}
			}
		})
	}
}

func TestAnAdapterOutsideTheListIsDropped(t *testing.T) {
	plan := BuildPlan([]AppChannels{{
		AppID: "probe",
		Config: channels.ModuleConfig{
			Providers: map[string]channels.ProviderConfig{
				"p": {Adapter: "webhoook", Activation: channels.ActivationConfig{Agent: "main"}},
			},
		},
	}}, nil, nil)
	var dropped bool
	for _, w := range plan.Warnings {
		if strings.Contains(w, "not wired") {
			dropped = true
		}
	}
	if !dropped {
		t.Fatal("a misspelled adapter must reach the default branch, otherwise the compiler rule guards nothing")
	}
	if channels.AdapterIsWired("webhoook") {
		t.Fatal("and the compiler must not accept it")
	}
}
