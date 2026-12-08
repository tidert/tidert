package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/contextcompact"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

var (
	e7Marker  = regexp.MustCompile(`\[\[m(\d+)\]\]`)
	e7Covered = regexp.MustCompile(`\[\[S:(\d+)-(\d+)\]\]`)
)

type e7Summarizer struct {
	latency time.Duration
}

func (s *e7Summarizer) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	var b strings.Builder
	for _, m := range req.Messages {
		if m.Role == "system" {
			continue
		}
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	select {
	case <-time.After(s.latency):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	text := b.String()
	var out []string
	seen := map[string]bool{}
	for _, m := range e7Covered.FindAllString(text, -1) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	lo, hi, ok := 0, 0, false
	for _, m := range e7Marker.FindAllStringSubmatch(text, -1) {
		v, _ := strconv.Atoi(m[1])
		if !ok || v < lo {
			lo = v
		}
		if !ok || v > hi {
			hi = v
		}
		ok = true
	}
	if ok {
		out = append(out, fmt.Sprintf("[[S:%d-%d]]", lo, hi))
	}
	if len(out) == 0 {
		return &llm.ChatResponse{Content: "empty"}, nil
	}
	prior := ""
	if i := strings.Index(text, "[[m"); i > 0 {
		prior = strings.TrimSpace(text[:i]) + "\n"
	}
	return &llm.ChatResponse{Content: prior + "Covered ranges: " + strings.Join(out, " ")}, nil
}

type e7Part struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	Input     json.RawMessage `json:"input"`
}

type e7Msg struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func e7Append(t *testing.T, bus *sessionstore.Bus, sid string, idx int, m e7Msg) {
	tag := fmt.Sprintf("[[m%d]] ", idx)
	payload := &sessionstore.MessagePayload{Role: m.Role}
	typ := sessionstore.EventAssistantMessage
	var asText string
	if json.Unmarshal(m.Content, &asText) == nil {
		payload.Content = tag + asText
		if m.Role == "user" {
			typ = sessionstore.EventUserMessage
		}
	} else {
		var parts []e7Part
		if err := json.Unmarshal(m.Content, &parts); err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		text.WriteString(tag)
		isResult := false
		for _, p := range parts {
			switch p.Type {
			case "text":
				text.WriteString(p.Text)
			case "tool_use":
				payload.Parts = append(payload.Parts, sessionstore.MessagePart{Type: sessionstore.PartTypeToolCall, ToolCall: &sessionstore.ToolCallSpec{ID: p.ID, Name: p.Name}})
				text.WriteString(" " + p.Name + " " + string(p.Input))
			case "tool_result":
				isResult = true
				var body string
				if json.Unmarshal(p.Content, &body) != nil {
					body = string(p.Content)
				}
				payload.Parts = append(payload.Parts, sessionstore.MessagePart{Type: sessionstore.PartTypeToolResult, ToolResult: &sessionstore.ToolResultSpec{ToolCallID: p.ToolUseID, Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: body}}}})
				text.WriteString(" " + body)
			}
		}
		payload.Role = "assistant"
		if isResult {
			payload.Role = "tool"
		}
		payload.Parts = append([]sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: text.String()}}, payload.Parts...)
		payload.Content = text.String()
	}
	seq, err := bus.AppendDurable(context.Background(), sessionstore.Event{Type: typ, SessionID: sid, AppID: "app1", Message: payload})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bus.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventMessageTokens, SessionID: sid,
		MsgTokens: &sessionstore.MessageTokensPayload{Seq: seq, Tokens: len(m.Content) / 4},
	}); err != nil {
		t.Fatal(err)
	}
}

type e7View struct {
	Task        string   `json:"task"`
	Mode        string   `json:"mode"`
	Ratio       float64  `json:"ratio"`
	Messages    int      `json:"messages"`
	Tokens      int      `json:"tokens"`
	Window      int      `json:"window"`
	Verbatim    []int    `json:"verbatim"`
	Summarized  [][2]int `json:"summarized"`
	Missing     []int    `json:"missing"`
	BlockedMs   float64  `json:"blocked_ms"`
	Compactions int      `json:"compactions"`
}

func TestPaperE7_BenchViews(t *testing.T) {
	in, out := os.Getenv("FLUXRT_PAPER_E7_IN"), os.Getenv("FLUXRT_PAPER_E7_OUT")
	if in == "" || out == "" {
		t.Skip("set FLUXRT_PAPER_E7_IN=<dir of H3 json> and FLUXRT_PAPER_E7_OUT=<json path>")
	}
	files, _ := filepath.Glob(filepath.Join(in, "*.H3.json"))
	sort.Strings(files)
	tau := time.Duration(e1Env("E7_TURN_MS", 100)) * time.Millisecond
	frac := e1Frac("E7_WINDOW_FRAC", 0.5)
	modes := []e1Mode{
		{"inline", "summarize", false, false, false, 0},
		{"cascade", "summarize", true, true, true, 0},
		{"slide-k1", "summarize", true, false, false, 1},
		{"slide-k4", "summarize", true, false, false, 4},
		{"truncate", "truncate", false, false, false, 0},
	}
	ratios := []float64{1, 2, 4}
	var mu sync.Mutex
	var views []e7View
	var wg sync.WaitGroup
	sem := make(chan struct{}, 12)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			H []e7Msg `json:"H"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		task := strings.TrimSuffix(filepath.Base(f), ".H3.json")
		total := 0
		for _, m := range doc.H {
			total += len(m.Content) / 4
		}
		window := int(frac * float64(total))
		for _, mode := range modes {
			if !e1Selected(mode.name) {
				continue
			}
			for _, ratio := range ratios {
				if mode.name == "truncate" && ratio != ratios[0] {
					continue
				}
				wg.Add(1)
				go func(mode e1Mode, ratio float64) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					model := &e7Summarizer{latency: time.Duration(ratio * float64(tau))}
					bus := newCompactorTestBus(t)
					c := newContextCompactor(bus, appsWithBrain(), model, discardLog())
					c.modelWindow = func(string) int { return window }
					c.nonBlocking = mode.nonBlocking
					c.hotPathTruncate = mode.hotPath
					c.pin = true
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
						c.slideKeep = e1Frac("E7_SLIDE_KEEP", 0.6)
						sl = newSummarySlider(bus, c, model, discardLog(), 4)
						sl.passes = mode.slide
						sl.estimate0 = model.latency
						defer sl.Stop()
						c.prepare = sl.Touch
					}
					sid := fmt.Sprintf("e7-%s-%s-%v", task, mode.name, ratio)
					var blocked time.Duration
					compactions := 0
					gate := func() {
						snap := mustSnap(t, bus, sid)
						if e1Used(snap) < int(0.8*float64(window)) {
							return
						}
						start := time.Now()
						if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid, mode.strategy, 4); err != nil {
							t.Error(err)
						}
						blocked += time.Since(start)
						compactions++
					}
					e7Append(t, bus, sid, 0, doc.H[0])
					for i := 1; i < len(doc.H); i++ {
						if doc.H[i].Role == "assistant" {
							gate()
							time.Sleep(tau)
						}
						e7Append(t, bus, sid, i, doc.H[i])
						if doc.H[i].Role != "assistant" {
							if m != nil {
								m.Touch(sid, "")
							}
							if sl != nil {
								sl.Touch(sid, "")
							}
						}
					}
					gate()
					snap := mustSnap(t, bus, sid)
					v := e7View{Task: task, Mode: mode.name, Ratio: ratio, Messages: len(doc.H), Tokens: total, Window: window, BlockedMs: float64(blocked.Microseconds()) / 1000, Compactions: compactions}
					seen := map[int]bool{}
					recap := ""
					msgs := snap.Messages
					if cc := snap.ContextCompaction; cc != nil && cc.CutoffSeq > 0 {
						recap, _ = contextcompact.EffectiveSummary(snap)
						msgs = contextcompact.ApplyViewPinned(snap.Messages, cc.CutoffSeq, "", cc.PinnedSeqs)
					}
					for _, msg := range msgs {
						if mm := e7Marker.FindStringSubmatch(msg.Content); mm != nil {
							idx, _ := strconv.Atoi(mm[1])
							v.Verbatim = append(v.Verbatim, idx)
							seen[idx] = true
						}
					}
					if os.Getenv("E7_DEBUG") != "" {
						fmt.Printf("E7RECAP %s %q\n", mode.name, recap)
					}
					for _, mm := range e7Covered.FindAllStringSubmatch(recap, -1) {
						a, _ := strconv.Atoi(mm[1])
						b, _ := strconv.Atoi(mm[2])
						v.Summarized = append(v.Summarized, [2]int{a, b})
						for k := a; k <= b; k++ {
							seen[k] = true
						}
					}
					for k := 0; k < len(doc.H); k++ {
						if !seen[k] {
							v.Missing = append(v.Missing, k)
						}
					}
					mu.Lock()
					views = append(views, v)
					mu.Unlock()
				}(mode, ratio)
			}
		}
	}
	wg.Wait()
	sort.Slice(views, func(i, j int) bool {
		if views[i].Task != views[j].Task {
			return views[i].Task < views[j].Task
		}
		if views[i].Mode != views[j].Mode {
			return views[i].Mode < views[j].Mode
		}
		return views[i].Ratio < views[j].Ratio
	})
	data, _ := json.MarshalIndent(views, "", " ")
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
