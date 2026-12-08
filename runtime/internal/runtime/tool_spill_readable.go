package runtime

import (
	"fmt"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/toolname"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

var spillReaders = map[string]bool{"filesystem.read": true, "filesystem.grep": true, "fs.read": true}

func canReadSpilledFiles(specs ...[]llm.ToolSpec) bool {
	for _, list := range specs {
		for _, t := range list {
			canonical := t.Canonical
			if canonical == "" {
				canonical = toolname.Canonicalize(t.Name)
			}
			if spillReaders[canonical] || spillReaders[t.Name] {
				return true
			}
		}
	}
	return false
}

func boundOversizedToolResult(workdir, callID, toolName string, parts []sessionstore.MessagePart, readable bool) ([]sessionstore.MessagePart, bool) {
	if readable {
		return spillOversizedToolResult(workdir, callID, toolName, parts)
	}
	total := 0
	for _, p := range parts {
		if p.Type != "" && p.Type != "text" {
			return parts, false
		}
		total += len(p.Text)
	}
	if total <= toolSpillThresholdBytes {
		return parts, false
	}
	var b strings.Builder
	b.Grow(total)
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	full := b.String()
	head, tail := spillHeadTail(full, toolSpillHeadBytes, toolSpillTailBytes)
	note := fmt.Sprintf("\n\n[… output cut: %s in all, only its start and end are kept. To see the rest, ask the tool for less: a filter, a page, a limit or a narrower query …]\n\n", humanBytes(total))
	return []sessionstore.MessagePart{{Type: "text", Text: head + note + tail}}, true
}
