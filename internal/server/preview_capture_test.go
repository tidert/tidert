package server

import (
	"strings"
	"testing"
)

// A headless capture loads the same preview page as the person's pane. If its
// shim polled too, it would take the agent's commands (type, press Enter) and
// run them in a page closed right after the screenshot.
func TestCaptureURLsKeepTheDrivingShimOff(t *testing.T) {
	d := &Daemon{}
	for name, u := range map[string]string{
		"serve":      d.previewServeURL("app", "sid", "web/dist/index.html"),
		"web-static": d.webStaticThumbURL("app", "sid"),
	} {
		if !strings.Contains(u, "_capture=1") {
			t.Errorf("%s capture URL lacks _capture=1: %s", name, u)
		}
	}
	if !strings.HasPrefix(previewAgentJS(), "(function(){try{if(/[?&]_capture=1(&|$)/.test(location.search))return;") {
		t.Error("the shim must stand down on capture URLs before doing anything")
	}
}
