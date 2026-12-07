package mcp

import (
	"context"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPoolRefreshToolsPicksUpToolsAServerAddedAfterConnecting(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	fc := &fakeConn{tools: []*mcpsdk.Tool{{Name: "get_deal"}}}
	p := newPool(0)
	p.now = func() time.Time { return clock }
	p.dialFn = func(context.Context, connectSpec) (mcpConn, error) { return fc, nil }
	if _, err := p.connect(context.Background(), "srv", connectSpec{}); err != nil {
		t.Fatal(err)
	}

	fc.tools = []*mcpsdk.Tool{{Name: "get_deal"}, {Name: "delete_deal"}}
	if p.refreshTools(context.Background(), time.Minute) {
		t.Fatal("refreshed before the interval passed")
	}

	clock = clock.Add(time.Minute)
	if !p.refreshTools(context.Background(), time.Minute) {
		t.Fatal("a new tool on the server was not reported as a change")
	}
	live := p.live()
	if len(live) != 1 || len(live[0].tools) != 2 || live[0].tools[1].Name != "delete_deal" {
		t.Fatalf("live tools = %+v, want get_deal and delete_deal", live)
	}

	clock = clock.Add(time.Minute)
	if p.refreshTools(context.Background(), time.Minute) {
		t.Fatal("an unchanged tool list was reported as a change")
	}
}
