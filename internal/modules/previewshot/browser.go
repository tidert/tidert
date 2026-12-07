package previewshot

import (
	"os/exec"
	"strings"

	"github.com/go-rod/rod/lib/launcher"
)

// headlessBrowserBin picks a system Chrome/Chromium for go-rod. Snap wrappers
// (chromium-browser on Ubuntu) fail under systemd (snap-confine), so we prefer
// a .deb Google Chrome install and skip snap paths.
func headlessBrowserBin() (string, bool) {
	for _, name := range []string{
		"/usr/bin/google-chrome-stable",
		"/usr/bin/google-chrome",
		"google-chrome-stable",
		"google-chrome",
	} {
		if bin, err := exec.LookPath(name); err == nil && !isSnapBrowser(bin) {
			return bin, true
		}
	}
	if bin, ok := launcher.LookPath(); ok && !isSnapBrowser(bin) && !isChromiumBrowserWrapper(bin) {
		return bin, true
	}
	return "", false
}

func isSnapBrowser(path string) bool {
	return strings.Contains(path, "/snap/")
}

func isChromiumBrowserWrapper(path string) bool {
	return strings.HasSuffix(path, "/chromium-browser")
}
