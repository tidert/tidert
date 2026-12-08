package compiler_test

import (
	"strings"
	"testing"
)

func triggerYAML(adapterLine string) string {
	return installHead + installAgent + `
tools:
  modules:
    channels:
      config:
        providers:
          inbox:
            ` + adapterLine + `
            activation:
              agent: main
            config:
              inbound_path: /hook/x
`
}

func TestProviderWithoutAdapterIsRefused(t *testing.T) {
	msgs := compileYAMLBody(t, triggerYAML(""))
	if !hasMsg(msgs, "has no adapter") {
		t.Fatalf("a provider with no adapter must not compile: %v", msgs)
	}
}

func TestProviderWithUnwiredAdapterIsRefused(t *testing.T) {
	msgs := compileYAMLBody(t, triggerYAML("adapter: webhoook"))
	if !hasMsg(msgs, "does not wire") {
		t.Fatalf("an adapter the runtime never wires must not compile: %v", msgs)
	}
	var suggested bool
	for _, m := range msgs {
		if strings.Contains(m, "webhoook") {
			suggested = true
		}
	}
	if !suggested {
		t.Fatalf("the diagnostic must name the adapter it refuses: %v", msgs)
	}
}

func TestProviderWithAWiredAdapterCompiles(t *testing.T) {
	msgs := compileYAMLBody(t, triggerYAML("adapter: webhook"))
	if hasMsg(msgs, "adapter") {
		t.Fatalf("webhook is wired by fluxrt-background: %v", msgs)
	}
}
