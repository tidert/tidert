package compiler_test

import (
	"strings"
	"testing"
)

func hasMsg(msgs []string, want string) bool {
	for _, m := range msgs {
		if strings.Contains(m, want) {
			return true
		}
	}
	return false
}

func TestNestedModuleConfigKeyIsChecked(t *testing.T) {
	msgs := compileYAMLBody(t, installHead+installAgent+`
tools:
  modules:
    rag:
      config:
        chunking:
          chunk_size: 2000
`)
	if !hasMsg(msgs, "rag.config.chunking.chunk_size") {
		t.Fatalf("a misspelled key inside chunking must not compile: %v", msgs)
	}
	if !hasMsg(msgs, `did you mean "size"`) && !hasMsg(msgs, "size") {
		t.Logf("no suggestion offered: %v", msgs)
	}
}

func TestNestedModuleConfigAcceptsTheRealKey(t *testing.T) {
	msgs := compileYAMLBody(t, installHead+installAgent+`
tools:
  modules:
    rag:
      config:
        chunking:
          size: 2000
          overlap: 100
          strategy: recursive
        backend:
          type: qdrant
`)
	if hasMsg(msgs, "rag.config") {
		t.Fatalf("a config the module reads must compile: %v", msgs)
	}
}

func TestConfigFieldWithSeveralShapesIsLeftAlone(t *testing.T) {
	for _, form := range []string{
		"        embedding_model: minilm-l12\n",
		"        embedding_model:\n          id: minilm-l12\n          dimensions: 384\n",
	} {
		msgs := compileYAMLBody(t, installHead+installAgent+`
tools:
  modules:
    rag:
      config:
`+form)
		if hasMsg(msgs, "embedding_model") {
			t.Fatalf("both shapes of embedding_model are valid, got: %v", msgs)
		}
	}
}

func TestChannelsConfigIsChecked(t *testing.T) {
	msgs := compileYAMLBody(t, installHead+installAgent+`
tools:
  modules:
    channels:
      config:
        provderz: {}
`)
	if !hasMsg(msgs, "channels.config.provderz") {
		t.Fatalf("an unknown channels config key must not compile: %v", msgs)
	}
}

func TestChannelsConfigAcceptsWhatTheRuntimeReads(t *testing.T) {
	msgs := compileYAMLBody(t, installHead+installAgent+`
tools:
  modules:
    channels:
      config:
        default_agent: main
        max_turns: 20
        timeout: 300
        history_limit: 50
        secret_filter_enabled: true
        providers:
          inbox:
            adapter: webhook
`)
	if hasMsg(msgs, "channels.config") {
		t.Fatalf("keys the background runtime reads must compile: %v", msgs)
	}
}
