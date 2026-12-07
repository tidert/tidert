package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/config"
)

// The reconciliation runs against real models through Vercel AI Gateway when
// ~/.config/fluxrt/vercel-ai-gateway.env holds AI_GATEWAY_API_KEY. It sends
// real requests through our gateway, then compares what our gateway billed
// with what Vercel billed for the same generation.

const vercelBase = "https://ai-gateway.vercel.sh/v1"

func vercelKey(t *testing.T) string {
	t.Helper()
	home, _ := os.UserHomeDir()
	raw, err := os.ReadFile(filepath.Join(home, ".config", "fluxrt", "vercel-ai-gateway.env"))
	if err != nil {
		t.Skip("no Vercel AI Gateway key file")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "AI_GATEWAY_API_KEY="); ok && v != "" {
			return v
		}
	}
	t.Skip("the key file has no AI_GATEWAY_API_KEY")
	return ""
}

type vercelModel struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Eligibility struct {
		Status string `json:"status"`
	} `json:"model_eligibility"`
	Pricing struct {
		Input      string `json:"input"`
		Output     string `json:"output"`
		CacheRead  string `json:"input_cache_read"`
		CacheWrite string `json:"input_cache_write"`
	} `json:"pricing"`
}

func perMillion(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f * 1e6
}

func vercelCatalog(t *testing.T, key string) map[string]vercelModel {
	t.Helper()
	req, _ := http.NewRequest("GET", vercelBase+"/models?include_availability", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Data []vercelModel `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	out := map[string]vercelModel{}
	for _, m := range body.Data {
		if m.Type == "language" && m.Eligibility.Status == "eligible" {
			out[m.ID] = m
		}
	}
	return out
}

// pick takes the first wanted model this account may use, else the cheapest
// usable model of the same creator.
func pick(t *testing.T, cat map[string]vercelModel, wanted ...string) vercelModel {
	t.Helper()
	for _, id := range wanted {
		if m, ok := cat[id]; ok {
			return m
		}
	}
	creator := strings.SplitN(wanted[0], "/", 2)[0] + "/"
	var best vercelModel
	for id, m := range cat {
		if strings.HasPrefix(id, creator) && perMillion(m.Pricing.Input) > 0 &&
			(best.ID == "" || perMillion(m.Pricing.Input) < perMillion(best.Pricing.Input)) {
			best = m
		}
	}
	if best.ID == "" {
		t.Skipf("no usable %s model for this account", creator)
	}
	return best
}

type vercelGeneration struct {
	TotalCost        float64 `json:"total_cost"`
	MarketCost       float64 `json:"market_cost"`
	Prompt           int     `json:"tokens_prompt"`
	Completion       int     `json:"tokens_completion"`
	NativePrompt     int     `json:"native_tokens_prompt"`
	NativeCompletion int     `json:"native_tokens_completion"`
	Reasoning        int     `json:"native_tokens_reasoning"`
	Cached           int     `json:"native_tokens_cached"`
	CacheCreation    int     `json:"native_tokens_cache_creation"`
	WebSearch        int     `json:"billable_web_search_calls"`
	Provider         string  `json:"provider_name"`
}

func lookupGeneration(t *testing.T, key, id string) vercelGeneration {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		req, _ := http.NewRequest("GET", vercelBase+"/generation?id="+id, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				var out struct {
					Data vercelGeneration `json:"data"`
				}
				if err := json.Unmarshal(b, &out); err != nil {
					t.Fatalf("generation %s: %s", id, b)
				}
				return out.Data
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("Vercel never returned generation %s", id)
		}
		time.Sleep(3 * time.Second)
	}
}

// generationID finds Vercel's gen_ id in what our gateway returned.
func generationID(t *testing.T, raw []byte) string {
	t.Helper()
	i := bytes.Index(raw, []byte("gen_"))
	if i < 0 {
		t.Fatalf("no Vercel generation id in the response: %.300s", raw)
	}
	j := i + 4
	for j < len(raw) && (raw[j] >= '0' && raw[j] <= '9' || raw[j] >= 'A' && raw[j] <= 'Z' || raw[j] >= 'a' && raw[j] <= 'z') {
		j++
	}
	return string(raw[i:j])
}

func longContext() string {
	var b strings.Builder
	for i := 0; b.Len() < 9000; i++ {
		fmt.Fprintf(&b, "Clause %d: the supplier delivers the goods within %d days, and any delay above %d days gives the buyer a credit of %d percent. ", i, 10+i%20, 3+i%7, 1+i%5)
	}
	return b.String()
}

func TestVercel_OurBillMatchesWhatTheProviderBilled(t *testing.T) {
	key := vercelKey(t)
	cat := vercelCatalog(t, key)
	models := []vercelModel{
		pick(t, cat, "openai/gpt-4.1-nano", "openai/gpt-5-nano", "openai/gpt-4o-mini"),
		pick(t, cat, "anthropic/claude-haiku-4.5", "anthropic/claude-3.5-haiku", "anthropic/claude-3-haiku"),
		pick(t, cat, "google/gemini-2.5-flash-lite", "google/gemini-2.0-flash-lite", "google/gemini-2.5-flash"),
	}

	id := newIssuer(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/providers", map[string]any{"slug": "vercel", "name": "Vercel AI Gateway", "base_url": vercelBase, "compat": "openai_compat", "auth_type": "api_key"})
	cred := g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": "vercel", "label": "vercel", "raw_value": key})
	for i, m := range models {
		alias := fmt.Sprintf("real-%d", i)
		g.admin("POST", "/admin/models", map[string]any{"alias": alias, "provider_slug": "vercel", "real_model_id": m.ID,
			"cost_per_1k_input_tokens": perMillion(m.Pricing.Input) / 1000, "cost_per_1k_output_tokens": perMillion(m.Pricing.Output) / 1000,
			"cost_per_1k_cache_read_tokens": perMillion(m.Pricing.CacheRead) / 1000, "cost_per_1k_cache_write_tokens": perMillion(m.Pricing.CacheWrite) / 1000,
			"max_context_tokens": 128000})
		g.admin("POST", "/admin/routes", map[string]any{"model_alias": alias, "credential_id": cred["id"], "priority": 1,
			"provider_slug": "vercel", "real_model_id": m.ID, "compat": "openai_compat", "base_url": vercelBase})
	}

	type call struct {
		name   string
		body   map[string]any
		stream bool
	}
	ctxText := longContext()
	tool := []any{map[string]any{"type": "function", "function": map[string]any{"name": "get_weather", "description": "Weather of a city",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}}}}}
	var report []string
	mismatches := 0
	for i, m := range models {
		alias := fmt.Sprintf("real-%d", i)
		calls := []call{
			{"unary", map[string]any{"model": alias, "max_tokens": 30, "messages": []any{map[string]any{"role": "user", "content": "Say hello in five words."}}}, false},
			{"stream", map[string]any{"model": alias, "max_tokens": 30, "messages": []any{map[string]any{"role": "user", "content": "Count from 1 to 10."}}}, true},
			{"tool", map[string]any{"model": alias, "max_tokens": 60, "tools": tool, "messages": []any{map[string]any{"role": "user", "content": "What is the weather in Lyon? Use the tool."}}}, false},
			{"long", map[string]any{"model": alias, "max_tokens": 20, "messages": []any{map[string]any{"role": "system", "content": ctxText}, map[string]any{"role": "user", "content": "How many days for clause 3?"}}}, false},
			{"long-again", map[string]any{"model": alias, "max_tokens": 20, "messages": []any{map[string]any{"role": "system", "content": ctxText}, map[string]any{"role": "user", "content": "How many days for clause 4?"}}}, true},
		}
		if strings.HasPrefix(m.ID, "anthropic/") {
			big := strings.Repeat(ctxText+" ", 5)
			cached := []any{map[string]any{"type": "text", "text": big, "cache_control": map[string]any{"type": "ephemeral"}}}
			calls = append(calls,
				call{"cache-write", map[string]any{"model": alias, "max_tokens": 10, "messages": []any{map[string]any{"role": "system", "content": cached}, map[string]any{"role": "user", "content": "Clause 2?"}}}, false},
				call{"cache-read", map[string]any{"model": alias, "max_tokens": 10, "messages": []any{map[string]any{"role": "system", "content": cached}, map[string]any{"role": "user", "content": "Clause 5?"}}}, true},
			)
		}
		for _, c := range calls {
			user := fmt.Sprintf("u-%d-%s", i, c.name)
			raw := g.send(c.body, c.stream, bearer(id.token(t, user)))
			gen := lookupGeneration(t, key, generationID(t, raw))
			var rows []billedRow
			eventually(t, "usage row", func() bool { rows = g.billedFor(user); return len(rows) == 1 })
			ours := rows[0]
			theirCost := gen.TotalCost
			// Our prompt_tokens follows OpenAI and includes cached tokens;
			// Vercel's tokens_prompt counts the uncached ones only.
			uncached := ours.prompt - ours.cacheRead - ours.cacheWrite
			ok := uncached == gen.Prompt && ours.completion == gen.Completion && ours.cacheRead == gen.Cached &&
				ours.cacheWrite == gen.CacheCreation && math.Abs(ours.cost-theirCost) <= 1e-9+theirCost*1e-6
			if !ok {
				mismatches++
			}
			report = append(report, fmt.Sprintf("%-5v %-30s %-10s ours: in=%d out=%d cached=%d written=%d $%.8f | vercel: in=%d out=%d cached=%d written=%d reasoning=%d search=%d $%.8f (market) $%.8f (total) via %s",
				ok, m.ID, c.name, ours.prompt, ours.completion, ours.cacheRead, ours.cacheWrite, ours.cost,
				gen.Prompt, gen.Completion, gen.Cached, gen.CacheCreation, gen.Reasoning, gen.WebSearch, gen.MarketCost, gen.TotalCost, gen.Provider))
		}
	}
	for _, line := range report {
		t.Log(line)
	}
	if mismatches > 0 {
		t.Fatalf("%d of %d calls billed differently from the provider", mismatches, len(report))
	}
}

// send posts a chat and returns the raw response, whole for a stream.
func (g *gateway) send(body map[string]any, stream bool, headers []string) []byte {
	g.t.Helper()
	body["stream"] = stream
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", g.url+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out bytes.Buffer
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		out.Write(sc.Bytes())
		out.WriteByte('\n')
	}
	if resp.StatusCode != 200 {
		g.t.Fatalf("%d %s", resp.StatusCode, out.Bytes())
	}
	return out.Bytes()
}
