package mcp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/pkg/module"
)

func TestProbeRealServers(t *testing.T) {
	npx := func(pkg string, args ...any) map[string]any {
		return map[string]any{"transport": "stdio", "command": "npx", "args": append([]any{"-y", "--silent", pkg}, args...), "timeout": 60}
	}
	uvx := func(pkg string, args ...any) map[string]any {
		return map[string]any{"transport": "stdio", "command": "uvx", "args": append([]any{pkg}, args...), "timeout": 60}
	}
	web := func(url string) map[string]any {
		return map[string]any{"transport": "streamable_http", "url": url, "timeout": 40}
	}
	dir := t.TempDir()
	_ = os.WriteFile(dir+"/note.txt", []byte("hello from a file"), 0o644)
	every := [][2]string{
		{"echo", `{"message":"hi"}`}, {"get-sum", `{"a":2,"b":3}`}, {"get-tiny-image", `{}`}, {"get-structured-content", `{"location":"New York"}`},
		{"get-annotated-message", `{"messageType":"success","includeImage":true}`}, {"get-resource-links", `{"count":2}`},
		{"get-resource-reference", `{"resourceType":"Text","resourceId":1}`}, {"get-resource-reference", `{"resourceType":"Blob","resourceId":1}`},
		{"trigger-long-running-operation", `{"duration":2,"steps":4}`}, {"trigger-elicitation-request", `{}`}, {"trigger-url-elicitation", `{}`},
		{"simulate-research-query", `{"topic":"tea"}`}, {"get-env-nope", `{}`}, {"get-sum", `{"a":"x"}`},
	}
	for _, s := range []struct {
		name  string
		cfg   map[string]any
		calls [][2]string
	}{
		{"everything-stdio", npx("@modelcontextprotocol/server-everything", "stdio"), every},
		{"everything-http", web("http://127.0.0.1:3001/mcp"), every},
		{"everything-sse", map[string]any{"transport": "sse", "url": "http://127.0.0.1:3002/sse", "timeout": 40}, every[:5]},
		{"filesystem", npx("@modelcontextprotocol/server-filesystem", dir), [][2]string{{"list_directory", `{"path":"` + dir + `"}`}, {"read_text_file", `{"path":"` + dir + `/note.txt"}`}, {"read_text_file", `{"path":"/etc/passwd"}`}}},
		{"memory", npx("@modelcontextprotocol/server-memory"), [][2]string{{"read_graph", `{}`}}},
		{"thinking", npx("@modelcontextprotocol/server-sequential-thinking"), [][2]string{{"sequentialthinking", `{"thought":"a","nextThoughtNeeded":false,"thoughtNumber":1,"totalThoughts":1}`}}},
		{"time-python", uvx("mcp-server-time"), [][2]string{{"get_current_time", `{"timezone":"Europe/Paris"}`}}},
		{"git-python", uvx("mcp-server-git"), [][2]string{{"git_status", `{"repo_path":"."}`}}},
		{"deepwiki", web("https://mcp.deepwiki.com/mcp"), [][2]string{{"read_wiki_structure", `{"repoName":"modelcontextprotocol/go-sdk"}`}}},
		{"microsoft-learn", web("https://learn.microsoft.com/api/mcp"), [][2]string{{"microsoft_docs_search", `{"query":"azure functions timeout"}`}}},
		{"context7", web("https://mcp.context7.com/mcp"), nil},
		{"huggingface", web("https://huggingface.co/mcp"), nil},
		{"gitmcp", web("https://gitmcp.io/docs"), nil},
		{"cloudflare-docs", web("https://docs.mcp.cloudflare.com/mcp"), nil},
		{"github-needs-token", web("https://api.githubcopilot.com/mcp/"), nil},
		{"linear-needs-token", web("https://mcp.linear.app/mcp"), nil},
	} {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			m := New()
			t.Cleanup(func() { m.pool.shutdown(context.Background()) })
			ctx := module.WithModuleConfig(t.Context(), map[string]any{"servers": map[string]any{"s": s.cfg}})
			start := time.Now()
			specs := m.LiveTools(ctx)
			names := []string{}
			for _, sp := range specs {
				names = append(names, strings.TrimPrefix(sp.Name, "mcp_s__"))
			}
			proto, why := "", ""
			m.pool.mu.RLock()
			for _, e := range m.pool.entries {
				why = e.errMsg
				if sc, ok := e.conn.(*sharedConn); ok {
					if c, ok := sc.mcpConn.(*conn); ok && c.session.InitializeResult() != nil {
						proto = c.session.InitializeResult().ProtocolVersion
					}
				}
			}
			m.pool.mu.RUnlock()
			t.Logf("PROBE %s: %d tools in %s, protocol %s, error %q: %v", s.name, len(specs), time.Since(start).Round(time.Millisecond), proto, why, names)
			start = time.Now()
			m.LiveTools(ctx)
			t.Logf("PROBE %s: listed again in %s", s.name, time.Since(start).Round(time.Microsecond))
			for _, c := range s.calls {
				start = time.Now()
				res, err := m.Invoke(ctx, "mcp_s__"+c[0], []byte(c[1]))
				raw, _ := json.Marshal(res.Data)
				parts := ""
				for _, p := range res.OutputParts {
					parts += string(p.Kind) + ":" + p.Mime + " "
				}
				if len(raw) > 700 {
					raw = append(raw[:700:700], []byte("…")...)
				}
				meta, _ := json.Marshal(res.Metadata)
				if len(meta) > 300 {
					meta = meta[:300]
				}
				t.Logf("PROBE %s.%s %s: ok=%v err=%v %q in %s parts[%s] files=%d meta=%s\n      %s", s.name, c[0], c[1], res.Success, err, res.Error, time.Since(start).Round(time.Millisecond), parts, len(res.Files), meta, raw)
			}
		})
	}
}
