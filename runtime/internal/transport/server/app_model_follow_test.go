package server

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func followApp(appID, model string, follows bool) *appmgr.RuntimeApp {
	a := windowAppNoYAMLMax(appID)
	a.Definition.Agents[0].Brain.Model = model
	a.Definition.Runtime = &schema.RuntimeBlock{EntryAgent: "main", ModelFollowsApp: follows}
	return a
}

func pinnedSession(t *testing.T, bus *sessionstore.Bus, sid, appID, model string) {
	t.Helper()
	ctx := context.Background()
	for _, ev := range []sessionstore.Event{
		{Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: appID, UserID: "u", Meta: &sessionstore.MetaPayload{EntryAgent: "main"}},
		{Type: sessionstore.EventModelChanged, SessionID: sid, AppID: appID, UserID: "u", Meta: &sessionstore.MetaPayload{Model: model, AgentID: "main", MaxContextTokens: 128000, MaxOutputTokens: 4000}},
	} {
		if _, err := bus.AppendDurable(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFollowAppModel_ASessionPinnedToAnOldModelRunsOnTheAppsModel(t *testing.T) {
	bus := newCompactorTestBus(t)
	d := &Daemon{appMgr: &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{"acme": followApp("acme", "kimi-k2.7-code", true)}}, sessionStore: bus, logger: discardLog()}
	setGatewayWindows(t, map[string]int{"kimi-k2.7-code": 262144, "kimi-k2.6": 256000})
	pinnedSession(t, bus, "s1", "acme", "kimi-k2.6")

	d.followAppModel(context.Background(), "u", "acme", "s1", "")
	d.ensureSessionModelWindow(context.Background(), "u", "acme", "s1", "")

	st, _ := bus.State("s1")
	snap := st.Snapshot()
	if snap.ModelOverrides["main"] != "" || snap.OutputTokenOverrides["main"] != 0 {
		t.Fatalf("the old model is gone, the session runs on the app's model: %v %v", snap.ModelOverrides, snap.OutputTokenOverrides)
	}
	if snap.EntryModelWindow != 262144 {
		t.Fatalf("the window is the app model's: %d", snap.EntryModelWindow)
	}
	seq := st.Snapshot().LastSeq
	d.followAppModel(context.Background(), "u", "acme", "s1", "")
	if st2, _ := bus.State("s1"); st2.Snapshot().LastSeq != seq {
		t.Fatal("once on the app's model, nothing more is written")
	}
}

func TestFollowAppModel_AppsWithoutTheSettingAreUntouched(t *testing.T) {
	bus := newCompactorTestBus(t)
	app := followApp("studio", "deepseek-v4-flash", false)
	noRuntime := followApp("bare", "deepseek-v4-flash", false)
	noRuntime.Definition.Runtime = nil
	d := &Daemon{appMgr: &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{"studio": app, "bare": noRuntime}}, sessionStore: bus, logger: discardLog()}
	setGatewayWindows(t, map[string]int{"deepseek-v4-flash": 262144, "gpt-x": 128000})
	pinnedSession(t, bus, "s2", "studio", "gpt-x")
	pinnedSession(t, bus, "s3", "bare", "gpt-x")
	before, _ := bus.State("s2")
	seq := before.Snapshot().LastSeq

	d.followAppModel(context.Background(), "u", "studio", "s2", "")
	d.followAppModel(context.Background(), "u", "bare", "s3", "")

	st, _ := bus.State("s2")
	if st.Snapshot().LastSeq != seq || st.Snapshot().ModelOverrides["main"] != "gpt-x" {
		t.Fatal("a model the user chose stays exactly as it was when the app does not ask to follow its model")
	}
	if st3, _ := bus.State("s3"); st3.Snapshot().ModelOverrides["main"] != "gpt-x" {
		t.Fatal("an app with no runtime block is untouched and never panics")
	}
}
