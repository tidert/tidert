package recall

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestV3CognitiveUnitSmoke(t *testing.T) {
	facets := extractQueryFacets("Compare two past fixes: (1) pallets/flask regarding blueprint empty name and (2) sympy/sympy regarding poly factor. State paths for both.")
	if len(facets) != 2 {
		t.Fatalf("expected 2 numbered facets, got %d: %v", len(facets), facets)
	}
	epTime := time.Date(2023, 7, 3, 13, 14, 0, 0, time.UTC)
	hints := resolveDeicticAnchors(epTime, "Melanie: I signed up for a pottery class yesterday and will go camping next week!")
	if !strings.Contains(hints, "yesterday=2 July 2023") {
		t.Fatalf("expected deictic yesterday=2 July 2023, got %q", hints)
	}
	refNano := time.Date(2023, 7, 10, 0, 0, 0, 0, time.UTC).UnixNano()
	view, toks := FormatGroundedView([]Result{
		{Unit: Unit{Session: "s1", Seq: 1, Part: 0, Time: epTime.UnixNano(), Role: "user", Text: "[3 July 2023] Melanie: I signed up for a pottery class yesterday!"}},
	}, refNano)
	if toks <= 0 || !strings.Contains(view, "7 days before current date") || !strings.Contains(view, "yesterday=2 July 2023") {
		t.Fatalf("unexpected grounded view:\n%s", view)
	}
}

func TestV3RetrievalQualificationSuite(t *testing.T) {
	if os.Getenv("TIDE_RUN_V3_QUAL") == "" {
		t.Skip("set TIDE_RUN_V3_QUAL=1 to run V3 full retrieval qualification")
	}

	// 1. SWE-bench 47-Compaction Session (0 B heap strings, 140 queries)
	if swePath := os.Getenv("TIDE_BENCH_SWE_SESSION"); swePath != "" {
		T_SWE47(t, swePath)
	}

	// 2. LongMemEval-S (479 evidence items, 115k tok/session)
	if lmePath := os.Getenv("TIDE_BENCH_LME"); lmePath != "" {
		T_LME479_V3(t, lmePath)
	}

	// 3. LoCoMo (1,532 evidence items, CPU + Centered int8)
	if locPath := os.Getenv("TIDE_BENCH_LOCOMO"); locPath != "" {
		T_LOCOMO1532_V3(t, locPath, os.Getenv("TIDE_BENCH_LOCOMO_VECS"))
	}
}

func T_SWE47(t *testing.T, sweSessionPath string) {
	raw, err := os.ReadFile(sweSessionPath)
	if err != nil {
		t.Fatal(err)
	}
	var bundle struct {
		TotalCompactions int    `json:"total_compactions"`
		MinActiveSeq     uint64 `json:"min_active_seq"`
		ActiveTail       []struct {
			Seq uint64 `json:"seq"`
		} `json:"active_tail"`
		Messages []struct {
			Seq        uint64 `json:"seq"`
			Role       string `json:"role"`
			TsUnixNano int64  `json:"ts_unix_nano"`
			Content    string `json:"content"`
		} `json:"messages"`
		TaskMeta []struct {
			GoldEvidenceSeqs []uint64 `json:"gold_evidence_seqs"`
		} `json:"task_meta"`
		Queries []struct {
			QID                string `json:"qid"`
			QType              string `json:"qtype"`
			Question           string `json:"question"`
			GoldTasks          []int  `json:"gold_tasks"`
			MaxCompactionDepth int    `json:"max_compaction_depth"`
		} `json:"queries"`
	}
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatal(err)
	}

	segDir := t.TempDir()
	set := DefaultSettings()
	set.Dir = func(sid string) string { return segDir }
	mem := NewMemory(nil, set)
	sm := mem.session("swe", true)
	ds, err := openDiskSegment(segDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ds.close()
	sm.mu.Lock()
	sm.seg = ds
	sm.ready = true
	for _, m := range bundle.Messages {
		mem.addLocked(sm, "swe", sessionstore.Message{
			Seq:        m.Seq,
			Role:       m.Role,
			Content:    m.Content,
			TsUnixNano: m.TsUnixNano,
		})
	}
	inlineBytes := 0
	for i := range sm.units {
		inlineBytes += len(sm.units[i].inlineText)
	}
	sm.mu.Unlock()
	if inlineBytes != 0 {
		t.Fatalf("expected 0 inline heap bytes, got %d", inlineBytes)
	}

	activeSeqs := map[uint64]bool{}
	for _, am := range bundle.ActiveTail {
		activeSeqs[am.Seq] = true
	}

	for _, mode := range []string{"fixed_3200", "adaptive_3200"} {
		hits := 0
		byType := map[string][2]int{}
		byDepth := map[string][2]int{}
		var totalTok int
		var durs []time.Duration

		for _, q := range bundle.Queries {
			t0 := time.Now()
			res, _ := mem.SearchBefore("swe", q.Question, len(sm.units), bundle.MinActiveSeq)
			durs = append(durs, time.Since(t0))

			var sel []Result
			if mode == "fixed_3200" {
				u := 0
				for _, r := range res {
					c := len(r.Text)/4 + 1
					if u+c > 3200 {
						continue
					}
					u += c
					sel = append(sel, r)
				}
			} else {
				sel = AdaptiveSelectResults(q.Question, res, 3200)
			}
			got := map[uint64]bool{}
			used := 0
			for _, r := range sel {
				got[r.Seq] = true
				used += len(r.Text)/4 + 1
			}
			totalTok += used

			allOk := true
			for _, ti := range q.GoldTasks {
				tm := bundle.TaskMeta[ti]
				ok := false
				for _, gs := range tm.GoldEvidenceSeqs[1:] {
					if got[gs] || activeSeqs[gs] {
						ok = true
						break
					}
				}
				if !ok {
					allOk = false
					break
				}
			}

			vt := byType[q.QType]
			vt[1]++
			bk := "31+"
			if q.MaxCompactionDepth <= 10 {
				bk = "01-10"
			} else if q.MaxCompactionDepth <= 20 {
				bk = "11-20"
			} else if q.MaxCompactionDepth <= 30 {
				bk = "21-30"
			}
			vd := byDepth[bk]
			vd[1]++
			if allOk {
				hits++
				vt[0]++
				vd[0]++
			}
			byType[q.QType] = vt
			byDepth[bk] = vd
		}

		nq := len(bundle.Queries)
		t.Logf("[V3 SWE-%d CPU %-13s (mean_tok=%4d, p50=%.2fms)] ALL-%d=%.2f%% (%d/%d) | file_commit=%.1f%% f2p=%.1f%% multi_synth=%.1f%% | d[31+]=%.1f%%(%d/%d)",
			bundle.TotalCompactions, mode, totalTok/nq, paperPercentileMs(durs, 0.50),
			nq, 100*float64(hits)/float64(nq), hits, nq,
			100*float64(byType["file_and_commit"][0])/float64(max(1, byType["file_and_commit"][1])),
			100*float64(byType["regression_test"][0])/float64(max(1, byType["regression_test"][1])),
			100*float64(byType["multi_compaction_synthesis"][0])/float64(max(1, byType["multi_compaction_synthesis"][1])),
			100*float64(byDepth["31+"][0])/float64(max(1, byDepth["31+"][1])), byDepth["31+"][0], byDepth["31+"][1],
		)
	}
}

func T_LME479_V3(t *testing.T, lmePath string) {
	raw, err := os.ReadFile(lmePath)
	if err != nil {
		t.Fatal(err)
	}
	var items []lmeFullItem
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}

	type modeStat struct {
		all, any, qs int
		tokSum       int
		byCat        map[string][2]int
	}
	modes := []string{"fixed_1600", "fixed_3200", "adaptive_3200", "fixed_6400"}
	stats := map[string]*modeStat{}
	for _, m := range modes {
		stats[m] = &modeStat{byCat: map[string][2]int{}}
	}
	var mu sync.Mutex
	jobs := make(chan lmeFullItem, len(items))
	for _, it := range items {
		jobs <- it
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range jobs {
				mem, sm, unitToTurn, goldTurns := buildLMEMemoryUnits(it)
				if len(goldTurns) == 0 {
					continue
				}
				qTime := parseLeadingTimestamp("[" + it.QDate + "]")
				res, _ := mem.SearchWithOptions("s", it.Question, len(sm.units), nil, qTime, 0)
				docBySP := make(map[[2]uint64]int, len(sm.units))
				for ui, u := range sm.units {
					docBySP[[2]uint64{u.seq, uint64(u.part)}] = ui
				}

				evalList := func(mName string, sel []Result) {
					gotTurn := map[int]bool{}
					used := 0
					for _, r := range sel {
						used += len(r.Text)/4 + 1
						if di, ok := docBySP[[2]uint64{r.Seq, uint64(r.Part)}]; ok {
							gotTurn[unitToTurn[di]] = true
						}
					}
					hit := 0
					for gt := range goldTurns {
						if gotTurn[gt] {
							hit++
						}
					}
					mu.Lock()
					st := stats[mName]
					st.qs++
					st.tokSum += used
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
					mu.Unlock()
				}

				takeFixed := func(b int) []Result {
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

				evalList("fixed_1600", takeFixed(1600))
				evalList("fixed_3200", takeFixed(3200))
				evalList("adaptive_3200", AdaptiveSelectResults(it.Question, res, 3200))
				evalList("fixed_6400", takeFixed(6400))
			}
		}()
	}
	wg.Wait()

	for _, m := range modes {
		st := stats[m]
		pct := func(k string) float64 {
			v := st.byCat[k]
			return 100 * float64(v[0]) / float64(max(1, v[1]))
		}
		t.Logf("[V3 LME-479 CPU %-13s (mean_tok=%4d)] ALL=%6.2f%% (%d/%d) ANY=%6.2f%% | user=%.1f%% asst=%.1f%% ku=%.1f%% temp=%.1f%% pref=%.1f%% ms=%.1f%%",
			m, st.tokSum/max(1, st.qs),
			100*float64(st.all)/float64(st.qs), st.all, st.qs,
			100*float64(st.any)/float64(st.qs),
			pct("single-session-user"), pct("single-session-assistant"), pct("knowledge-update"),
			pct("temporal-reasoning"), pct("single-session-preference"), pct("multi-session"),
		)
	}
}

func T_LOCOMO1532_V3(t *testing.T, locPath, vecPath string) {
	rawLoc, err := os.ReadFile(locPath)
	if err != nil {
		t.Fatal(err)
	}
	var samples []locomoFullSample
	if err := json.Unmarshal(rawLoc, &samples); err != nil {
		t.Fatal(err)
	}
	var vb precomputedVecBundle
	hasVecs := false
	if vecPath != "" {
		if rawV, err := os.ReadFile(vecPath); err == nil {
			if err := json.Unmarshal(rawV, &vb); err == nil {
				hasVecs = true
			}
		}
	}

	modes := []string{"v3_cpu_3200", "v3_cpu_adaptive"}
	if hasVecs {
		modes = append(modes, "v3_int8_3200", "v3_int8_adaptive")
	}
	type locSt struct {
		all, any, qs, tokSum int
		byCat                map[int][2]int
	}
	stats := map[string]*locSt{}
	for _, m := range modes {
		stats[m] = &locSt{byCat: map[int][2]int{}}
	}

	for ci, s := range samples {
		var nums []int
		for k := range s.Conv {
			if m := sessionKey.FindStringSubmatch(k); m != nil {
				n, _ := strconv.Atoi(m[1])
				nums = append(nums, n)
			}
		}
		sort.Ints(nums)
		byDia := map[string]int{}
		var texts []string
		for _, n := range nums {
			var date string
			_ = json.Unmarshal(s.Conv[fmt.Sprintf("session_%d_date_time", n)], &date)
			var turns []locomoTurn
			_ = json.Unmarshal(s.Conv[fmt.Sprintf("session_%d", n)], &turns)
			for _, tr := range turns {
				tx := tr.Speaker + ": " + tr.Text
				if tr.Caption != "" {
					tx += " [shares a photo: " + tr.Caption + "]"
				}
				byDia[tr.DiaID] = len(texts)
				texts = append(texts, "["+date+"] "+tx)
			}
		}
		msgs := make([]sessionstore.Message, len(texts))
		for i, tx := range texts {
			msgs[i] = sessionstore.Message{
				Seq:     uint64(i + 1),
				Role:    "user",
				Content: tx,
				Parts:   []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: tx}},
			}
		}
		mCPU := NewMemory(fakeSource{"s": msgs}, DefaultSettings())
		mCPU.Warm("s")

		var mI8 *Memory
		if hasVecs {
			mI8 = NewMemory(fakeSource{"s": msgs}, DefaultSettings())
			mI8.Warm("s")
			smI8 := mI8.session("s", false)
			uVecs := vb.ConvUnitVecs[ci]
			uids := make([]uint32, len(uVecs))
			for i := range uVecs {
				uids[i] = uint32(i)
			}
			smI8.vecs.addBatch(uids, uVecs)
		}

		bConv := benchConv{id: s.ID, texts: texts, byDia: byDia}
		for qi, qa := range s.QA {
			if qa.Category < 1 || qa.Category > 4 {
				continue
			}
			lqa := locomoQA{Question: qa.Question, Evidence: qa.Evidence, Category: qa.Category}
			_, _, tot := evidenceInView(bConv, lqa, map[int]bool{})
			if tot == 0 {
				continue
			}

			evalSel := func(mName string, sel []Result) {
				iv := map[int]bool{}
				used := 0
				for _, r := range sel {
					iv[int(r.Seq)-1] = true
					used += len(r.Text)/4 + 1
				}
				all, f, _ := evidenceInView(bConv, lqa, iv)
				st := stats[mName]
				st.qs++
				st.tokSum += used
				vc := st.byCat[qa.Category]
				vc[1]++
				if f > 0 {
					st.any++
				}
				if all {
					st.all++
					vc[0]++
				}
				st.byCat[qa.Category] = vc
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

			resCPU, _ := mCPU.Search("s", qa.Question, 180)
			evalSel("v3_cpu_3200", takeFixed(resCPU, 3200))
			evalSel("v3_cpu_adaptive", AdaptiveSelectResults(qa.Question, resCPU, 3200))

			if hasVecs {
				qVec := vb.ConvQAVecs[ci][qi]
				resI8, _ := mI8.SearchWithOptions("s", qa.Question, 180, qVec, 0, 0)
				evalSel("v3_int8_3200", takeFixed(resI8, 3200))
				evalSel("v3_int8_adaptive", AdaptiveSelectResults(qa.Question, resI8, 3200))
			}
		}
	}

	for _, m := range modes {
		st := stats[m]
		pct := func(c int) float64 {
			v := st.byCat[c]
			return 100 * float64(v[0]) / float64(max(1, v[1]))
		}
		t.Logf("[V3 LoCoMo-1532 %-17s (mean_tok=%4d)] ALL=%6.2f%% (%d/%d) ANY=%6.2f%% | sh=%.1f%% temp=%.1f%% mh=%.1f%% od=%.1f%%",
			m, st.tokSum/max(1, st.qs),
			100*float64(st.all)/float64(st.qs), st.all, st.qs,
			100*float64(st.any)/float64(st.qs),
			pct(4), pct(2), pct(1), pct(3),
		)
	}
}

func TestV3ExportAllViewsAndAblations(t *testing.T) {
	mode := os.Getenv("TIDE_V3_EXPORT_MODE")
	if mode == "" {
		t.Skip("set TIDE_V3_EXPORT_MODE")
	}
	workDir := os.Getenv("TIDE_BENCH_WORK_DIR")
	outDir := os.Getenv("TIDE_BENCH_OUT_DIR")
	switch mode {
	case "export_lme500_chunks":
		v3ExportLME500Chunks(t, os.Getenv("TIDE_BENCH_LME"), workDir)
	case "build_lme500_views":
		v3BuildLME500Views(t, os.Getenv("TIDE_BENCH_LME"), workDir, outDir)
	case "build_locomo1986_views":
		v3BuildLocomo1986Views(t, os.Getenv("TIDE_BENCH_LOCOMO"), outDir)
	case "build_swe_views":
		v3BuildSWEViews(t, os.Getenv("TIDE_BENCH_SWE_SESSION"), workDir, outDir, os.Getenv("TIDE_SWE_OUT_PREFIX"))
	default:
		t.Fatalf("unknown TIDE_V3_EXPORT_MODE=%q", mode)
	}
}

func v3ExportLME500Chunks(t *testing.T, lmePath, workDir string) {
	raw, err := os.ReadFile(lmePath)
	if err != nil {
		t.Fatal(err)
	}
	var items []lmeFullItem
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(workDir, 0o755)
	seen := make(map[uint64]int, 500000)
	fChunks, err := os.Create(workDir + "/lme500_uniq_chunks.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer fChunks.Close()

	var qTexts []string
	for _, it := range items {
		_, sm, _, _ := buildLMEMemoryUnits(it)
		qTexts = append(qTexts, it.Question)
		for ui := range sm.units {
			txt := sm.textOf(ui)
			h := hashChunk64(txt)
			if _, ok := seen[h]; !ok {
				seen[h] = len(seen)
				b, _ := json.Marshal(txt)
				_, _ = fChunks.Write(b)
				_, _ = fChunks.Write([]byte("\n"))
			}
		}
	}
	qb, _ := json.Marshal(qTexts)
	if err := os.WriteFile(workDir+"/lme500_questions.json", qb, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("Exported %d unique 800B chunks across ALL %d LongMemEval-S items (including _abs)", len(seen), len(items))
}

func v3BuildLME500Views(t *testing.T, lmePath, workDir, outDir string) {
	const dim = 1024
	raw, err := os.ReadFile(lmePath)
	if err != nil {
		t.Fatal(err)
	}
	var items []lmeFullItem
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}

	// Map unique chunk hash -> index
	seen := make(map[uint64]int, 500000)
	rawChunks, err := os.ReadFile(workDir + "/lme500_uniq_chunks.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawChunks)), "\n")
	for idx, ln := range lines {
		var txt string
		if err := json.Unmarshal([]byte(ln), &txt); err != nil {
			t.Fatal(err)
		}
		seen[hashChunk64(txt)] = idx
	}
	rawChunks = nil

	chunkVecBytes, err := os.ReadFile(workDir + "/lme500_chunk_vecs.i8")
	if err != nil {
		t.Fatal(err)
	}
	qVecBytes, err := os.ReadFile(workDir + "/lme500_q_vecs.i8")
	if err != nil {
		t.Fatal(err)
	}

	type rStat struct {
		all, any, qs, tokSum int
		byCat                map[string][2]int
	}
	retModes := []string{"bgem3_gpu_3200", "v3_cpu_3200", "v3_cpu_adaptive", "v3_int8_3200", "v3_int8_adaptive", "v3_int8_6400"}
	rStats := map[string]*rStat{}
	for _, m := range retModes {
		rStats[m] = &rStat{byCat: map[string][2]int{}}
	}

	exported := make([]exportedLMEView, len(items))
	var mu sync.Mutex
	type job struct {
		idx int
		it  lmeFullItem
	}
	jobs := make(chan job, len(items))
	for i, it := range items {
		jobs <- job{idx: i, it: it}
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < min(runtime.NumCPU(), 12); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for jb := range jobs {
				it := jb.it
				memCPU, smCPU, unitToTurn, goldTurns := buildLMEMemoryUnits(it)
				memI8, smI8, _, _ := buildLMEMemoryUnits(it)
				nUnits := len(smI8.units)

				qOff := jb.idx * dim
				qVecF32 := make([]float32, dim)
				var qVecI8 [dim]int8
				for d := 0; d < dim; d++ {
					v := int8(qVecBytes[qOff+d])
					qVecI8[d] = v
					qVecF32[d] = float32(v) / 127.0
				}

				dv := &diskVectors{
					dim:     dim,
					unitIDs: make([]uint32, nUnits),
					hasUnit: make(map[uint32]struct{}, nUnits),
					data:    make([]int8, nUnits*dim),
				}
				bgeHits := make([]Hit, nUnits)
				for ui := 0; ui < nUnits; ui++ {
					txt := smI8.textOf(ui)
					cid := seen[hashChunk64(txt)]
					dv.unitIDs[ui] = uint32(ui)
					dv.hasUnit[uint32(ui)] = struct{}{}
					srcOff := cid * dim
					dstOff := ui * dim
					var dot int32
					for d := 0; d < dim; d++ {
						vb := int8(chunkVecBytes[srcOff+d])
						dv.data[dstOff+d] = vb
						dot += int32(qVecI8[d]) * int32(vb)
					}
					bgeHits[ui] = Hit{Doc: ui, Score: float64(dot)}
				}
				sort.Slice(bgeHits, func(i, j int) bool { return bgeHits[i].Score > bgeHits[j].Score })
				smI8.vecs = dv

				qTime := parseLeadingTimestamp("[" + it.QDate + "]")
				resCPU, _ := memCPU.SearchWithOptions("s", it.Question, nUnits, nil, qTime, 0)
				resI8, _ := memI8.SearchWithOptions("s", it.Question, nUnits, qVecF32, qTime, 0)

				// Round BM25 baseline for frontier model paired bootstrap CI parity
				var roundTexts []string
				roundIdx := NewIndex(DefaultParams(), DefaultAnalyzer())
				for s, sess := range it.Sessions {
					date := ""
					if s < len(it.Dates) {
						date = it.Dates[s]
					}
					for _, tr := range sess {
						tx := "[" + date + "] " + tr.Role + ": " + tr.Content
						roundIdx.Add(Doc{Seq: uint64(len(roundTexts) + 1), Part: 0, Text: tx})
						roundTexts = append(roundTexts, tx)
					}
				}
				rHits := roundIdx.LexicalFiltered(it.Question, 120, nil)
				var rRes []Result
				for _, h := range rHits {
					rRes = append(rRes, Result{Unit: Unit{Seq: uint64(h.Doc + 1), Part: 0, Text: roundTexts[h.Doc]}, Score: h.Score})
				}
				vRound, tokRound, _ := packChronologicalView(rRes, 3200)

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
				bgeRes := make([]Result, len(bgeHits))
				for i, h := range bgeHits {
					bgeRes[i] = Result{Unit: smI8.unitOf(h.Doc), Score: h.Score}
				}

				selCPUAdapt := AdaptiveSelectResults(it.Question, resCPU, 3200)
				selI8Adapt := AdaptiveSelectResults(it.Question, resI8, 3200)
				selI8Fixed := takeFixed(resI8, 3200)

				if len(goldTurns) > 0 {
					docBySP := make(map[[2]uint64]int, nUnits)
					for ui, u := range smCPU.units {
						docBySP[[2]uint64{u.seq, uint64(u.part)}] = ui
					}
					evalSel := func(mName string, sel []Result) {
						got := map[int]bool{}
						used := 0
						for _, r := range sel {
							used += len(r.Text)/4 + 1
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
						mu.Lock()
						st := rStats[mName]
						st.qs++
						st.tokSum += used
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
						mu.Unlock()
					}
					evalSel("bgem3_gpu_3200", takeFixed(bgeRes, 3200))
					evalSel("v3_cpu_3200", takeFixed(resCPU, 3200))
					evalSel("v3_cpu_adaptive", selCPUAdapt)
					evalSel("v3_int8_3200", selI8Fixed)
					evalSel("v3_int8_adaptive", selI8Adapt)
					evalSel("v3_int8_6400", takeFixed(resI8, 6400))
				}

				vCPU, tokCPU := FormatGroundedView(selCPUAdapt, qTime)
				vI8Adapt, tokI8Adapt := FormatGroundedView(selI8Adapt, qTime)
				vI8Fixed, tokI8Fixed := FormatGroundedView(selI8Fixed, qTime)

				exported[jb.idx] = exportedLMEView{
					Index:        jb.idx,
					QuestionID:   it.ID,
					Category:     it.Type,
					Abstention:   strings.HasSuffix(it.ID, "_abs"),
					Question:     it.Question,
					QuestionDate: it.QDate,
					Gold:         stringifyAns(it.Answer),
					Views: map[string]string{
						"round_bm25":         vRound,
						"tidert_v3_cpu":      vCPU,
						"tidert_v3_int8_3200": vI8Fixed,
						"tidert_v3_int8":     vI8Adapt,
					},
					Tokens: map[string]int{
						"round_bm25":         tokRound,
						"tidert_v3_cpu":      tokCPU,
						"tidert_v3_int8_3200": tokI8Fixed,
						"tidert_v3_int8":     tokI8Adapt,
					},
				}
			}
		}()
	}
	wg.Wait()

	var rep strings.Builder
	rep.WriteString("=== V3 LONGMEMEVAL-S COMPLETE (479/479 EVIDENCE ITEMS) RETRIEVAL ABLATION ===\n")
	for _, m := range retModes {
		st := rStats[m]
		pct := func(k string) float64 {
			v := st.byCat[k]
			return 100 * float64(v[0]) / float64(max(1, v[1]))
		}
		fmt.Fprintf(&rep, "%-18s (mean_tok=%4d) | ALL=%6.2f%% (%3d/%d) | ANY=%6.2f%% | user=%5.1f%% asst=%5.1f%% ku=%5.1f%% temp=%5.1f%% pref=%5.1f%% ms=%5.1f%%\n",
			m, st.tokSum/max(1, st.qs),
			100*float64(st.all)/float64(st.qs), st.all, st.qs,
			100*float64(st.any)/float64(st.qs),
			pct("single-session-user"), pct("single-session-assistant"), pct("knowledge-update"),
			pct("temporal-reasoning"), pct("single-session-preference"), pct("multi-session"),
		)
	}
	_ = os.WriteFile(outDir+"/data/v3_lme479_retrieval_report.txt", []byte(rep.String()), 0o644)
	fOut, err := os.Create(outDir + "/data/v3_lme500_views.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(fOut)
	for _, r := range exported {
		if err := enc.Encode(r); err != nil {
			t.Fatal(err)
		}
	}
	_ = fOut.Close()
	t.Log("\n" + rep.String())
}

func v3BuildLocomo1986Views(t *testing.T, locPath, outDir string) {
	rawLoc, err := os.ReadFile(locPath)
	if err != nil {
		t.Fatal(err)
	}
	var samples []locomoFullSample
	if err := json.Unmarshal(rawLoc, &samples); err != nil {
		t.Fatal(err)
	}
	rawV, err := os.ReadFile(outDir + "/data/locomo_bgem3_vecs.json")
	if err != nil {
		t.Fatal(err)
	}
	var vb precomputedVecBundle
	if err := json.Unmarshal(rawV, &vb); err != nil {
		t.Fatal(err)
	}

	var allExported []exportedLocomoView
	for ci, s := range samples {
		var nums []int
		for k := range s.Conv {
			if m := sessionKey.FindStringSubmatch(k); m != nil {
				n, _ := strconv.Atoi(m[1])
				nums = append(nums, n)
			}
		}
		sort.Ints(nums)
		var texts []string
		for _, n := range nums {
			var date string
			_ = json.Unmarshal(s.Conv[fmt.Sprintf("session_%d_date_time", n)], &date)
			var turns []locomoTurn
			_ = json.Unmarshal(s.Conv[fmt.Sprintf("session_%d", n)], &turns)
			for _, tr := range turns {
				tx := tr.Speaker + ": " + tr.Text
				if tr.Caption != "" {
					tx += " [shares a photo: " + tr.Caption + "]"
				}
				texts = append(texts, "["+date+"] "+tx)
			}
		}
		msgs := make([]sessionstore.Message, len(texts))
		for i, tx := range texts {
			ts := parseLeadingTimestamp(tx)
			msgs[i] = sessionstore.Message{
				Seq:        uint64(i + 1),
				Role:       "user",
				Content:    tx,
				TsUnixNano: ts,
				Parts:      []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: tx}},
			}
		}
		mCPU := NewMemory(fakeSource{"s": msgs}, DefaultSettings())
		mCPU.Warm("s")

		mI8 := NewMemory(fakeSource{"s": msgs}, DefaultSettings())
		mI8.Warm("s")
		smI8 := mI8.session("s", false)
		uVecs := vb.ConvUnitVecs[ci]
		uids := make([]uint32, len(uVecs))
		for i := range uVecs {
			uids[i] = uint32(i)
		}
		smI8.vecs.addBatch(uids, uVecs)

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

		for qi, qa := range s.QA {
			qVec := vb.ConvQAVecs[ci][qi]
			resCPU, _ := mCPU.Search("s", qa.Question, 180)
			resI8, _ := mI8.SearchWithOptions("s", qa.Question, 180, qVec, 0, 0)

			// Pure BGE-M3 Dense GPU baseline view (3200 tok)
			type dsc struct {
				doc int
				sc  float64
			}
			f32s := make([]dsc, len(uVecs))
			for ui, uv := range uVecs {
				var dot float64
				for j := range qVec {
					dot += float64(qVec[j]) * float64(uv[j])
				}
				f32s[ui] = dsc{ui, dot}
			}
			sort.Slice(f32s, func(i, j int) bool { return f32s[i].sc > f32s[j].sc })
			bgeRes := make([]Result, min(180, len(f32s)))
			for i := range bgeRes {
				bgeRes[i] = Result{Unit: smI8.unitOf(f32s[i].doc), Score: f32s[i].sc}
			}
			vDense, tDense, _ := packChronologicalView(bgeRes, 3200)

			vCPU, tCPU := FormatGroundedView(AdaptiveSelectResults(qa.Question, resCPU, 3200), 0)
			vI8Fixed, tI8Fixed := FormatGroundedView(takeFixed(resI8, 3200), 0)
			vI8Adapt, tI8Adapt := FormatGroundedView(AdaptiveSelectResults(qa.Question, resI8, 3200), 0)

			allExported = append(allExported, exportedLocomoView{
				ConvIdx:   ci,
				SampleID:  s.ID,
				QAIdx:     qi,
				Category:  qa.Category,
				Question:  qa.Question,
				Gold:      stringifyAns(qa.Answer),
				AdvAnswer: qa.AdversarialAnswer,
				Views: map[string]string{
					"bgem3_dense":        vDense,
					"tidert_v3_cpu":      vCPU,
					"tidert_v3_int8_3200": vI8Fixed,
					"tidert_v3_int8":     vI8Adapt,
				},
				Tokens: map[string]int{
					"bgem3_dense":        tDense,
					"tidert_v3_cpu":      tCPU,
					"tidert_v3_int8_3200": tI8Fixed,
					"tidert_v3_int8":     tI8Adapt,
				},
			})
		}
	}

	fOut, err := os.Create(outDir + "/data/v3_locomo1986_views.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(fOut)
	for _, r := range allExported {
		if err := enc.Encode(r); err != nil {
			t.Fatal(err)
		}
	}
	_ = fOut.Close()
	t.Logf("Exported all %d V3 LoCoMo grounded views", len(allExported))
}

func v3BuildSWEViews(t *testing.T, sweSessionPath, workDir, outDir, prefix string) {
	if prefix == "" {
		prefix = "v3_swe47"
	}
	raw, err := os.ReadFile(sweSessionPath)
	if err != nil {
		t.Fatal(err)
	}
	var bundle struct {
		TotalCompactions    int    `json:"total_compactions"`
		MinActiveSeq        uint64 `json:"min_active_seq"`
		FinalRollingSummary string `json:"final_rolling_summary"`
		ActiveTail          []struct {
			Seq     uint64 `json:"seq"`
			Content string `json:"content"`
		} `json:"active_tail"`
		Messages []struct {
			Seq        uint64 `json:"seq"`
			Role       string `json:"role"`
			TsUnixNano int64  `json:"ts_unix_nano"`
			Content    string `json:"content"`
		} `json:"messages"`
		TaskMeta []struct {
			GoldEvidenceSeqs []uint64 `json:"gold_evidence_seqs"`
		} `json:"task_meta"`
		Queries []struct {
			QID                string  `json:"qid"`
			QType              string  `json:"qtype"`
			Question           string  `json:"question"`
			Gold               string  `json:"gold"`
			GoldTasks          []int   `json:"gold_tasks"`
			MaxCompactionDepth int     `json:"max_compaction_depth"`
			MeanCompDepth      float64 `json:"mean_compaction_depth"`
		} `json:"queries"`
	}
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatal(err)
	}

	segDir := t.TempDir()
	set := DefaultSettings()
	set.Dir = func(sid string) string { return segDir }
	mem := NewMemory(nil, set)
	sm := mem.session("swe", true)
	ds, err := openDiskSegment(segDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ds.close()
	sm.mu.Lock()
	sm.seg = ds
	sm.ready = true

	vanillaBM25 := NewIndex(DefaultParams(), DefaultAnalyzer())
	var vanillaUnits []struct {
		seq  uint64
		text string
	}
	for _, m := range bundle.Messages {
		before := len(sm.units)
		mem.addLocked(sm, "swe", sessionstore.Message{
			Seq:        m.Seq,
			Role:       m.Role,
			Content:    m.Content,
			TsUnixNano: m.TsUnixNano,
		})
		after := len(sm.units)
		if m.Seq < bundle.MinActiveSeq {
			for ui := before; ui < after; ui++ {
				tx := sm.textOf(ui)
				vanillaBM25.Add(Doc{Seq: m.Seq, Part: int(sm.units[ui].part), Text: tx})
				vanillaUnits = append(vanillaUnits, struct {
					seq  uint64
					text string
				}{m.Seq, tx})
			}
		}
	}
	inlineBytes := 0
	for i := range sm.units {
		inlineBytes += len(sm.units[i].inlineText)
	}
	sm.mu.Unlock()
	if inlineBytes != 0 {
		t.Fatalf("expected 0 inline heap bytes, got %d", inlineBytes)
	}

	_ = os.MkdirAll(workDir, 0o755)
	vecFile := workDir + "/" + prefix + "_vecs.json"
	if _, err := os.Stat(vecFile); os.IsNotExist(err) {
		var uTexts, qTexts []string
		for ui := range sm.units {
			uTexts = append(uTexts, sm.textOf(ui))
		}
		for _, q := range bundle.Queries {
			qTexts = append(qTexts, q.Question)
		}
		dump, _ := json.Marshal(map[string]any{"unit_texts": uTexts, "query_texts": qTexts})
		_ = os.WriteFile(workDir+"/"+prefix+"_to_embed.json", dump, 0o644)
		t.Logf("Exported %d units + %d queries to %s/%s_to_embed.json", len(uTexts), len(qTexts), workDir, prefix)
		return
	}

	vraw, err := os.ReadFile(vecFile)
	if err != nil {
		t.Fatal(err)
	}
	var vdata struct {
		UnitVecs  [][]float32 `json:"unit_vecs"`
		QueryVecs [][]float32 `json:"query_vecs"`
	}
	if err := json.Unmarshal(vraw, &vdata); err != nil {
		t.Fatal(err)
	}
	dv := openDiskVectors(segDir)
	uids := make([]uint32, len(vdata.UnitVecs))
	for i := range uids {
		uids[i] = uint32(i)
	}
	dv.addBatch(uids, vdata.UnitVecs)

	var tailB strings.Builder
	for _, tm := range bundle.ActiveTail {
		tailB.WriteString(tm.Content)
		tailB.WriteString("\n\n")
	}
	compOnly := "[Rolling Session Summary after " + fmt.Sprint(bundle.TotalCompactions) + " Compactions]\n" +
		bundle.FinalRollingSummary + "\n\n[Active Recent Turns]\n" + strings.TrimSpace(tailB.String())
	targetTok := len(compOnly)/4 + 1 + 3200

	var fifoMsgs []string
	fifoUsed := 0
	for i := len(bundle.Messages) - 1; i >= 0; i-- {
		c := bundle.Messages[i].Content
		ct := len(c)/4 + 1
		if len(fifoMsgs) > 0 && fifoUsed+ct > targetTok {
			break
		}
		fifoMsgs = append(fifoMsgs, c)
		fifoUsed += ct
	}
	for l, r := 0, len(fifoMsgs)-1; l < r; l, r = l+1, r-1 {
		fifoMsgs[l], fifoMsgs[r] = fifoMsgs[r], fifoMsgs[l]
	}
	fifoView := strings.Join(fifoMsgs, "\n\n")

	activeSeqs := map[uint64]bool{}
	for _, am := range bundle.ActiveTail {
		activeSeqs[am.Seq] = true
	}
	allowArchived := func(doc int) bool {
		return doc >= 0 && doc < len(sm.units) && !(sm.units[doc].session == "swe" && sm.units[doc].seq >= bundle.MinActiveSeq)
	}

	fOut, err := os.Create(outDir + "/data/" + prefix + "_views.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer fOut.Close()

	methods := []string{"bm25_800b", "bgem3_dense", "tidert_v3_cpu_3200", "tidert_v3_cpu", "tidert_v3_int8"}
	recHits := map[string]int{}
	for qi, q := range bundle.Queries {
		// 1. BM25 800B
		bmHits := vanillaBM25.Lexical(q.Question, len(vanillaUnits))
		var bmRes []Result
		for _, h := range bmHits {
			u := vanillaUnits[h.Doc]
			bmRes = append(bmRes, Result{Unit: Unit{Session: "swe", Seq: u.seq, Text: u.text}, Score: h.Score})
		}
		bmTxt, _, _ := packChronologicalView(bmRes, 3200)
		viewBM25 := compOnly + "\n\n<recalled>\n" + bmTxt + "\n</recalled>"
		seqBM25 := map[uint64]bool{}
		used := 0
		for _, r := range bmRes {
			c := len(r.Text)/4 + 1
			if used+c > 3200 {
				continue
			}
			used += c
			seqBM25[r.Seq] = true
		}

		// 2. BGE-M3 Dense GPU
		qv := vdata.QueryVecs[qi]
		var bgeHits []Hit
		for ui := range sm.units {
			if !allowArchived(ui) {
				continue
			}
			uv := vdata.UnitVecs[ui]
			var dot float32
			for d := range qv {
				dot += qv[d] * uv[d]
			}
			bgeHits = append(bgeHits, Hit{Doc: ui, Score: float64(dot)})
		}
		sort.Slice(bgeHits, func(i, j int) bool { return bgeHits[i].Score > bgeHits[j].Score })
		var bgeRes []Result
		seqBGE := map[uint64]bool{}
		used = 0
		for _, h := range bgeHits {
			u := sm.unitOf(h.Doc)
			c := len(u.Text)/4 + 1
			if used+c <= 3200 {
				used += c
				seqBGE[u.Seq] = true
				bgeRes = append(bgeRes, Result{Unit: u, Score: h.Score})
			}
		}
		bgeTxt, _ := FormatGroundedView(bgeRes, 0)
		viewBGE := compOnly + "\n\n<recalled>\n" + bgeTxt + "\n</recalled>"

		// 3. TideRT V3 CPU (fixed 3200 & adaptive 3200)
		sm.vecs = nil
		resCPU, _ := mem.SearchWithOptions("swe", q.Question, len(sm.units), nil, 0, bundle.MinActiveSeq)
		var cpuFixed []Result
		seqCPU3200 := map[uint64]bool{}
		used = 0
		for _, r := range resCPU {
			c := len(r.Text)/4 + 1
			if used+c <= 3200 {
				used += c
				cpuFixed = append(cpuFixed, r)
				seqCPU3200[r.Seq] = true
			}
		}
		cpuAdapt := AdaptiveSelectResults(q.Question, resCPU, 3200)
		seqCPUAdapt := map[uint64]bool{}
		for _, r := range cpuAdapt {
			seqCPUAdapt[r.Seq] = true
		}
		cpuTxt3200, _ := FormatGroundedView(cpuFixed, 0)
		cpuTxtAdapt, _ := FormatGroundedView(cpuAdapt, 0)
		viewCPU3200 := compOnly + "\n\n<recalled>\n" + cpuTxt3200 + "\n</recalled>"
		viewCPUAdapt := compOnly + "\n\n<recalled>\n" + cpuTxtAdapt + "\n</recalled>"

		// 4. TideRT V3 + Centered int8 (Adaptive 3200)
		sm.vecs = dv
		resI8, _ := mem.SearchWithOptions("swe", q.Question, len(sm.units), qv, 0, bundle.MinActiveSeq)
		i8Adapt := AdaptiveSelectResults(q.Question, resI8, 3200)
		seqI8 := map[uint64]bool{}
		for _, r := range i8Adapt {
			seqI8[r.Seq] = true
		}
		i8Txt, _ := FormatGroundedView(i8Adapt, 0)
		viewI8 := compOnly + "\n\n<recalled>\n" + i8Txt + "\n</recalled>"

		checkEv := func(got map[uint64]bool) bool {
			for _, ti := range q.GoldTasks {
				tm := bundle.TaskMeta[ti]
				ok := false
				for _, gs := range tm.GoldEvidenceSeqs[1:] {
					if got[gs] || activeSeqs[gs] {
						ok = true
						break
					}
				}
				if !ok {
					return false
				}
			}
			return true
		}
		for mn, gm := range map[string]map[uint64]bool{
			"bm25_800b":          seqBM25,
			"bgem3_dense":        seqBGE,
			"tidert_v3_cpu_3200": seqCPU3200,
			"tidert_v3_cpu":      seqCPUAdapt,
			"tidert_v3_int8":     seqI8,
		} {
			if checkEv(gm) {
				recHits[mn]++
			}
		}

		row := map[string]any{
			"qid":                  q.QID,
			"qtype":                q.QType,
			"question":             q.Question,
			"gold":                 q.Gold,
			"gold_tasks":           q.GoldTasks,
			"max_compaction_depth": q.MaxCompactionDepth,
			"mean_comp_depth":      q.MeanCompDepth,
			"views": map[string]string{
				"fifo_window":        fifoView,
				"compaction_only":    compOnly,
				"bm25_800b":          viewBM25,
				"bgem3_dense":        viewBGE,
				"tidert_v3_cpu_3200": viewCPU3200,
				"tidert_v3_cpu":      viewCPUAdapt,
				"tidert_v3_int8":     viewI8,
			},
		}
		rb, _ := json.Marshal(row)
		_, _ = fOut.Write(rb)
		_, _ = fOut.Write([]byte("\n"))
	}

	var rep strings.Builder
	fmt.Fprintf(&rep, "=== V3 SWE-BENCH %d-COMPACTION RETRIEVAL RECALL (%d QUERIES, 0 B HEAP STRINGS, %d UNITS) ===\n",
		bundle.TotalCompactions, len(bundle.Queries), len(sm.units))
	for _, m := range methods {
		fmt.Fprintf(&rep, "%-20s | ALL=%6.2f%% (%3d/%d)\n", m, 100*float64(recHits[m])/float64(len(bundle.Queries)), recHits[m], len(bundle.Queries))
	}
	_ = os.WriteFile(outDir+"/data/"+prefix+"_retrieval_report.txt", []byte(rep.String()), 0o644)
	t.Log("\n" + rep.String())
}
