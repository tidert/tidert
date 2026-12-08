package discovery

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/channels"
)

func sentinelFor(p channels.AdapterParam) (any, []string) {
	switch p.Type {
	case "integer":
		return 4242, []string{"4242", (4242 * time.Second).String()}
	case "boolean":
		return true, []string{"true"}
	case "object":
		return map[string]any{"probe": "sentinel-" + p.Name}, []string{"sentinel-" + p.Name}
	default:
		if p.Name == "schedule" {
			return "*/5 * * * *", []string{"*/5", "5m0s", "300"}
		}
		if p.Name == "timezone" {
			return "Asia/Tokyo", []string{"Asia/Tokyo"}
		}
		if p.Name == "url" || strings.HasSuffix(p.Name, "_url") || p.Name == "api_base" {
			return "https://example.test/" + p.Name, []string{p.Name}
		}
		if p.Name == "inbound_path" {
			return "/" + p.Name, []string{p.Name}
		}
		return "sentinel-" + p.Name, []string{"sentinel-" + p.Name}
	}
}

func planContains(plan Plan, needles []string) bool {
	v := reflect.ValueOf(plan)
	for i := 0; i < v.NumField(); i++ {
		if strings.Contains(strings.ToLower(v.Type().Field(i).Name), "warning") {
			continue
		}
		rendered := fmt.Sprintf("%+v", v.Field(i).Interface())
		for _, needle := range needles {
			if strings.Contains(rendered, needle) {
				return true
			}
		}
	}
	return false
}

func TestEveryDeclaredAdapterParamIsRead(t *testing.T) {
	for adapter, params := range channels.AdapterParams {
		if len(params) == 0 {
			continue
		}
		t.Run(adapter, func(t *testing.T) {
			cfg := map[string]any{}
			needles := map[string][]string{}
			for _, p := range params {
				value, needle := sentinelFor(p)
				cfg[p.Name] = value
				needles[p.Name] = needle
			}
			plan := BuildPlan([]AppChannels{{
				AppID: "probe",
				Config: channels.ModuleConfig{
					Providers: map[string]channels.ProviderConfig{
						"p": {
							Adapter:    adapter,
							Config:     cfg,
							Activation: channels.ActivationConfig{Agent: "main"},
						},
					},
				},
			}}, nil, nil)

			for _, w := range plan.Warnings {
				t.Fatalf("%s refused a config built from its own declared keys: %s", adapter, w)
			}
			for name, needle := range needles {
				if !planContains(plan, needle) {
					t.Errorf("%s declares %q but nothing in the armed provider carries it: the form would show a field that changes nothing", adapter, name)
				}
			}
		})
	}
}

func TestEveryWiredAdapterDeclaresItsParams(t *testing.T) {
	for _, adapter := range channels.WiredAdapters {
		if _, ok := channels.AdapterParams[adapter]; !ok {
			t.Errorf("adapter %q is wired but declares no config vocabulary, so its form has nothing to draw", adapter)
		}
	}
}
