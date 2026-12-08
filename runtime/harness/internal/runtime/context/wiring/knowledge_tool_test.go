package wiring_test

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/wiring"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
)

type grants map[string]bool

func (g grants) HasKnowledge(_ context.Context, userID, appID string) bool {
	return g[userID+"|"+appID]
}

func countNamed(res runtime.ContextResult, name string) int {
	n := 0
	for _, t := range res.Tools {
		if t.Name == name {
			n++
		}
	}
	return n
}

func TestKnowledgeTool_OfferedExactlyWhenTheUserHasABaseForTheApp(t *testing.T) {
	chat := paranoidApp("faq", "1.0")
	chatBuilder := wiring.New(nil).WithKnowledge(grants{"ana|faq": true})

	res, _ := chatBuilder.BuildFor(context.Background(), runtime.ContextRequest{App: chat, Agent: &chat.Definition.Agents[0], UserID: "ana"})
	if len(res.Tools) != 1 || countNamed(res, "knowledge__search") != 1 {
		t.Fatalf("a pure chat app with a base keeps its knowledge search, and only that: %v", res.Tools)
	}
	res, _ = chatBuilder.BuildFor(context.Background(), runtime.ContextRequest{App: chat, Agent: &chat.Definition.Agents[0], UserID: "bob"})
	if len(res.Tools) != 0 {
		t.Fatalf("without a base a pure chat app gets no tool at all: %v", res.Tools)
	}

	bot := approvalBotApp()
	actions := &staticActions{byApp: map[string][]policy.AvailableAction{"approval-bot": sampleUniverse()}}
	botBuilder := wiring.New(actions).WithKnowledge(grants{"ana|approval-bot": true})
	res, _ = botBuilder.BuildFor(context.Background(), runtime.ContextRequest{App: bot, Agent: &bot.Definition.Agents[0], UserID: "bob"})
	if countNamed(res, "knowledge__search") != 0 {
		t.Fatal("an agent with tools but no base is not offered an empty search")
	}
	res, _ = botBuilder.BuildFor(context.Background(), runtime.ContextRequest{App: bot, Agent: &bot.Definition.Agents[0], UserID: "ana"})
	if countNamed(res, "knowledge__search") != 1 {
		t.Fatal("an agent with tools and a base gets the search exactly once")
	}
}

func TestKnowledgeTool_OfferedWhenOnlyTheChannelHasABase(t *testing.T) {
	chat := paranoidApp("faq", "1.0")
	b := wiring.New(nil).WithKnowledge(grants{"ana|channel-moreau": true})
	res, _ := b.BuildFor(context.Background(), runtime.ContextRequest{App: chat, Agent: &chat.Definition.Agents[0], UserID: "ana", ConnectorApps: []string{"channel-moreau"}})
	if countNamed(res, "knowledge__search") != 1 {
		t.Fatalf("a member of a channel with a base must be able to search it: %v", res.Tools)
	}
	res, _ = b.BuildFor(context.Background(), runtime.ContextRequest{App: chat, Agent: &chat.Definition.Agents[0], UserID: "ana", ConnectorApps: []string{"channel-other"}})
	if countNamed(res, "knowledge__search") != 0 {
		t.Fatal("another channel's base is never offered")
	}
}
