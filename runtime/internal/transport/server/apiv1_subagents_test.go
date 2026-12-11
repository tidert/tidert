package server

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/application/subagent"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
	"github.com/tidert/tidert/runtime/pkg/harness"
)

type v1RunFixture struct {
	x     *v1Harness
	owner map[string]string
	other map[string]string
	root  string
	run   string
	child string
}

func newV1RunFixture(t *testing.T) *v1RunFixture {
	t.Helper()
	x := newV1Harness(t)
	id, sk, _ := x.project(t, `{"enabled":true}`)
	x.d.gdb.Model(&models.PublicProject{}).Where("id = ?", id).Update("agents", `["support"]`)
	for _, u := range []models.PublicEndUser{{ID: "u-ada", ProjectID: id, ExternalID: "ada", Kind: "token"}, {ID: "u-bob", ProjectID: id, ExternalID: "bob", Kind: "token"}} {
		if err := x.d.gdb.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	x.d.sessionStore = newCompactorTestBus(t)
	f := &v1RunFixture{
		x:     x,
		owner: map[string]string{"Authorization": "Bearer " + sk, v1UserHeader: "ada"},
		other: map[string]string{"Authorization": "Bearer " + sk, v1UserHeader: "bob"},
		root:  "conv-root-0001",
		run:   "writer#3fa9c1d2e4",
	}
	f.child = f.root + sessionstore.SubAgentSep + f.run
	add := func(ev sessionstore.Event) {
		t.Helper()
		ev.AppID = "support"
		if _, err := x.d.sessionStore.AppendDurable(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	add(sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: f.root, UserID: "eu_u-ada"})
	add(sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: f.root, Message: &sessionstore.MessagePayload{Role: "user", Content: "Answer the three promoters"}})
	add(sessionstore.Event{Type: sessionstore.EventAgentSpawn, SessionID: f.root, Agent: &sessionstore.AgentPayload{RunID: f.run, Kind: "writer", ChildSessionID: f.child, Status: "running", Task: "Draft the reply to Lena"}})
	add(sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: f.child, UserID: "eu_u-ada"})
	add(sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: f.child, Message: &sessionstore.MessagePayload{Role: "user", Content: "Draft the reply to Lena"}})
	add(sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: f.child, Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Draft ready: Hi Lena, …"}})
	add(sessionstore.Event{Type: sessionstore.EventAgentResult, SessionID: f.root, Agent: &sessionstore.AgentPayload{RunID: f.run, Kind: "writer", ChildSessionID: f.child, Status: "completed", ResultSummary: "Draft ready: Hi Lena, …", DurationMs: 4200, TokensIn: 1800, TokensOut: 240, ToolCalls: 2}})
	return f
}

func TestV1Subagents_ARunIsAConversationItsOwnerCanOpen(t *testing.T) {
	f := newV1RunFixture(t)

	rec, out := f.x.do(t, "GET", "/v1/conversations/"+f.root+"/agents", f.owner, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list the runs: %d %v", rec.Code, out)
	}
	data, _ := out["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("one run expected: %v", out)
	}
	run := data[0].(map[string]any)
	id, _ := run["conversation"].(string)
	if id == "" || id == f.child || run["agent"] != "writer" || run["status"] != "completed" || run["task"] != "Draft the reply to Lena" || run["result"] != "Draft ready: Hi Lena, …" {
		t.Fatalf("the run as listed: %v", run)
	}
	if usage, _ := run["usage"].(map[string]any); usage["input_tokens"] != float64(1800) || usage["output_tokens"] != float64(240) {
		t.Fatalf("the run's usage: %v", run)
	}

	rec, out = f.x.do(t, "GET", "/v1/conversations/"+id, f.owner, "")
	if rec.Code != http.StatusOK || out["id"] != id || out["parent"] != f.root || out["status"] != "completed" {
		t.Fatalf("the run opened as a conversation: %d %v", rec.Code, out)
	}
	if r, _ := out["run"].(map[string]any); r["id"] != f.run || r["agent"] != "writer" {
		t.Fatalf("the run's own fields: %v", out)
	}
	rec, out = f.x.do(t, "GET", "/v1/conversations/"+id+"/messages", f.owner, "")
	msgs, _ := out["data"].([]any)
	if rec.Code != http.StatusOK || len(msgs) != 2 || msgs[1].(map[string]any)["content"] != "Draft ready: Hi Lena, …" {
		t.Fatalf("the run's messages: %d %v", rec.Code, out)
	}
}

func TestV1Subagents_ARunIsInvisibleToEveryoneElse(t *testing.T) {
	f := newV1RunFixture(t)
	_, out := f.x.do(t, "GET", "/v1/conversations/"+f.root+"/agents", f.owner, "")
	id := out["data"].([]any)[0].(map[string]any)["conversation"].(string)

	for _, path := range []string{"/v1/conversations/" + id, "/v1/conversations/" + id + "/messages", "/v1/conversations/" + f.root + "/agents"} {
		if rec, out := f.x.do(t, "GET", path, f.other, ""); rec.Code != http.StatusNotFound || errCodeOf(out) != "conversation_not_found" {
			t.Fatalf("another user reached %s: %d %v", path, rec.Code, out)
		}
	}
	forged := []string{
		v1SubPrefix + base64.RawURLEncoding.EncodeToString([]byte(f.root)),
		v1SubPrefix + base64.RawURLEncoding.EncodeToString([]byte("conv-root-9999"+sessionstore.SubAgentSep+f.run)),
		v1SubPrefix + base64.RawURLEncoding.EncodeToString([]byte("../x"+sessionstore.SubAgentSep+f.run)),
		v1SubPrefix + "not base64!",
		f.child,
	}
	for _, id := range forged {
		if rec, out := f.x.do(t, "GET", "/v1/conversations/"+url.PathEscape(id), f.owner, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("a forged id %q was accepted: %d %v", id, rec.Code, out)
		}
	}
}

func TestV1Subagents_ARunTakesNoMessageAndIsDeletedWithItsParent(t *testing.T) {
	f := newV1RunFixture(t)
	_, out := f.x.do(t, "GET", "/v1/conversations/"+f.root+"/agents", f.owner, "")
	id := out["data"].([]any)[0].(map[string]any)["conversation"].(string)

	if rec, out := f.x.do(t, "POST", "/v1/conversations/"+id+"/messages", f.owner, `{"content":"hello"}`); rec.Code != http.StatusConflict || errCodeOf(out) != "subagent_conversation" {
		t.Fatalf("a message to a run: %d %v", rec.Code, out)
	}
	if rec, out := f.x.do(t, "DELETE", "/v1/conversations/"+id, f.owner, ""); rec.Code != http.StatusConflict || errCodeOf(out) != "subagent_conversation" {
		t.Fatalf("deleting a run: %d %v", rec.Code, out)
	}
}

func TestV1Subagents_TheParentStreamTellsWhenARunStartsAndEnds(t *testing.T) {
	child := "conv-root-0001" + sessionstore.SubAgentSep + "writer#3fa9c1d2e4"
	kind, data, ok := v1PublicEvent(sessionstore.Event{Type: sessionstore.EventAgentSpawn, SessionID: "conv-root-0001",
		Agent: &sessionstore.AgentPayload{RunID: "writer#3fa9c1d2e4", Kind: "writer", ChildSessionID: child, Status: "running", Task: "Draft the reply to Lena"}})
	if !ok || kind != "agent.started" || data["conversation"] != v1PublicID(child) || data["run"] != "writer#3fa9c1d2e4" || data["agent"] != "writer" || data["task"] != "Draft the reply to Lena" {
		t.Fatalf("agent.started: %v %v %v", ok, kind, data)
	}
	kind, data, ok = v1PublicEvent(sessionstore.Event{Type: sessionstore.EventAgentResult, SessionID: "conv-root-0001",
		Agent: &sessionstore.AgentPayload{RunID: "writer#3fa9c1d2e4", Kind: "writer", ChildSessionID: child, Status: "errored", Error: "model unavailable", DurationMs: 900, TokensIn: 10, TokensOut: 2}})
	if !ok || kind != "agent.ended" || data["status"] != "failed" || data["error"] != "model unavailable" || data["duration_ms"] != int64(900) {
		t.Fatalf("agent.ended: %v %v %v", ok, kind, data)
	}
	if usage, _ := data["usage"].(map[string]any); usage["input_tokens"] != int64(10) || usage["output_tokens"] != int64(2) {
		t.Fatalf("agent.ended usage: %v", data)
	}
	kind, data, ok = v1PublicEvent(sessionstore.Event{Type: sessionstore.EventAgentProgress, SessionID: "conv-root-0001",
		Agent: &sessionstore.AgentPayload{RunID: "writer#3fa9c1d2e4", Kind: "writer", Status: "running", CurrentTool: "mail.create_draft", ToolCalls: 3}})
	if !ok || kind != "agent.progress" || data["current_tool"] != "mail.create_draft" || data["tool_calls"] != int64(3) {
		t.Fatalf("agent.progress: %v %v %v", ok, kind, data)
	}
}

type v1WritingRunner struct {
	bus     *sessionstore.Bus
	started chan struct{}
}

func (r *v1WritingRunner) RunSubAgent(ctx context.Context, spec harness.SubAgentSpec) (harness.AgentResult, error) {
	child := spec.ParentSession + sessionstore.SubAgentSep + spec.RunID
	for _, ev := range []sessionstore.Event{
		{Type: sessionstore.EventSessionStarted},
		{Type: sessionstore.EventUserMessage, Message: &sessionstore.MessagePayload{Role: "user", Content: spec.Task}},
		{Type: sessionstore.EventAssistantMessage, Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Reading Lena's thread"}},
	} {
		ev.SessionID, ev.AppID, ev.UserID = child, spec.AppID, spec.UserID
		if _, err := r.bus.AppendDurable(ctx, ev); err != nil {
			return harness.AgentResult{}, err
		}
	}
	close(r.started)
	<-ctx.Done()
	return harness.AgentResult{RunID: spec.RunID, Status: "cancelled"}, ctx.Err()
}

func TestV1Subagents_AUserOpensALiveRunAndStopsIt(t *testing.T) {
	f := newV1RunFixture(t)
	bus := f.x.d.sessionStore
	runner := &v1WritingRunner{bus: bus, started: make(chan struct{})}
	mgr := subagent.New(nil)
	mgr.AttachRunner(runner)
	mgr.AttachSink(bus)
	f.x.d.agents = mgr

	run, err := mgr.Spawn(context.Background(), subagent.SpawnRequest{AppID: "support", RootSession: f.root, UserID: "eu_u-ada", AgentID: "writer", Task: "Draft the reply to Marc"})
	if err != nil {
		t.Fatal(err)
	}
	<-runner.started
	child := v1PublicID(f.root + sessionstore.SubAgentSep + run)

	rec, out := f.x.do(t, "GET", "/v1/conversations/"+f.root+"/agents", f.owner, "")
	data, _ := out["data"].([]any)
	if rec.Code != http.StatusOK || len(data) != 2 {
		t.Fatalf("both runs listed: %d %v", rec.Code, out)
	}
	live := data[1].(map[string]any)
	if live["conversation"] != child || live["status"] != "running" || live["task"] != "Draft the reply to Marc" {
		t.Fatalf("the live run: %v", live)
	}
	rec, out = f.x.do(t, "GET", "/v1/conversations/"+child, f.owner, "")
	if rec.Code != http.StatusOK || out["status"] != "running" {
		t.Fatalf("the live run as a conversation: %d %v", rec.Code, out)
	}
	if rec, out := f.x.do(t, "POST", "/v1/conversations/"+child+"/cancel", f.other, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("another user stopped the run: %d %v", rec.Code, out)
	}
	rec, out = f.x.do(t, "POST", "/v1/conversations/"+child+"/cancel", f.owner, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stop the run: %d %v", rec.Code, out)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, out = f.x.do(t, "GET", "/v1/conversations/"+child, f.owner, "")
		if out["status"] == "cancelled" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never stopped: %v", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, out = f.x.do(t, "GET", "/v1/conversations/"+f.root+"/agents", f.owner, "")
	if ended := out["data"].([]any)[1].(map[string]any); ended["status"] != "cancelled" || ended["error"] == nil {
		t.Fatalf("the stopped run as listed: %v", ended)
	}
}
