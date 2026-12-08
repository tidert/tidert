package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/contextcompact"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm/bifrost"
)

type e8Turn struct {
	Speaker string `json:"speaker"`
	DiaID   string `json:"dia_id"`
	Text    string `json:"text"`
	Caption string `json:"blip_caption"`
}

type e8QA struct {
	Question string          `json:"question"`
	Answer   json.RawMessage `json:"answer"`
	Evidence []string        `json:"evidence"`
	Category int             `json:"category"`
}

type e8Sample struct {
	ID           string                     `json:"sample_id"`
	QA           []e8QA                     `json:"qa"`
	Conversation map[string]json.RawMessage `json:"conversation"`
}

func e8Gold(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

func e8View(snap sessionstore.SessionSnapshot) []llm.ChatMessage {
	view := snap.Messages
	if cc := snap.ContextCompaction; cc != nil && cc.CutoffSeq > 0 {
		recap, _ := contextcompact.EffectiveSummary(snap)
		view = contextcompact.ApplyView(snap.Messages, cc.CutoffSeq, recap)
	}
	msgs := []llm.ChatMessage{{Role: "system", Content: "You answer questions about a long conversation between two people. Use only the conversation so far."}}
	for _, v := range view {
		role := v.Role
		if role != "user" && role != "assistant" {
			role = "user"
		}
		msgs = append(msgs, llm.ChatMessage{Role: role, Content: v.Content})
	}
	return msgs
}

type e8Logged struct {
	seq  uint64
	text string
}

func e8Words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

func e8Recall(logged []e8Logged, cutoff uint64, question string, budget int) string {
	var docs [][]string
	var pool []e8Logged
	df := map[string]int{}
	total := 0
	for _, l := range logged {
		if l.seq > cutoff {
			continue
		}
		words := e8Words(l.text)
		seen := map[string]bool{}
		for _, w := range words {
			if !seen[w] {
				seen[w] = true
				df[w]++
			}
		}
		total += len(words)
		docs = append(docs, words)
		pool = append(pool, l)
	}
	if len(pool) == 0 {
		return ""
	}
	avg := float64(total) / float64(len(pool))
	query := e8Words(question)
	type hit struct {
		i     int
		score float64
	}
	var hits []hit
	for i, words := range docs {
		tf := map[string]int{}
		for _, w := range words {
			tf[w]++
		}
		score := 0.0
		for _, w := range query {
			if tf[w] == 0 {
				continue
			}
			idf := math.Log(1 + (float64(len(pool))-float64(df[w])+0.5)/(float64(df[w])+0.5))
			f := float64(tf[w])
			score += idf * f * 2.2 / (f + 1.2*(0.25+0.75*float64(len(words))/avg))
		}
		if score > 0 {
			hits = append(hits, hit{i, score})
		}
	}
	sort.Slice(hits, func(a, b int) bool { return hits[a].score > hits[b].score })
	var keep []int
	used := 0
	for _, h := range hits {
		cost := len(pool[h.i].text)/4 + 1
		if used+cost > budget {
			break
		}
		used += cost
		keep = append(keep, h.i)
	}
	sort.Ints(keep)
	var b strings.Builder
	for _, i := range keep {
		b.WriteString(pool[i].text)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestPaperE8_LoCoMo(t *testing.T) {
	path := os.Getenv("FLUXRT_PAPER_E8")
	data := os.Getenv("E8_DATA")
	token := os.Getenv("E6_GATEWAY_TOKEN")
	if path == "" || data == "" || token == "" {
		t.Skip("set FLUXRT_PAPER_E8=<csv path>, E8_DATA=<locomo10.json> and E6_GATEWAY_TOKEN to run the public-benchmark experiment")
	}
	raw, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	var samples []e8Sample
	if err := json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	if n := e1Env("E8_CONVS", 1); n < len(samples) {
		samples = samples[:n]
	}
	budget := e1Env("E6_BUDGET_DOLLARS_CENTS", 100)
	window := e1Env("E8_WINDOW", 8000)
	keep := e1Env("E8_KEEP", 40)
	qaMax := e1Env("E8_QA_MAX", 0)
	qaConc := e1Env("E8_QA_CONC", 4)
	tau := time.Duration(e1Env("E8_TURN_MS", 1000)) * time.Millisecond
	modes := []e1Mode{
		{"none", "", false, false, false, 0},
		{"truncate", "truncate", false, false, false, 0},
		{"inline", "summarize", false, false, false, 0},
		{"cascade", "summarize", true, true, true, 0},
		{"slide-k4", "summarize", true, false, false, 4},
		{"parallel-4", "summarize", false, false, false, 0},
		{"slide-k4-recall", "summarize", true, false, false, 4},
		{"inline-recall", "summarize", false, false, false, 0},
	}
	recall := e1Env("E8_RECALL_TOKENS", 1500)
	svc, err := bifrost.NewService(context.Background(), bifrost.Config{Concurrency: 16, BufferSize: 64, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	model := &e6Model{t0: time.Now(), svc: svc, model: e6ModelID(), priceIn: e6Price("E6_PRICE_IN", 0.10), priceOut: e6Price("E6_PRICE_OUT", 0.50), token: token}
	model.think = e1Env("E6_THINK_TOKENS", 0)
	model.summaryThink = e1Env("E6_SUMMARY_THINK_TOKENS", 0)
	model.gateway = os.Getenv("E6_GATEWAY_URL")
	if model.gateway == "" {
		model.gateway = "https://gateway.fluxrt.dev/v1"
	}

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	_ = w.Write([]string{"kind", "mode", "conv", "index", "gate_ms", "context_tokens", "category", "state", "question", "gold", "answer", "model", "t_s"})

	for _, mode := range modes {
		if !e1Selected(mode.name) {
			continue
		}
		modeStart := model.cost()
		over := func() bool { return (model.cost()-modeStart)*100 > float64(budget) }
		model.mode.Store(mode.name)
		modeBegan := time.Now()
		var wg sync.WaitGroup
		var wmu sync.Mutex
		for _, sample := range samples {
			wg.Add(1)
			go func(sample e8Sample) {
				defer wg.Done()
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
				sid := fmt.Sprintf("e8-%s-%s", mode.name, sample.ID)
				var speakerA string
				_ = json.Unmarshal(sample.Conversation["speaker_a"], &speakerA)
				var sessions []int
				for k := range sample.Conversation {
					if n, err := strconv.Atoi(strings.TrimPrefix(k, "session_")); err == nil {
						sessions = append(sessions, n)
					}
				}
				sort.Ints(sessions)
				seqOf := map[string]uint64{}
				var logged []e8Logged
				date := ""
				idx := 0
				step := func(role, text, dia string) bool {
					if over() {
						return false
					}
					idx++
					seq := e6Append(t, bus, sid, role, text)
					if dia != "" {
						seqOf[dia] = seq
						logged = append(logged, e8Logged{seq: seq, text: "[" + date + "] " + text})
					}
					snap := mustSnap(t, bus, sid)
					start := time.Now()
					if mode.strategy != "" && e1Used(snap) >= int(0.8*float64(window)) {
						if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid, mode.strategy, keep); err != nil {
							t.Error(err)
							return false
						}
					}
					gate := time.Since(start)
					time.Sleep(tau)
					if m != nil {
						m.Touch(sid, "")
					}
					if sl != nil {
						sl.Touch(sid, "")
					}
					wmu.Lock()
					_ = w.Write([]string{"turn", mode.name, sample.ID, strconv.Itoa(idx), strconv.FormatFloat(float64(gate.Microseconds())/1000, 'f', 1, 64), strconv.Itoa(e1Used(snap)), "", "", "", "", "", model.model, strconv.FormatFloat(time.Since(modeBegan).Seconds(), 'f', 1, 64)})
					wmu.Unlock()
					return true
				}
				for _, n := range sessions {
					var turns []e8Turn
					if json.Unmarshal(sample.Conversation[fmt.Sprintf("session_%d", n)], &turns) != nil || len(turns) == 0 {
						continue
					}
					_ = json.Unmarshal(sample.Conversation[fmt.Sprintf("session_%d_date_time", n)], &date)
					if !step("user", fmt.Sprintf("[Conversation session %d. Date: %s]", n, date), "") {
						return
					}
					for _, turn := range turns {
						text := turn.Speaker + ": " + turn.Text
						if turn.Caption != "" {
							text += " [shares a photo: " + turn.Caption + "]"
						}
						role := "assistant"
						if turn.Speaker == speakerA {
							role = "user"
						}
						if !step(role, text, turn.DiaID) {
							return
						}
					}
				}
				final := mustSnap(t, bus, sid)
				base := e8View(final)
				state := func(q e8QA) string {
					worst := "verbatim"
					cc := final.ContextCompaction
					_, covered := contextcompact.EffectiveSummary(final)
					for _, ev := range q.Evidence {
						seq, ok := seqOf[ev]
						if !ok || cc == nil || seq > cc.CutoffSeq {
							continue
						}
						if seq <= covered {
							if worst == "verbatim" {
								worst = "summarized"
							}
							continue
						}
						worst = "missing"
					}
					return worst
				}
				var asked []e8QA
				for _, q := range sample.QA {
					if q.Category == 5 || len(q.Answer) == 0 {
						continue
					}
					asked = append(asked, q)
				}
				if qaMax > 0 && len(asked) > qaMax {
					stride := float64(len(asked)) / float64(qaMax)
					var pick []e8QA
					for i := 0; i < qaMax; i++ {
						pick = append(pick, asked[int(float64(i)*stride)])
					}
					asked = pick
				}
				sem := make(chan struct{}, qaConc)
				var qwg sync.WaitGroup
				for qi, q := range asked {
					if over() {
						break
					}
					qwg.Add(1)
					sem <- struct{}{}
					go func(qi int, q e8QA) {
						defer qwg.Done()
						defer func() { <-sem }()
						prompt := "Based on the above conversation, write an answer in the form of a short phrase for the following question. Answer with exact words from the conversation whenever possible. If the conversation does not contain the answer, write UNKNOWN."
						if q.Category == 2 {
							prompt += " Use the dates of the conversation sessions to answer with an approximate date."
						}
						msgs := append([]llm.ChatMessage{}, base...)
						if strings.HasSuffix(mode.name, "-recall") && final.ContextCompaction != nil {
							if found := e8Recall(logged, final.ContextCompaction.CutoffSeq, q.Question, recall); found != "" {
								msgs = append(msgs, llm.ChatMessage{Role: "user", Content: "Earlier messages retrieved verbatim from the session log, oldest first:\n" + found})
							}
						}
						msgs = append(msgs, llm.ChatMessage{Role: "user", Content: prompt + "\n\nQuestion: " + q.Question})
						max := e1Env("E6_PROBE_MAX", 8192)
						resp, err := model.Chat(context.Background(), &llm.ChatRequest{Messages: msgs, MaxTokens: &max, AgentRole: "probe"})
						answer := ""
						if err != nil {
							t.Logf("qa: %v", err)
							answer = "ERROR"
						} else {
							answer = strings.TrimSpace(stripInlineReasoning(resp.Content))
						}
						wmu.Lock()
						_ = w.Write([]string{"qa", mode.name, sample.ID, strconv.Itoa(qi), "", strconv.Itoa(e1Used(final)), strconv.Itoa(q.Category), state(q), q.Question, e8Gold(q.Answer), answer, model.model, strconv.FormatFloat(time.Since(modeBegan).Seconds(), 'f', 1, 64)})
						wmu.Unlock()
					}(qi, q)
				}
				qwg.Wait()
			}(sample)
		}
		wg.Wait()
		w.Flush()
		t.Logf("done %s: calls=%d empty=%d empty_summaries=%d in=%d out=%d cost=$%.3f mode_cost=$%.3f", mode.name, model.calls.Load(), model.empty.Load(), model.emptySummaries.Load(), model.inTok.Load(), model.outTok.Load(), model.cost(), model.cost()-modeStart)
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
}
