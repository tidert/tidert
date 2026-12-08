package runtime

import (
	"strings"
	"testing"
)

func TestLogSafeError_MasksWhatACustomerWrote(t *testing.T) {
	got := logSafeError("invalid recipient +225 07 07 12 34 56 / mail awa.k@example.com, ref 20261102998877")
	for _, leak := range []string{"07 07 12", "awa.k@example.com", "20261102998877"} {
		if strings.Contains(got, leak) {
			t.Fatalf("%q stays in the journal: %s", leak, got)
		}
	}
	if !strings.Contains(got, "invalid recipient") || !strings.Contains(got, "<num>") || !strings.Contains(got, "<email>") {
		t.Fatalf("the error stays readable: %s", got)
	}
	if long := logSafeError(strings.Repeat("x", 1000)); len(long) > 410 {
		t.Fatalf("a long error is cut: %d bytes", len(long))
	}
}

func TestArgKeys_NamesNeverValues(t *testing.T) {
	keys := argKeys(map[string]any{"text": "bonjour Awa", "phone": "+2250707123456"})
	if strings.Join(keys, ",") != "phone,text" {
		t.Fatalf("only the sorted names: %v", keys)
	}
}
