package filesystem

import (
	"fmt"
	"regexp"
	"strings"
)

const outlineMaxEntries = 500

var outlinePatterns = []*regexp.Regexp{
	regexp.MustCompile(`^\s*(func|type|const|var)\s`),
	regexp.MustCompile(`^\s*(async\s+)?(def|class)\s`),
	regexp.MustCompile(`^\s*(export\s+)?(default\s+)?(async\s+)?function[\s*]`),
	regexp.MustCompile(`^\s*(export\s+)?(default\s+)?(abstract\s+)?class\s`),
	regexp.MustCompile(`^\s*(export\s+)?(interface|enum|struct|trait|impl|module)\s`),
	regexp.MustCompile(`^\s*(export\s+)?(const|let|var)\s+\w+\s*=\s*(async\s*)?\(?[^=]*=>`),
	regexp.MustCompile(`^\s*(public|private|protected|internal|static|fn)\b.*\(`),
	regexp.MustCompile(`^#{1,6}\s`),
}

func matchesOutline(line string) bool {
	for _, re := range outlinePatterns {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

func outlineOf(content string) (string, int) {
	lines := splitLines(content)
	var b strings.Builder
	width := len(fmt.Sprintf("%d", len(lines)))
	if width < 4 {
		width = 4
	}
	n := 0
	for i, l := range lines {
		if strings.TrimSpace(l) == "" || !matchesOutline(l) {
			continue
		}
		if n >= outlineMaxEntries {
			fmt.Fprintf(&b, "… (outline truncated at %d entries — read a line range for detail)\n", outlineMaxEntries)
			break
		}
		t := strings.TrimRight(l, " \t")
		if len(t) > 200 {
			t = t[:200] + " …"
		}
		fmt.Fprintf(&b, "%*d\t%s\n", width, i+1, t)
		n++
	}
	return b.String(), n
}
