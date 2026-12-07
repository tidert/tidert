package tui

import (
	"encoding/json"
	"fmt"
	"strings"
)

func formatToolResult(p map[string]any) string {
	if e := payloadStr(p, "error"); e != "" {
		return e
	}
	raw := payloadPartsText(p)
	if raw == "" {
		raw = payloadStr(p, "output")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	switch stripModulePrefix(toolDisplayName(p)) {
	case "bash", "run", "exec", "shell":
		return formatShellOutput(raw)
	case "glob":
		return formatGlobOutput(raw)
	case "grep", "search":
		return formatGrepOutput(raw)
	case "write", "edit", "multi_edit":
		return formatMutationOutput(raw)
	case "background_run":
		return formatBackgroundOutput(raw)
	case "run_parallel":
		return formatParallelOutput(raw)
	default:
		return raw
	}
}

func formatParallelOutput(raw string) string {
	m, ok := asJSONObject(raw)
	if !ok {
		return raw
	}
	arr, ok := m["results"].([]any)
	if !ok {
		return raw
	}
	var lines []string
	for _, e := range arr {
		r, _ := e.(map[string]any)
		if r == nil {
			continue
		}
		name := stripModulePrefix(mapStr(r, "name"))
		glyph := "·"
		switch mapStr(r, "status") {
		case "completed", "done", "ok", "success":
			glyph = "✓"
		case "errored", "error", "failed", "cancelled":
			glyph = "✗"
		}
		line := glyph + " " + name
		if e := mapStr(r, "error"); e != "" {
			line += " — " + oneLine(e, 60)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return raw
	}
	return strings.Join(lines, "\n")
}

func formatBackgroundOutput(raw string) string {
	m, ok := asJSONObject(raw)
	if !ok {
		return raw
	}
	var parts []string
	if name := mapStr(m, "name"); name != "" {
		parts = append(parts, strings.ReplaceAll(name, "__", "."))
	}
	if state := mapStr(m, "state"); state != "" {
		parts = append(parts, state)
	} else if status := mapStr(m, "status"); status != "" {
		parts = append(parts, status)
	}
	if id := mapStr(m, "task_id"); id != "" {
		if i := strings.IndexByte(id, '-'); i > 0 {
			id = id[:i]
		}
		parts = append(parts, id)
	}
	if len(parts) == 0 {
		return raw
	}
	return strings.Join(parts, " · ")
}

func asJSONObject(raw string) (map[string]any, bool) {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, false
	}
	return m, true
}

func formatShellOutput(raw string) string {
	m, ok := asJSONObject(raw)
	if !ok {
		return raw
	}
	stdout := strings.TrimRight(mapStr(m, "stdout"), "\n")
	stderr := strings.TrimRight(mapStr(m, "stderr"), "\n")
	var b strings.Builder
	if stdout != "" {
		b.WriteString(stdout)
	}
	if stderr != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(stderr)
	}
	if code, okc := mapInt(m, "exit_code"); okc && code != 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "exit %d", code)
	}
	if b.Len() == 0 {
		return "(no output)"
	}
	return b.String()
}

func formatGlobOutput(raw string) string {
	m, ok := asJSONObject(raw)
	if !ok {
		return raw
	}
	files := mapStrSlice(m["files"])
	if len(files) == 0 {
		if c, okc := mapInt(m, "count"); okc {
			return fmt.Sprintf("%d files", c)
		}
		return "(no matches)"
	}
	out := strings.Join(files, "\n")
	if truncated, _ := m["truncated"].(bool); truncated {
		out += "\n…"
	}
	return out
}

func formatGrepOutput(raw string) string {
	m, ok := asJSONObject(raw)
	if !ok {
		return raw
	}
	if arr, isArr := m["matches"].([]any); isArr {
		var lines []string
		for _, e := range arr {
			mm, _ := e.(map[string]any)
			if mm == nil {
				continue
			}
			file := mapStr(mm, "file")
			ln, _ := mapInt(mm, "line")
			text := strings.TrimSpace(mapStr(mm, "text"))
			lines = append(lines, fmt.Sprintf("%s:%d  %s", file, ln, text))
		}
		if truncated, _ := m["truncated"].(bool); truncated {
			lines = append(lines, "…")
		}
		if len(lines) > 0 {
			return strings.Join(lines, "\n")
		}
	}
	if files := mapStrSlice(m["files"]); len(files) > 0 {
		return strings.Join(files, "\n")
	}
	if c, okc := mapInt(m, "count"); okc {
		return fmt.Sprintf("%d matches", c)
	}
	return "(no matches)"
}

func formatMutationOutput(raw string) string {
	m, ok := asJSONObject(raw)
	if !ok {
		return raw
	}
	if action := mapStr(m, "action"); action != "" {
		if b, okb := mapInt(m, "bytes"); okb {
			return fmt.Sprintf("%s · %d bytes", action, b)
		}
		return action
	}
	if r, okr := mapInt(m, "replacements"); okr {
		if r == 1 {
			return "1 replacement"
		}
		return fmt.Sprintf("%d replacements", r)
	}
	return raw
}

func mapInt(m map[string]any, key string) (int, bool) {
	switch v := m[key].(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	case int64:
		return int(v), true
	}
	return 0, false
}

func mapStrSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
