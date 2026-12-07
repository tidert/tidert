package routes

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/routehealth"
)

// The live view exists because the old one lied: it grouped the last five
// minutes of usage events and stamped every row "active", so a finished agent
// kept showing as running and a one-event run reported an elapsed time of zero.
// These numbers come from memory instead, and must stay honest when there is
// nothing to report.

func TestSnapshotWithoutAStoreIsEmptyNotNil(t *testing.T) {
	h := &AdminHandler{}
	s := h.snapshot()
	if s.Rows == nil {
		t.Fatal("rows is nil; it marshals to JSON null and every caller has to guard")
	}
	if s.Inflight != 0 || s.Credentials != 0 {
		t.Fatalf("expected an idle snapshot, got %+v", s)
	}
	if s.Instance == "" {
		t.Error("no instance stamped: a second gateway would be indistinguishable")
	}
}

func TestSnapshotCountsWhatIsInFlight(t *testing.T) {
	store := routehealth.New()
	store.IncInflight("cred-a")
	store.IncInflight("cred-a")
	store.IncInflight("cred-b")
	store.DecInflight("cred-b")

	h := &AdminHandler{Health: store}
	s := h.snapshot()

	byID := map[string]liveRow{}
	for _, r := range s.Rows {
		byID[r.CredID] = r
	}
	if got := byID["cred-a"].Inflight; got != 2 {
		t.Errorf("cred-a in flight = %d, want 2", got)
	}
	if got := byID["cred-b"].Inflight; got != 0 {
		t.Errorf("cred-b in flight = %d, want 0 after the dispatch returned", got)
	}
	if s.Inflight != 2 {
		t.Errorf("total in flight = %d, want 2", s.Inflight)
	}
}

func TestSnapshotMarshalsAsAList(t *testing.T) {
	// A nil slice marshals to `null`, which is exactly how the connectors view
	// went down elsewhere in this product. Not twice.
	h := &AdminHandler{}
	body, err := json.Marshal(h.snapshot())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(body), `"rows":[]`) {
		t.Fatalf("rows should serialise as [], got %s", body)
	}
}
