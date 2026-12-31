//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

type faultKind uint8

const (
	noProviderFault faultKind = iota
	providerHTTPError
	cutProviderStream
	malformedToolArguments
	stalledFirstToken
)

type providerFault struct {
	Kind       faultKind
	Status     int
	RetryAfter int // seconds, sent as Retry-After for an HTTP error when positive
}

type modelCall struct {
	Number int
	Role   string
	Text   string
	Stream bool
}

type injectedFault struct {
	Call  modelCall
	Fault providerFault
}

// nextModelFaults creates a bounded schedule for matching calls. The model
// invokes it under its lock, so even concurrent calls consume it in order.
func nextModelFaults(n int, match func(modelCall) bool, fault providerFault) func(modelCall) providerFault {
	return func(call modelCall) providerFault {
		if n > 0 && match(call) {
			n--
			return fault
		}
		return providerFault{}
	}
}

// serveProviderFault handles faults that replace a completion entirely.
// Invalid tool arguments are written by writeCompletionArgs so the normal
// tool selection rules still apply.
func serveProviderFault(w http.ResponseWriter, r *http.Request, stream bool, fault providerFault) bool {
	switch fault.Kind {
	case providerHTTPError:
		w.Header().Set("Content-Type", "application/json")
		if fault.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(fault.RetryAfter))
		}
		kind := "server_error"
		if fault.Status == http.StatusTooManyRequests {
			kind = "rate_limit_error"
		}
		w.WriteHeader(fault.Status)
		writeJSONBody(w, map[string]any{"error": map[string]any{"message": fmt.Sprintf("scripted provider error %d", fault.Status), "type": kind}})
		return true
	case cutProviderStream:
		// A truncated HTTP body, rather than a clean EOF or a [DONE] frame,
		// exercises how the client handles a connection cut after valid deltas.
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "100000")
		for _, text := range []string{"scripted ", "partial", " reply"} {
			b, _ := json.Marshal(map[string]any{
				"id": "chatcmpl-cut", "object": "chat.completion.chunk",
				"choices": []any{map[string]any{
					"index": 0, "delta": map[string]any{"role": "assistant", "content": text},
					"finish_reason": nil,
				}},
			})
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				break
			}
			w.(http.Flusher).Flush()
		}
		return true
	case stalledFirstToken:
		// The test's timeout or cancellation must close this request. Send
		// headers but no chunks, and avoid a sleeping/leaked server goroutine.
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
		return true
	}
	return false
}

func TestModel_FaultScheduleAndWireResponse(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fault providerFault
	}{
		{"500", providerFault{Kind: providerHTTPError, Status: http.StatusInternalServerError}},
		{"503", providerFault{Kind: providerHTTPError, Status: http.StatusServiceUnavailable}},
		{"429", providerFault{Kind: providerHTTPError, Status: http.StatusTooManyRequests, RetryAfter: 2}},
		{"cut stream", providerFault{Kind: cutProviderStream}},
		{"malformed arguments", providerFault{Kind: malformedToolArguments}},
		{"stalled first token", providerFault{Kind: stalledFirstToken}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newModel()
			t.Cleanup(m.srv.Close)
			m.setRules(rule{When: "write", Tool: "write", Args: func(string) map[string]any {
				return map[string]any{"path": "note.txt", "content": "hello"}
			}})
			m.setFaultPlan(nextModelFaults(1, func(c modelCall) bool { return c.Stream && c.Role == "user" && c.Text == "write" }, tc.fault))
			// Provider discovery and unrelated chat requests must not consume the fault.
			resp, err := http.Get(m.url() + "/models")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			request := func(text string) (*http.Response, string, error) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				data, _ := json.Marshal(map[string]any{
					"stream":   true,
					"messages": []any{map[string]any{"role": "user", "content": text}},
					"tools":    []any{map[string]any{"function": map[string]any{"name": "write"}}},
				})
				req, err := http.NewRequestWithContext(ctx, "POST", m.url()+"/chat/completions", strings.NewReader(string(data)))
				if err != nil {
					t.Fatal(err)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					return nil, "", err
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				return resp, string(body), err
			}
			if _, body, err := request("unrelated"); err != nil || !strings.Contains(body, "Echo: unrelated") {
				t.Fatalf("unrelated call before fault: %q, %v", body, err)
			}
			resp, body, err := request("write")
			switch tc.fault.Kind {
			case providerHTTPError:
				if err != nil || resp == nil || resp.StatusCode != tc.fault.Status || !strings.Contains(body, "scripted provider error") {
					t.Fatalf("HTTP fault: response=%v body=%q err=%v", resp, body, err)
				}
				if tc.fault.RetryAfter > 0 && resp.Header.Get("Retry-After") != strconv.Itoa(tc.fault.RetryAfter) {
					t.Fatalf("Retry-After: %v", resp.Header)
				}
			case cutProviderStream:
				if err == nil || resp == nil || !strings.Contains(body, "scripted ") || !strings.Contains(body, "partial") || strings.Contains(body, "[DONE]") {
					t.Fatalf("stream did not cut after chunks: %q, %v", body, err)
				}
			case malformedToolArguments:
				if err != nil || !strings.Contains(body, `"arguments":"{invalid-json"`) || !strings.Contains(body, `"finish_reason":"tool_calls"`) {
					t.Fatalf("malformed argument stream: %q, %v", body, err)
				}
			case stalledFirstToken:
				if err == nil || resp == nil || body != "" {
					t.Fatalf("stall must send headers but no data before cancellation: response=%v body=%q err=%v", resp, body, err)
				}
			}
			if _, body, err := request("write"); err != nil || !strings.Contains(body, "[DONE]") || strings.Contains(body, "invalid-json") {
				t.Fatalf("one-shot fault did not clear: %q, %v", body, err)
			}
			faults := m.injectedFaults()
			if len(faults) != 1 || faults[0].Call.Number != 2 || faults[0].Fault != tc.fault {
				t.Fatalf("wrong fault recorded: %+v", faults)
			}
		})
	}
}

func TestModel_FaultScheduleSelection(t *testing.T) {
	fault := providerFault{Kind: providerHTTPError, Status: http.StatusServiceUnavailable}
	plan := nextModelFaults(2, func(c modelCall) bool { return c.Role == "user" && c.Text == "this turn" }, fault)
	for i, text := range []string{"another turn", "this turn", "background", "this turn", "this turn"} {
		want := providerFault{}
		if i == 1 || i == 3 {
			want = fault
		}
		if got := plan(modelCall{Number: i + 1, Role: "user", Text: text}); got != want {
			t.Errorf("call %d: got %+v want %+v", i+1, got, want)
		}
	}
}
