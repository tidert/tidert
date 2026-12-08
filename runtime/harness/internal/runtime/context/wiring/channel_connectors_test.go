package wiring_test

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/wiring"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type fakeConnectors struct {
	byApp map[string][]string
	asked []string
}

func (f *fakeConnectors) ForUserApp(_ context.Context, appID, _ string) []policy.AvailableAction {
	f.asked = append(f.asked, appID)
	out := []policy.AvailableAction{}
	for _, name := range f.byApp[appID] {
		out = append(out, policy.AvailableAction{
			Module: "connector", Action: name,
			Spec: &tool.Spec{Name: "connector." + name, Description: name},
		})
	}
	return out
}

func connectorToolNames(res runtime.ContextResult) map[string]bool {
	out := map[string]bool{}
	for _, t := range res.Tools {
		if t.Canonical != "" && len(t.Canonical) > len("connector.") && t.Canonical[:len("connector.")] == "connector." {
			out[t.Canonical] = true
		}
	}
	return out
}

func buildWithConnectors(t *testing.T, conn *fakeConnectors, extra []string) runtime.ContextResult {
	t.Helper()
	app := approvalBotApp()
	b := wiring.New(&staticActions{byApp: map[string][]policy.AvailableAction{"approval-bot": sampleUniverse()}}).WithConnectors(conn)
	res, err := b.BuildFor(context.Background(), runtime.ContextRequest{
		App: app, Agent: &app.Definition.Agents[0], AppName: "Approval Bot", UserID: "u1",
		ConnectorApps: extra,
	})
	if err != nil {
		t.Fatalf("BuildFor: %v", err)
	}
	return res
}

func TestBuildFor_ConnectorsWithoutScopesOnlyOwnApp(t *testing.T) {
	conn := &fakeConnectors{byApp: map[string][]string{
		"approval-bot": {"gmail.send"},
		"channel-x":    {"slack.post"},
	}}
	got := connectorToolNames(buildWithConnectors(t, conn, nil))
	if !got["connector.gmail.send"] || got["connector.slack.post"] || len(got) != 1 {
		t.Fatalf("own app only expected, got %v", got)
	}
	if len(conn.asked) != 1 || conn.asked[0] != "approval-bot" {
		t.Fatalf("hub must be asked for the own app only, asked %v", conn.asked)
	}
}

func TestBuildFor_ChannelScopeAddsChannelConnectors(t *testing.T) {
	conn := &fakeConnectors{byApp: map[string][]string{
		"approval-bot": {"gmail.send"},
		"channel-x":    {"slack.post", "gmail.send"},
	}}
	got := connectorToolNames(buildWithConnectors(t, conn, []string{"channel-x", "approval-bot", ""}))
	if !got["connector.gmail.send"] || !got["connector.slack.post"] || len(got) != 2 {
		t.Fatalf("own + channel connectors, deduplicated, expected; got %v", got)
	}
	if len(conn.asked) != 2 {
		t.Fatalf("own app then channel app expected, asked %v", conn.asked)
	}
}

func TestBuildFor_ChannelScopeWithoutOwnConnectors(t *testing.T) {
	conn := &fakeConnectors{byApp: map[string][]string{"channel-x": {"notion.search"}}}
	got := connectorToolNames(buildWithConnectors(t, conn, []string{"channel-x"}))
	if !got["connector.notion.search"] || len(got) != 1 {
		t.Fatalf("channel connectors expected for an app with none of its own, got %v", got)
	}
}
