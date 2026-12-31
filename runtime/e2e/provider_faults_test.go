//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

const providerFaultToolApp = `tools:
  modules:
    filesystem: {}
  capabilities:
    default_policy: auto
`

// Exercise the public API against actual tided, observing current behavior
// rather than teaching the runtime how to handle the injected faults.
func TestProviderFaults_ConversationSurvives(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fault     providerFault
		afterTool bool
		withTool  bool
	}{
		{"500 after tool result", providerFault{Kind: providerHTTPError, Status: http.StatusInternalServerError}, true, true},
		{"503 after tool result", providerFault{Kind: providerHTTPError, Status: http.StatusServiceUnavailable}, true, true},
		{"429 with Retry-After", providerFault{Kind: providerHTTPError, Status: http.StatusTooManyRequests, RetryAfter: 60}, false, false},
		{"cut stream", providerFault{Kind: cutProviderStream}, false, false},
		{"malformed argument JSON", providerFault{Kind: malformedToolArguments}, false, true},
		{"stalled first token", providerFault{Kind: stalledFirstToken}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := startRuntime(t)
			agents := rt.agent("main", "worker", "")
			if tc.fault.Kind == stalledFirstToken {
				// Bound the genuine no-token stall with the brain's timeout,
				// not an artificial pause in the HTTP test client.
				agents = strings.Replace(agents, "model: mock,", "model: mock, timeout: 2,", 1)
			}
			body := ""
			if tc.withTool {
				rt.llm.setRules(writeRule("provider fault", "fixture effect"))
				body = providerFaultToolApp
			}
			rt.install("chat", agents, body)
			c := call{key: rt.key("chat"), user: "u1"}
			code, first := rt.do(c, "POST", "/v1/conversations", map[string]any{"agent": "chat", "message": "before fault", "wait": 20})
			id := str(first["id"])
			if code >= 300 || id == "" || str(first["status"]) != "completed" || str(first["reply"]) != "Echo: before fault" {
				t.Fatalf("initial conversation: %d %v", code, first)
			}
			seq := lastEventSeq(t, rt, c, id)
			rt.llm.setFaultPlan(nextModelFaults(1, func(call modelCall) bool {
				if !call.Stream {
					return false // title generation is not the turn under test
				}
				if tc.afterTool {
					return call.Role == "tool" && strings.Contains(call.Text, "note.txt")
				}
				return call.Role == "user" && call.Text == "provider fault"
			}, tc.fault))
			path := "/v1/conversations/" + id + "/messages"
			code, out := rt.do(c, "POST", path, map[string]any{"content": "provider fault", "client_message_id": "fault", "wait": 20})
			if code != http.StatusOK || str(out["conversation"]) != id {
				t.Fatalf("fault turn: %d %v", code, out)
			}
			if got := rt.llm.injectedFaults(); len(got) != 1 || got[0].Fault != tc.fault {
				t.Fatalf("fault was not injected exactly once: %+v", got)
			}

			events := readEvents(t, rt, c, id, seq)
			var retry, failure, ended, result, delta []event
			for _, ev := range events {
				switch ev.kind {
				case "turn.retry":
					retry = append(retry, ev)
				case "error":
					failure = append(failure, ev)
				case "turn.ended":
					ended = append(ended, ev)
				case "tool.result":
					result = append(result, ev)
				case "text.delta":
					delta = append(delta, ev)
				}
			}
			status, eventStatus := "completed", "done"
			if tc.fault.Kind == cutProviderStream {
				status, eventStatus = "failed", "errored"
			}
			if str(out["status"]) != status || len(ended) != 1 || str(ended[0].data["status"]) != eventStatus {
				t.Fatalf("turn did not end with %q: %v; events %+v", status, out, events)
			}
			switch tc.fault.Kind {
			case cutProviderStream:
				err, _ := out["error"].(map[string]any)
				if len(retry) != 0 || len(failure) != 1 || len(delta) < 2 ||
					str(err["code"]) != "network_error" || str(err["message"]) == "" ||
					str(failure[0].data["code"]) != "network_error" ||
					!strings.Contains(str(out["reply"]), "scripted partial reply") ||
					!strings.Contains(str(out["reply"]), `type="interrupted"`) {
					t.Fatalf("partial response must be visibly interrupted, not silently completed or retried: %v; events %+v", out, events)
				}
			case malformedToolArguments:
				calls := asList(out["tool_calls"])
				if len(retry) != 0 || len(failure) != 0 || len(result) != 1 ||
					len(calls) != 1 || str(calls[0]["status"]) != "errored" ||
					!strings.Contains(str(out["reply"]), "path must not be empty") {
					t.Fatalf("malformed argument becomes a visible tool error: %v; events %+v", out, events)
				}
				if file, found := written(rt.home, "note.txt"); found {
					t.Fatalf("malformed tool arguments unexpectedly wrote a file: %q", file)
				}
			default:
				if len(retry) != 1 || len(failure) != 0 || str(retry[0].data["message"]) == "" {
					t.Fatalf("a transient fault must expose a retry and complete: %v; events %+v", out, events)
				}
				if tc.afterTool {
					calls := asList(out["tool_calls"])
					if len(result) != 1 || len(calls) != 1 || str(calls[0]["status"]) != "completed" ||
						result[0].seq >= retry[0].seq || !strings.HasPrefix(str(out["reply"]), "Done:") {
						t.Fatalf("a provider failure after a tool result repeats no tool effect: %v; events %+v", out, events)
					}
					if file, found := written(rt.home, "note.txt"); !found || file != "fixture effect" {
						t.Fatalf("the tool result survives the retry: %q, found=%v", file, found)
					}
				} else if str(out["reply"]) != "Echo: provider fault" {
					t.Fatalf("retried answer lost: %v", out)
				}
				if tc.fault.Status == http.StatusTooManyRequests {
					// Current behavior uses the engine's one-second backoff
					// even though the provider requests 60s. The wait=20
					// response also establishes that it did not wait 60s.
					if str(retry[0].data["code"]) != "rate_limited" || retry[0].data["retry_in_ms"] != float64(1000) {
						t.Fatalf("current 429 retry semantics changed: %+v", retry[0])
					}
				}
			}

			// Verify both stored history and what reaches the model on the
			// next request; a fresh conversation would not satisfy this.
			code, next := rt.do(c, "POST", path, map[string]any{"content": "after fault", "client_message_id": "next", "wait": 20})
			if code != http.StatusOK || str(next["conversation"]) != id ||
				str(next["status"]) != "completed" || str(next["reply"]) != "Echo: after fault" {
				t.Fatalf("same conversation stopped answering: %d %v", code, next)
			}
			msgs := rt.messages(c, id)
			var users []string
			for _, msg := range msgs {
				if str(msg["role"]) == "user" {
					users = append(users, str(msg["content"]))
				}
			}
			if strings.Join(users, "|") != "before fault|provider fault|after fault" ||
				lastContent(msgs) != "Echo: after fault" ||
				!rt.llm.sawTogether("before fault", "provider fault", "after fault") {
				t.Fatalf("history did not survive: %v", msgs)
			}
			if _, now := rt.do(c, "GET", "/v1/conversations/"+id, nil); str(now["status"]) != "idle" {
				t.Fatalf("conversation remained active: %v", now)
			}
		})
	}
}
