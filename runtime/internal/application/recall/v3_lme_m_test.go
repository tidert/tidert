package recall

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

// TestV3LongMemEvalM_MillionTokenStream streams the 2.73 GB LongMemEval-M corpus
// (~500 sessions / ~1.5 million tokens per haystack, ~740 million total tokens across
// all 500 items) one item at a time through a disk-backed recall.seg (asserting 0 B
// of inline passage strings in Go heap RAM), records exact 1.5M-token retrieval recall
// and CPU latency, and exports grounded reader views to TIDE_BENCH_OUT_DIR/data/v3_lme_m_views.jsonl.
func TestV3LongMemEvalM_MillionTokenStream(t *testing.T) {
	lmeMPath := os.Getenv("TIDE_BENCH_LME_M")
	outDir := os.Getenv("TIDE_BENCH_OUT_DIR")
	if lmeMPath == "" || outDir == "" {
		t.Skip("set TIDE_BENCH_LME_M and TIDE_BENCH_OUT_DIR")
	}
	f, err := os.Open(lmeMPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	dec := json.NewDecoder(bufio.NewReaderSize(f, 4<<20))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('[') {
		t.Fatalf("expected JSON array '[' in LongMemEval-M, got %v (err=%v)", tok, err)
	}

	_ = os.MkdirAll(outDir+"/data", 0o755)
	fViews, err := os.Create(outDir + "/data/v3_lme_m_views.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer fViews.Close()
	enc := json.NewEncoder(fViews)

	type mStat struct {
		all, any, qs int
		byCat        map[string][2]int
	}
	methods := []string{"round_bm25_3200", "bm25_800b_3200", "v3_cpu_3200", "v3_cpu_adaptive"}
	stats := map[string]*mStat{}
	for _, m := range methods {
		stats[m] = &mStat{byCat: map[string][2]int{}}
	}

	var totalHaystackTokens int64
	var totalUnitsIndexed int64
	var totalSessions int64
	var searchDurs []time.Duration
	var peakHeapAllocMB float64
	idx := 0

	for dec.More() {
		var it lmeFullItem
		if err := dec.Decode(&it); err != nil {
			t.Fatalf("decode item %d: %v", idx, err)
		}

		segDir, err := os.MkdirTemp("", "tidert_lmem_*")
		if err != nil {
			t.Fatal(err)
		}
		set := DefaultSettings()
		set.Dir = func(sid string) string { return segDir }
		mem := NewMemory(nil, set)
		sm := mem.session("m", true)
		ds, err := openDiskSegment(segDir, nil)
		if err != nil {
			_ = os.RemoveAll(segDir)
			t.Fatal(err)
		}
		sm.mu.Lock()
		sm.seg = ds
		sm.ready = true

		roundIdx := NewIndex(DefaultParams(), DefaultAnalyzer())
		var roundTexts []string
		wordsOwn := NewIndex(DefaultParams(), DefaultAnalyzer())

		var unitToTurn []int
		goldTurns := map[int]bool{}
		roundToGold := map[int]bool{}
		turnIdx := 0
		seq := uint64(0)

		for si, sess := range it.Sessions {
			totalSessions++
			date := ""
			if si < len(it.Dates) {
				date = it.Dates[si]
			}
			ts := parseLeadingTimestamp("[" + date + "]")
			for _, tr := range sess {
				if tr.HasAnswer {
					goldTurns[turnIdx] = true
					roundToGold[len(roundTexts)] = true
				}
				rawTurnText := "[" + date + "] " + tr.Role + ": " + tr.Content
				totalHaystackTokens += int64(len(rawTurnText)/4 + 1)
				roundIdx.Add(Doc{Seq: uint64(len(roundTexts) + 1), Part: 0, Text: rawTurnText})
				roundTexts = append(roundTexts, rawTurnText)

				seq++
				before := len(sm.units)
				mem.addLocked(sm, "m", sessionstore.Message{
					Seq:        seq,
					Role:       tr.Role,
					Content:    tr.Content,
					TsUnixNano: ts,
				})
				after := len(sm.units)
				for u := before; u < after; u++ {
					unitToTurn = append(unitToTurn, turnIdx)
					wordsOwn.Add(Doc{Seq: seq, Part: int(sm.units[u].part), Text: sm.textOf(u)})
				}
				turnIdx++
			}
		}

		nUnits := len(sm.units)
		totalUnitsIndexed += int64(nUnits)
		inlineBytes := 0
		for u := range sm.units {
			inlineBytes += len(sm.units[u].inlineText)
		}
		sm.mu.Unlock()
		if inlineBytes != 0 {
			ds.close()
			_ = os.RemoveAll(segDir)
			t.Fatalf("expected 0 B inline heap text on 1.5M-token LongMemEval-M item %d, got %d", idx, inlineBytes)
		}

		qTime := parseLeadingTimestamp("[" + it.QDate + "]")
		t0 := time.Now()
		resV3, _ := mem.SearchWithOptions("m", it.Question, 180, nil, qTime, 0)
		searchDurs = append(searchDurs, time.Since(t0))

		// Round BM25
		rHits := roundIdx.LexicalFiltered(it.Question, 120, nil)
		var rRes []Result
		rGotGold := map[int]bool{}
		rUsed := 0
		for _, h := range rHits {
			tx := roundTexts[h.Doc]
			c := len(tx)/4 + 1
			if rUsed+c > 3200 {
				continue
			}
			rUsed += c
			if roundToGold[h.Doc] {
				rGotGold[h.Doc] = true
			}
			rRes = append(rRes, Result{Unit: Unit{Seq: uint64(h.Doc + 1), Part: 0, Text: tx}, Score: h.Score})
		}
		vRound, tokRound, _ := packChronologicalView(rRes, 3200)

		// 800B Vanilla BM25
		c0Hits := wordsOwn.LexicalFiltered(it.Question, 180, nil)
		c0Res := make([]Result, len(c0Hits))
		for i, h := range c0Hits {
			c0Res[i] = Result{Unit: sm.unitOf(h.Doc), Score: h.Score}
		}

		takeFixed := func(res []Result, b int) []Result {
			var out []Result
			u := 0
			for _, r := range res {
				c := len(r.Text)/4 + 1
				if u+c > b {
					continue
				}
				u += c
				out = append(out, r)
			}
			return out
		}
		selBM25 := takeFixed(c0Res, 3200)
		selV3Fixed := takeFixed(resV3, 3200)
		selV3Adapt := AdaptiveSelectResults(it.Question, resV3, 3200)

		if len(goldTurns) > 0 {
			// Record Round BM25 recall
			stR := stats["round_bm25_3200"]
			stR.qs++
			vcR := stR.byCat[it.Type]
			vcR[1]++
			if len(rGotGold) > 0 {
				stR.any++
			}
			if len(rGotGold) == len(goldTurns) {
				stR.all++
				vcR[0]++
			}
			stR.byCat[it.Type] = vcR

			docBySP := make(map[[2]uint64]int, nUnits)
			for ui, u := range sm.units {
				docBySP[[2]uint64{u.seq, uint64(u.part)}] = ui
			}
			evalUnitSel := func(mName string, sel []Result) {
				got := map[int]bool{}
				for _, r := range sel {
					if di, ok := docBySP[[2]uint64{r.Seq, uint64(r.Part)}]; ok {
						got[unitToTurn[di]] = true
					}
				}
				hit := 0
				for gt := range goldTurns {
					if got[gt] {
						hit++
					}
				}
				st := stats[mName]
				st.qs++
				vc := st.byCat[it.Type]
				vc[1]++
				if hit > 0 {
					st.any++
				}
				if hit == len(goldTurns) {
					st.all++
					vc[0]++
				}
				st.byCat[it.Type] = vc
			}
			evalUnitSel("bm25_800b_3200", selBM25)
			evalUnitSel("v3_cpu_3200", selV3Fixed)
			evalUnitSel("v3_cpu_adaptive", selV3Adapt)
		}

		vV3Adapt, tokV3Adapt := FormatGroundedView(selV3Adapt, qTime)
		vV3Fixed, tokV3Fixed := FormatGroundedView(selV3Fixed, qTime)

		if err := enc.Encode(exportedLMEView{
			Index:        idx,
			QuestionID:   it.ID,
			Category:     it.Type,
			Abstention:   strings.HasSuffix(it.ID, "_abs"),
			Question:     it.Question,
			QuestionDate: it.QDate,
			Gold:         stringifyAns(it.Answer),
			Views: map[string]string{
				"round_bm25":         vRound,
				"tidert_v3_cpu_3200": vV3Fixed,
				"tidert_v3_cpu":      vV3Adapt,
			},
			Tokens: map[string]int{
				"round_bm25":         tokRound,
				"tidert_v3_cpu_3200": tokV3Fixed,
				"tidert_v3_cpu":      tokV3Adapt,
			},
		}); err != nil {
			ds.close()
			_ = os.RemoveAll(segDir)
			t.Fatal(err)
		}

		ds.close()
		_ = os.RemoveAll(segDir)
		idx++
		if idx%25 == 0 {
			runtime.GC()
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			mb := float64(ms.HeapAlloc) / (1024.0 * 1024.0)
			if mb > peakHeapAllocMB {
				peakHeapAllocMB = mb
			}
			t.Logf("Streamed %d/500 LongMemEval-M items (~%.1fM tokens indexed, heap=%.1f MB, p50=%.2f ms)",
				idx, float64(totalHaystackTokens)/1e6, mb, paperPercentileMs(searchDurs, 0.50))
		}
	}

	var rep strings.Builder
	fmt.Fprintf(&rep, "=== TIDERT V3 LONGMEMEVAL-M MILLION-TOKEN STREAMING BENCHMARK (%d ITEMS) ===\n", idx)
	fmt.Fprintf(&rep, "Mean Haystack Size: %d tokens/item (~%.2fM tokens/item; %.1fM total tokens; %d sessions/item; %d 800B disk units/item)\n",
		totalHaystackTokens/int64(max(1, idx)),
		float64(totalHaystackTokens)/float64(max(1, idx))/1e6,
		float64(totalHaystackTokens)/1e6,
		totalSessions/int64(max(1, idx)),
		totalUnitsIndexed/int64(max(1, idx)),
	)
	fmt.Fprintf(&rep, "Disk-Segment Memory Invariant: 0 B inline passage strings in Go heap RAM (peak live HeapAlloc after GC = %.1f MB)\n", peakHeapAllocMB)
	fmt.Fprintf(&rep, "1.5M-Token CPU Search Latency: p50=%.2f ms, p95=%.2f ms, p99=%.2f ms, mean=%.2f ms\n\n",
		paperPercentileMs(searchDurs, 0.50), paperPercentileMs(searchDurs, 0.95), paperPercentileMs(searchDurs, 0.99), paperMeanMs(searchDurs))

	for _, m := range methods {
		st := stats[m]
		pct := func(k string) float64 {
			v := st.byCat[k]
			return 100 * float64(v[0]) / float64(max(1, v[1]))
		}
		fmt.Fprintf(&rep, "%-18s | ALL=%6.2f%% (%3d/%d) | ANY=%6.2f%% | user=%5.1f%% asst=%5.1f%% ku=%5.1f%% temp=%5.1f%% pref=%5.1f%% ms=%5.1f%%\n",
			m,
			100*float64(st.all)/float64(max(1, st.qs)), st.all, st.qs,
			100*float64(st.any)/float64(max(1, st.qs)),
			pct("single-session-user"), pct("single-session-assistant"), pct("knowledge-update"),
			pct("temporal-reasoning"), pct("single-session-preference"), pct("multi-session"),
		)
	}
	_ = os.WriteFile(outDir+"/data/v3_lme_m_retrieval_report.txt", []byte(rep.String()), 0o644)
	t.Log("\n" + rep.String())
}
