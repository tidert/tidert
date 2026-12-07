//go:build mcpintegration

package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProbeConfig_HTTPAndSSE_ExternalStyle(t *testing.T) {
	httpSrv := httptest.NewServer(mcpsdk.NewStreamableHTTPHandler(
		func(*http.Request) *mcpsdk.Server { return newEchoServer() },
		&mcpsdk.StreamableHTTPOptions{JSONResponse: true},
	))
	t.Cleanup(httpSrv.Close)

	sseSrv := httptest.NewServer(mcpsdk.NewSSEHandler(
		func(*http.Request) *mcpsdk.Server { return newEchoServer() }, nil,
	))
	t.Cleanup(sseSrv.Close)

	for _, c := range []struct {
		name, transport, url string
	}{
		{"streamable_http", "streamable_http", httpSrv.URL},
		{"sse", "sse", sseSrv.URL},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			res := ProbeConfig(ctx, ProbeInput{Transport: c.transport, URL: c.url, Timeout: 15 * time.Second})
			if !res.OK {
				t.Fatalf("probe failed: %s", res.Error)
			}
			if res.ToolCount < 1 {
				t.Fatalf("expected tools, got %+v", res)
			}
			found := false
			for _, n := range res.ToolNames {
				if n == "echo" {
					found = true
				}
			}
			if !found {
				t.Fatalf("echo missing: %+v", res.ToolNames)
			}
			t.Logf("%s ok tools=%v", c.transport, res.ToolNames)
		})
	}
}

func TestRegistryBrowse_HundredsNotJustCatalog(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	seen := map[string]bool{}
	var cursor string
	pages := 0
	for pages < 12 {
		batch, next := RegistryBrowse(ctx, "", cursor, 100)
		pages++
		if len(batch) == 0 {
			t.Logf("page=%d empty (cursor=%q)", pages, cursor)
			break
		}
		for _, r := range batch {
			if r.Source != "registry" {
				t.Fatalf("expected registry source, got %q for %s", r.Source, r.ServerID)
			}
			seen[r.ServerID] = true
		}
		t.Logf("page=%d batch=%d unique=%d next=%v", pages, len(batch), len(seen), next != "")
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) < 200 {
		t.Fatalf("want >=200 unique registry servers, got %d (pages=%d)", len(seen), pages)
	}
	if cat := len(CatalogList()); len(seen) <= cat {
		t.Fatalf("registry unique=%d not larger than fluxrt catalog=%d", len(seen), cat)
	}
	t.Logf("registry browse unique=%d catalog=%d", len(seen), len(CatalogList()))
}

func TestProbeConfig_Stdio_NPM_Memory(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res := ProbeConfig(ctx, ProbeInput{
		Transport: "stdio",
		Command:   "npx",
		Args:      []string{"-y", "@modelcontextprotocol/server-memory"},
		Timeout:   75 * time.Second,
	})
	if !res.OK {
		t.Fatalf("stdio memory probe failed: %s", res.Error)
	}
	if res.ToolCount < 1 {
		t.Fatalf("memory server returned no tools: %+v", res)
	}
	t.Logf("memory tools=%d names=%v", res.ToolCount, res.ToolNames)
}

func TestProbeConfig_Stdio_NPM_Everything(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res := ProbeConfig(ctx, ProbeInput{
		Transport: "stdio",
		Command:   "npx",
		Args:      []string{"-y", "@modelcontextprotocol/server-everything"},
		Timeout:   75 * time.Second,
	})
	if !res.OK {
		t.Fatalf("stdio everything probe failed: %s", res.Error)
	}
	if res.ToolCount < 1 {
		t.Fatalf("everything server returned no tools: %+v", res)
	}
	n := min(8, len(res.ToolNames))
	t.Logf("everything tools=%d sample=%v", res.ToolCount, res.ToolNames[:n])
}

func TestProbeConfig_RemoteHTTP_FromRegistryRemotes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	tried := 0
	okCount := 0
	var okNames []string
	var failSamples []string
	var cursor string
	for page := 0; page < 6 && tried < 15; page++ {
		servers, next := listRegistry(ctx, "", cursor, 100)
		if len(servers) == 0 {
			break
		}
		for _, s := range servers {
			if tried >= 15 {
				break
			}
			for _, remote := range s.Remotes {
				if tried >= 15 {
					break
				}
				u := strings.TrimSpace(remote.URL)
				if u == "" {
					continue
				}
				tr := strings.ToLower(remote.transport())
				switch {
				case strings.Contains(tr, "sse"):
					tr = "sse"
				default:
					tr = "streamable_http"
				}
				tried++
				pctx, pcancel := context.WithTimeout(ctx, 12*time.Second)
				pres := ProbeConfig(pctx, ProbeInput{
					Transport: tr,
					URL:       u,
					Timeout:   10 * time.Second,
				})
				pcancel()
				id := registryBrowseID(s.Name)
				if pres.OK {
					okCount++
					okNames = append(okNames, fmt.Sprintf("%s(%d)", id, pres.ToolCount))
					t.Logf("REMOTE OK %s tools=%d url=%s", id, pres.ToolCount, u)
				} else {
					msg := pres.Error
					if len(msg) > 140 {
						msg = msg[:140]
					}
					failSamples = append(failSamples, id+": "+msg)
					t.Logf("REMOTE FAIL %s: %s", id, msg)
				}
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}

	t.Logf("remote probes tried=%d ok=%d fails=%d ok=%v", tried, okCount, len(failSamples), okNames)
	if tried == 0 {
		t.Fatal("expected remote URLs in official registry")
	}
	// Remotes often need auth — soft pass if dial path exercised.
	if okCount == 0 {
		n := min(5, len(failSamples))
		t.Logf("no public remotes answered tools/list; sample fails: %v", failSamples[:n])
	}
}
