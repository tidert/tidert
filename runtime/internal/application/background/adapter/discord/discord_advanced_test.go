package discord

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
)

func reassemble(chunks []string) string {
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString(c)
	}
	return b.String()
}

func stripSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' {
			return -1
		}
		return r
	}, s)
}

func TestChunkTextBoundaries(t *testing.T) {
	const max = 2000
	cases := []struct {
		name      string
		in        string
		wantNil   bool
		minChunks int
	}{
		{name: "empty", in: "", wantNil: true},
		{name: "whitespace only", in: "   \n\t \n  ", wantNil: true},
		{name: "single char", in: "x", minChunks: 1},
		{name: "exactly at limit", in: strings.Repeat("a", max), minChunks: 1},
		{name: "one over limit", in: strings.Repeat("a", max+1), minChunks: 2},
		{name: "far over, multi-chunk", in: strings.Repeat("word ", 4000), minChunks: 2},
		{name: "no break points (one giant token)", in: strings.Repeat("a", max*3+7), minChunks: 4},
		{name: "newline-only separators", in: strings.Repeat("line\n", 800), minChunks: 2},
		{name: "trailing whitespace then content", in: "   " + strings.Repeat("z", max+50), minChunks: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chunks := chunkText(tc.in, max)
			if tc.wantNil {
				if len(chunks) != 0 {
					t.Fatalf("want no chunks, got %d: %q", len(chunks), chunks)
				}
				return
			}
			if len(chunks) == 0 {
				t.Fatalf("non-empty input produced zero chunks")
			}
			if tc.minChunks > 0 && len(chunks) < tc.minChunks {
				t.Fatalf("want >= %d chunks, got %d", tc.minChunks, len(chunks))
			}
			for i, c := range chunks {
				if c == "" {
					t.Fatalf("chunk %d is empty", i)
				}
				if n := utf8.RuneCountInString(c); n > max {
					t.Fatalf("chunk %d has %d runes (> %d limit)", i, n, max)
				}
				if !utf8.ValidString(c) {
					t.Fatalf("chunk %d is not valid UTF-8 (a rune was split): %q", i, c)
				}
			}
			if got, want := stripSpace(reassemble(chunks)), stripSpace(tc.in); got != want {
				t.Fatalf("content lost: reassembled %d runes, original had %d",
					utf8.RuneCountInString(got), utf8.RuneCountInString(want))
			}
		})
	}
}

func TestChunkTextMultibyte(t *testing.T) {
	const max = 100

	in := strings.Repeat("🚀", max*3+13)
	chunks := chunkText(in, max)
	if len(chunks) < 4 {
		t.Fatalf("want >= 4 chunks for %d runes at max %d, got %d", max*3+13, max, len(chunks))
	}
	sawWideByteChunk := false
	for i, c := range chunks {
		n := utf8.RuneCountInString(c)
		if n == 0 || n > max {
			t.Fatalf("chunk %d has %d runes (must be 1..%d)", i, n, max)
		}
		if !utf8.ValidString(c) {
			t.Fatalf("chunk %d split a multibyte rune: %q", i, c)
		}
		if len(c) > max {
			sawWideByteChunk = true
		}
	}
	if !sawWideByteChunk {
		t.Fatal("expected at least one chunk whose byte length exceeds the rune limit")
	}
	if got, want := utf8.RuneCountInString(reassemble(chunks)), utf8.RuneCountInString(in); got != want {
		t.Fatalf("rune count changed: reassembled %d, original %d", got, want)
	}
}

func TestChunkTextMixedScript(t *testing.T) {
	const max = 50
	unit := "café 日本語 🚀 naïve résumé "
	in := strings.Repeat(unit, 60)
	chunks := chunkText(in, max)
	if len(chunks) < 2 {
		t.Fatalf("want multiple chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if n := utf8.RuneCountInString(c); n == 0 || n > max {
			t.Fatalf("chunk %d has %d runes (must be 1..%d)", i, n, max)
		}
		if !utf8.ValidString(c) {
			t.Fatalf("chunk %d is invalid UTF-8: %q", i, c)
		}
	}
	if got, want := stripSpace(reassemble(chunks)), stripSpace(in); got != want {
		t.Fatalf("content lost in mixed-script chunking")
	}
}

func TestChunkTextDefaultMax(t *testing.T) {
	for _, bad := range []int{0, -1, -2000} {
		chunks := chunkText(strings.Repeat("a", maxMessageChars+500), bad)
		if len(chunks) < 2 {
			t.Fatalf("max=%d: expected fallback to default chunking, got %d chunk(s)", bad, len(chunks))
		}
		for i, c := range chunks {
			if n := utf8.RuneCountInString(c); n > maxMessageChars {
				t.Fatalf("max=%d chunk %d has %d runes (> default %d)", bad, i, n, maxMessageChars)
			}
		}
	}
}

func sendHarness(t *testing.T, status int) (*Adapter, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/messages") {
			atomic.AddInt32(&hits, 1)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"boom","code":50035}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	a := New([]Provider{{Name: "dc", Token: "supersecret", APIBase: srv.URL}}, nil)
	return a, &hits
}

func TestSendHTTPErrorsSurface(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		a, hits := sendHarness(t, status)
		ref := map[string]any{"provider": "dc", "channel_id": "c1"}
		err := a.Send(context.Background(), ref, "hello")
		if err == nil {
			t.Fatalf("status %d: expected an error from Send", status)
		}
		if atomic.LoadInt32(hits) != 1 {
			t.Fatalf("status %d: expected exactly 1 POST, got %d", status, atomic.LoadInt32(hits))
		}
	}
}

func TestSendStopsAtFirstFailure(t *testing.T) {
	a, hits := sendHarness(t, http.StatusInternalServerError)
	ref := map[string]any{"provider": "dc", "channel_id": "c1"}

	err := a.Send(context.Background(), ref, strings.Repeat("a", maxMessageChars*3))
	if err == nil {
		t.Fatal("expected an error")
	}
	if n := atomic.LoadInt32(hits); n != 1 {
		t.Fatalf("expected send to stop after the first failure (1 POST), got %d", n)
	}
}

func TestSendUnknownProviderAndChannel(t *testing.T) {
	a := New([]Provider{{Name: "dc", Token: "x", APIBase: "http://127.0.0.1:0"}}, nil)
	cases := []struct {
		name string
		ref  map[string]any
	}{
		{"unknown provider", map[string]any{"provider": "nope", "channel_id": "c1"}},
		{"missing provider", map[string]any{"channel_id": "c1"}},
		{"missing channel", map[string]any{"provider": "dc"}},
		{"empty channel", map[string]any{"provider": "dc", "channel_id": ""}},
		{"nil ref", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := a.Send(context.Background(), tc.ref, "hi"); err == nil {
				t.Fatalf("expected an error for %s", tc.name)
			}
		})
	}
}

func TestSendNetworkErrorRedactsToken(t *testing.T) {

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	a := New([]Provider{{Name: "dc", Token: "TOPSECRET-abc123", APIBase: url}}, nil)
	err := a.Send(context.Background(), map[string]any{"provider": "dc", "channel_id": "c1"}, "hi")
	if err == nil {
		t.Skip("transport unexpectedly succeeded against a closed server")
	}
	if strings.Contains(err.Error(), "TOPSECRET-abc123") {
		t.Fatalf("token leaked into error: %v", err)
	}
}

func interactionHarness(t *testing.T) (*Adapter, Provider) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<16))
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	a := New([]Provider{{Name: "dc", Token: "x", APIBase: srv.URL}}, nil)
	return a, a.byName["dc"]
}

func TestOnInteractionMalformed(t *testing.T) {
	a, p := interactionHarness(t)

	live := &pendingPrompt{
		options: []adapter.PromptOption{{ID: "grant", Label: "OK"}},
		result:  make(chan promptHit, 1),
	}
	a.pmu.Lock()
	a.prompts["livenonce"] = live
	a.pmu.Unlock()

	bad := []string{
		`not json at all`,
		`{}`,
		`{"type":3,"data":{"custom_id":""}}`,
		`{"type":3,"data":{"custom_id":"justonepart"}}`,

		`{"type":3,"data":{"custom_id":"b:livenonce:0"}}`,

		`{"type":3,"data":{"custom_id":"a:unknownnonce:0"}}`,

		`{"type":3,"data":{"custom_id":"a:livenonce:notanumber"}}`,

		`{"type":3,"data":{"custom_id":"a:livenonce:"}}`,

		`{"type":3,"data":{"custom_id":"a:livenonce:99999"}}`,

		`{"type":5,"data":{"custom_id":"x:livenonce"}}`,
		`{"type":5,"data":{"custom_id":"m:unknownnonce","components":[]}}`,

		`{"type":99,"data":{"custom_id":"a:livenonce:0"}}`,

		`{"type":3,"data":{"custom_id":"a::0"}}`,
	}
	for _, raw := range bad {

		a.onInteraction(context.Background(), p, json.RawMessage(raw))
	}

	select {
	case hit := <-live.result:
		if hit.optionIdx != 99999 {
			t.Fatalf("unexpected hit delivered to live prompt: %+v", hit)
		}
	default:

	}
}

func TestOnInteractionOutOfRangeIndexSafe(t *testing.T) {
	a, p, getNonce, _ := promptHarness(t)
	req := adapter.PromptRequest{
		ReplyRef: map[string]any{"provider": "dc", "channel_id": "c1"},
		Title:    "Pick",
		Options:  []adapter.PromptOption{{ID: "only", Label: "Only"}},
	}
	type result struct {
		r adapter.PromptResponse
		e error
	}
	ch := make(chan result, 1)
	go func() {
		r, e := a.Prompt(context.Background(), req)
		ch <- result{r, e}
	}()

	nonce := getNonce()
	if nonce == "" {
		t.Fatal("prompt was never posted")
	}

	a.onInteraction(context.Background(), p, json.RawMessage(`{"id":"i1","token":"t","type":3,"data":{"custom_id":"a:`+nonce+`:5"},"member":{"user":{"id":"u9"}}}`))

	select {
	case got := <-ch:
		if got.e != nil {
			t.Fatalf("unexpected error: %v", got.e)
		}
		if got.r.OptionID != "" {
			t.Fatalf("out-of-range index must not resolve to an option, got %+v", got.r)
		}
		if got.r.UserID != "u9" {
			t.Fatalf("expected user id carried through, got %+v", got.r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not resolve")
	}
}

func TestOnInteractionUserIDFromUserField(t *testing.T) {
	a, p, getNonce, _ := promptHarness(t)
	req := adapter.PromptRequest{
		ReplyRef: map[string]any{"provider": "dc", "channel_id": "c1"},
		Title:    "Pick",
		Options:  []adapter.PromptOption{{ID: "grant", Label: "OK"}},
	}
	ch := make(chan adapter.PromptResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		r, e := a.Prompt(context.Background(), req)
		ch <- r
		errCh <- e
	}()
	nonce := getNonce()
	if nonce == "" {
		t.Fatal("prompt was never posted")
	}

	a.onInteraction(context.Background(), p, json.RawMessage(`{"id":"i1","token":"t","type":3,"data":{"custom_id":"a:`+nonce+`:0"},"user":{"id":"dmuser"}}`))
	select {
	case r := <-ch:
		if err := <-errCh; err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.OptionID != "grant" || r.UserID != "dmuser" {
			t.Fatalf("DM user not attributed: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not resolve")
	}
}

func TestTakeHitConcurrentFirstWins(t *testing.T) {
	a, _ := interactionHarness(t)
	pp := &pendingPrompt{result: make(chan promptHit, 1)}
	a.pmu.Lock()
	a.prompts["n"] = pp
	a.pmu.Unlock()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			a.takeHit("n", promptHit{optionIdx: idx})
		}(i)
	}
	wg.Wait()

	got := 0
	for {
		select {
		case <-pp.result:
			got++
			continue
		default:
		}
		break
	}
	if got != 1 {
		t.Fatalf("expected exactly one delivered hit, got %d", got)
	}
}

func TestParseCustomID(t *testing.T) {
	cases := []struct {
		in, prefix       string
		wantNonce, wantR string
		wantOK           bool
	}{
		{"a:abc:0", "a", "abc", "0", true},
		{"a:abc:t", "a", "abc", "t", true},

		{"m:abc", "m", "abc", "", true},

		{"a:abc:1:2", "a", "abc", "1:2", true},

		{"a:abc", "m", "", "", false},

		{"abc", "a", "", "", false},

		{"", "a", "", "", false},

		{"a:", "a", "", "", true},

		{":abc:0", "a", "", "", false},
	}
	for _, tc := range cases {
		nonce, rest, ok := parseCustomID(tc.in, tc.prefix)
		if ok != tc.wantOK || nonce != tc.wantNonce || rest != tc.wantR {
			t.Fatalf("parseCustomID(%q,%q) = (%q,%q,%v), want (%q,%q,%v)",
				tc.in, tc.prefix, nonce, rest, ok, tc.wantNonce, tc.wantR, tc.wantOK)
		}
	}
}
