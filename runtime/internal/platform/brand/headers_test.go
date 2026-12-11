package brand

import (
	"net/http"
	"testing"
)

func TestHeader_TheNewNameFirstAndTheFormerOneStillAccepted(t *testing.T) {
	h := http.Header{}
	h.Set("X-TideRT-Session-Id", "old")
	if Header(h, "Session-Id") != "old" {
		t.Fatal("a client still sending the former header is understood")
	}
	h.Set(HeaderPrefix+"Session-Id", "new")
	if Header(h, "Session-Id") != "new" {
		t.Fatal("the new header wins")
	}
	if Header(http.Header{}, "Session-Id") != "" {
		t.Fatal("absent stays absent")
	}
}
