package browserdrv

import "testing"

// Two users never share a browser profile (its cookies are their sign-ins).
func TestSafeSeg_DistinctNamesGiveDistinctFolders(t *testing.T) {
	seen := map[string]string{}
	for _, name := range []string{"myapp:a.b", "myapp:a_b", "myapp:a|b", "myapp_a_b", "myapp_a.b", "", "default"} {
		seg := safeSeg(name)
		if other, taken := seen[seg]; taken && !(name == "default" && other == "") {
			t.Errorf("%q and %q share the profile folder %q", other, name, seg)
		}
		seen[seg] = name
	}
	if got := safeSeg("4f1c0d2e-0000-4000"); got != "4f1c0d2e-0000-4000" {
		t.Errorf("a plain id keeps its folder: %q", got)
	}
}
