package server

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

const (
	chanChoicesMax      = 10
	chanChoiceRunes     = 60
	chanButtonRunes     = 20
	chanButtonsMax      = 3
	chanQuickRepliesMax = 13
)

const chanChoicesRule = "CHOICES: when you ask the customer to pick among a few clear options (yes or no, two or three products, sizes, colours, delivery or pickup), end that message with the options on one last line between double brackets, like [[Oui, je prends | Autre taille | Non merci]]: they get buttons to tap. " +
	"Options are a few words each, at most ten, in the customer's language; never for an open question, and at most one such line per reply."

var chanChoicesLine = regexp.MustCompile(`(?m)^[ \t]*\[\[([^\[\]\n]{1,600})\]\][ \t]*$`)

func chanChoicesOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FLUXRT_CHANNEL_CHOICES")), "on")
}

func splitChoices(text string) (string, []string) {
	if !chanChoicesOn() || !strings.Contains(text, "[[") {
		return text, nil
	}
	locs := chanChoicesLine.FindAllStringSubmatchIndex(text, -1)
	if len(locs) == 0 {
		return text, nil
	}
	last := locs[len(locs)-1]
	var opts []string
	seen := map[string]bool{}
	for _, o := range strings.Split(text[last[2]:last[3]], "|") {
		o = strings.Join(strings.Fields(o), " ")
		if r := []rune(o); len(r) > chanChoiceRunes {
			o = string(r[:chanChoiceRunes])
		}
		if o == "" || seen[strings.ToLower(o)] || len(opts) >= chanChoicesMax {
			continue
		}
		seen[strings.ToLower(o)] = true
		opts = append(opts, o)
	}
	rest := strings.TrimSpace(chanChoicesLine.ReplaceAllString(text, ""))
	return rest, opts
}

func attachChoices(bubbles []string) []string {
	if !chanChoicesOn() {
		return bubbles
	}
	out := make([]string, 0, len(bubbles))
	for _, b := range bubbles {
		if rest, opts := splitChoices(b); rest == "" && len(opts) > 0 && len(out) > 0 {
			out[len(out)-1] += "\n" + strings.TrimSpace(b)
			continue
		}
		out = append(out, b)
	}
	return out
}

func numberedChoices(text string, opts []string) string {
	if len(opts) == 0 {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	if text != "" {
		b.WriteString("\n\n")
	}
	for i, o := range opts {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(strconv.Itoa(i+1) + ". " + o)
	}
	return b.String()
}

func choicesFit(opts []string, max, runes int) bool {
	if len(opts) == 0 || len(opts) > max {
		return false
	}
	for _, o := range opts {
		if len([]rune(o)) > runes {
			return false
		}
	}
	return true
}

func choicesVisible(text string) string {
	rest, opts := splitChoices(text)
	if len(opts) == 0 {
		return text
	}
	return strings.TrimSpace(rest + "\n(" + strings.Join(opts, " · ") + ")")
}
