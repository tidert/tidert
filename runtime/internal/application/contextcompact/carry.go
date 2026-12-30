package contextcompact

import (
	"regexp"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/tokencount"
)

const earlierFactsHeader = "KEY FACTS FROM THE PREVIOUS RECAP (not repeated above; where they disagree, the recap above is newer):"

// carryForward gives next, the recap just written, what it left out of the recap before it. Every recap is written from
// the one before: a fact left out once is out of the conversation for good. The new recap is always kept: putting the old
// one back would lose every message it was written from.
func carryForward(prior, next string, maxTokens int, model string) string {
	next = strings.TrimSpace(next)
	lines := factLines(prior)
	if len(lines) == 0 || len(next) < len(prior)/2 {
		lines = textLines(prior)
	}
	seen := strings.ToLower(next)
	out, header := next, "\n\n"+earlierFactsHeader
	for _, line := range lines {
		if factKept(line, seen) {
			continue
		}
		with := out + header + "\n- " + line
		if !fitsRecap(with, maxTokens, model) {
			continue
		}
		out, header = with, ""
		seen += "\n" + strings.ToLower(line)
	}
	return out
}

// CarryForwardFacts appends the KEY FACTS of prior that next, such as a cut of the summary tree, does not hold; the
// narrative lines of prior are left out. It also says whether every fact found its place under maxTokens.
func CarryForwardFacts(prior, next string, maxTokens int, model string) (string, bool) {
	next = strings.TrimSpace(next)
	seen := strings.ToLower(next)
	out, header, all := next, "\n\n"+earlierFactsHeader, true
	for _, line := range factLines(prior) {
		if factKept(line, seen) {
			continue
		}
		with := out + header + "\n- " + line
		if !fitsRecap(with, maxTokens, model) {
			all = false
			continue
		}
		out, header = with, ""
		seen += "\n" + strings.ToLower(line)
	}
	return out, all
}

// FactsCost is how many tokens the KEY FACTS of prior take when CarryForwardFacts adds them all.
func FactsCost(prior, model string) int {
	lines := factLines(prior)
	if len(lines) == 0 {
		return 0
	}
	return tokencount.NearestCount("\n\n"+earlierFactsHeader+"\n- "+strings.Join(lines, "\n- "), model)
}

// factLines are the facts of a recap, those it carried from an earlier one included.
func factLines(recap string) []string {
	var out []string
	if i := strings.Index(recap, earlierFactsHeader); i >= 0 {
		out = textLines(recap[i+len(earlierFactsHeader):])
		recap = recap[:i]
	}
	return append(textLines(keyFactsSection(recap)), out...)
}

func textLines(s string) []string {
	var out []string
	for _, raw := range strings.Split(s, "\n") {
		if strings.HasPrefix(raw, earlierFactsHeader) {
			continue
		}
		if line := cleanFactLine(raw); line != "" {
			out = append(out, line)
		}
	}
	return out
}

var factWordRe = regexp.MustCompile(`[\p{L}\p{N}]{4,}`)

// factKept says whether recap, in lower case, still holds line: each of its names, numbers and identifiers, and most of
// its words. A recap may reword a fact; it may not lose what makes it one.
func factKept(line, recap string) bool {
	low := strings.ToLower(line)
	if strings.Contains(recap, low) {
		return true
	}
	tokens := map[string]struct{}{}
	structuredTokensIn(line, tokens)
	for t := range tokens {
		if !strings.Contains(recap, t) {
			return false
		}
	}
	words := factWordRe.FindAllString(low, -1)
	if len(words) == 0 {
		return len(tokens) > 0
	}
	held := 0
	for _, w := range words {
		if strings.Contains(recap, w) {
			held++
		}
	}
	need := 0.75
	if len(tokens) > 0 {
		need = 0.5
	}
	return float64(held) >= need*float64(len(words))
}
