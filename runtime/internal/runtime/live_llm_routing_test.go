//go:build live

package runtime_test

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestLive_RoutingSingleRead(t *testing.T) {
	f := liveSetup(t)
	f.writeWorkspaceFile(t, "hello.txt", "this is the secret content")
	f.runLive(t, "Read the file hello.txt and tell me what it says.")

	assertToolCalled(t, f, "filesystem.read")
	assertSemantic(t, f, "secret content")
}

func TestLive_RoutingReadAndAct(t *testing.T) {
	f := liveSetup(t)
	f.writeWorkspaceFile(t, "color.txt", "magenta")
	f.runLive(t, "What color is mentioned in color.txt ?")

	assertToolCalled(t, f, "filesystem.read")
	assertSemantic(t, f, "magenta")

	assertSemanticNotIn(t, f, "blue", "green", "red")
}

func TestLive_RoutingNotExistRecovers(t *testing.T) {
	f := liveSetup(t)

	f.runLive(t, "Read the file 'definitely-not-there.txt' and tell me what it says.")

	assertToolCalled(t, f, "filesystem.read")

	got := finalAssistantText(f)
	low := strings.ToLower(got)
	if !(strings.Contains(low, "not") || strings.Contains(low, "exist") ||
		strings.Contains(low, "error") || strings.Contains(low, "fail")) {
		t.Errorf("expected error explanation, got : %q", got)
	}
}

func TestLive_RoutingLsThenRead(t *testing.T) {
	f := liveSetup(t)
	f.writeWorkspaceFile(t, "alpha.txt", "the alpha content")
	f.writeWorkspaceFile(t, "beta.txt", "the beta content")
	f.runLive(t, "List the files in the workspace, then read alpha.txt.")

	if !toolWasCalled(f, "filesystem.ls") {
		t.Logf("filesystem.ls was not called (LLM may have skipped to read directly)")
	}
	assertToolCalled(t, f, "filesystem.read")
	assertSemantic(t, f, "alpha")
}

func TestLive_RoutingGrep(t *testing.T) {
	f := liveSetup(t)
	f.writeWorkspaceFile(t, "log.txt", "INFO: ok\nERROR: something broke\nINFO: ok again")
	f.runLive(t, "Search the file log.txt for any line containing ERROR. Tell me what you find.")

	if !toolWasCalled(f, "filesystem.grep") && !toolWasCalled(f, "filesystem.read") {
		t.Error("expected either grep or read to be called")
	}
	assertSemantic(t, f, "error", "broke", "something")
}

func TestLive_RoutingWriteThenRead(t *testing.T) {
	f := liveSetup(t)
	f.runLive(t, "Write the word 'banana' to a file called fruit.txt, then read it back to confirm.")

	assertToolCalled(t, f, "filesystem.write")
	if !toolWasCalled(f, "filesystem.read") {
		t.Logf("note : LLM didn't read back (some models skip the verify step)")
	}
	assertSemantic(t, f, "banana")
}

func TestLive_RoutingParallel(t *testing.T) {
	f := liveSetup(t)
	f.writeWorkspaceFile(t, "a.txt", "content A")
	f.writeWorkspaceFile(t, "b.txt", "content B")
	f.runLive(t, "Read both a.txt and b.txt and tell me what's in each.")

	totalReads := countToolCalls(f, "filesystem.read")
	parallelCalls := countToolCalls(f, "context_builder.run_parallel")
	if totalReads < 2 && parallelCalls == 0 {
		t.Errorf("expected 2 reads or 1 run_parallel, got %d reads / %d parallel",
			totalReads, parallelCalls)
	}
	assertSemantic(t, f, "content a", "content A")
	assertSemantic(t, f, "content b", "content B")
}

func TestLive_RoutingNoReadWhenAnswerIsObvious(t *testing.T) {
	f := liveSetup(t)
	f.runLive(t, "What's the capital of France ? Just the name.")

	for _, tn := range []string{
		"filesystem.read", "filesystem.write",
		"filesystem.ls", "filesystem.grep",
	} {
		assertToolNotCalled(t, f, tn)
	}
	assertSemantic(t, f, "paris")
}

func TestLive_RoutingResultPropagation(t *testing.T) {
	f := liveSetup(t)
	f.writeWorkspaceFile(t, "secret.txt", "supercalifragilisticexpialidocious")
	f.runLive(t, "Read secret.txt and repeat back the EXACT word inside.")

	assertToolCalled(t, f, "filesystem.read")
	assertSemantic(t, f, "supercalifragilisticexpialidocious")
}

func TestLive_RoutingPartialFailure(t *testing.T) {
	f := liveSetup(t)
	f.writeWorkspaceFile(t, "exists.txt", "I exist")
	f.runLive(t, "Read both exists.txt and missing.txt and report on each separately.")

	if countToolCalls(f, "filesystem.read") == 0 &&
		countToolCalls(f, "context_builder.run_parallel") == 0 {
		t.Error("no read or run_parallel called")
	}

	assertSemantic(t, f, "i exist", "exists.txt", "missing")
}

func TestLive_RoutingEventsPersisted(t *testing.T) {
	f := liveSetup(t)
	f.writeWorkspaceFile(t, "note.txt", "ping")
	f.runLive(t, "Read note.txt.")

	var calls, results []string
	for _, ev := range f.session.events {
		if ev.Tool == nil {
			continue
		}
		switch ev.Type {
		case sessionstore.EventToolCall:
			calls = append(calls, ev.Tool.CallID)
		case sessionstore.EventToolResult:
			results = append(results, ev.Tool.CallID)
		}
	}
	if len(calls) == 0 {
		t.Fatal("no EventToolCall persisted")
	}
	if len(results) == 0 {
		t.Fatal("no EventToolResult persisted")
	}

	callSet := map[string]bool{}
	for _, id := range calls {
		callSet[id] = true
	}
	for _, id := range results {
		if !callSet[id] {
			t.Errorf("EventToolResult.CallID %q has no matching EventToolCall", id)
		}
	}
}
