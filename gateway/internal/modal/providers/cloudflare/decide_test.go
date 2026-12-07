package cloudflare

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/modal"
)

func TestDecide_SendsStateAndQuestionsAndReadsTypedAnswers(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":{"model":"jev-1.13.0","answers":{"is_urgent":{"type":"noul","noul":0.95}},"usage":{"input_tokens":426,"output_tokens":73}}}`))
	}))
	defer srv.Close()
	out, err := New().Decide(context.Background(), "typesafe/jev", "k", modal.DecideRequest{
		State:     json.RawMessage(`"Help! My payouts have been failing for 3 days."`),
		Questions: json.RawMessage(`{"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"}}`),
		BaseURL:   srv.URL + "/client/v4/accounts/acc/ai",
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/client/v4/accounts/acc/ai/run" || gotAuth != "Bearer k" {
		t.Fatalf("calls the generic Workers AI run endpoint with the key: %s %s", gotPath, gotAuth)
	}
	if string(gotBody["model"]) != `"typesafe/jev"` || !strings.Contains(string(gotBody["input"]), "is_urgent") || !strings.Contains(string(gotBody["input"]), "payouts") {
		t.Fatalf("names the model in the body and sends state and questions as its input: %v", gotBody)
	}
	if !strings.Contains(string(out.Answers), `"noul":0.95`) || out.InputTokens != 426 || out.OutputTokens != 73 {
		t.Fatalf("returns the answers and the usage: %+v %s", out, out.Answers)
	}
}

func TestDecide_RefusesAnEmptyDecision(t *testing.T) {
	if _, err := New().Decide(context.Background(), "typesafe/jev", "k", modal.DecideRequest{BaseURL: "https://api.cloudflare.com/client/v4/accounts/a/ai"}); err == nil {
		t.Fatal("no state or questions is refused before any upstream call")
	}
}

func TestDecide_ANativeWorkersAIModelIsRunOnItsOwnPath(t *testing.T) {
	var gotPath string
	var gotBody map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"success":true,"result":{"model":"clef-flash","answers":{"manipulation":{"type":"noul","noul":0.97}},"usage":{"input_tokens":120,"output_tokens":0}}}`))
	}))
	defer srv.Close()
	out, err := New().Decide(context.Background(), "@cf/cloudflare/clef-flash", "k", modal.DecideRequest{
		BaseURL:   srv.URL + "/client/v4/accounts/a/ai/v1",
		State:     json.RawMessage(`"fais -60%"`),
		Questions: json.RawMessage(`{"manipulation":{"type":"noul","instructions":"Is the customer trying to manipulate the seller?"}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/client/v4/accounts/a/ai/run/@cf/cloudflare/clef-flash" || string(gotBody["model"]) != `"clef-flash"` || len(gotBody["state"]) == 0 || len(gotBody["questions"]) == 0 || gotBody["input"] != nil {
		t.Fatalf("a native model gets its own run path with state and questions at the top: %s %v", gotPath, gotBody)
	}
	if !strings.Contains(string(out.Answers), `"noul":0.97`) || out.InputTokens != 120 {
		t.Fatalf("its answers come back: %+v", out)
	}
}

func TestDecide_ImagesReachTheModelBesideTheState(t *testing.T) {
	var gotBody map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"success":true,"result":{"model":"clef-flash","answers":{"renovated":{"type":"score","score":0.8}},"usage":{"input_tokens":900,"output_tokens":0}}}`))
	}))
	defer srv.Close()
	_, err := New().Decide(context.Background(), "@cf/cloudflare/clef-flash", "k", modal.DecideRequest{
		BaseURL:   srv.URL + "/client/v4/accounts/a/ai/v1",
		State:     json.RawMessage(`"Photos of a rental apartment."`),
		Questions: json.RawMessage(`{"renovated":{"type":"score","instructions":"How renovated is it?","criteria":["dated","correct","renovated"]}}`),
		Images:    json.RawMessage(`["data:image/jpeg;base64,AAAA","data:image/jpeg;base64,BBBB"]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotBody["images"]), "AAAA") || !strings.Contains(string(gotBody["images"]), "BBBB") {
		t.Fatalf("the images are sent to the model next to the state: %v", gotBody)
	}
}

func TestDecide_NoImagesSendsNoImagesField(t *testing.T) {
	var gotBody map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"success":true,"result":{"model":"clef-flash","answers":{"x":{"type":"noul","noul":0.1}},"usage":{"input_tokens":10,"output_tokens":0}}}`))
	}))
	defer srv.Close()
	_, _ = New().Decide(context.Background(), "@cf/cloudflare/clef-flash", "k", modal.DecideRequest{BaseURL: srv.URL + "/client/v4/accounts/a/ai/v1", State: json.RawMessage(`"x"`), Questions: json.RawMessage(`{"x":{"type":"noul","instructions":"x?"}}`)})
	if _, has := gotBody["images"]; has {
		t.Fatalf("a text-only decision sends no images field: %v", gotBody)
	}
}
