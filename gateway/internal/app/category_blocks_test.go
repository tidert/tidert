package app

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRouting_ARefusedKeyStaysAsideForItsCategorysAuthBlock(t *testing.T) {
	refused, good := newUpstream(t), newUpstream(t)
	g := newGateway(t, nil)
	g.route(refused, "m1", "up-model")
	g.routeExtra(good, "m1", "up-model", 2)
	g.categorize("fake1openaicompat", map[string]any{"auth_block_s": 1})
	refused.reply = status(401, `{"error":{"message":"bad key","type":"invalid_request_error"}}`)
	good.reply = jsonReply("saved")

	if code, out := g.do("POST", "/v1/chat/completions", chatOf("hi")); code != 200 || refused.count() != 1 || good.count() != 1 {
		t.Fatalf("first call: %d %s, refused key called %d times, good %d", code, out, refused.count(), good.count())
	}
	if code, out := g.do("POST", "/v1/chat/completions", chatOf("hi")); code != 200 || refused.count() != 1 {
		t.Fatalf("while blocked: %d %s, refused key called %d times, want it set aside", code, out, refused.count())
	}
	time.Sleep(1200 * time.Millisecond)
	g.do("POST", "/v1/chat/completions", chatOf("hi"))
	if refused.count() != 2 {
		t.Fatalf("after its 1 s block the refused key was called %d times in all, want it tried again", refused.count())
	}
}

func TestCategories_BlockDurationsHaveDefaultsAndBounds(t *testing.T) {
	g := newGateway(t, nil)
	c := g.admin("POST", "/admin/credential-categories", map[string]any{"slug": "x", "name": "X"})
	if c["auth_block_s"] != float64(300) || c["out_of_credit_block_s"] != float64(3600) {
		t.Fatalf("defaults: %v %v", c["auth_block_s"], c["out_of_credit_block_s"])
	}
	for _, body := range []map[string]any{{"auth_block_s": 0}, {"out_of_credit_block_s": 604801}} {
		if code, out := g.do("PATCH", "/admin/credential-categories/x", body, g.adminAuth...); code != http.StatusBadRequest {
			t.Fatalf("%v: %d %s", body, code, out)
		}
	}
}

func TestRouting_ARefusedOrUnpaidKeyHandsTheCallToTheNextRoute(t *testing.T) {
	for _, code := range []int{401, 402, 403} {
		for _, stream := range []bool{false, true} {
			bad, good := newUpstream(t), newUpstream(t)
			g := newGateway(t, nil)
			g.route(bad, "m1", "up-model")
			g.routeExtra(good, "m1", "up-model", 2)
			bad.reply = status(code, `{"error":{"message":"no","type":"invalid_request_error"}}`)
			if stream {
				good.reply = sse(textChunk("c1", "saved"), finishChunk("c1", 3, 1))
			} else {
				good.reply = jsonReply("saved")
			}
			body := chatOf("hi")
			body["stream"] = stream
			got, out := g.do("POST", "/v1/chat/completions", body)
			if got != 200 || good.count() != 1 || !strings.Contains(string(out), "saved") {
				t.Errorf("provider %d (stream=%v): client got %d %s", code, stream, got, out)
			}
		}
	}
}
