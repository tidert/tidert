package server

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/contextcompact"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

type e1Mode struct {
	name        string
	strategy    string
	nonBlocking bool
	maintainer  bool
	hotPath     bool
	slide       int
}

var e1Modes = []e1Mode{
	{"inline", "summarize", false, false, false, 0},
	{"prepared", "summarize", true, true, false, 0},
	{"cascade", "summarize", true, true, true, 0},
	{"truncate", "truncate", false, false, false, 0},
	{"slide-k1", "summarize", true, false, false, 1},
	{"slide-k2", "summarize", true, false, false, 2},
	{"slide-k4", "summarize", true, false, false, 4},
	{"slide-k8", "summarize", true, false, false, 8},
}

const (
	e1Window      = 128000
	e1Trigger     = 0.80
	e1UserTokens  = 2000
	e1AgentTokens = 6000
)

func e1Frac(key string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(key), 64); err == nil && v > 0 && v < 1 {
		return v
	}
	return def
}

func e1Latencies() []int {
	var out []int
	for _, f := range strings.Split(os.Getenv("E1_LS"), ",") {
		if v, err := strconv.Atoi(strings.TrimSpace(f)); err == nil && v > 0 {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return []int{500, 1000, 2000}
	}
	return out
}

func e1Selected(name string) bool {
	sel := os.Getenv("E1_MODES")
	if sel == "" {
		return true
	}
	for _, f := range strings.Split(sel, ",") {
		if strings.TrimSpace(f) == name {
			return true
		}
	}
	return false
}

func e1Env(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return def
}

func e1Used(snap sessionstore.SessionSnapshot) int {
	cut := uint64(0)
	used := 0
	if snap.ContextCompaction != nil {
		cut = snap.ContextCompaction.CutoffSeq
		used += len(snap.ContextCompaction.Summary) / 4
	}
	for _, m := range snap.Messages {
		if m.Seq > cut {
			used += m.Tokens
		}
	}
	return used
}

func e1Append(t *testing.T, bus *sessionstore.Bus, sid, role string, tokens int) uint64 {
	ctx := context.Background()
	typ := sessionstore.EventUserMessage
	if role == "assistant" {
		typ = sessionstore.EventAssistantMessage
	}
	seq, err := bus.AppendDurable(ctx, sessionstore.Event{
		Type: typ, SessionID: sid, AppID: "app1",
		Message: &sessionstore.MessagePayload{Role: role, Content: role + " turn body"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bus.AppendDurable(ctx, sessionstore.Event{
		Type: sessionstore.EventMessageTokens, SessionID: sid,
		MsgTokens: &sessionstore.MessageTokensPayload{Seq: seq, Tokens: tokens},
	}); err != nil {
		t.Fatal(err)
	}
	return seq
}

type e1Row struct {
	mode, sid            string
	summaryMs, turn      int
	gateMs, turnMs       float64
	compaction           string
	used, lost, messages int
	wallMs               float64
	aTok, vTok, nTok     int
}

type e1Rig struct {
	bus *sessionstore.Bus
	c   *contextCompactor
	m   *summaryMaintainer
	s   *summarySlider
}

func newE1Rig(t *testing.T, mode e1Mode, summary time.Duration) *e1Rig {
	bus := newCompactorTestBus(t)
	llm := &fakeLLM{reply: "SUMMARY of decisions, files, state and open threads", sleep: summary}
	c := newContextCompactor(bus, appsWithBrain(), llm, discardLog())
	c.modelWindow = func(string) int { return e1Window }
	c.nonBlocking = mode.nonBlocking
	c.hotPathTruncate = mode.hotPath
	r := &e1Rig{bus: bus, c: c}
	if mode.slide > 0 {
		c.slide = true
		c.slideKeep = e1Frac("E1_SLIDE_KEEP", 0.75)
		r.s = newSummarySlider(bus, c, llm, discardLog(), 8)
		r.s.passes = mode.slide
		r.s.estimate0 = summary
		c.prepare = r.s.Touch
	}
	if mode.maintainer {
		r.m = newSummaryMaintainer(bus, c, llm, discardLog())
		r.m.Start(8)
		c.prepare = r.m.Touch
	}
	return r
}

func e1Session(t *testing.T, rig *e1Rig, mode e1Mode, summary, agent time.Duration, turns int, sid string, out chan<- e1Row, res chan<- int) {
	bus, c, m, sl := rig.bus, rig.c, rig.m, rig.s
	entered := map[uint64]int{}
	var seqs []uint64
	wrote := map[uint64]time.Time{}
	size := map[uint64]int{}
	began := time.Now()
	for i := 1; i <= turns; i++ {
		seqs = append(seqs, e1Append(t, bus, sid, "user", e1UserTokens))
		wrote[seqs[len(seqs)-1]] = time.Now()
		size[seqs[len(seqs)-1]] = e1UserTokens
		snap := mustSnap(t, bus, sid)
		start := time.Now()
		kind := ""
		if e1Used(snap) >= int(e1Frac("E1_TRIGGER", e1Trigger)*e1Window) {
			before := uint64(0)
			if snap.ContextCompaction != nil {
				before = snap.ContextCompaction.CutoffSeq
			}
			if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid, mode.strategy, 4); err != nil {
				t.Fatal(err)
			}
			snap = mustSnap(t, bus, sid)
			if cc := snap.ContextCompaction; cc != nil && cc.CutoffSeq > before {
				kind = cc.Strategy
			}
		}
		gate := time.Since(start)
		time.Sleep(agent)
		seqs = append(seqs, e1Append(t, bus, sid, "assistant", e1AgentTokens))
		wrote[seqs[len(seqs)-1]] = time.Now()
		size[seqs[len(seqs)-1]] = e1AgentTokens
		if m != nil {
			m.Touch(sid, "")
		}
		if sl != nil {
			sl.Touch(sid, "")
		}
		lost := 0
		missing := map[uint64]bool{}
		cur := mustSnap(t, bus, sid)
		now := time.Now()
		var aTok, vTok, nTok int
		cutoff := uint64(0)
		if cc := cur.ContextCompaction; cc != nil {
			cutoff = cc.CutoffSeq
		}
		for _, seq := range seqs {
			if now.Sub(wrote[seq]) < summary {
				aTok += size[seq]
			}
			if seq > cutoff {
				vTok += size[seq]
			}
		}
		if cc := cur.ContextCompaction; cc != nil {
			_, covered := contextcompact.EffectiveSummary(cur)
			for _, seq := range seqs {
				if seq > covered && seq <= cc.CutoffSeq {
					lost++
					nTok += size[seq]
					missing[seq] = true
					if _, ok := entered[seq]; !ok {
						entered[seq] = i
					}
				}
			}
		}
		for seq, at := range entered {
			if !missing[seq] {
				if res != nil {
					res <- i - at
				}
				delete(entered, seq)
			}
		}
		out <- e1Row{mode.name, sid, int(summary / time.Millisecond), i,
			float64(gate.Microseconds()) / 1000, float64((gate + agent).Microseconds()) / 1000,
			kind, e1Used(snap), lost, len(seqs), float64(time.Since(began).Microseconds()) / 1000, aTok, vTok, nTok}
	}
}

func TestPaperE1_ContextPressure(t *testing.T) {
	path := os.Getenv("FLUXRT_PAPER_E1")
	if path == "" {
		t.Skip("set FLUXRT_PAPER_E1=<csv path> to run the paper's context-pressure experiment")
	}
	sessions := e1Env("E1_SESSIONS", 20)
	turns := e1Env("E1_TURNS", 60)
	agent := time.Duration(e1Env("E1_AGENT_MS", 150)) * time.Millisecond
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	_ = w.Write([]string{"run", "mode", "summary_ms", "session", "turn", "gate_ms", "turn_ms", "compaction", "context_tokens", "lost_messages", "messages", "wall_ms", "written_last_L", "verbatim_tokens", "missing_tokens"})
	reps := e1Env("E1_REPS", 3)
	rf, err := os.Create(strings.TrimSuffix(path, ".csv") + "-residence.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer rf.Close()
	fmt.Fprintln(rf, "mode,summary_ms,run,residence_turns")
	for run := 1; run <= reps; run++ {
		for _, summaryMs := range e1Latencies() {
			for _, mode := range e1Modes {
				if !e1Selected(mode.name) {
					continue
				}
				out := make(chan e1Row, sessions*turns)
				res := make(chan int, sessions*turns*4)
				rig := newE1Rig(t, mode, time.Duration(summaryMs)*time.Millisecond)
				var wg sync.WaitGroup
				for s := 0; s < sessions; s++ {
					wg.Add(1)
					go func(s int) {
						defer wg.Done()
						rig := rig
						if os.Getenv("E1_DEDICATED") == "1" {
							rig = newE1Rig(t, mode, time.Duration(summaryMs)*time.Millisecond)
							if rig.m != nil {
								defer rig.m.Stop()
							}
							if rig.s != nil {
								defer rig.s.Stop()
							}
						}
						e1Session(t, rig, mode, time.Duration(summaryMs)*time.Millisecond, agent, turns, fmt.Sprintf("e1-%s-%d-%d-r%d", mode.name, summaryMs, s, run), out, res)
					}(s)
				}
				wg.Wait()
				if rig.m != nil {
					rig.m.Stop()
				}
				close(out)
				close(res)
				for r := range res {
					fmt.Fprintf(rf, "%s,%d,%d,%d\n", mode.name, summaryMs, run, r)
				}
				for r := range out {
					_ = w.Write([]string{strconv.Itoa(run), r.mode, strconv.Itoa(r.summaryMs), r.sid, strconv.Itoa(r.turn),
						strconv.FormatFloat(r.gateMs, 'f', 3, 64), strconv.FormatFloat(r.turnMs, 'f', 3, 64),
						r.compaction, strconv.Itoa(r.used), strconv.Itoa(r.lost), strconv.Itoa(r.messages), strconv.FormatFloat(r.wallMs, 'f', 1, 64), strconv.Itoa(r.aTok), strconv.Itoa(r.vTok), strconv.Itoa(r.nTok)})
				}
				w.Flush()
				t.Logf("done run=%d mode=%s summary=%dms", run, mode.name, summaryMs)
			}
		}
	}
}
