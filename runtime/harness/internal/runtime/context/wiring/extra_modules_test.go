package wiring_test

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/wiring"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type moduleActions struct {
	staticActions
	asked [][]string
}

func (m *moduleActions) ForModules(ids []string) []policy.AvailableAction {
	m.asked = append(m.asked, ids)
	var out []policy.AvailableAction
	for _, id := range ids {
		if id != "tasks" {
			continue
		}
		for _, a := range []string{"list", "create"} {
			out = append(out, policy.AvailableAction{Module: "tasks", Action: a, Spec: &tool.Spec{Name: "tasks." + a, Description: a}})
		}
	}
	return out
}

func buildWithExtra(t *testing.T, extra []string) (runtime.ContextResult, *moduleActions) {
	t.Helper()
	app := approvalBotApp()
	src := &moduleActions{staticActions: staticActions{byApp: map[string][]policy.AvailableAction{"approval-bot": sampleUniverse()}}}
	res, err := wiring.New(src).BuildFor(context.Background(), runtime.ContextRequest{
		App: app, Agent: &app.Definition.Agents[0], AppName: "Approval Bot", UserID: "u1",
		ExtraModules: extra,
	})
	if err != nil {
		t.Fatalf("BuildFor: %v", err)
	}
	return res, src
}

func toolNames(res runtime.ContextResult) map[string]bool {
	out := map[string]bool{}
	for _, t := range res.Tools {
		out[t.Name] = true
	}
	return out
}

func TestBuildFor_ExtraModulesAddTheirToolsOnlyToThatSession(t *testing.T) {
	plain, _ := buildWithExtra(t, nil)
	if n := toolNames(plain); n["tasks__list"] || n["tasks__create"] {
		t.Fatalf("a session without extra modules got the tasks tools: %v", n)
	}
	team, src := buildWithExtra(t, []string{"tasks"})
	n := toolNames(team)
	if !n["tasks__list"] || !n["tasks__create"] {
		t.Fatalf("team session is missing the tasks tools: %v", n)
	}
	if len(team.Tools) != len(plain.Tools)+2 {
		t.Fatalf("extra modules must only add their own tools: %d vs %d", len(team.Tools), len(plain.Tools))
	}
	if len(src.asked) != 1 || src.asked[0][0] != "tasks" {
		t.Fatalf("ForModules asked %v", src.asked)
	}
}

func TestBuildFor_ExtraModulesNeverLeakIntoTheSharedCache(t *testing.T) {
	app := approvalBotApp()
	src := &moduleActions{staticActions: staticActions{byApp: map[string][]policy.AvailableAction{"approval-bot": sampleUniverse()}}}
	b := wiring.New(src)
	req := runtime.ContextRequest{App: app, Agent: &app.Definition.Agents[0], AppName: "Approval Bot", UserID: "u1"}
	withTasks := req
	withTasks.ExtraModules = []string{"tasks"}
	if _, err := b.BuildFor(context.Background(), withTasks); err != nil {
		t.Fatal(err)
	}
	res, err := b.BuildFor(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if toolNames(res)["tasks__list"] {
		t.Fatal("a team session's tools leaked to the next session of the same app")
	}
}

func TestBuildFor_TeamSessionsHaveOneNotionOfTask(t *testing.T) {
	base := []llm.ToolSpec{{Name: "memory__task_create"}, {Name: "memory__task_update"}, {Name: "memory__remember"}, {Name: "tasks__create"},
		{Name: "context_builder.ask_agent"}, {Name: "context_builder.check_agent"}, {Name: "context_builder.list_agents"}}
	got := map[string]bool{}
	for _, tl := range wiring.WithoutSessionTodoForTest(base) {
		got[tl.Name] = true
	}
	if got["memory__task_create"] || got["memory__task_update"] || !got["memory__remember"] || !got["tasks__create"] ||
		got["context_builder.ask_agent"] || got["context_builder.check_agent"] || !got["context_builder.list_agents"] {
		t.Fatalf("tools = %v", got)
	}
}

func TestOffersModule_LooksAtWhatTheModelActuallyGets(t *testing.T) {
	tools := []llm.ToolSpec{{Name: "memory__remember"}, {Name: "filesystem.read"}}
	if wiring.OffersModuleForTest(tools, "tasks") {
		t.Fatal("a module only known to the index (discoverable) is not offered")
	}
	if !wiring.OffersModuleForTest(append(tools, llm.ToolSpec{Name: "tasks__create"}), "tasks") {
		t.Fatal("tasks__create offers the tasks module")
	}
	if !wiring.OffersModuleForTest(tools, "filesystem") {
		t.Fatal("dotted names count too")
	}
}

func TestBuildFor_ExtraModulesSurviveConnectors(t *testing.T) {
	app := approvalBotApp()
	src := &moduleActions{staticActions: staticActions{byApp: map[string][]policy.AvailableAction{"approval-bot": sampleUniverse()}}}
	conn := &fakeConnectors{byApp: map[string][]string{"approval-bot": {"gmail.send"}}}
	b := wiring.New(src).WithConnectors(conn)
	res, err := b.BuildFor(context.Background(), runtime.ContextRequest{
		App: app, Agent: &app.Definition.Agents[0], AppName: "Approval Bot", UserID: "u1",
		ExtraModules: []string{"tasks"},
	})
	if err != nil {
		t.Fatal(err)
	}
	n := toolNames(res)
	if !n["tasks__create"] {
		t.Fatalf("connectors must not wipe the session's extra modules: %v", n)
	}
	if !connectorToolNames(res)["connector.gmail.send"] {
		t.Fatal("connectors must still be merged")
	}
}
