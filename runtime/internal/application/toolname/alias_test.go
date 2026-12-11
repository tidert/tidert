package toolname_test

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/toolname"
)

func TestResolveAlias(t *testing.T) {
	cases := map[string]string{
		"agent":                        "agent_spawn.agent",
		"Agent":                        "agent_spawn.agent",
		"remember":                     "memory.remember",
		"Remember":                     "memory.remember",
		"set_goal":                     "memory.set_goal",
		"SetGoal":                      "memory.set_goal",
		"task_create":                  "memory.task_create",
		"TaskCreate":                   "memory.task_create",
		"task_update":                  "memory.task_update",
		"TaskUpdate":                   "memory.task_update",
		"memory.remember":              "memory.remember",
		"agent_spawn.agent":            "agent_spawn.agent",
		"filesystem.read":              "filesystem.read",
		"context_builder.execute_tool": "context_builder.execute_tool",
		"search_tools":                 "context_builder.search_tools",
		"":                             "",
	}
	for in, want := range cases {
		if got := toolname.ResolveAlias(in); got != want {
			t.Errorf("ResolveAlias(%q) = %q, want %q", in, got, want)
		}
	}
}
