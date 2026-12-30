package runtime_test

import (
	"context"
	"sync"
	"testing"

	"github.com/tidert/tidert/harness/internal/runtime"
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/schema"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

type focusedContextStub struct {
	offered   []llm.ToolSpec
	reachable []llm.ToolSpec
}

func (f *focusedContextStub) BuildFor(_ context.Context, _ runtime.ContextRequest) (runtime.ContextResult, error) {
	return runtime.ContextResult{
		Mode:      "focused",
		Tools:     f.offered,
		Reachable: f.reachable,
	}, nil
}

type recordedDispatch struct {
	mu    sync.Mutex
	calls []runtime.ToolInvocation
}

func (r *recordedDispatch) Dispatch(_ context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.mu.Unlock()
	return runtime.ToolOutcome{
		Status: "completed",
		Parts:  []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: "ok"}},
	}
}

func TestEngine_CanonicalizesReachableToolCallsInFocusedMode(t *testing.T) {
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := newProjectingSessions("sess-reachable")
	offered := []llm.ToolSpec{
		{Name: "context_builder__execute_tool"},
		{Name: "context_builder__run_parallel"},
		{Name: "alpha__list"},
	}
	reachable := []llm.ToolSpec{
		{Name: "mcp_shop__archive_order"},
		{Name: "mcp_my_shop__find_order"},
		{Name: "export_report", Canonical: "mcp_reports.export_report"},
		{Name: "connector_crm_sync_contact", Canonical: "connector.crm.sync_contact"},
		{Name: "alpha__list"},
		{Name: "beta__list"},
		{Name: "gamma__count"},
		{Name: "delta__count"},
	}
	lc := &stubLLM{
		responses: []*llm.ChatResponse{
			{
				Model: "gpt-4o-mini",
				ToolCalls: []llm.ChatToolCall{
					{ID: "c1", Name: "mcp_shop_archive_order"},
					{ID: "c2", Name: "mcp_my_shop_find_order"},
					{ID: "c3", Name: "archive_order"},
					{ID: "c4", Name: "export_report"},
					{ID: "c5", Name: "context_builder.archive_order"},
					{ID: "c6", Name: "context_builder_find_order"},
					{ID: "c7", Name: "list"},
					{ID: "c8", Name: "count"},
					{ID: "c9", Name: "execute_tool", Arguments: map[string]any{"name": "mcp_my_shop_find_order", "params": map[string]any{"id": "7"}}},
					{ID: "c10", Name: "context_builder__run_parallel", Arguments: map[string]any{"tasks": []any{
						map[string]any{"tool": "mcp_shop_archive_order"},
						map[string]any{"name": "connector_crm_sync_contact"},
					}}},
				},
			},
			{Content: "done", Model: "gpt-4o-mini"},
		},
	}

	disp := &recordedDispatch{}
	e := newEngine(t, apps, sess, lc)
	e.Context = &focusedContextStub{offered: offered, reachable: reachable}
	e.Dispatcher = disp

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-reachable", UserID: "u1",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	byID := make(map[string]runtime.ToolInvocation, len(disp.calls))
	for _, c := range disp.calls {
		byID[c.CallID] = c
	}

	wantNames := []struct {
		id   string
		want string
	}{
		{"c1", "mcp_shop.archive_order"},
		{"c2", "mcp_my_shop.find_order"},
		{"c3", "mcp_shop.archive_order"},
		{"c4", "mcp_reports.export_report"},
		{"c5", "mcp_shop.archive_order"},
		{"c6", "mcp_my_shop.find_order"},
		{"c7", "alpha.list"},
		{"c8", "count"},
		{"c9", "context_builder.execute_tool"},
		{"c10", "context_builder.run_parallel"},
	}
	for _, tc := range wantNames {
		got, ok := byID[tc.id]
		if !ok {
			t.Fatalf("missing dispatched call %s", tc.id)
		}
		if got.Name != tc.want {
			t.Errorf("call %s: dispatched %q, want %q", tc.id, got.Name, tc.want)
		}
	}

	if got, _ := byID["c9"].Args["name"].(string); got != "mcp_my_shop.find_order" {
		t.Errorf("execute_tool target: got %q, want %q", got, "mcp_my_shop.find_order")
	}
	tasks, _ := byID["c10"].Args["tasks"].([]any)
	if len(tasks) != 2 {
		t.Fatalf("run_parallel tasks len = %d, want 2", len(tasks))
	}
	if got, _ := tasks[0].(map[string]any)["tool"].(string); got != "mcp_shop.archive_order" {
		t.Errorf("run_parallel task 0: got %q, want %q", got, "mcp_shop.archive_order")
	}
	if got, _ := tasks[1].(map[string]any)["name"].(string); got != "connector.crm.sync_contact" {
		t.Errorf("run_parallel task 1: got %q, want %q", got, "connector.crm.sync_contact")
	}
}
