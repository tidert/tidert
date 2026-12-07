package filesystem

import (
	"sort"
	"strings"
)

type matchSpan struct {
	start, end int
	indent     string
}

func locateFuzzy(content, old string) ([]matchSpan, string) {

	type strategy struct {
		name   string
		norm   func(string) string
		indent bool
	}
	strategies := []strategy{
		{"line-endings", stripCR, false},
		{"trailing-space", func(s string) string { return strings.TrimRight(s, " \t\r") }, false},
		{"indentation", strings.TrimSpace, true},
	}
	for _, st := range strategies {
		if spans := matchLineBlocks(content, old, st.norm, st.indent); len(spans) > 0 {
			return spans, st.name
		}
	}
	if spans := matchBlockAnchors(content, old); len(spans) > 0 {
		return spans, "block-anchor"
	}
	return nil, ""
}

func matchLineBlocks(content, old string, norm func(string) string, captureIndent bool) []matchSpan {
	oldLines := splitLogicalLines(old)
	if len(oldLines) == 0 {
		return nil
	}
	lines, spans := splitLinesWithSpans(content)
	if len(oldLines) > len(lines) {
		return nil
	}
	normOld := make([]string, len(oldLines))
	for i, l := range oldLines {
		normOld[i] = norm(l)
	}
	var out []matchSpan
	for i := 0; i+len(oldLines) <= len(lines); i++ {
		ok := true
		for j := range oldLines {
			if norm(lines[i+j]) != normOld[j] {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		ms := matchSpan{start: spans[i].start, end: spans[i+len(oldLines)-1].end}
		if captureIndent {
			ms.indent = indentDelta(leadingWS(lines[i]), leadingWS(oldLines[0]))
		}
		out = append(out, ms)
		i += len(oldLines) - 1
	}
	return out
}

func reindentReplacement(replacement, delta string) string {
	if delta == "" {
		return replacement
	}
	lines := strings.Split(replacement, "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if strings.HasPrefix(delta, "-") {
			lines[i] = strings.TrimPrefix(l, delta[1:])
		} else {
			lines[i] = delta + l
		}
	}
	return strings.Join(lines, "\n")
}

type suggestion struct {
	StartLine  int     `json:"start_line"`
	EndLine    int     `json:"end_line"`
	Similarity float64 `json:"similarity"`
	Preview    string  `json:"preview"`
}

func closestMatches(content, old string, n int) []suggestion {
	oldLines := splitLogicalLines(old)
	if len(oldLines) == 0 {
		return nil
	}
	lines, _ := splitLinesWithSpans(content)
	if len(lines) == 0 {
		return nil
	}
	win := len(oldLines)
	if win > len(lines) {
		win = len(lines)
	}
	oldJoined := strings.TrimSpace(strings.Join(oldLines, "\n"))
	var all []suggestion
	for i := 0; i+win <= len(lines); i++ {
		block := lines[i : i+win]
		sim := similarity(oldJoined, strings.TrimSpace(strings.Join(block, "\n")))
		if sim <= 0 {
			continue
		}
		all = append(all, suggestion{
			StartLine:  i + 1,
			EndLine:    i + win,
			Similarity: sim,

			Preview: strings.Join(block, "\n"),
		})
	}
	sort.SliceStable(all, func(a, b int) bool { return all[a].Similarity > all[b].Similarity })
	if len(all) > n {
		all = all[:n]
	}
	return all
}

func matchBlockAnchors(content, old string) []matchSpan {
	oldLines := splitLogicalLines(old)
	if len(oldLines) < 3 {
		return nil
	}
	lines, spans := splitLinesWithSpans(content)
	if len(lines) < 3 {
		return nil
	}

	firstAnchor := strings.TrimSpace(oldLines[0])
	lastAnchor := strings.TrimSpace(oldLines[len(oldLines)-1])
	middleCount := len(oldLines) - 2

	var out []matchSpan
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != firstAnchor {
			continue
		}
		for j := i + 2; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) != lastAnchor {
				continue
			}
			blockSize := j - i + 1
			if blockSize != len(oldLines) {
				continue
			}
			linesToCheck := middleCount
			if linesToCheck <= 0 {
				out = append(out, matchSpan{start: spans[i].start, end: spans[j].end})
				break
			}
			sim := 0.0
			for k := 1; k <= middleCount; k++ {
				origLine := strings.TrimSpace(lines[i+k])
				findLine := strings.TrimSpace(oldLines[k])
				maxLen := len(origLine)
				if len(findLine) > maxLen {
					maxLen = len(findLine)
				}
				if maxLen == 0 {
					sim += 1.0
					continue
				}
				dist := levenshtein(origLine, findLine)
				sim += 1.0 - float64(dist)/float64(maxLen)
			}
			sim /= float64(linesToCheck)
			if sim >= 0.5 {
				out = append(out, matchSpan{start: spans[i].start, end: spans[j].end})
			}
			break
		}
	}
	return out
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(curr[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}

func min(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}

func stripCR(s string) string { return strings.TrimRight(s, "\r") }

func stripReadLineNumbers(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, len(lines))
	stripped := false
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			out[i] = l
			continue
		}
		rest, ok := trimLineNumberPrefix(l)
		if ok {
			out[i] = rest
			stripped = true
		} else {
			out[i] = l
		}
	}
	if !stripped {
		return s
	}
	return strings.Join(out, "\n")
}

func trimLineNumberPrefix(l string) (string, bool) {
	i := 0
	for i < len(l) && l[i] == ' ' {
		i++
	}
	j := i
	for j < len(l) && l[j] >= '0' && l[j] <= '9' {
		j++
	}
	if j == i || j >= len(l) || l[j] != '\t' {
		return l, false
	}
	return l[j+1:], true
}

func splitLogicalLines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "\n")
	if len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	for i := range parts {
		parts[i] = stripCR(parts[i])
	}
	return parts
}

type byteSpan struct{ start, end int }

func splitLinesWithSpans(s string) ([]string, []byteSpan) {
	var lines []string
	var spans []byteSpan
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			spans = append(spans, byteSpan{start, i})
			start = i + 1
		}
	}
	lines = append(lines, s[start:])
	spans = append(spans, byteSpan{start, len(s)})
	return lines, spans
}

func leadingWS(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

func indentDelta(have, want string) string {
	if have == want {
		return ""
	}
	if strings.HasPrefix(have, want) {
		return have[len(want):]
	}
	if strings.HasPrefix(want, have) {
		return "-" + want[len(have):]
	}
	return ""
}

func clipPreview(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", "\\n")
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

func similarity(a, b string) float64 {
	ta, tb := strings.Fields(a), strings.Fields(b)
	if len(ta) == 0 && len(tb) == 0 {
		return 1
	}
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	counts := make(map[string]int, len(tb))
	for _, t := range tb {
		counts[t]++
	}
	inter := 0
	for _, t := range ta {
		if counts[t] > 0 {
			counts[t]--
			inter++
		}
	}
	return 2 * float64(inter) / float64(len(ta)+len(tb))
}
