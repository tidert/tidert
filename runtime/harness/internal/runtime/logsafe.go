package runtime

import (
	"regexp"
	"sort"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

var (
	logEmail  = regexp.MustCompile(`[\w.+-]+@[\w-]+(?:\.[\w-]+)+`)
	logDigits = regexp.MustCompile(`\+?\d[\d .-]{6,}\d`)
)

// logSafeError keeps an error readable in the journal without carrying what a customer wrote: e-mails and long
// digit runs (phone numbers, account and payment references) are masked, and the text is cut at 400 characters.
func logSafeError(s string) string {
	s = logEmail.ReplaceAllString(s, "<email>")
	s = logDigits.ReplaceAllString(s, "<num>")
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	return s
}

// argKeys names the arguments a tool was called with, never their values.
func argKeys(args map[string]any) []string {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func agentIDOf(a *schema.Agent) string {
	if a == nil {
		return ""
	}
	return a.ID
}
