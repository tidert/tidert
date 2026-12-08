package filesystem

import (
	"fmt"
	"strings"
)

type editLocator struct {
	OldString    string
	NewString    string
	ReplaceAll   bool
	Occurrence   int
	StartLine    int
	EndLine      int
	InsertAfter  string
	InsertBefore string
	Prepend      bool
	Append       bool
	Expect       string
	// ExactOnly disables the whitespace-tolerant fuzzy fallback for this edit.
	// Set for indentation-significant files (YAML/JSON) where a reindented
	// fuzzy replacement silently corrupts structure - there, a stale old_string
	// must fail loudly (with closest_matches) so the caller re-reads, never be
	// force-fitted at the wrong nesting depth.
	ExactOnly bool
}

type lineModel struct {
	lines      []string
	trailingNL bool
}

func newLineModel(content string) lineModel {
	return lineModel{lines: splitLines(content), trailingNL: strings.HasSuffix(content, "\n")}
}

func (m lineModel) join() string {
	s := strings.Join(m.lines, "\n")
	if m.trailingNL && s != "" {
		s += "\n"
	}
	return s
}

func replacementLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func resolveEditOp(content string, loc editLocator) (updated string, count int, strategy string, err error) {
	switch {
	case loc.OldString != "":
		if loc.Occurrence > 0 {
			return editNthOccurrence(content, loc.OldString, loc.NewString, loc.Occurrence)
		}
		if loc.StartLine > 0 && !loc.ReplaceAll {
			if upd, n, strat, ok := editNearestLine(content, loc.OldString, loc.NewString, loc.StartLine); ok {
				return upd, n, strat, nil
			}
		}
		return applyEdit(content, loc.OldString, loc.NewString, loc.ReplaceAll, loc.ExactOnly)
	case loc.InsertAfter != "":
		return editInsert(content, loc.InsertAfter, loc.NewString, true)
	case loc.InsertBefore != "":
		return editInsert(content, loc.InsertBefore, loc.NewString, false)
	case loc.StartLine > 0 || loc.EndLine > 0:
		return editLineRange(content, loc)
	case loc.Prepend:
		return editEnds(content, loc.NewString, true)
	case loc.Append:
		return editEnds(content, loc.NewString, false)
	default:
		return "", 0, "", &editError{kind: "args", message: "no edit locator: provide ONE of old_string, start_line(/end_line), insert_after, insert_before, prepend, or append"}
	}
}

func editLineRange(content string, loc editLocator) (string, int, string, error) {
	m := newLineModel(content)
	n := len(m.lines)
	start, end := loc.StartLine, loc.EndLine
	if start == 0 {
		start = end
	}
	if end == 0 {
		end = start
	}
	if start < 1 {
		return "", 0, "", &editError{kind: "range", message: fmt.Sprintf("start_line must be >= 1 (got %d)", start)}
	}
	if end < start {
		return "", 0, "", &editError{kind: "range", message: fmt.Sprintf("end_line (%d) must be >= start_line (%d) — you have them swapped. Correct call: edit(start_line=%d, end_line=%d, ...)", end, start, end, start)}
	}
	if start > n {
		return "", 0, "", &editError{kind: "range", message: fmt.Sprintf("start_line %d is past end of file (%d lines) — use append=true to add at the end", start, n)}
	}
	if end > n {
		end = n
	}
	if loc.Expect != "" {
		target := strings.Join(m.lines[start-1:end], "\n")
		if !strings.Contains(target, strings.TrimRight(loc.Expect, "\r\n")) {
			return "", 0, "", &editError{kind: "verify", message: fmt.Sprintf("expect mismatch: lines %d-%d do not contain the expected text (the file likely changed since you read it). Re-read and retry.", start, end)}
		}
	}
	repl := replacementLines(loc.NewString)
	out := make([]string, 0, n-(end-start+1)+len(repl))
	out = append(out, m.lines[:start-1]...)
	out = append(out, repl...)
	out = append(out, m.lines[end:]...)
	m.lines = out
	return m.join(), end - start + 1, "line_range", nil
}

func editInsert(content, anchor, newStr string, after bool) (string, int, string, error) {
	strat := "insert_before"
	if after {
		strat = "insert_after"
	}
	m := newLineModel(content)
	var hits []int
	for i, l := range m.lines {
		if strings.Contains(l, anchor) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 0 {
		return "", 0, "", &editError{kind: "not_found", message: fmt.Sprintf("%s anchor %q not found on any line", strat, anchor), closest: closestMatches(content, anchor, 3)}
	}
	if len(hits) > 1 {
		ln := make([]int, 0, len(hits))
		for _, i := range hits {
			ln = append(ln, i+1)
		}
		return "", 0, "", &editError{kind: "ambiguous", message: fmt.Sprintf("%s anchor %q matches %d lines %v — include more of the line to make it unique", strat, anchor, len(hits), ln)}
	}
	at := hits[0]
	if after {
		at++

		// Only chase a matching close brace when the ANCHOR line itself
		// opens one (e.g. `func foo() {`) - otherwise blockCloseLine scans
		// forward from the anchor for the first `{`/`}` pair ANYWHERE later
		// in the file and treats it as "the block the anchor opened". YAML
		// commonly has single-line empty maps (`modules: {}`, `config: {}`)
		// with no relation to the anchor at all; the first one after the
		// anchor line was silently adopted as its close, landing the
		// insertion many lines away in an unrelated section. Reproduced on
		// a real app.yaml: insert_after "role: assistant" jumped past
		// `filesystem: {}` and inserted mid-way through tools.modules.
		if lineOpensBrace(m.lines[hits[0]]) {
			if end, ok := blockCloseLine(m.lines, hits[0]); ok && end+1 > at {
				at = end + 1
				strat = "insert_after_block"
			}
		}
	}
	ins := replacementLines(newStr)
	out := make([]string, 0, len(m.lines)+len(ins))
	out = append(out, m.lines[:at]...)
	out = append(out, ins...)
	out = append(out, m.lines[at:]...)
	m.lines = out
	return m.join(), 1, strat, nil
}

// lineOpensBrace reports whether a single line has a net-unbalanced opening
// brace (e.g. `function foo() {`, `if (x) {`) - the only case blockCloseLine
// should be trusted to chase a later close for. A line with a self-balanced
// pair (`modules: {}`) or no brace at all returns false. Mirrors the
// character-class handling in blockCloseLine's loop (strings/comments don't
// count) so the two agree on what a "real" brace is.
func lineOpensBrace(l string) bool {
	depth := 0
	var str byte
	lineComment := false
	inBlock := false
	for i := 0; i < len(l); i++ {
		c := l[i]
		switch {
		case inBlock:
			if c == '*' && i+1 < len(l) && l[i+1] == '/' {
				inBlock = false
				i++
			}
		case lineComment:
			i = len(l)
		case str != 0:
			if c == '\\' {
				i++
			} else if c == str {
				str = 0
			}
		case c == '/' && i+1 < len(l) && l[i+1] == '/':
			lineComment = true
		case c == '/' && i+1 < len(l) && l[i+1] == '*':
			inBlock = true
			i++
		case c == '"' || c == '\'' || c == '`':
			str = c
		case c == '{':
			depth++
		case c == '}':
			depth--
		}
	}
	return depth > 0
}

func blockCloseLine(lines []string, start int) (int, bool) {
	depth := 0
	opened := false
	var str byte
	inBlock := false
	for li := start; li < len(lines); li++ {
		l := lines[li]
		lineComment := false
		for i := 0; i < len(l); i++ {
			c := l[i]
			switch {
			case inBlock:
				if c == '*' && i+1 < len(l) && l[i+1] == '/' {
					inBlock = false
					i++
				}
			case lineComment:
				i = len(l)
			case str != 0:
				if c == '\\' {
					i++
				} else if c == str {
					str = 0
				}
			case c == '/' && i+1 < len(l) && l[i+1] == '/':
				lineComment = true
			case c == '/' && i+1 < len(l) && l[i+1] == '*':
				inBlock = true
				i++
			case c == '"' || c == '\'' || c == '`':
				str = c
			case c == '{':
				depth++
				opened = true
			case c == '}':
				depth--
				if opened && depth == 0 {
					return li, true
				}
				if depth < 0 {
					return 0, false
				}
			}
		}
	}
	return 0, false
}

func editEnds(content, newStr string, prepend bool) (string, int, string, error) {
	m := newLineModel(content)
	ins := replacementLines(newStr)
	if len(ins) == 0 {
		return content, 0, "noop", nil
	}
	if prepend {
		m.lines = append(append([]string{}, ins...), m.lines...)
		return m.join(), 1, "prepend", nil
	}
	m.lines = append(m.lines, ins...)
	return m.join(), 1, "append", nil
}

func editNearestLine(content, oldStr, newStr string, line int) (string, int, string, bool) {
	if oldStr == "" {
		return "", 0, "", false
	}
	var offs []int
	for off := 0; ; {
		i := strings.Index(content[off:], oldStr)
		if i < 0 {
			break
		}
		abs := off + i
		offs = append(offs, abs)
		off = abs + len(oldStr)
	}
	if len(offs) < 2 {
		return "", 0, "", false
	}
	best, bestDist := 0, 1<<30
	for idx, abs := range offs {
		ln := 1 + strings.Count(content[:abs], "\n")
		d := ln - line
		if d < 0 {
			d = -d
		}
		if d < bestDist {
			bestDist, best = d, idx
		}
	}
	abs := offs[best]
	return content[:abs] + newStr + content[abs+len(oldStr):], 1, "old_string@nearest_line", true
}

func editNthOccurrence(content, oldStr, newStr string, n int) (string, int, string, error) {
	if oldStr == "" {
		return "", 0, "", &editError{kind: "empty", message: "old_string must not be empty"}
	}
	var offs []int
	for off := 0; ; {
		i := strings.Index(content[off:], oldStr)
		if i < 0 {
			break
		}
		abs := off + i
		offs = append(offs, abs)
		off = abs + len(oldStr)
	}
	if len(offs) == 0 {
		return "", 0, "", &editError{kind: "not_found", message: "old_string not found", closest: closestMatches(content, oldStr, 3)}
	}
	if n > len(offs) {
		return "", 0, "", &editError{kind: "range", message: fmt.Sprintf("occurrence %d out of range — old_string has only %d match(es)", n, len(offs))}
	}
	abs := offs[n-1]
	return content[:abs] + newStr + content[abs+len(oldStr):], 1, fmt.Sprintf("occurrence#%d", n), nil
}

func isFuzzyStrategy(strategy string) bool {
	switch strategy {
	case "exact", "line_range", "insert_after", "insert_after_block", "insert_before", "prepend", "append", "noop":
		return false
	}
	return !strings.HasPrefix(strategy, "occurrence")
}
