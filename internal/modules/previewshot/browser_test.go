package previewshot

import "testing"

func TestIsSnapBrowser(t *testing.T) {
	if !isSnapBrowser("/snap/bin/chromium") {
		t.Fatal("expected snap path")
	}
	if isSnapBrowser("/usr/bin/google-chrome-stable") {
		t.Fatal("google-chrome is not snap")
	}
}

func TestIsChromiumBrowserWrapper(t *testing.T) {
	if !isChromiumBrowserWrapper("/usr/bin/chromium-browser") {
		t.Fatal("expected chromium-browser wrapper")
	}
	if isChromiumBrowserWrapper("/usr/bin/google-chrome-stable") {
		t.Fatal("google-chrome-stable is not the wrapper")
	}
}
