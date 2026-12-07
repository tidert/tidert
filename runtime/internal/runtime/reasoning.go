package runtime

import (
	"regexp"
	"strings"
)

var (
	reThinkBlock     = regexp.MustCompile(`(?is)<think(?:ing)?\b[^>]*>(.*?)</think(?:ing)?\s*>`)
	reThinkDangClose = regexp.MustCompile(`(?is)^(.*?)</think(?:ing)?\s*>`)
	reThinkDangOpen  = regexp.MustCompile(`(?is)<think(?:ing)?\b[^>]*>(.*)\z`)
)

func splitInlineReasoning(content string) (clean, reasoning string) {
	lo := strings.ToLower(content)
	if !strings.Contains(lo, "<think") && !strings.Contains(lo, "</think") {
		return content, ""
	}
	var think []string

	clean = reThinkBlock.ReplaceAllStringFunc(content, func(m string) string {
		if sub := reThinkBlock.FindStringSubmatch(m); len(sub) > 1 {
			if t := strings.TrimSpace(sub[1]); t != "" {
				think = append(think, t)
			}
		}
		return ""
	})

	if loc := reThinkDangClose.FindStringSubmatchIndex(clean); loc != nil {
		if t := strings.TrimSpace(clean[loc[2]:loc[3]]); t != "" {
			think = append(think, t)
		}
		clean = clean[loc[1]:]
	}

	if loc := reThinkDangOpen.FindStringSubmatchIndex(clean); loc != nil {
		if t := strings.TrimSpace(clean[loc[2]:loc[3]]); t != "" {
			think = append(think, t)
		}
		clean = clean[:loc[0]]
	}

	return strings.TrimSpace(clean), strings.TrimSpace(strings.Join(think, "\n"))
}
