package appmgr

import (
	"regexp"
	"strings"
)

// app_id is IMMUTABLE: the install record, the editing session's workdir, and
// a builder are all bound to it. An assistant that edits app.yaml
// directly and could (against its instructions) change app.app_id; the canvas
// autosave could carry a drifted one too. PinAppID is the self-heal: it forces
// app.app_id back to the canonical id, in place, preserving all other formatting
// and comments (a scoped rewrite of just the value line).

// appIDLineRe matches an `app_id:` scalar line, capturing everything but the value
// so quotes and trailing comments survive untouched.
//
//	group1 = indent + "app_id:" + spaces   group2 = opening quote (optional)
//	group3 = value                          group4 = closing quote (optional)
//	group5 = trailing spaces + optional comment
var appIDLineRe = regexp.MustCompile(`^(\s+app_id:[ \t]*)(['"]?)([^'"#\s]*)(['"]?)([ \t]*(?:#.*)?)$`)

// PinAppID forces the top-level app.app_id in app.yaml text to canonical.
// Returns the (possibly rewritten) text, whether it changed, and whether the
// app_id line under the top-level `app:` block could be located at all. When
// located==false the caller cannot self-heal and should fall back to rejecting
// a mismatch (never silently accept a wrong id).
func PinAppID(yamlText, canonical string) (out string, changed bool, located bool) {
	lines := strings.Split(yamlText, "\n")
	inApp := false
	for i, ln := range lines {
		trimmed := strings.TrimLeft(ln, " \t")
		indent := len(ln) - len(trimmed)
		// A top-level key (column 0, not a comment/blank) opens or closes the
		// `app:` block. Only the app_id INSIDE that block is the identity.
		if indent == 0 && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			inApp = strings.HasPrefix(trimmed, "app:")
			continue
		}
		if !inApp {
			continue
		}
		m := appIDLineRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		located = true
		if m[3] == canonical {
			return yamlText, false, true
		}
		lines[i] = m[1] + m[2] + canonical + m[4] + m[5]
		return strings.Join(lines, "\n"), true, true
	}
	return yamlText, false, located
}
