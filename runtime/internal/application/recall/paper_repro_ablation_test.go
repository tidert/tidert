package recall

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

type paperAblationFlags struct {
	name          string
	pureLexWords  bool
	pureLexOwn    bool
	useWordsOwn   bool
	useSubQ       bool
	useSpeaker    bool
	useRecency    bool
	useRelTime    bool
	usePragmatics bool
	usePPR        bool
	useDyads      bool
	useSubmodular bool
}

func runPaperAblationPipeline(sm *sessionMemory, wordsOwn *Index, query string, cfg paperAblationFlags, k int) []Result {
	n := len(sm.units)
	if n == 0 || k <= 0 {
		return nil
	}
	depth := max(k*4, 160)
	if cfg.pureLexWords {
		hits := wordsOwn.LexicalFiltered(query, depth, nil)
		out := make([]Result, 0, min(k, len(hits)))
		for _, h := range hits {
			if len(out) >= k {
				break
			}
			out = append(out, Result{Unit: sm.unitOf(h.Doc), Score: h.Score})
		}
		return out
	}
	if cfg.pureLexOwn {
		hits := sm.own.LexicalFiltered(query, depth, nil)
		out := make([]Result, 0, min(k, len(hits)))
		for _, h := range hits {
			if len(out) >= k {
				break
			}
			out = append(out, Result{Unit: sm.unitOf(h.Doc), Score: h.Score})
		}
		return out
	}

	ownIdx := sm.own
	if cfg.useWordsOwn {
		ownIdx = wordsOwn
	}
	var prag queryPragmatics
	if cfg.usePragmatics {
		prag = classifyQueryPragmatics(query)
	}

	ownHits := pruneLexicalTail(ownIdx.LexicalFiltered(query, depth, nil))
	ctxHits := pruneLexicalTail(sm.ctx.LexicalFiltered(query, depth, nil))
	lists := make([]weightedHits, 0, 8)
	lists = append(lists,
		weightedHits{weight: 1.30, hits: ownHits},
		weightedHits{weight: 0.90, hits: ctxHits},
	)
	if cfg.useSubQ {
		subDepth := max(k*2, 48)
		for _, subQ := range splitRecallSubQueries(query) {
			subHits := pruneLexicalTail(ownIdx.LexicalFiltered(subQ, subDepth, nil))
			if len(subHits) > 0 {
				lists = append(lists, weightedHits{weight: 0.55, hits: subHits})
			}
		}
	}

	var fused []Hit
	if cfg.useRecency {
		fused = fuseWeightedWithPragmatics(60, sm.units, prag, lists...)
	} else {
		fused = fuseNoRecencyPaperAblation(60, sm.units, prag, lists...)
	}

	if cfg.useSpeaker {
		fused = applySpeakerSubjectBoost(query, fused, sm.units)
	}
	if cfg.useRelTime {
		fused = applyRelativeTemporalBoost(query, fused, sm.units, nil)
	}
	if cfg.usePPR && len(fused) > 0 && n >= 16 {
		pprHits := ownIdx.CoEpisodicPPR(query, fused, 10, 18, max(k*2, 64), nil)
		if len(pprHits) > 0 {
			qForPPR := query
			if !cfg.useSpeaker {
				qForPPR = ""
			}
			fused = blendCoEpisodicPPR(fused, pprHits, sm.units, prag, qForPPR)
		}
	}
	if cfg.useDyads {
		fused = expandCoherentNeighborsWithPragmatics(fused, sm.units, prag, nil)
	}
	if cfg.useSubmodular {
		fused = submodularDensityPackWithPragmatics(fused, sm.units, ownIdx, prag)
	}

	out := make([]Result, 0, min(k, len(fused)))
	for _, h := range fused {
		if len(out) >= k {
			break
		}
		if h.Doc < 0 || h.Doc >= len(sm.units) {
			continue
		}
		out = append(out, Result{Unit: sm.unitOf(h.Doc), Score: h.Score})
	}
	return out
}

func fuseNoRecencyPaperAblation(fuseK float64, units []unitEntry, prag queryPragmatics, lists ...weightedHits) []Hit {
	acc := make(map[int]float64, 96)
	for _, wl := range lists {
		if wl.weight <= 0 || len(wl.hits) == 0 {
			continue
		}
		topScore := wl.hits[0].Score
		for rank, h := range wl.hits {
			rrf := 1.0 / (fuseK + float64(rank))
			contrib := rrf
			if topScore > 0 && h.Score > 0 {
				rel := min(h.Score/topScore, 1.0)
				contrib = 0.50*rrf + 0.50*(rel/fuseK)
			}
			acc[h.Doc] += wl.weight * contrib
		}
	}
	if len(acc) == 0 {
		return nil
	}
	out := make([]Hit, 0, len(acc))
	for doc, score := range acc {
		if doc >= 0 && doc < len(units) {
			score *= pragmaticRoleWeight(units[doc].roleCode, prag)
		}
		out = append(out, Hit{Doc: doc, Score: score})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Doc > out[j].Doc
	})
	return out
}

func buildPaperWordsOwnIndex(sm *sessionMemory, p Params) *Index {
	ix := NewIndex(p, DefaultAnalyzer())
	for i := range sm.units {
		u := &sm.units[i]
		ix.Add(Doc{Seq: u.seq, Part: int(u.part), Time: u.time, Text: sm.textOf(i)})
	}
	return ix
}

func paperPercentileMs(durs []time.Duration, pct float64) float64 {
	if len(durs) == 0 {
		return 0
	}
	cp := make([]time.Duration, len(durs))
	copy(cp, durs)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp)-1) * pct)
	return float64(cp[idx].Microseconds()) / 1000.0
}

func paperMeanMs(durs []time.Duration) float64 {
	if len(durs) == 0 {
		return 0
	}
	var sum int64
	for _, d := range durs {
		sum += d.Microseconds()
	}
	return (float64(sum) / float64(len(durs))) / 1000.0
}

// TestPaperRepro_AblationsAndPareto deterministically reproduces the 15-configuration
// cumulative (C0..C7) and leave-one-out (C7 - X) retrieval ablation tables and 8-budget
// Pareto curves across all 1,532 LoCoMo and 479 LongMemEval-S evidence questions.
//
// Required env vars: TIDE_BENCH_LME, TIDE_BENCH_LOCOMO
// Optional env var:  TIDE_BENCH_OUT_DIR (writes data/paper_results.txt and figures/pareto_*.csv)
func TestPaperRepro_AblationsAndPareto(t *testing.T) {
	if os.Getenv("TIDE_BENCH_LME") == "" || os.Getenv("TIDE_BENCH_LOCOMO") == "" {
		t.Skip("set TIDE_BENCH_LME and TIDE_BENCH_LOCOMO to run paper ablation replay")
	}
	budgets := []int{400, 800, 1200, 1600, 2400, 3200, 4800, 6400}
	configs := []paperAblationFlags{
		{name: "C0_Vanilla_BM25", pureLexWords: true},
		{name: "C1_Bilingual_Morph_MicroFacets", pureLexOwn: true},
		{name: "C2_DualIndex_CalibRRF_Recency", useRecency: true},
		{name: "C3_Plus_SubQ_RelTime_Speaker", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true},
		{name: "C4_Plus_Pragmatic_Polarity", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: true},
		{name: "C5_Plus_CoEpisodic_PPR", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: true, usePPR: true},
		{name: "C6_Plus_Pragmatic_Dyads", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: true, usePPR: true, useDyads: true},
		{name: "C7_Full_TideRT_V2", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: true, usePPR: true, useDyads: true, useSubmodular: true},

		{name: "LOO_wo_Submodular_Packing", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: true, usePPR: true, useDyads: true, useSubmodular: false},
		{name: "LOO_wo_Pragmatic_Polarity", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: false, usePPR: true, useDyads: true, useSubmodular: true},
		{name: "LOO_wo_CoEpisodic_PPR", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: true, usePPR: false, useDyads: true, useSubmodular: true},
		{name: "LOO_wo_Morph_MicroFacets", useWordsOwn: true, useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: true, usePPR: true, useDyads: true, useSubmodular: true},
		{name: "LOO_wo_Dyads_Continuation", useRecency: true, useSubQ: true, useSpeaker: true, useRelTime: true, usePragmatics: true, usePPR: true, useDyads: false, useSubmodular: true},
		{name: "LOO_wo_Speaker_Attribution", useRecency: true, useSubQ: true, useSpeaker: false, useRelTime: true, usePragmatics: true, usePPR: true, useDyads: true, useSubmodular: true},
		{name: "LOO_wo_Recency_RelTime", useRecency: false, useSubQ: true, useSpeaker: true, useRelTime: false, usePragmatics: true, usePPR: true, useDyads: true, useSubmodular: true},
	}

	type aggMetrics struct {
		all, any, qs int
		tFound, tTot int
		lmeByType    map[string][2]int
		locByCat     map[int][2]int
	}
	newAgg := func() *aggMetrics {
		return &aggMetrics{
			lmeByType: map[string][2]int{},
			locByCat:  map[int][2]int{},
		}
	}

	lmeStats := make([][]*aggMetrics, len(configs))
	locStats := make([][]*aggMetrics, len(configs))
	for ci := range configs {
		lmeStats[ci] = make([]*aggMetrics, len(budgets))
		locStats[ci] = make([]*aggMetrics, len(budgets))
		for bi := range budgets {
			lmeStats[ci][bi] = newAgg()
			locStats[ci][bi] = newAgg()
		}
	}

	convs := loadLocomo(t)
	var locLatMu sync.Mutex
	var locDurs []time.Duration
	var statsMu sync.Mutex

	for ciConv, c := range convs {
		msgs := make([]sessionstore.Message, len(c.texts))
		for i, tx := range c.texts {
			msgs[i] = sessionstore.Message{
				Seq:     uint64(i + 1),
				Role:    "user",
				Content: tx,
				Parts:   []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: tx}},
			}
		}
		sid := fmt.Sprintf("loc-%d", ciConv)
		m := NewMemory(fakeSource{sid: msgs}, DefaultSettings())
		m.Warm(sid)
		sm := m.session(sid, false)
		wordsOwn := buildPaperWordsOwnIndex(sm, m.set.Params)

		workers := runtime.NumCPU()
		jobs := make(chan locomoQA, len(c.qa))
		for _, qa := range c.qa {
			if qa.Category >= 1 && qa.Category <= 4 {
				jobs <- qa
			}
		}
		close(jobs)

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for qa := range jobs {
					_, _, totCheck := evidenceInView(c, qa, map[int]bool{})
					if totCheck == 0 {
						continue
					}
					t0 := time.Now()
					prodHits, _ := m.Search(sid, qa.Question, 180)
					dt := time.Since(t0)
					locLatMu.Lock()
					locDurs = append(locDurs, dt)
					locLatMu.Unlock()

					for cfgIdx, cfg := range configs {
						res := runPaperAblationPipeline(sm, wordsOwn, qa.Question, cfg, 180)
						if cfg.name == "C7_Full_TideRT_V2" && len(res) != len(prodHits) {
							t.Errorf("C7 length mismatch vs prod Search: %d vs %d", len(res), len(prodHits))
						}
						for bIdx, b := range budgets {
							inView := make(map[int]bool, 32)
							usedTok := 0
							for _, h := range res {
								cost := benchToks(h.Text)
								if usedTok+cost > b {
									continue
								}
								usedTok += cost
								inView[int(h.Seq)-1] = true
							}
							all, f, tot := evidenceInView(c, qa, inView)
							statsMu.Lock()
							st := locStats[cfgIdx][bIdx]
							st.qs++
							st.tFound += f
							st.tTot += tot
							cs := st.locByCat[qa.Category]
							cs[1]++
							if all {
								st.all++
								cs[0]++
							}
							if f > 0 {
								st.any++
							}
							st.locByCat[qa.Category] = cs
							statsMu.Unlock()
						}
					}
				}
			}()
		}
		wg.Wait()
	}

	items := loadLME(t)
	var lmeLatMu sync.Mutex
	var lmeDurs []time.Duration
	type lmeJob struct {
		idx int
		it  lmeItem
	}
	lmeJobs := make(chan lmeJob, len(items))
	for ii, it := range items {
		lmeJobs <- lmeJob{idx: ii, it: it}
	}
	close(lmeJobs)

	var wgLME sync.WaitGroup
	for w := 0; w < runtime.NumCPU(); w++ {
		wgLME.Add(1)
		go func() {
			defer wgLME.Done()
			for jb := range lmeJobs {
				c, gold := lmeConv(jb.it)
				if len(gold) == 0 {
					continue
				}
				msgs := make([]sessionstore.Message, len(c.texts))
				for i, tx := range c.texts {
					role := "user"
					if strings.Contains(tx, "] assistant: ") {
						role = "assistant"
					}
					msgs[i] = sessionstore.Message{
						Seq:     uint64(i + 1),
						Role:    role,
						Content: tx,
						Parts:   []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: tx}},
					}
				}
				sid := fmt.Sprintf("lme-%d", jb.idx)
				m := NewMemory(fakeSource{sid: msgs}, DefaultSettings())
				m.Warm(sid)
				sm := m.session(sid, false)
				wordsOwn := buildPaperWordsOwnIndex(sm, m.set.Params)

				t0 := time.Now()
				prodHits, _ := m.Search(sid, jb.it.Question, 180)
				dt := time.Since(t0)
				lmeLatMu.Lock()
				lmeDurs = append(lmeDurs, dt)
				lmeLatMu.Unlock()

				for cfgIdx, cfg := range configs {
					res := runPaperAblationPipeline(sm, wordsOwn, jb.it.Question, cfg, 180)
					if cfg.name == "C7_Full_TideRT_V2" && len(res) != len(prodHits) {
						t.Errorf("LME C7 length mismatch vs prod Search: %d vs %d", len(res), len(prodHits))
					}
					for bIdx, b := range budgets {
						inView := make(map[int]bool, 32)
						usedTok := 0
						for _, h := range res {
							cost := benchToks(h.Text)
							if usedTok+cost > b {
								continue
							}
							usedTok += cost
							inView[int(h.Seq)-1] = true
						}
						foundCnt := 0
						for _, g := range gold {
							if inView[g] {
								foundCnt++
							}
						}
						allOk := foundCnt == len(gold)
						anyOk := foundCnt > 0

						statsMu.Lock()
						st := lmeStats[cfgIdx][bIdx]
						st.qs++
						st.tFound += foundCnt
						st.tTot += len(gold)
						ts := st.lmeByType[jb.it.Type]
						ts[1]++
						if allOk {
							st.all++
							ts[0]++
						}
						if anyOk {
							st.any++
						}
						st.lmeByType[jb.it.Type] = ts
						statsMu.Unlock()
					}
				}
			}
		}()
	}
	wgLME.Wait()

	var sb strings.Builder
	fmt.Fprintf(&sb, "LOCOMO LATENCY (1532 Qs, parallel load): p50=%.2f ms, p95=%.2f ms, p99=%.2f ms, mean=%.2f ms\n",
		paperPercentileMs(locDurs, 0.50), paperPercentileMs(locDurs, 0.95), paperPercentileMs(locDurs, 0.99), paperMeanMs(locDurs))
	fmt.Fprintf(&sb, "LONGMEMEVAL LATENCY (479 Qs, parallel load): p50=%.2f ms, p95=%.2f ms, p99=%.2f ms, mean=%.2f ms\n\n",
		paperPercentileMs(lmeDurs, 0.50), paperPercentileMs(lmeDurs, 0.95), paperPercentileMs(lmeDurs, 0.99), paperMeanMs(lmeDurs))

	for bIdx, b := range budgets {
		if b != 1600 && b != 3200 && b != 6400 {
			continue
		}
		fmt.Fprintf(&sb, "=== ABLATION @ %d TOKENS ===\n", b)
		for cfgIdx, cfg := range configs {
			ls := lmeStats[cfgIdx][bIdx]
			cs := locStats[cfgIdx][bIdx]
			pctLME := func(k string) float64 {
				v := ls.lmeByType[k]
				return 100 * float64(v[0]) / float64(max(v[1], 1))
			}
			pctLOC := func(cat int) float64 {
				v := cs.locByCat[cat]
				return 100 * float64(v[0]) / float64(max(v[1], 1))
			}
			fmt.Fprintf(&sb, "%-32s | LME ALL=%6.2f%% (%3d/%3d) TURN=%6.2f%% ANY=%6.2f%% [user=%5.1f%% asst=%5.1f%% ku=%5.1f%% temp=%5.1f%% pref=%5.1f%% ms=%5.1f%%] | LOC ALL=%6.2f%% (%4d/%4d) TURN=%6.2f%% ANY=%6.2f%% [sh=%5.1f%% temp=%5.1f%% mh=%5.1f%% od=%5.1f%%]\n",
				cfg.name,
				100*float64(ls.all)/float64(ls.qs), ls.all, ls.qs,
				100*float64(ls.tFound)/float64(ls.tTot),
				100*float64(ls.any)/float64(ls.qs),
				pctLME("single-session-user"), pctLME("single-session-assistant"), pctLME("knowledge-update"),
				pctLME("temporal-reasoning"), pctLME("single-session-preference"), pctLME("multi-session"),
				100*float64(cs.all)/float64(cs.qs), cs.all, cs.qs,
				100*float64(cs.tFound)/float64(cs.tTot),
				100*float64(cs.any)/float64(cs.qs),
				pctLOC(4), pctLOC(2), pctLOC(1), pctLOC(3))
		}
		sb.WriteByte('\n')
	}

	v1LME := []float64{53.44, 64.30, 70.15, 75.16, 79.54, 83.09, 84.13, 86.22}
	v1LOC := []float64{63.84, 70.82, 74.41, 76.76, 80.29, 82.25, 84.66, 85.84}

	var csvLME, csvLOC strings.Builder
	csvLME.WriteString("budget,bm25,concept,dualrrf,tidert_v1,tidert,tidert_any\n")
	csvLOC.WriteString("budget,bm25,concept,dualrrf,tidert_v1,tidert,tidert_any\n")
	fmt.Fprintf(&sb, "=== PARETO 8 BUDGETS (LME & LOCOMO) ===\n")
	for bIdx, b := range budgets {
		l0, l1, l2, l7 := lmeStats[0][bIdx], lmeStats[1][bIdx], lmeStats[2][bIdx], lmeStats[7][bIdx]
		c0, c1, c2, c7 := locStats[0][bIdx], locStats[1][bIdx], locStats[2][bIdx], locStats[7][bIdx]
		fmt.Fprintf(&csvLME, "%d,%.2f,%.2f,%.2f,%.2f,%.2f,%.2f\n",
			b,
			100*float64(l0.all)/float64(l0.qs),
			100*float64(l1.all)/float64(l1.qs),
			100*float64(l2.all)/float64(l2.qs),
			v1LME[bIdx],
			100*float64(l7.all)/float64(l7.qs),
			100*float64(l7.any)/float64(l7.qs))
		fmt.Fprintf(&csvLOC, "%d,%.2f,%.2f,%.2f,%.2f,%.2f,%.2f\n",
			b,
			100*float64(c0.all)/float64(c0.qs),
			100*float64(c1.all)/float64(c1.qs),
			100*float64(c2.all)/float64(c2.qs),
			v1LOC[bIdx],
			100*float64(c7.all)/float64(c7.qs),
			100*float64(c7.any)/float64(c7.qs))
		fmt.Fprintf(&sb, "B=%4d | LME: BM25=%.2f V1=%.2f V2=%.2f ANY=%.2f | LOC: BM25=%.2f V1=%.2f V2=%.2f ANY=%.2f\n",
			b,
			100*float64(l0.all)/float64(l0.qs), v1LME[bIdx], 100*float64(l7.all)/float64(l7.qs), 100*float64(l7.any)/float64(l7.qs),
			100*float64(c0.all)/float64(c0.qs), v1LOC[bIdx], 100*float64(c7.all)/float64(c7.qs), 100*float64(c7.any)/float64(c7.qs))
	}

	if outDir := os.Getenv("TIDE_BENCH_OUT_DIR"); outDir != "" {
		_ = os.MkdirAll(filepath.Join(outDir, "data"), 0o755)
		_ = os.MkdirAll(filepath.Join(outDir, "figures"), 0o755)
		if err := os.WriteFile(filepath.Join(outDir, "data", "paper_results.txt"), []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outDir, "figures", "pareto_lme.csv"), []byte(csvLME.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outDir, "figures", "pareto_locomo.csv"), []byte(csvLOC.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("\n" + sb.String())
}
