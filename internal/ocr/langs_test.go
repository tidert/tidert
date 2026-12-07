package ocr

import "testing"

func TestPickOCRLangs(t *testing.T) {
	full := map[string]bool{
		"eng": true, "fra": true, "deu": true, "chi_sim": true, "chi_tra": true,
		"ara": true, "rus": true, "jpn": true,
	}
	cases := []struct {
		name      string
		installed map[string]bool
		script    string
		want      string
	}{
		{"latin picks fra+eng", full, "Latin", "fra+eng"},
		{"han picks both simplified/traditional", full, "Han", "chi_sim+chi_tra"},
		{"arabic", full, "Arabic", "ara"},
		{"japanese", full, "Japanese", "jpn"},
		{"unknown script falls back to latin", full, "Klingon", "fra+eng"},
		{"empty script falls back to latin", full, "", "fra+eng"},
		// Only eng installed: any script degrades to eng, never a missing pack.
		{"eng-only latin", map[string]bool{"eng": true}, "Latin", "eng"},
		{"eng-only han", map[string]bool{"eng": true}, "Han", "eng"},
		// A script whose packs aren't installed, and no eng → tesseract default.
		{"no matching pack, no eng", map[string]bool{"deu": true}, "Han", ""},
		// Nothing installed → let tesseract decide.
		{"none installed", map[string]bool{}, "Latin", ""},
	}
	for _, c := range cases {
		if got := pickOCRLangs(c.installed, c.script); got != c.want {
			t.Errorf("%s: pickOCRLangs(%v) = %q, want %q", c.name, c.script, got, c.want)
		}
	}
}
