package server

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	humanBubblesMax   = 3
	humanPauseBase    = 700 * time.Millisecond
	humanPausePerRune = 20 * time.Millisecond
	humanPauseMax     = 2500 * time.Millisecond
	humanPauseTotal   = 4 * time.Second
)

var (
	humanParagraphs = regexp.MustCompile(`\n\s*\n+`)
	humanHeading    = regexp.MustCompile(`(?m)^[ \t]{0,3}#{1,6}[ \t]+`)
	humanEmphasis   = regexp.MustCompile(`\*\*([^*\n]+)\*\*|__([^_\n]+)__`)
	humanCode       = regexp.MustCompile("`([^`\n]+)`")
	humanEmoji      = regexp.MustCompile(`[ \t]*[\x{1F000}-\x{1FAFF}\x{2600}-\x{27BF}\x{2B00}-\x{2BFF}\x{1F1E6}-\x{1F1FF}\x{FE0F}\x{200D}\x{20E3}]+`)
	humanSpaces     = regexp.MustCompile(`[ \t]{2,}`)
)

func withoutEmoji(text string) string {
	text = humanEmoji.ReplaceAllString(text, "")
	text = humanSpaces.ReplaceAllString(text, " ")
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// appAllowsChoices: an app whose agent talks like a person (features.choices
// false) never gets the tap-to-answer options, nor their numbered fallback.
func (d *Daemon) appAllowsChoices(ctx context.Context, appID string) bool {
	if d.appMgr == nil || appID == "" {
		return true
	}
	app, err := d.appMgr.Get(ctx, appID)
	if err != nil || app == nil || app.Definition == nil || app.Definition.UI == nil {
		return true
	}
	if v, ok := app.Definition.UI.Features["choices"]; ok {
		return v
	}
	return true
}

func (d *Daemon) appAllowsEmoji(ctx context.Context, appID string) bool {
	if d.appMgr == nil || appID == "" {
		return true
	}
	app, err := d.appMgr.Get(ctx, appID)
	if err != nil || app == nil || app.Definition == nil || app.Definition.UI == nil {
		return true
	}
	if v, ok := app.Definition.UI.Features["emoji"]; ok {
		return v
	}
	return true
}

func (d *Daemon) appHidesWork(appID string) bool {
	if d.appMgr == nil || appID == "" {
		return false
	}
	app, err := d.appMgr.Get(context.Background(), appID)
	if err != nil || app == nil || app.Definition == nil || app.Definition.UI == nil {
		return false
	}
	show, ok := app.Definition.UI.Features["show_work"]
	return ok && !show
}

var humanSleep = func(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func plainChat(text string) string {
	text = humanHeading.ReplaceAllString(text, "")
	text = humanEmphasis.ReplaceAllString(text, "$1$2")
	text = humanCode.ReplaceAllString(text, "$1")
	return strings.TrimSpace(text)
}

var internalLeak = regexp.MustCompile(`(?i)\b(memory|phone|context_builder)\.[a-z_]{3,}|\b(next_step|last_step|owner_rule|say_with_link|no_reply|system_prompt)\b|prix plancher|prix minimum accept|tentative de (manipulation|fraude)|je (le |la |te |vous )?signale|signal(er|é|ée) (ce|cette|le|la) (client|tentative|conversation)|report(ed|ing)? (this|the) customer|manipulation attempt|lowest price|floor price|\[instruction from the owner|\[the owner answered|^\s*\[(the customer|the owner|the business|payment|order|delivery)\b`)

func withoutInternals(text string) string {
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, l := range lines {
		if !internalLeak.MatchString(l) {
			kept = append(kept, l)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func humanBubbles(texts []string, keepEmoji bool) []string {
	var out []string
	for _, t := range texts {
		t = withoutInternals(plainChat(t))
		if !keepEmoji {
			t = withoutEmoji(t)
		}
		if t == "" || isNoReply(t) {
			continue
		}
		for _, p := range humanParagraphs.Split(t, -1) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	out = withoutStallBubbles(withoutRepeatedBubbles(out))
	if len(out) > humanBubblesMax {
		out = append(out[:humanBubblesMax-1], strings.Join(out[humanBubblesMax-1:], "\n\n"))
	}
	return out
}

var stallGreeting = regexp.MustCompile(`(?i)^\s*((?:bonjour|bonsoir|salut|hello|hi|bonjou|akwaba|merci)[^.!?]{0,30}[!.,]*)\s*`)

var stallBubble = regexp.MustCompile(`(?i)^(?:(?:ok|oui|yes|d'accord|super|parfait|très bien|attends?|un instant|une seconde|deux secondes|patiente[sz]?(?: un peu)?)[ ,!.…]*)?(?:je|j'|laisse[- ]moi|let me|i'?ll|i am|i'm)[^.?!\n]{0,40}\b(?:regarde|vérifie|verifie|check|cherche|consulte|reviens|look|see|checking|looking)\b[^?\n]{0,90}[.!…]*$`)

func withoutStallBubbles(bubbles []string) []string {
	if len(bubbles) < 2 {
		return bubbles
	}
	out := make([]string, 0, len(bubbles))
	carry := ""
	for i, b := range bubbles {
		rest := b
		greet := ""
		if m := stallGreeting.FindStringSubmatch(b); m != nil {
			greet, rest = strings.TrimSpace(m[1]), strings.TrimSpace(b[len(m[0]):])
		}
		if i < len(bubbles)-1 && len([]rune(rest)) < 160 && stallBubble.MatchString(rest) {
			if greet != "" && carry == "" {
				carry = greet
			}
			continue
		}
		if carry != "" && !stallGreeting.MatchString(b) {
			b = carry + " " + b
		}
		carry = ""
		out = append(out, b)
	}
	return out
}

type humanPacer struct {
	spent time.Duration
}

func (p *humanPacer) before(ctx context.Context, i int, bubble string, typing func()) {
	if i == 0 || p.spent >= humanPauseTotal {
		return
	}
	d := humanPauseBase + time.Duration(utf8.RuneCountInString(bubble))*humanPausePerRune
	if d > humanPauseMax {
		d = humanPauseMax
	}
	if p.spent+d > humanPauseTotal {
		d = humanPauseTotal - p.spent
	}
	if typing != nil {
		typing()
	}
	humanSleep(ctx, d)
	p.spent += d
}

var bubbleSentence = regexp.MustCompile(`[^.!?…\n]+`)

func bubbleSentences(text string) []string {
	var out []string
	for _, m := range bubbleSentence.FindAllString(text, -1) {
		if s := strings.Join(strings.Fields(strings.ToLower(m)), " "); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func withoutRepeatedBubbles(bubbles []string) []string {
	out := make([]string, 0, len(bubbles))
	for i, b := range bubbles {
		later := map[string]bool{}
		for _, s := range bubbleSentences(strings.Join(bubbles[i+1:], "\n")) {
			later[s] = true
		}
		own := bubbleSentences(b)
		repeated := len(own) > 0
		for _, s := range own {
			if !later[s] {
				repeated = false
				break
			}
		}
		if !repeated {
			out = append(out, b)
		}
	}
	return out
}
