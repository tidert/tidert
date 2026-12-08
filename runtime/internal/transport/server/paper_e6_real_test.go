package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/contextcompact"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm/bifrost"
)

type e6Model struct {
	svc            *bifrost.Service
	key            string
	model          string
	gateway        string
	token          string
	priceIn        float64
	priceOut       float64
	think          int
	empty          atomic.Int64
	emptySummaries atomic.Int64
	summaryThink   int
	inTok          atomic.Int64
	outTok         atomic.Int64
	calls          atomic.Int64
	mu             sync.Mutex
	passes         [][2]float64
	passLog        []string
	mode           atomic.Value
	t0             time.Time
}

func (m *e6Model) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	if m.gateway != "" {
		return m.viaGateway(ctx, req)
	}
	r := *req
	r.BYOK = true
	r.Provider = "anthropic"
	r.Backend = "anthropic"
	r.Model = m.model
	r.APIKey = m.key
	r.Temperature = nil
	r.TopP = nil
	began := time.Now()
	resp, err := m.svc.Chat(ctx, &r)
	if err != nil {
		return nil, err
	}
	m.calls.Add(1)
	m.inTok.Add(int64(resp.Usage.PromptTokens))
	m.outTok.Add(int64(resp.Usage.CompletionTokens))
	if req.AgentRole != "probe" {
		m.mu.Lock()
		m.passes = append(m.passes, [2]float64{float64(resp.Usage.PromptTokens), time.Since(began).Seconds()})
		m.mu.Unlock()
	}
	return resp, nil
}

func (m *e6Model) viaGateway(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	body := struct {
		Model     string `json:"model"`
		Messages  []msg  `json:"messages"`
		MaxTokens int    `json:"max_tokens,omitempty"`
	}{Model: m.model}
	for _, c := range req.Messages {
		body.Messages = append(body.Messages, msg{Role: c.Role, Content: c.Content})
	}
	if req.MaxTokens != nil {
		body.MaxTokens = *req.MaxTokens
	} else {
		body.MaxTokens = 1024
	}
	body.MaxTokens += m.think
	if req.AgentRole != "probe" {
		body.MaxTokens += m.summaryThink
	}
	raw, _ := json.Marshal(body)
	began := time.Now()
	var resp *http.Response
	var err error
	attempts := 0
	for attempt := 0; attempt < 8; attempt++ {
		attempts++
		hr, _ := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(m.gateway, "/")+"/chat/completions", bytes.NewReader(raw))
		hr.Header.Set("Content-Type", "application/json")
		hr.Header.Set("Authorization", "Bearer "+m.bearer())
		resp, err = http.DefaultClient.Do(hr)
		if err == nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && m.renew() {
			resp.Body.Close()
			continue
		}
		if err == nil && resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			break
		}
		wait := time.Duration(2<<attempt) * time.Second
		if resp != nil {
			if ra, perr := strconv.Atoi(resp.Header.Get("Retry-After")); perr == nil && ra > 0 {
				wait = time.Duration(ra) * time.Second
			}
			resp.Body.Close()
		}
		if wait > 60*time.Second {
			wait = 60 * time.Second
		}
		time.Sleep(wait)
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		if len(data) > 300 {
			data = data[:300]
		}
		return nil, fmt.Errorf("gateway %d: %s", resp.StatusCode, data)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage llm.Usage `json:"usage"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	res := &llm.ChatResponse{Usage: out.Usage}
	if len(out.Choices) > 0 {
		res.Content = out.Choices[0].Message.Content
	}
	if strings.TrimSpace(res.Content) == "" {
		m.empty.Add(1)
		if os.Getenv("E6_DEBUG") != "" {
			fr := ""
			if len(out.Choices) > 0 {
				fr = out.Choices[0].FinishReason
			}
			fmt.Printf("E6EMPTY role=%s finish=%s max=%d prompt=%d completion=%d\n", req.AgentRole, fr, body.MaxTokens, res.Usage.PromptTokens, res.Usage.CompletionTokens)
		}
		if req.AgentRole != "probe" {
			m.emptySummaries.Add(1)
		}
	}
	m.calls.Add(1)
	m.inTok.Add(int64(res.Usage.PromptTokens))
	m.outTok.Add(int64(res.Usage.CompletionTokens))
	if req.AgentRole != "probe" {
		m.mu.Lock()
		m.passes = append(m.passes, [2]float64{float64(res.Usage.PromptTokens), time.Since(began).Seconds()})
		mode, _ := m.mode.Load().(string)
		m.passLog = append(m.passLog, fmt.Sprintf("%s,%.1f,%d,%d,%.2f,%d,%v", mode, began.Sub(m.t0).Seconds(), res.Usage.PromptTokens, res.Usage.CompletionTokens, time.Since(began).Seconds(), attempts, strings.TrimSpace(res.Content) == ""))
		m.mu.Unlock()
	}
	return res, nil
}

func (m *e6Model) bearer() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.token
}

func (m *e6Model) renew() bool {
	path := os.Getenv("E6_WRANGLER_CONFIG")
	if path == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if bin := os.Getenv("E6_WRANGLER_BIN"); bin != "" {
		_ = exec.Command(bin, "whoami").Run()
	} else {
		_ = exec.Command("npx", "--no-install", "wrangler", "whoami").Run()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_, after, ok := strings.Cut(string(raw), "oauth_token = \"")
	if !ok {
		return false
	}
	tok, _, _ := strings.Cut(after, "\"")
	if tok == "" {
		return false
	}
	m.token = tok
	time.Sleep(3 * time.Second)
	return true
}

func (m *e6Model) cost() float64 {
	return float64(m.inTok.Load())*m.priceIn/1e6 + float64(m.outTok.Load())*m.priceOut/1e6
}

func e6Price(name string, def float64) float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(name)), 64); err == nil && v >= 0 {
		return v
	}
	return def
}

var e6Words = []string{"amber", "basalt", "cobalt", "delta", "ember", "falcon", "garnet", "harbor", "indigo", "juniper", "krypton", "lumen", "marble", "nebula", "onyx", "prism", "quartz", "raven", "sierra", "tundra"}

func e6Filler(rnd *rand.Rand, tokens int) string {
	var b strings.Builder
	for b.Len() < tokens*4 {
		fmt.Fprintf(&b, "line %d: status=%s value=%d checksum=%x module=%s\n", rnd.Intn(100000), e6Words[rnd.Intn(len(e6Words))], rnd.Intn(1000000), rnd.Int63(), e6Words[rnd.Intn(len(e6Words))])
	}
	return b.String()
}

type e6Fact struct {
	turn int
	seq  uint64
	code string
}

func e6AskAll(ctx context.Context, m *e6Model, snap sessionstore.SessionSnapshot, facts []e6Fact) (map[int]bool, bool, error) {
	view := snap.Messages
	if cc := snap.ContextCompaction; cc != nil && cc.CutoffSeq > 0 {
		recap, _ := contextcompact.EffectiveSummary(snap)
		view = contextcompact.ApplyView(snap.Messages, cc.CutoffSeq, recap)
	}
	var msgs []llm.ChatMessage
	msgs = append(msgs, llm.ChatMessage{Role: "system", Content: "You are an assistant working on a long task. Answer using only the conversation so far. For each project asked, write one line 'project N: CODE', with CODE the exact code name, or UNKNOWN if the conversation does not give it."})
	for _, v := range view {
		role := v.Role
		if role != "user" && role != "assistant" {
			role = "user"
		}
		msgs = append(msgs, llm.ChatMessage{Role: role, Content: v.Content})
	}
	var nums []string
	for _, f := range facts {
		nums = append(nums, strconv.Itoa(f.turn))
	}
	msgs = append(msgs, llm.ChatMessage{Role: "user", Content: "Question: what are the code names of projects " + strings.Join(nums, ", ") + "?"})
	max := e1Env("E6_PROBE_MAX", 8192)
	resp, err := m.Chat(ctx, &llm.ChatRequest{Messages: msgs, MaxTokens: &max, AgentRole: "probe"})
	if err != nil {
		return nil, false, err
	}
	answer := strings.ToLower(resp.Content)
	out := map[int]bool{}
	for _, f := range facts {
		out[f.turn] = strings.Contains(answer, strings.ToLower(f.code))
	}
	return out, strings.TrimSpace(resp.Content) == "", nil
}

func e6Visible(snap sessionstore.SessionSnapshot, f e6Fact) bool {
	view := snap.Messages
	if cc := snap.ContextCompaction; cc != nil && cc.CutoffSeq > 0 {
		recap, _ := contextcompact.EffectiveSummary(snap)
		view = contextcompact.ApplyView(snap.Messages, cc.CutoffSeq, recap)
	}
	for _, v := range view {
		if strings.Contains(strings.ToLower(v.Content), strings.ToLower(f.code)) {
			return true
		}
	}
	return false
}

func TestPaperE6_RealModel(t *testing.T) {
	path := os.Getenv("FLUXRT_PAPER_E6")
	key := os.Getenv("ANTHROPIC_API_KEY")
	token := os.Getenv("E6_GATEWAY_TOKEN")
	if path == "" || (key == "" && token == "") {
		t.Skip("set FLUXRT_PAPER_E6=<csv path> and E6_GATEWAY_TOKEN or ANTHROPIC_API_KEY to run the real-model experiment")
	}
	sessions := e1Env("E6_SESSIONS", 4)
	turns := e1Env("E6_TURNS", 40)
	budget := e1Env("E6_BUDGET_DOLLARS_CENTS", 300)
	window := e1Env("E6_WINDOW", 32000)
	tau := time.Duration(e1Env("E6_TURN_MS", 1500)) * time.Millisecond
	modes := []e1Mode{
		{"inline", "summarize", false, false, false, 0},
		{"cascade", "summarize", true, true, true, 0},
		{"slide-k1", "summarize", true, false, false, 1},
		{"slide-k4", "summarize", true, false, false, 4},
		{"slide-k8", "summarize", true, false, false, 8},
		{"parallel-4", "summarize", false, false, false, 0},
	}
	svc, err := bifrost.NewService(context.Background(), bifrost.Config{Concurrency: 16, BufferSize: 64, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	model := &e6Model{t0: time.Now(), svc: svc, key: key, model: e6ModelID(), priceIn: e6Price("E6_PRICE_IN", 0.10), priceOut: e6Price("E6_PRICE_OUT", 0.50)}
	if token != "" {
		model.token = token
		model.think = e1Env("E6_THINK_TOKENS", 0)
		model.summaryThink = e1Env("E6_SUMMARY_THINK_TOKENS", 0)
		model.gateway = os.Getenv("E6_GATEWAY_URL")
		if model.gateway == "" {
			model.gateway = "https://gateway.fluxrt.dev/v1"
		}
	}

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	_ = w.Write([]string{"mode", "session", "turn", "gate_ms", "fact_turn", "age_turns", "recalled", "state", "context_tokens", "in_view", "empty_answer", "model", "t_s"})

	for _, mode := range modes {
		if !e1Selected(mode.name) {
			continue
		}
		modeStart := model.cost()
		model.mode.Store(mode.name)
		modeBegan := time.Now()
		var wg sync.WaitGroup
		var wmu sync.Mutex
		for s := 0; s < sessions; s++ {
			wg.Add(1)
			go func(s int) {
				defer wg.Done()
				rnd := rand.New(rand.NewSource(int64(1000 + e1Env("E6_SEED", 0)*100 + s)))
				bus := newCompactorTestBus(t)
				var client chatLLM = model
				if strings.HasPrefix(mode.name, "parallel") {
					client = &e6Parallel{inner: model, blocks: e1Env("E6_PARALLEL_BLOCKS", 4)}
				}
				c := newContextCompactor(bus, appsWithBrain(), client, discardLog())
				c.modelWindow = func(string) int { return window }
				c.nonBlocking = mode.nonBlocking
				c.hotPathTruncate = mode.hotPath
				var m *summaryMaintainer
				var sl *summarySlider
				if mode.maintainer {
					m = newSummaryMaintainer(bus, c, model, discardLog())
					m.Start(2)
					defer m.Stop()
					c.prepare = m.Touch
				}
				if mode.slide > 0 {
					c.slide = true
					c.slideKeep = e1Frac("E6_SLIDE_KEEP", 0.6)
					sl = newSummarySlider(bus, c, model, discardLog(), 4)
					sl.passes = mode.slide
					sl.estimate0 = 4 * time.Second
					defer sl.Stop()
					c.prepare = sl.Touch
				}
				sid := fmt.Sprintf("e6-%s-%d", mode.name, s)
				var facts []e6Fact
				state := func(snap sessionstore.SessionSnapshot, seq uint64) string {
					cc := snap.ContextCompaction
					if cc == nil || seq > cc.CutoffSeq {
						return "verbatim"
					}
					if _, covered := contextcompact.EffectiveSummary(snap); seq <= covered {
						return "summarized"
					}
					return "missing"
				}
				for i := 1; i <= turns; i++ {
					if (model.cost()-modeStart)*100 > float64(budget) {
						return
					}
					code := fmt.Sprintf("%s-%d", e6Words[rnd.Intn(len(e6Words))], 100+rnd.Intn(900))
					e6Append(t, bus, sid, "user", fmt.Sprintf("Step %d: please continue the analysis.", i))
					snap := mustSnap(t, bus, sid)
					start := time.Now()
					if e1Used(snap) >= int(0.8*float64(window)) {
						if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid, mode.strategy, 4); err != nil {
							t.Error(err)
							return
						}
					}
					gate := time.Since(start)
					time.Sleep(tau)
					size := 1200
					if rnd.Intn(6) == 0 {
						size = 9000
					}
					half := e6Filler(rnd, size/2)
					seq := e6Append(t, bus, sid, "assistant", "Tool output:\n"+half+fmt.Sprintf("NOTE: the code name of project %d is %s.\n", i, code)+e6Filler(rnd, size-size/2))
					facts = append(facts, e6Fact{turn: i, seq: seq, code: code})
					if m != nil {
						m.Touch(sid, "")
					}
					if sl != nil {
						sl.Touch(sid, "")
					}
					if i%4 != 0 || i < 8 {
						wmu.Lock()
						_ = w.Write([]string{mode.name, strconv.Itoa(s), strconv.Itoa(i), strconv.FormatFloat(float64(gate.Microseconds())/1000, 'f', 1, 64), "", "", "", "", strconv.Itoa(e1Used(snap)), "", "", model.model, strconv.FormatFloat(time.Since(modeBegan).Seconds(), 'f', 1, 64)})
						wmu.Unlock()
						continue
					}
					cur := mustSnap(t, bus, sid)
					var asked []e6Fact
					var ages []int
					for _, age := range []int{1, 3, 6, 10, 15} {
						if age < len(facts) {
							asked = append(asked, facts[len(facts)-1-age])
							ages = append(ages, age)
						}
					}
					got, empty, err := e6AskAll(context.Background(), model, cur, asked)
					if err != nil {
						t.Logf("probe: %v", err)
						continue
					}
					wmu.Lock()
					for n, fact := range asked {
						_ = w.Write([]string{mode.name, strconv.Itoa(s), strconv.Itoa(i), strconv.FormatFloat(float64(gate.Microseconds())/1000, 'f', 1, 64), strconv.Itoa(fact.turn), strconv.Itoa(ages[n]), strconv.FormatBool(got[fact.turn]), state(cur, fact.seq), strconv.Itoa(e1Used(cur)), strconv.FormatBool(e6Visible(cur, fact)), strconv.FormatBool(empty), model.model, strconv.FormatFloat(time.Since(modeBegan).Seconds(), 'f', 1, 64)})
					}
					wmu.Unlock()
				}
			}(s)
		}
		wg.Wait()
		w.Flush()
		t.Logf("done %s: calls=%d empty=%d empty_summaries=%d in=%d out=%d cost=$%.3f", mode.name, model.calls.Load(), model.empty.Load(), model.emptySummaries.Load(), model.inTok.Load(), model.outTok.Load(), model.cost())
	}
	if lf, lerr := os.Create(strings.TrimSuffix(path, ".csv") + "-passlog.csv"); lerr == nil {
		fmt.Fprintln(lf, "mode,start_s,input_tokens,output_tokens,seconds,attempts,empty")
		model.mu.Lock()
		for _, l := range model.passLog {
			fmt.Fprintln(lf, l)
		}
		model.mu.Unlock()
		lf.Close()
	}
	pf, err := os.Create(strings.TrimSuffix(path, ".csv") + "-passes.csv")
	if err == nil {
		fmt.Fprintln(pf, "input_tokens,seconds")
		model.mu.Lock()
		for _, p := range model.passes {
			fmt.Fprintf(pf, "%.0f,%.3f\n", p[0], p[1])
		}
		model.mu.Unlock()
		pf.Close()
	}
}

type e6Parallel struct {
	inner  chatLLM
	blocks int
}

func e6Blocks(transcript string, n int) []string {
	lines := strings.Split(strings.TrimRight(transcript, "\n"), "\n")
	if n < 1 {
		n = 1
	}
	if n > len(lines) {
		n = len(lines)
	}
	target := (len(transcript) + n - 1) / n
	var out []string
	var b strings.Builder
	for i, line := range lines {
		b.WriteString(line)
		b.WriteByte('\n')
		left := len(lines) - i - 1
		need := n - len(out) - 1
		if (b.Len() >= target && need > 0 && left >= need) || left == need && need > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

func (p *e6Parallel) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	last := len(req.Messages) - 1
	if last < 0 {
		return p.inner.Chat(ctx, req)
	}
	_, transcript, ok := strings.Cut(req.Messages[last].Content, "\n\n")
	if !ok {
		return p.inner.Chat(ctx, req)
	}
	blocks := e6Blocks(transcript, p.blocks)
	if len(blocks) < 2 {
		return p.inner.Chat(ctx, req)
	}
	parts := make([]*llm.ChatResponse, len(blocks))
	errs := make([]error, len(blocks))
	var wg sync.WaitGroup
	for k := range blocks {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			var b strings.Builder
			b.WriteString("The earlier conversation below is split into blocks, in order. The blocks before the target are context only. Write the handoff for the content inside <TARGET_BLOCK> only.\n\n")
			for i := 0; i < k; i++ {
				b.WriteString(blocks[i])
			}
			b.WriteString("<TARGET_BLOCK>\n")
			b.WriteString(blocks[k])
			b.WriteString("</TARGET_BLOCK>\n")
			sub := *req
			sub.Messages = append(append([]llm.ChatMessage{}, req.Messages[:last]...), llm.ChatMessage{Role: req.Messages[last].Role, Content: b.String()})
			parts[k], errs[k] = p.inner.Chat(ctx, &sub)
		}(k)
	}
	wg.Wait()
	var merged []string
	var out *llm.ChatResponse
	for k := range blocks {
		if errs[k] != nil {
			return nil, errs[k]
		}
		if parts[k] == nil {
			continue
		}
		if out == nil {
			cp := *parts[k]
			out = &cp
		}
		if text := strings.TrimSpace(stripInlineReasoning(parts[k].Content)); text != "" {
			merged = append(merged, text)
		}
	}
	if out == nil {
		return nil, fmt.Errorf("parallel compaction: no worker answered")
	}
	out.Content = strings.Join(merged, "\n\n")
	return out, nil
}

func e6Append(t *testing.T, bus *sessionstore.Bus, sid, role, text string) uint64 {
	typ := sessionstore.EventUserMessage
	if role == "assistant" {
		typ = sessionstore.EventAssistantMessage
	}
	seq, err := bus.AppendDurable(context.Background(), sessionstore.Event{
		Type: typ, SessionID: sid, AppID: "app1",
		Message: &sessionstore.MessagePayload{Role: role, Content: text},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bus.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventMessageTokens, SessionID: sid,
		MsgTokens: &sessionstore.MessageTokensPayload{Seq: seq, Tokens: len(text) / 4},
	}); err != nil {
		t.Fatal(err)
	}
	return seq
}

func e6ModelID() string {
	if v := strings.TrimSpace(os.Getenv("E6_MODEL")); v != "" {
		return v
	}
	return "claude-haiku-5-5"
}
