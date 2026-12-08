package runtime_test

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestEngineMemory_YAMLContractGatesTools(t *testing.T) {
	offeredTools := func(withMemory bool) []llm.ToolSpec {
		app := realDispatchApp()
		if withMemory {
			app.Definition.Tools.Modules = map[string]schema.ModuleBlock{
				"memory": {},
			}
		}
		apps := &stubApps{app: app}
		sess := newProjectingSessions("sess-1")
		lc := &stubLLM{responses: []*llm.ChatResponse{{Content: "done"}}}
		cb, disp := buildRealBus(t, t.TempDir())
		e := newEngine(t, apps, sess, lc)
		e.Context = cb
		e.Dispatcher = disp
		if _, err := e.Run(context.Background(), runtime.TurnInput{
			AppID: "rt3-app", SessionID: "sess-1", UserID: "u",
		}); err != nil {
			t.Fatalf("Run(withMemory=%v): %v", withMemory, err)
		}
		if lc.got == nil {
			t.Fatal("LLM not called")
		}
		return lc.got.Tools
	}
	hasMemoryTool := func(tools []llm.ToolSpec) bool {
		for _, ts := range tools {
			if strings.Contains(ts.Name, "set_goal") || strings.Contains(ts.Name, "remember") ||
				strings.Contains(ts.Name, "task_create") {
				return true
			}
		}
		return false
	}

	if hasMemoryTool(offeredTools(false)) {
		t.Error("app WITHOUT the memory module must NOT be offered memory tools (YAML contract violated)")
	}
	if !hasMemoryTool(offeredTools(true)) {
		t.Error("app that DECLARED tools.modules.memory must be offered the memory tools")
	}
}
