package middleware

import "github.com/tidert/tidert/runtime/internal/application/compiler/schema"

func ScreenUserText(entries []schema.MiddlewareEntry, text string) (string, bool) {
	out := text
	for _, e := range entries {
		if e.Enabled != nil && !*e.Enabled {
			continue
		}
		switch e.Name {
		case "content_filter":
			mw, err := newContentFilter(e.Config, Deps{})
			if err != nil {
				continue
			}
			for _, re := range mw.(*contentFilter).patterns {
				if re.MatchString(text) {
					return "", true
				}
			}
		case "mask_secrets":
			if mw, err := newMaskSecrets(e.Config, Deps{}); err == nil {
				out = mw.(*maskSecrets).mask(out)
			}
		}
	}
	return out, false
}

func ScreenAnswerText(entries []schema.MiddlewareEntry, text string) string {
	out := text
	for _, e := range entries {
		if e.Enabled != nil && !*e.Enabled {
			continue
		}
		switch e.Name {
		case "mask_secrets":
			if mw, err := newMaskSecrets(e.Config, Deps{}); err == nil {
				out = mw.(*maskSecrets).mask(out)
			}
		case "response_filter":
			if mw, err := newResponseFilter(e.Config, Deps{}); err == nil && mw.(*responseFilter).masker != nil {
				out = mw.(*responseFilter).masker.mask(out)
			}
		}
	}
	return out
}
