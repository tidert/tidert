package filesystem

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/tidwall/gjson"
	"github.com/tidwall/pretty"
)

func looksJSON(data []byte) bool {
	t := strings.TrimSpace(string(data))
	if len(t) == 0 || (t[0] != '{' && t[0] != '[') {
		return false
	}
	return json.Valid([]byte(t))
}

func applyJSONPatch(content string, patchRaw json.RawMessage) (string, int, error) {
	p, err := jsonpatch.DecodePatch(patchRaw)
	if err != nil {
		return "", 0, fmt.Errorf("invalid JSON Patch (RFC 6902): %w", err)
	}
	doc := []byte(content)
	if strings.TrimSpace(content) == "" {
		doc = []byte("{}")
	}
	out, err := p.ApplyIndent(doc, "  ")
	if err != nil {
		return "", 0, fmt.Errorf("patch failed: %w", err)
	}
	return string(out) + "\n", len(p), nil
}

func selectJSONPath(content, path string) (string, error) {
	gp := path
	if strings.HasPrefix(path, "/") {
		gp = jsonPointerToGJSON(path)
	}
	res := gjson.Get(content, gp)
	if !res.Exists() {
		return "", fmt.Errorf("no value at json_path %q", path)
	}
	return string(pretty.Pretty([]byte(res.Raw))), nil
}

func jsonPointerToGJSON(ptr string) string {
	ptr = strings.TrimPrefix(ptr, "/")
	if ptr == "" {
		return "@this"
	}
	parts := strings.Split(ptr, "/")
	for i, p := range parts {
		p = strings.ReplaceAll(p, "~1", "/")
		p = strings.ReplaceAll(p, "~0", "~")
		parts[i] = p
	}
	return strings.Join(parts, ".")
}

const (
	structMaxDepth    = 6
	structMaxItems    = 40
	structSalientKeys = 5
	structStrCap      = 48
)

var preferredKeys = []string{"id", "type", "name", "key", "label", "title", "role"}

func jsonStructure(content string) (string, error) {
	return jsonStructureFor("", content)
}

// jsonStructureFor prefers a geometry-aware overview for Excalidraw scenes
// (*.excalidraw or documents with an elements[] of typed shapes).
func jsonStructureFor(path, content string) (string, error) {
	var root any
	if err := json.Unmarshal([]byte(content), &root); err != nil {
		return "", fmt.Errorf("file is not valid JSON: %w", err)
	}
	if isExcalidrawPath(path) || looksExcalidraw(root) {
		if st, ok := excalidrawStructure(root); ok {
			return st, nil
		}
	}
	var b strings.Builder
	renderStruct(&b, root, 0)
	return strings.TrimRight(b.String(), "\n"), nil
}

func isExcalidrawPath(path string) bool {
	p := strings.ToLower(path)
	return strings.HasSuffix(p, ".excalidraw") || strings.HasSuffix(p, ".excalidraw.json")
}

func looksExcalidraw(root any) bool {
	m, ok := root.(map[string]any)
	if !ok {
		return false
	}
	els, ok := m["elements"].([]any)
	if !ok || len(els) == 0 {
		return false
	}
	first, ok := els[0].(map[string]any)
	if !ok {
		return false
	}
	_, hasType := first["type"]
	_, hasXY := first["x"]
	return hasType && hasXY
}

const excalStructMaxElements = 200

func excalidrawStructure(root any) (string, bool) {
	m, ok := root.(map[string]any)
	if !ok {
		return "", false
	}
	elements, ok := m["elements"].([]any)
	if !ok {
		return "", false
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Excalidraw scene overview\n")
	live, deleted := 0, 0
	typeCounts := map[string]int{}
	for _, raw := range elements {
		el, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if isTruthy(el["isDeleted"]) {
			deleted++
			continue
		}
		live++
		t, _ := el["type"].(string)
		if t == "" {
			t = "?"
		}
		typeCounts[t]++
	}
	fmt.Fprintf(&b, "elements: %d live", live)
	if deleted > 0 {
		fmt.Fprintf(&b, ", %d deleted", deleted)
	}
	fmt.Fprintf(&b, " · %s\n", plural(len(elements), "item total"))
	if len(typeCounts) > 0 {
		keys := make([]string, 0, len(typeCounts))
		for k := range typeCounts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s×%d", k, typeCounts[k]))
		}
		fmt.Fprintf(&b, "types: %s\n", strings.Join(parts, ", "))
	}
	if files, ok := m["files"].(map[string]any); ok {
		fmt.Fprintf(&b, "files: %s (binary embeds — preserve this map on edit)\n", plural(len(files), "file"))
	} else {
		fmt.Fprintf(&b, "files: (none)\n")
	}
	if as, ok := m["appState"].(map[string]any); ok {
		fmt.Fprintf(&b, "appState: viewBackgroundColor=%s gridSize=%s gridModeEnabled=%s\n",
			scalar(as["viewBackgroundColor"]), scalar(as["gridSize"]), scalar(as["gridModeEnabled"]))
	}
	fmt.Fprintf(&b, "elements[] (id type x y w×h · text/bindings) — use json_path / edit(patch) for full objects:\n")

	shown := 0
	for i, raw := range elements {
		el, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if isTruthy(el["isDeleted"]) {
			continue
		}
		if shown >= excalStructMaxElements {
			fmt.Fprintf(&b, "  … %d more live elements\n", live-shown)
			break
		}
		fmt.Fprintf(&b, "  [%d] %s\n", i, excalElementSummary(el))
		shown++
	}
	return strings.TrimRight(b.String(), "\n"), true
}

func isTruthy(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

func excalElementSummary(el map[string]any) string {
	id, _ := el["id"].(string)
	typ, _ := el["type"].(string)
	if typ == "" {
		typ = "?"
	}
	x := numOr(el["x"])
	y := numOr(el["y"])
	w := numOr(el["width"])
	h := numOr(el["height"])
	parts := []string{
		fmt.Sprintf("id:%s", quoteShort(id)),
		typ,
		fmt.Sprintf("xy:%.0f,%.0f", x, y),
		fmt.Sprintf("wh:%.0f×%.0f", w, h),
	}
	if text, ok := el["text"].(string); ok && text != "" {
		parts = append(parts, "text:"+quoteShort(text))
	}
	if name, ok := el["name"].(string); ok && name != "" {
		parts = append(parts, "name:"+quoteShort(name))
	}
	if cid, ok := el["containerId"].(string); ok && cid != "" {
		parts = append(parts, "in:"+quoteShort(cid))
	}
	if fid, ok := el["frameId"].(string); ok && fid != "" {
		parts = append(parts, "frame:"+quoteShort(fid))
	}
	if sb, ok := el["startBinding"].(map[string]any); ok {
		if eid, _ := sb["elementId"].(string); eid != "" {
			parts = append(parts, "from:"+quoteShort(eid))
		}
	}
	if eb, ok := el["endBinding"].(map[string]any); ok {
		if eid, _ := eb["elementId"].(string); eid != "" {
			parts = append(parts, "to:"+quoteShort(eid))
		}
	}
	if be, ok := el["boundElements"].([]any); ok && len(be) > 0 {
		parts = append(parts, fmt.Sprintf("bound:%d", len(be)))
	}
	return strings.Join(parts, " ")
}

func numOr(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case json.Number:
		f, _ := t.Float64()
		return f
	default:
		return 0
	}
}

func quoteShort(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 36 {
		s = s[:36] + "…"
	}
	return strconv.Quote(s)
}

func indent(d int) string { return strings.Repeat("  ", d) }

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func renderStruct(b *strings.Builder, node any, depth int) {
	switch v := node.(type) {
	case map[string]any:
		fmt.Fprintf(b, "object · %s\n", plural(len(v), "key"))
		if depth >= structMaxDepth {
			return
		}
		for _, k := range sortedKeys(v) {
			fmt.Fprintf(b, "%s%s: ", indent(depth+1), k)
			renderChild(b, v[k], depth+1)
		}
	case []any:
		fmt.Fprintf(b, "array · %s\n", plural(len(v), "item"))
		if depth >= structMaxDepth {
			return
		}
		shown := len(v)
		if shown > structMaxItems {
			shown = structMaxItems
		}
		for i := 0; i < shown; i++ {
			fmt.Fprintf(b, "%s[%d] %s\n", indent(depth+1), i, itemSummary(v[i]))
		}
		if len(v) > shown {
			fmt.Fprintf(b, "%s… %d more\n", indent(depth+1), len(v)-shown)
		}
	default:
		fmt.Fprintf(b, "%s\n", scalar(node))
	}
}

func renderChild(b *strings.Builder, node any, depth int) {
	switch node.(type) {
	case map[string]any, []any:
		renderStruct(b, node, depth)
	default:
		fmt.Fprintf(b, "%s\n", scalar(node))
	}
}

func itemSummary(node any) string {
	switch v := node.(type) {
	case map[string]any:
		fields := salientFields(v)
		return fmt.Sprintf("object · %s {%s}", plural(len(v), "key"), strings.Join(fields, ", "))
	case []any:
		return fmt.Sprintf("array · %s", plural(len(v), "item"))
	default:
		return scalar(node)
	}
}

func salientFields(m map[string]any) []string {
	var out []string
	seen := map[string]bool{}
	add := func(k string) {
		if seen[k] || len(out) >= structSalientKeys {
			return
		}
		if val, ok := m[k]; ok {
			out = append(out, fmt.Sprintf("%s:%s", k, scalar(val)))
			seen[k] = true
		}
	}
	for _, k := range preferredKeys {
		add(k)
	}
	for _, k := range sortedKeys(m) {
		if len(out) >= structSalientKeys {
			break
		}
		if _, isScalar := m[k].(map[string]any); isScalar {
			continue
		}
		if _, isArr := m[k].([]any); isArr {
			continue
		}
		add(k)
	}
	return out
}

func scalar(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case string:
		s := t
		if len(s) > structStrCap {
			s = s[:structStrCap] + "…"
		}
		return strconv.Quote(s)
	case map[string]any:
		return fmt.Sprintf("{…%d}", len(t))
	case []any:
		return fmt.Sprintf("[%d]", len(t))
	default:
		return fmt.Sprint(v)
	}
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
