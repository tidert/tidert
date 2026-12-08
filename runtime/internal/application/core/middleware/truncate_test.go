package middleware

import (
	"testing"
	"unicode/utf8"
)

func TestTruncateUTF8_NeverSplitsRune(t *testing.T) {
	s := "aé€😀bçü日本語🚀z"
	for max := 0; max <= len(s)+2; max++ {
		got := truncateUTF8(s, max)
		if !utf8.ValidString(got) {
			t.Fatalf("max=%d produced invalid UTF-8: %q", max, got)
		}
		if len(got) > max && max >= 0 {
			t.Fatalf("max=%d : result %q is %d bytes, exceeds max", max, got, len(got))
		}
	}
}

func TestTruncateUTF8_ShortStringUnchanged(t *testing.T) {
	if got := truncateUTF8("héllo", 100); got != "héllo" {
		t.Fatalf("short string altered: %q", got)
	}
	if got := truncateUTF8("x", 0); got != "" {
		t.Fatalf("max=0 must be empty, got %q", got)
	}
}
