package runtime_test

import (
	"context"
	"fmt"
	"testing"

	runtimepkg "github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/harness/internal/runtime/turn"
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

func BenchmarkRuntime_FullTurn(b *testing.B) {
	apps := &stubApps{app: benchApp()}
	disp := &runtimepkg.StaticToolDispatcher{Outcomes: map[string]runtimepkg.ToolOutcome{
		"t": {Status: "completed", Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: "ok"}}},
	}}
	pool := turn.NewPool(turn.PoolConfig{})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sess := newProjectingSessions(fmt.Sprintf("s-%d", i))
		lc := &stubLLM{responses: []*llm.ChatResponse{
			{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "t"}}},
			{Content: "done"},
		}}
		e := &runtimepkg.Engine{
			Apps: apps, Sessions: sess, LLM: lc, Dispatcher: disp,
			Pool:   pool,
			IDGen:  benchIDGen(),
			Logger: discardLogger(),
		}
		if _, err := e.Run(context.Background(), runtimepkg.TurnInput{
			AppID: "app-1", SessionID: fmt.Sprintf("s-%d", i), UserID: "u",
		}); err != nil {
			b.Fatalf("run: %v", err)
		}
	}
}
