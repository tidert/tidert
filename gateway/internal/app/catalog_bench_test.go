package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/config"
	"github.com/tidert/tidert/gateway/internal/providercatalog"
)

type benchUsage struct {
	prompt, completion, cacheRead, cacheWrite int64
}

func TestCatalog_Bench(t *testing.T) {
	if os.Getenv("TIDE_CATALOG_BENCH") == "" {
		t.Skip("calls real providers with real keys and costs a few cents; set TIDE_CATALOG_BENCH=1 and the providers' keys")
	}
	only := map[string]bool{}
	for _, s := range strings.Split(os.Getenv("TIDE_CATALOG_BENCH_ONLY"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			only[s] = true
		}
	}
	id := newIssuer(t)
	g := newGateway(t, func(c *config.Config) {
		id.trust(c)
		c.PriceCatalogs = "on"
	})
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	user := bearer(id.token(t, "bench"))
	all := providercatalog.All()
	proofs := map[string]*providercatalog.Proof{}
	var lines []string
	for _, p := range all {
		if len(only) > 0 && !only[p.Slug] {
			continue
		}
		key := ""
		if p.Auth == "api_key" {
			if key = os.Getenv(p.EnvVar); key == "" {
				continue
			}
		} else if !reachable(p.BaseURL) {
			continue
		}
		if params := p.Params(); len(params) > 0 {
			values := map[string]string{}
			missing := ""
			for _, k := range params {
				name := "TIDE_BENCH_" + strings.ToUpper(p.Slug+"_"+k)
				if values[k] = os.Getenv(name); values[k] == "" {
					missing = name
				}
			}
			if missing != "" {
				t.Errorf("%s needs %s to be benched", p.Slug, missing)
				continue
			}
			p.BaseURL = p.Fill(values)
		}
		proof, notes := benchProvider(g, p, key, user)
		proofs[p.Slug] = proof
		lines = append(lines, fmt.Sprintf("%-14s %-40s %-50s %s", p.Slug, proof.Model, strings.Join(proof.Features, ","), strings.Join(notes, "; ")))
	}
	t.Log("\n" + strings.Join(lines, "\n"))
	if len(proofs) == 0 {
		t.Fatal("no provider was benched: no key was set")
	}
	for slug, pr := range proofs {
		if pr.Model == "" || len(pr.Features) == 0 {
			delete(proofs, slug)
			t.Errorf("%s proved nothing: see its line above; its entry is left as it was", slug)
		}
	}
	if os.Getenv("TIDE_CATALOG_BENCH_WRITE") == "" {
		return
	}
	for i := range all {
		if pr, ok := proofs[all[i].Slug]; ok {
			if len(pr.Features) == 0 {
				all[i].Proven = nil
			} else {
				all[i].Proven = pr
			}
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(all); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("../providercatalog/providers.json", bytes.TrimRight(buf.Bytes(), "\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func reachable(base string) bool {
	c := http.Client{Timeout: time.Second}
	resp, err := c.Get(base + "/models")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var list struct {
		Data []json.RawMessage `json:"data"`
	}
	return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&list) == nil && len(list.Data) > 0
}

func benchProvider(g *gateway, p providercatalog.Provider, key string, user []string) (*providercatalog.Proof, []string) {
	proof := &providercatalog.Proof{Date: time.Now().UTC().Format("2006-01-02")}
	var notes []string
	note := func(f string, a ...any) { notes = append(notes, fmt.Sprintf(f, a...)) }
	g.admin("POST", "/admin/providers", map[string]any{"slug": p.Slug, "name": p.Name, "base_url": p.BaseURL, "compat": p.Compat, "auth_type": "api_key", "env_var": p.EnvVar})
	if key == "" {
		key = "none"
	}
	g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": p.Slug, "label": "bench", "raw_value": key})

	model := os.Getenv("TIDE_BENCH_MODEL_" + strings.ToUpper(strings.ReplaceAll(p.Slug, "-", "_")))
	if model == "" && p.Proven != nil {
		model = p.Proven.Model
	}
	if model == "" {
		var why string
		if model, why = cheapestModel(g, p.Slug); model == "" {
			note("%s", why)
			return proof, notes
		}
	} else {
		g.do("POST", "/admin/providers/"+p.Slug+"/models", map[string]any{"models": []string{model}}, g.adminAuth...)
	}
	if model == "" {
		note("no model to test with: none of its models is in the public price lists; set TIDE_BENCH_MODEL_%s", strings.ToUpper(p.Slug))
		return proof, notes
	}
	proof.Model = model
	add := func(f string) { proof.Features = append(proof.Features, f) }

	text := func(prompt string, extra map[string]any) (int, map[string]any) {
		body := map[string]any{"model": model, "max_tokens": 300, "messages": []any{map[string]any{"role": "user", "content": prompt}}}
		for k, v := range extra {
			body[k] = v
		}
		code, out := g.do("POST", "/v1/chat/completions", body, user...)
		var m map[string]any
		_ = json.Unmarshal(out, &m)
		if code != 200 {
			note("%s: %d %s", prompt[:min(len(prompt), 20)], code, firstLine(string(out)))
		}
		return code, m
	}

	before := benchCount(g, model)
	if code, m := text("Reply with the single word: ok", nil); code == 200 && answerOf(m) != "" {
		if u, ok := benchLast(g, model, before); ok && u.prompt > 0 && u.completion > 0 {
			add(providercatalog.FeatureChat)
		} else {
			note("chat answered but its tokens were not recorded")
		}
	}

	before = benchCount(g, model)
	code, events := g.stream(map[string]any{"model": model, "max_tokens": 300, "stream_options": map[string]any{"include_usage": true}, "messages": []any{map[string]any{"role": "user", "content": "Count from 1 to 5."}}}, user...)
	if code == 200 && len(events) > 1 {
		if u, ok := benchLast(g, model, before); ok && u.prompt > 0 && u.completion > 0 {
			add(providercatalog.FeatureStream)
		} else {
			note("stream answered but its tokens were not recorded")
		}
	} else {
		note("stream: %d, %d events", code, len(events))
	}

	tool := []any{map[string]any{"type": "function", "function": map[string]any{"name": "get_weather", "description": "Weather of a city", "parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}}}}}
	for _, choice := range []any{"required", "auto"} {
		code, m := text("What is the weather in Paris? Use the tool.", map[string]any{"tools": tool, "tool_choice": choice})
		if code == 200 && hasToolCall(m) {
			add(providercatalog.FeatureTools)
			break
		}
	}

	img := redSquare()
	if code, m := text("x", map[string]any{"messages": []any{map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "What color is this square? Answer with one word."},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}},
	}}}}); code == 200 && strings.Contains(strings.ToLower(answerOf(m)), "red") {
		add(providercatalog.FeatureVision)
	}

	long := longPrompt()
	var read, write bool
	for _, marked := range []bool{true, false} {
		sys := any(long)
		if marked {
			sys = []any{map[string]any{"type": "text", "text": long, "cache_control": map[string]any{"type": "ephemeral"}}}
		}
		ok := true
		for i := 0; i < 3 && ok && !read; i++ {
			before = benchCount(g, model)
			code, _ := text("y", map[string]any{"max_tokens": 5, "messages": []any{map[string]any{"role": "system", "content": sys}, map[string]any{"role": "user", "content": "Say ok."}}})
			if code != 200 {
				ok = false
				break
			}
			if u, got := benchLast(g, model, before); got {
				read = read || u.cacheRead > 0
				write = write || u.cacheWrite > 0
			}
			time.Sleep(2 * time.Second)
		}
		if read || ok {
			break
		}
	}
	if read {
		add(providercatalog.FeatureCacheRead)
	}
	if write {
		add(providercatalog.FeatureCacheWrite)
	}
	return proof, notes
}

func cheapestModel(g *gateway, slug string) (string, string) {
	code, out := g.do("GET", "/admin/providers/"+slug+"/upstream-models", nil, g.adminAuth...)
	var ups map[string]any
	_ = json.Unmarshal(out, &ups)
	rows, _ := ups["rows"].([]any)
	if code != 200 || len(rows) == 0 {
		return "", fmt.Sprintf("could not list its models with this key, check the key: %d %s", code, firstLine(string(out)))
	}
	var ids []string
	for _, r := range rows {
		id, _ := r.(map[string]any)["id"].(string)
		low := strings.ToLower(id)
		if id == "" || slices.ContainsFunc([]string{"embed", "whisper", "tts", "audio", "image", "moderation", "guard", "rerank", "transcribe", "realtime", "search", "dall-e", "imagen", "veo", "lyria", "speech", "ocr"}, func(s string) bool { return strings.Contains(low, s) }) {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) > 200 {
		ids = ids[:200]
	}
	if len(ids) == 0 {
		return "", "it lists no chat model"
	}
	g.do("POST", "/admin/providers/"+slug+"/models", map[string]any{"models": ids}, g.adminAuth...)
	best, bestCost := "", 0.0
	ms := g.admin("GET", "/admin/models", nil)
	list, _ := ms["rows"].([]any)
	for _, r := range list {
		m := r.(map[string]any)
		if m["provider_slug"] != slug {
			continue
		}
		in, _ := m["cost_per_1k_input_tokens"].(float64)
		out, _ := m["cost_per_1k_output_tokens"].(float64)
		if in <= 0 || out <= 0 {
			continue
		}
		if c := in + out; best == "" || c < bestCost {
			best, bestCost = m["alias"].(string), c
		}
	}
	if best == "" {
		return "", fmt.Sprintf("none of its %d models is in the public price lists; set TIDE_BENCH_MODEL_%s", len(ids), strings.ToUpper(strings.ReplaceAll(slug, "-", "_")))
	}
	return best, ""
}

func benchCount(g *gateway, model string) int {
	var n int
	_ = g.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM gateway_usage_events WHERE model = $1`, model).Scan(&n)
	return n
}

func benchLast(g *gateway, model string, before int) (benchUsage, bool) {
	var u benchUsage
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if benchCount(g, model) > before {
			err := g.pool.QueryRow(context.Background(), `SELECT prompt_tokens, completion_tokens, cache_read_tokens, cache_write_tokens FROM gateway_usage_events WHERE model = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, model).Scan(&u.prompt, &u.completion, &u.cacheRead, &u.cacheWrite)
			return u, err == nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return u, false
}

func answerOf(m map[string]any) string {
	ch, _ := m["choices"].([]any)
	if len(ch) == 0 {
		return ""
	}
	msg, _ := ch[0].(map[string]any)["message"].(map[string]any)
	s, _ := msg["content"].(string)
	if s == "" {
		s, _ = msg["reasoning_content"].(string)
	}
	return s
}

func hasToolCall(m map[string]any) bool {
	ch, _ := m["choices"].([]any)
	if len(ch) == 0 {
		return false
	}
	msg, _ := ch[0].(map[string]any)["message"].(map[string]any)
	calls, _ := msg["tool_calls"].([]any)
	return len(calls) > 0
}

func redSquare() string {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for x := 0; x < 64; x++ {
		for y := 0; y < 64; y++ {
			img.Set(x, y, color.RGBA{220, 20, 20, 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func longPrompt() string {
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	var b strings.Builder
	b.WriteString("Session " + hex.EncodeToString(nonce) + ". You are a support assistant for a fictional shop. Rules follow.\n")
	for i := 1; b.Len() < 12000; i++ {
		fmt.Fprintf(&b, "Rule %d: when a customer asks about order %d, check the order status, the delivery address and the payment state before answering, and never promise a date you cannot see.\n", i, 1000+i*7)
	}
	return b.String()
}
