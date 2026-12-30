package recall

import (
	"bufio"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

type locomoFullQA struct {
	Question          string   `json:"question"`
	Answer            any      `json:"answer"`
	AdversarialAnswer string   `json:"adversarial_answer"`
	Evidence          []string `json:"evidence"`
	Category          int      `json:"category"`
}

type locomoFullSample struct {
	ID   string                     `json:"sample_id"`
	Conv map[string]json.RawMessage `json:"conversation"`
	QA   []locomoFullQA             `json:"qa"`
}

type lmeFullItem struct {
	ID       string      `json:"question_id"`
	Type     string      `json:"question_type"`
	Question string      `json:"question"`
	QDate    string      `json:"question_date"`
	Answer   any         `json:"answer"`
	Dates    []string    `json:"haystack_dates"`
	Sessions [][]lmeTurn `json:"haystack_sessions"`
}

type exportedLMEView struct {
	Index        int               `json:"index"`
	QuestionID   string            `json:"question_id"`
	Category     string            `json:"category"`
	Abstention   bool              `json:"abstention"`
	Question     string            `json:"question"`
	QuestionDate string            `json:"question_date"`
	Gold         string            `json:"gold"`
	Views        map[string]string `json:"views"`
	Tokens       map[string]int    `json:"tokens"`
}

type exportedLocomoUnits struct {
	Convs []exportedLocomoConv `json:"convs"`
}

type exportedLocomoConv struct {
	SampleID string            `json:"sample_id"`
	Units    []exportedUnitRec `json:"units"`
	ByDia    map[string]int    `json:"by_dia"`
	QA       []exportedQAItem  `json:"qa"`
}

type exportedUnitRec struct {
	UnitID int    `json:"uid"`
	Seq    uint64 `json:"seq"`
	Part   int    `json:"part"`
	Text   string `json:"text"`
}

type exportedQAItem struct {
	Index             int      `json:"index"`
	Category          int      `json:"category"`
	Question          string   `json:"question"`
	Gold              string   `json:"gold"`
	AdversarialAnswer string   `json:"adversarial_answer"`
	Evidence          []string `json:"evidence"`
}

type precomputedVecBundle struct {
	ConvUnitVecs [][][]float32 `json:"conv_unit_vecs"`
	ConvQAVecs   [][][]float32 `json:"conv_qa_vecs"`
}

type exportedLocomoView struct {
	ConvIdx   int               `json:"conv_idx"`
	SampleID  string            `json:"sample_id"`
	QAIdx     int               `json:"qa_idx"`
	Category  int               `json:"category"`
	Question  string            `json:"question"`
	Gold      string            `json:"gold"`
	AdvAnswer string            `json:"adv_answer"`
	Views     map[string]string `json:"views"`
	Tokens    map[string]int    `json:"tokens"`
}

func packChronologicalView(results []Result, budgetTok int) (string, int, map[int]bool) {
	type sel struct {
		seq  uint64
		part int
		text string
	}
	var chosen []sel
	inView := make(map[int]bool, 24)
	used := 0
	for _, r := range results {
		cost := benchToks(r.Text)
		if used+cost > budgetTok {
			continue
		}
		used += cost
		inView[int(r.Seq)-1] = true
		chosen = append(chosen, sel{seq: r.Seq, part: r.Part, text: r.Text})
	}
	sort.Slice(chosen, func(i, j int) bool {
		if chosen[i].seq != chosen[j].seq {
			return chosen[i].seq < chosen[j].seq
		}
		return chosen[i].part < chosen[j].part
	})
	parts := make([]string, len(chosen))
	for i, c := range chosen {
		parts[i] = c.text
	}
	return strings.Join(parts, "\n"), used, inView
}

func stringifyAns(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == math.Trunc(x) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return ""
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func hashChunk64(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

func buildLMEMemoryUnits(it lmeFullItem) (*Memory, *sessionMemory, []int, map[int]bool) {
	mem := NewMemory(nil, DefaultSettings())
	sm := mem.session("s", true)
	sm.mu.Lock()
	sm.ready = true
	seq := uint64(0)
	var unitToTurn []int
	goldTurns := map[int]bool{}
	turnIdx := 0
	for si, sess := range it.Sessions {
		date := ""
		if si < len(it.Dates) {
			date = it.Dates[si]
		}
		ts := parseLeadingTimestamp("[" + date + "]")
		for _, tr := range sess {
			if tr.HasAnswer {
				goldTurns[turnIdx] = true
			}
			seq++
			before := len(sm.units)
			mem.addLocked(sm, "s", sessionstore.Message{
				Seq:        seq,
				Role:       tr.Role,
				Content:    tr.Content,
				TsUnixNano: ts,
			})
			after := len(sm.units)
			for u := before; u < after; u++ {
				unitToTurn = append(unitToTurn, turnIdx)
			}
			turnIdx++
		}
	}
	sm.mu.Unlock()
	return mem, sm, unitToTurn, goldTurns
}

// TestPaperRepro_ExportAll500LMEAndLocomoUnits exports deterministic retrieved context views
// across all 500 LongMemEval-S items (including 30 false-premise _abs items) and exports
// all 800-byte LoCoMo units for exact identical-chunk BGE-M3 embedding parity.
//
// Required env vars: TIDE_BENCH_LME, TIDE_BENCH_LOCOMO, TIDE_BENCH_OUT_DIR
func TestPaperRepro_ExportAll500LMEAndLocomoUnits(t *testing.T) {
	lmePath := os.Getenv("TIDE_BENCH_LME")
	locPath := os.Getenv("TIDE_BENCH_LOCOMO")
	outDir := os.Getenv("TIDE_BENCH_OUT_DIR")
	if lmePath == "" || locPath == "" || outDir == "" {
		t.Skip("set TIDE_BENCH_LME, TIDE_BENCH_LOCOMO, and TIDE_BENCH_OUT_DIR")
	}
	dataDir := filepath.Join(outDir, "data")
	_ = os.MkdirAll(dataDir, 0o755)

	rawLME, err := os.ReadFile(lmePath)
	if err != nil {
		t.Fatal(err)
	}
	var lmeItems []lmeFullItem
	if err := json.Unmarshal(rawLME, &lmeItems); err != nil {
		t.Fatal(err)
	}

	lmeOut := make([]exportedLMEView, len(lmeItems))
	type job struct {
		idx int
		it  lmeFullItem
	}
	jobs := make(chan job, len(lmeItems))
	for i, it := range lmeItems {
		jobs <- job{idx: i, it: it}
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for jb := range jobs {
				it := jb.it
				var texts []string
				for s, sess := range it.Sessions {
					date := ""
					if s < len(it.Dates) {
						date = it.Dates[s]
					}
					for _, tr := range sess {
						texts = append(texts, "["+date+"] "+tr.Role+": "+tr.Content)
					}
				}
				msgs := make([]sessionstore.Message, len(texts))
				roundIdx := NewIndex(DefaultParams(), DefaultAnalyzer())
				for i, tx := range texts {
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
					roundIdx.Add(Doc{Seq: uint64(i + 1), Part: 0, Text: tx})
				}
				sid := fmt.Sprintf("lme500-%d", jb.idx)
				m := NewMemory(fakeSource{sid: msgs}, DefaultSettings())
				m.Warm(sid)
				sm := m.session(sid, false)

				rHits := roundIdx.LexicalFiltered(it.Question, 120, nil)
				var rRes []Result
				for _, h := range rHits {
					rRes = append(rRes, Result{Unit: Unit{Seq: uint64(h.Doc + 1), Part: 0, Text: texts[h.Doc]}, Score: h.Score})
				}
				vRound, tokRound, _ := packChronologicalView(rRes, 3200)

				wordsOwn := buildPaperWordsOwnIndex(sm, m.set.Params)
				c0Hits := wordsOwn.LexicalFiltered(it.Question, 180, nil)
				c0Res := make([]Result, len(c0Hits))
				for i, h := range c0Hits {
					c0Res[i] = Result{Unit: sm.unitOf(h.Doc), Score: h.Score}
				}
				vBM25, tokBM25, _ := packChronologicalView(c0Res, 3200)

				v2Hits, _ := m.Search(sid, it.Question, 180)
				vTide3200, tokTide3200, _ := packChronologicalView(v2Hits, 3200)
				vTide6400, tokTide6400, _ := packChronologicalView(v2Hits, 6400)

				isAbs := strings.HasSuffix(it.ID, "_abs")
				lmeOut[jb.idx] = exportedLMEView{
					Index:        jb.idx,
					QuestionID:   it.ID,
					Category:     it.Type,
					Abstention:   isAbs,
					Question:     it.Question,
					QuestionDate: it.QDate,
					Gold:         stringifyAns(it.Answer),
					Views: map[string]string{
						"round_bm25":     vRound,
						"bm25_800b":      vBM25,
						"tidert_v2_3200": vTide3200,
						"tidert_v2_6400": vTide6400,
					},
					Tokens: map[string]int{
						"round_bm25":     tokRound,
						"bm25_800b":      tokBM25,
						"tidert_v2_3200": tokTide3200,
						"tidert_v2_6400": tokTide6400,
					},
				}
			}
		}()
	}
	wg.Wait()

	fLME, err := os.Create(filepath.Join(dataDir, "lme500_views.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	encLME := json.NewEncoder(fLME)
	for _, row := range lmeOut {
		if err := encLME.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	_ = fLME.Close()
	t.Logf("Exported all %d LongMemEval-S items (including _abs)", len(lmeOut))

	rawLoc, err := os.ReadFile(locPath)
	if err != nil {
		t.Fatal(err)
	}
	var samples []locomoFullSample
	if err := json.Unmarshal(rawLoc, &samples); err != nil {
		t.Fatal(err)
	}
	var bundle exportedLocomoUnits
	totalUnits, totalQA := 0, 0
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
		sid := fmt.Sprintf("loc-exp-%d", ci)
		m := NewMemory(fakeSource{sid: msgs}, DefaultSettings())
		m.Warm(sid)
		sm := m.session(sid, false)
		units := make([]exportedUnitRec, len(sm.units))
		for i := range sm.units {
			units[i] = exportedUnitRec{
				UnitID: i,
				Seq:    sm.units[i].seq,
				Part:   int(sm.units[i].part),
				Text:   sm.textOf(i),
			}
		}
		totalUnits += len(units)
		var qas []exportedQAItem
		for qi, q := range s.QA {
			qas = append(qas, exportedQAItem{
				Index:             qi,
				Category:          q.Category,
				Question:          q.Question,
				Gold:              stringifyAns(q.Answer),
				AdversarialAnswer: q.AdversarialAnswer,
				Evidence:          q.Evidence,
			})
		}
		totalQA += len(qas)
		bundle.Convs = append(bundle.Convs, exportedLocomoConv{
			SampleID: s.ID,
			Units:    units,
			ByDia:    byDia,
			QA:       qas,
		})
	}
	rawBundle, _ := json.Marshal(bundle)
	if err := os.WriteFile(filepath.Join(dataDir, "locomo_units_and_qa.json"), rawBundle, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("Exported LoCoMo %d conversations, %d 800B units, %d total QA items", len(bundle.Convs), totalUnits, totalQA)
}

// TestPaperRepro_Int8AnisotropyAndLocomo1986Views reproduces the LoCoMo-1532 dense/int8
// anisotropy-centering ablation and exports all 1,986 LoCoMo QA retrieved views.
//
// Required env vars: TIDE_BENCH_LOCOMO, TIDE_BENCH_OUT_DIR (expects data/locomo_bgem3_vecs.json)
func TestPaperRepro_Int8AnisotropyAndLocomo1986Views(t *testing.T) {
	locPath := os.Getenv("TIDE_BENCH_LOCOMO")
	outDir := os.Getenv("TIDE_BENCH_OUT_DIR")
	if locPath == "" || outDir == "" {
		t.Skip("set TIDE_BENCH_LOCOMO and TIDE_BENCH_OUT_DIR")
	}
	dataDir := filepath.Join(outDir, "data")
	vecPath := filepath.Join(dataDir, "locomo_bgem3_vecs.json")
	rawVecs, err := os.ReadFile(vecPath)
	if err != nil {
		t.Skipf("locomo_bgem3_vecs.json not present yet (%v); run embed_bgem3.py first", err)
	}
	var vb precomputedVecBundle
	if err := json.Unmarshal(rawVecs, &vb); err != nil {
		t.Fatal(err)
	}
	rawBundle, err := os.ReadFile(filepath.Join(dataDir, "locomo_units_and_qa.json"))
	if err != nil {
		t.Fatal(err)
	}
	var bundle exportedLocomoUnits
	if err := json.Unmarshal(rawBundle, &bundle); err != nil {
		t.Fatal(err)
	}
	rawLoc, err := os.ReadFile(locPath)
	if err != nil {
		t.Fatal(err)
	}
	var samples []locomoFullSample
	if err := json.Unmarshal(rawLoc, &samples); err != nil {
		t.Fatal(err)
	}

	budgets := []int{1600, 3200, 6400}
	methods := []string{
		"Pure_BGE_M3_Float32",
		"Pure_BGE_M3_Int8",
		"TideRT_V2_ZeroLLM_CPU",
		"TideRT_V2_Plus_Uncentered_Aniso_Int8",
		"TideRT_V2_Plus_Centered_Aniso_Int8",
		"TideRT_V2_Plus_Centered_BGE_M3_Int8",
	}
	type evStat struct {
		all, any, qs, tFound, tTot int
		byCat                      map[int][2]int
	}
	stats := map[string]map[int]*evStat{}
	for _, mName := range methods {
		stats[mName] = map[int]*evStat{}
		for _, b := range budgets {
			stats[mName][b] = &evStat{byCat: map[int][2]int{}}
		}
	}

	var allExported []exportedLocomoView
	var meanBgCosSum float64
	var meanBgCosCnt int

	dim := len(vb.ConvUnitVecs[0][0])
	coneAxis := make([]float32, dim)
	for j := 0; j < dim; j++ {
		if j%2 == 0 {
			coneAxis[j] = 1.0 / float32(math.Sqrt(float64(dim)))
		} else {
			coneAxis[j] = -1.0 / float32(math.Sqrt(float64(dim)))
		}
	}
	addAnisoCone := func(v []float32, alpha float32) []float32 {
		out := make([]float32, len(v))
		var normSq float64
		for j := range v {
			val := float32(math.Sqrt(float64(1-alpha*alpha)))*v[j] + alpha*coneAxis[j]
			out[j] = val
			normSq += float64(val) * float64(val)
		}
		inv := float32(1.0 / math.Sqrt(normSq))
		for j := range out {
			out[j] *= inv
		}
		return out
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
			msgs[i] = sessionstore.Message{
				Seq:     uint64(i + 1),
				Role:    "user",
				Content: tx,
				Parts:   []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: tx}},
			}
		}
		sidCPU := fmt.Sprintf("loc-cpu-%d", ci)
		mCPU := NewMemory(fakeSource{sidCPU: msgs}, DefaultSettings())
		mCPU.Warm(sidCPU)
		smCPU := mCPU.session(sidCPU, false)

		sidInt8 := fmt.Sprintf("loc-int8-%d", ci)
		mInt8 := NewMemory(fakeSource{sidInt8: msgs}, DefaultSettings())
		mInt8.Warm(sidInt8)
		smInt8 := mInt8.session(sidInt8, false)
		uVecs := vb.ConvUnitVecs[ci]
		uids := make([]uint32, len(uVecs))
		for i := range uVecs {
			uids[i] = uint32(i)
		}
		smInt8.vecs.addBatch(uids, uVecs)

		dvAniso := openDiskVectors("")
		anisoUVecs := make([][]float32, len(uVecs))
		for i := range uVecs {
			anisoUVecs[i] = addAnisoCone(uVecs[i], 0.86)
		}
		dvAniso.addBatch(uids, anisoUVecs)

		wordsOwn := buildPaperWordsOwnIndex(smCPU, mCPU.set.Params)
		bConv := benchConv{id: s.ID, texts: texts, byDia: bundle.Convs[ci].ByDia}

		for qi, qa := range bundle.Convs[ci].QA {
			qVec := vb.ConvQAVecs[ci][qi]
			qAniso := addAnisoCone(qVec, 0.86)

			type dScore struct {
				doc   int
				score float64
			}
			f32Scores := make([]dScore, len(uVecs))
			var bgSum float64
			for ui, uv := range uVecs {
				var dot float64
				for j := 0; j < dim; j++ {
					dot += float64(qVec[j]) * float64(uv[j])
				}
				f32Scores[ui] = dScore{doc: ui, score: dot}
				bgSum += dot
			}
			meanBgCosSum += bgSum / float64(len(uVecs))
			meanBgCosCnt++
			sort.Slice(f32Scores, func(i, j int) bool { return f32Scores[i].score > f32Scores[j].score })
			f32Res := make([]Result, min(180, len(f32Scores)))
			for i := range f32Res {
				f32Res[i] = Result{Unit: smCPU.unitOf(f32Scores[i].doc), Score: f32Scores[i].score}
			}

			qI8, _ := quantizeInt8(qVec)
			i8Scores := make([]dScore, len(uVecs))
			for ui := range uVecs {
				base := ui * dim
				row := smInt8.vecs.data[base : base+dim]
				var dot int32
				for j := 0; j < dim; j++ {
					dot += int32(qI8[j]) * int32(row[j])
				}
				i8Scores[ui] = dScore{doc: ui, score: float64(dot) / (127.0 * 127.0)}
			}
			sort.Slice(i8Scores, func(i, j int) bool { return i8Scores[i].score > i8Scores[j].score })
			i8Res := make([]Result, min(180, len(i8Scores)))
			for i := range i8Res {
				i8Res[i] = Result{Unit: smCPU.unitOf(i8Scores[i].doc), Score: i8Scores[i].score}
			}

			cpuRes, _ := mCPU.Search(sidCPU, qa.Question, 180)

			runHybridWithDenseHits := func(denseHits []Hit) []Result {
				depth := 720
				prag := classifyQueryPragmatics(qa.Question)
				ownHits := pruneLexicalTail(smInt8.own.LexicalFiltered(qa.Question, depth, nil))
				ctxHits := pruneLexicalTail(smInt8.ctx.LexicalFiltered(qa.Question, depth, nil))
				lists := []weightedHits{
					{weight: 1.30, hits: ownHits},
					{weight: 0.90, hits: ctxHits},
					{weight: 1.25, hits: denseHits},
				}
				for _, subQ := range splitRecallSubQueries(qa.Question) {
					subHits := pruneLexicalTail(smInt8.own.LexicalFiltered(subQ, 360, nil))
					if len(subHits) > 0 {
						lists = append(lists, weightedHits{weight: 0.55, hits: subHits})
					}
				}
				fused := fuseWeightedWithPragmatics(60, smInt8.units, prag, lists...)
				fused = applySpeakerSubjectBoost(qa.Question, fused, smInt8.units)
				fused = applyRelativeTemporalBoost(qa.Question, fused, smInt8.units, nil)
				if len(fused) > 0 && len(smInt8.units) >= 16 {
					pprHits := smInt8.own.CoEpisodicPPR(qa.Question, fused, 10, 18, 360, nil)
					if len(pprHits) > 0 {
						fused = blendCoEpisodicPPR(fused, pprHits, smInt8.units, prag, qa.Question)
					}
				}
				fused = expandCoherentNeighborsWithPragmatics(fused, smInt8.units, prag, nil)
				fused = submodularDensityPackWithPragmatics(fused, smInt8.units, smInt8.own, prag)
				out := make([]Result, 0, min(180, len(fused)))
				for _, h := range fused {
					out = append(out, Result{Unit: smInt8.unitOf(h.Doc), Score: h.Score})
				}
				return out
			}

			qAnisoI8, _ := quantizeInt8(qAniso)
			uncenteredHits := make([]Hit, len(uVecs))
			for ui := range uVecs {
				base := ui * dim
				row := dvAniso.data[base : base+dim]
				var dot int32
				for j := 0; j < dim; j++ {
					dot += int32(qAnisoI8[j]) * int32(row[j])
				}
				uncenteredHits[ui] = Hit{Doc: ui, Score: float64(dot) / (127.0 * 127.0)}
			}
			sort.Slice(uncenteredHits, func(i, j int) bool { return uncenteredHits[i].Score > uncenteredHits[j].Score })
			if len(uncenteredHits) > 180 {
				uncenteredHits = uncenteredHits[:180]
			}
			uncenteredRes := runHybridWithDenseHits(uncenteredHits)

			centeredHitsAniso := dvAniso.search(qAniso, len(uVecs), 720, nil)
			centeredAnisoRes := runHybridWithDenseHits(centeredHitsAniso)

			centeredHitsBGE := smInt8.vecs.search(qVec, len(uVecs), 720, nil)
			centeredRes := runHybridWithDenseHits(centeredHitsBGE)

			c0Hits := wordsOwn.LexicalFiltered(qa.Question, 180, nil)
			c0Res := make([]Result, len(c0Hits))
			for i, h := range c0Hits {
				c0Res[i] = Result{Unit: smCPU.unitOf(h.Doc), Score: h.Score}
			}

			if qa.Category >= 1 && qa.Category <= 4 {
				lqa := locomoQA{Question: qa.Question, Evidence: qa.Evidence, Category: qa.Category}
				_, _, tot := evidenceInView(bConv, lqa, map[int]bool{})
				if tot > 0 {
					resByMethod := map[string][]Result{
						"Pure_BGE_M3_Float32":                  f32Res,
						"Pure_BGE_M3_Int8":                     i8Res,
						"TideRT_V2_ZeroLLM_CPU":                cpuRes,
						"TideRT_V2_Plus_Uncentered_Aniso_Int8": uncenteredRes,
						"TideRT_V2_Plus_Centered_Aniso_Int8":   centeredAnisoRes,
						"TideRT_V2_Plus_Centered_BGE_M3_Int8":  centeredRes,
					}
					for mName, rList := range resByMethod {
						for _, b := range budgets {
							_, _, iv := packChronologicalView(rList, b)
							all, f, tCnt := evidenceInView(bConv, lqa, iv)
							st := stats[mName][b]
							st.qs++
							st.tFound += f
							st.tTot += tCnt
							cs := st.byCat[qa.Category]
							cs[1]++
							if all {
								st.all++
								cs[0]++
							}
							if f > 0 {
								st.any++
							}
							st.byCat[qa.Category] = cs
						}
					}
				}
			}

			vBM25, tBM25, _ := packChronologicalView(c0Res, 3200)
			vDense, tDense, _ := packChronologicalView(f32Res, 3200)
			vCPU, tCPU, _ := packChronologicalView(cpuRes, 3200)
			vInt8, tInt8, _ := packChronologicalView(centeredRes, 3200)
			allExported = append(allExported, exportedLocomoView{
				ConvIdx:   ci,
				SampleID:  s.ID,
				QAIdx:     qi,
				Category:  qa.Category,
				Question:  qa.Question,
				Gold:      qa.Gold,
				AdvAnswer: qa.AdversarialAnswer,
				Views: map[string]string{
					"bm25_800b":      vBM25,
					"bgem3_dense":    vDense,
					"tidert_v2":      vCPU,
					"tidert_v2_int8": vInt8,
				},
				Tokens: map[string]int{
					"bm25_800b":      tBM25,
					"bgem3_dense":    tDense,
					"tidert_v2":      tCPU,
					"tidert_v2_int8": tInt8,
				},
			})
		}
	}

	var report strings.Builder
	fmt.Fprintf(&report, "BGE-M3 Mean Background Cosine across 10 LoCoMo Sessions: %.4f\n\n", meanBgCosSum/float64(max(meanBgCosCnt, 1)))
	for _, b := range budgets {
		fmt.Fprintf(&report, "=== DENSE & INT8 ANISOTROPY ABLATION ON LOCOMO (1,532 Qs) @ %d TOKENS ===\n", b)
		for _, mName := range methods {
			st := stats[mName][b]
			pct := func(c int) float64 {
				v := st.byCat[c]
				return 100 * float64(v[0]) / float64(max(v[1], 1))
			}
			fmt.Fprintf(&report, "%-40s | ALL=%6.2f%% (%4d/%4d) TURN=%6.2f%% ANY=%6.2f%% [sh=%5.1f%% temp=%5.1f%% mh=%5.1f%% od=%5.1f%%]\n",
				mName,
				100*float64(st.all)/float64(st.qs), st.all, st.qs,
				100*float64(st.tFound)/float64(st.tTot),
				100*float64(st.any)/float64(st.qs),
				pct(4), pct(2), pct(1), pct(3))
		}
		report.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dataDir, "int8_anisotropy_ablation.txt"), []byte(report.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	fOut, err := os.Create(filepath.Join(dataDir, "locomo1986_views.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(fOut)
	for _, row := range allExported {
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	_ = fOut.Close()
	t.Log("\n" + report.String())
	t.Logf("Exported all %d/1986 LoCoMo QA views", len(allExported))
}

// TestPaperRepro_ExtraBenchmarks runs the identical-chunk 468,417-unit LongMemEval-S BGE-M3
// vs. TideRT + Centered int8 comparison and the 47-compaction SWE-bench disk-backed zero-heap
// retrieval benchmark based on TIDE_EXTRA_MODE:
//   - export_lme_chunks:    exports unique 800B LongMemEval-S chunks to TIDE_BENCH_WORK_DIR
//   - eval_lme_bgem3:       evaluates BGE-M3 int8 vs TideRT CPU vs TideRT + Centered int8
//   - eval_swe_compactions: evaluates 47-compaction SWE-bench disk segment (asserting 0 B heap strings)
func TestPaperRepro_ExtraBenchmarks(t *testing.T) {
	mode := os.Getenv("TIDE_EXTRA_MODE")
	if mode == "" {
		t.Skip("set TIDE_EXTRA_MODE to export_lme_chunks, eval_lme_bgem3, or eval_swe_compactions")
	}
	workDir := os.Getenv("TIDE_BENCH_WORK_DIR")
	if workDir == "" {
		workDir = os.TempDir()
	}
	outDir := os.Getenv("TIDE_BENCH_OUT_DIR")

	switch mode {
	case "export_lme_chunks":
		paperExportLMEChunks(t, os.Getenv("TIDE_BENCH_LME"), workDir)
	case "eval_lme_bgem3":
		paperEvalLMEBGEM3(t, os.Getenv("TIDE_BENCH_LME"), workDir, outDir)
	case "eval_swe_compactions":
		paperEvalSWECompactions(t, os.Getenv("TIDE_BENCH_SWE_SESSION"), workDir, outDir)
	default:
		t.Fatalf("unknown TIDE_EXTRA_MODE=%q", mode)
	}
}

func paperExportLMEChunks(t *testing.T, lmePath, workDir string) {
	if lmePath == "" {
		t.Skip("TIDE_BENCH_LME required")
	}
	raw, err := os.ReadFile(lmePath)
	if err != nil {
		t.Fatal(err)
	}
	var items []lmeFullItem
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(workDir, 0o755)
	seen := make(map[uint64]int, 400000)
	fChunks, err := os.Create(filepath.Join(workDir, "lme479_uniq_chunks.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer fChunks.Close()
	bw := bufio.NewWriterSize(fChunks, 1<<20)

	var qTexts []string
	totalEvidenceQs := 0
	for _, it := range items {
		_, sm, _, goldTurns := buildLMEMemoryUnits(it)
		if len(goldTurns) == 0 {
			continue
		}
		totalEvidenceQs++
		qTexts = append(qTexts, it.Question)
		for ui := range sm.units {
			txt := sm.textOf(ui)
			h := hashChunk64(txt)
			if _, ok := seen[h]; !ok {
				seen[h] = len(seen)
				b, _ := json.Marshal(txt)
				_, _ = bw.Write(b)
				_ = bw.WriteByte('\n')
			}
		}
	}
	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}
	qb, _ := json.Marshal(qTexts)
	if err := os.WriteFile(filepath.Join(workDir, "lme479_questions.json"), qb, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("Exported %d unique 800B chunks across %d LongMemEval-S evidence questions", len(seen), totalEvidenceQs)
}

func paperEvalLMEBGEM3(t *testing.T, lmePath, workDir, outDir string) {
	const dim = 1024
	if lmePath == "" {
		t.Skip("TIDE_BENCH_LME required")
	}
	raw, err := os.ReadFile(lmePath)
	if err != nil {
		t.Fatal(err)
	}
	var items []lmeFullItem
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}

	seen := make(map[uint64]int, 400000)
	fChunks, err := os.Open(filepath.Join(workDir, "lme479_uniq_chunks.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(fChunks)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	idx := 0
	for sc.Scan() {
		var txt string
		if err := json.Unmarshal(sc.Bytes(), &txt); err != nil {
			t.Fatal(err)
		}
		seen[hashChunk64(txt)] = idx
		idx++
	}
	_ = fChunks.Close()

	chunkVecBytes, err := os.ReadFile(filepath.Join(workDir, "lme479_chunk_vecs.i8"))
	if err != nil {
		t.Fatal(err)
	}
	if len(chunkVecBytes) != idx*dim {
		t.Fatalf("chunkVecBytes size mismatch: got %d, want %d", len(chunkVecBytes), idx*dim)
	}
	qVecBytes, err := os.ReadFile(filepath.Join(workDir, "lme479_q_vecs.i8"))
	if err != nil {
		t.Fatal(err)
	}

	budgets := []int{1600, 3200, 6400}
	methods := []string{"bgem3_dense_int8", "tidert_v2_cpu", "tidert_v2_centered_int8"}
	cats := []string{
		"single-session-user",
		"single-session-assistant",
		"knowledge-update",
		"temporal-reasoning",
		"single-session-preference",
		"multi-session",
	}

	type stat struct {
		all, any int
		turnHit  int
		turnTot  int
		total    int
		byCatHit map[string]int
		byCatTot map[string]int
	}
	stats := map[int]map[string]*stat{}
	for _, b := range budgets {
		stats[b] = map[string]*stat{}
		for _, m := range methods {
			stats[b][m] = &stat{byCatHit: map[string]int{}, byCatTot: map[string]int{}}
		}
	}

	qi := 0
	for _, it := range items {
		mem, sm, unitToTurn, goldTurns := buildLMEMemoryUnits(it)
		if len(goldTurns) == 0 {
			continue
		}
		qOff := qi * dim
		qVecF32 := make([]float32, dim)
		var qVecI8 [dim]int8
		for d := 0; d < dim; d++ {
			v := int8(qVecBytes[qOff+d])
			qVecI8[d] = v
			qVecF32[d] = float32(v) / 127.0
		}
		qi++

		nUnits := len(sm.units)
		dv := &diskVectors{
			dim:     dim,
			unitIDs: make([]uint32, nUnits),
			hasUnit: make(map[uint32]struct{}, nUnits),
			data:    make([]int8, nUnits*dim),
		}
		rawDenseHits := make([]Hit, nUnits)
		for ui := 0; ui < nUnits; ui++ {
			txt := sm.textOf(ui)
			cid, ok := seen[hashChunk64(txt)]
			if !ok {
				t.Fatalf("missing chunk hash at ui=%d", ui)
			}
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
			rawDenseHits[ui] = Hit{Doc: ui, Score: float64(dot)}
		}
		sort.Slice(rawDenseHits, func(i, j int) bool {
			if rawDenseHits[i].Score != rawDenseHits[j].Score {
				return rawDenseHits[i].Score > rawDenseHits[j].Score
			}
			return rawDenseHits[i].Doc > rawDenseHits[j].Doc
		})

		resCPU, _ := mem.Search("s", it.Question, nUnits)

		sm.vecs = dv
		prag := classifyQueryPragmatics(it.Question)
		depth := max(nUnits, 160)
		ownHits := pruneLexicalTail(sm.own.LexicalFiltered(it.Question, depth, nil))
		ctxHits := pruneLexicalTail(sm.ctx.LexicalFiltered(it.Question, depth, nil))
		centeredHits := dv.search(qVecF32, nUnits, depth, nil)
		lists := []weightedHits{
			{weight: 1.30, hits: ownHits},
			{weight: 0.90, hits: ctxHits},
			{weight: 1.25, hits: centeredHits},
		}
		for _, subQ := range splitRecallSubQueries(it.Question) {
			if sh := pruneLexicalTail(sm.own.LexicalFiltered(subQ, depth, nil)); len(sh) > 0 {
				lists = append(lists, weightedHits{weight: 0.55, hits: sh})
			}
		}
		fused := fuseWeightedWithPragmatics(mem.set.FuseK, sm.units, prag, lists...)
		fused = applySpeakerSubjectBoost(it.Question, fused, sm.units)
		fused = applyRelativeTemporalBoost(it.Question, fused, sm.units, nil)
		if len(fused) > 0 && nUnits >= 16 {
			if ppr := sm.own.CoEpisodicPPR(it.Question, fused, 10, 18, depth, nil); len(ppr) > 0 {
				fused = blendCoEpisodicPPR(fused, ppr, sm.units, prag, it.Question)
			}
		}
		fused = expandCoherentNeighborsWithPragmatics(fused, sm.units, prag, nil)
		fused = submodularDensityPackWithPragmatics(fused, sm.units, sm.own, prag)

		evalOrder := func(docOrder []int, b int, st *stat) {
			used := 0
			gotTurn := map[int]bool{}
			for _, doc := range docOrder {
				cost := len(sm.textOf(doc))/4 + 1
				if used+cost > b {
					continue
				}
				used += cost
				gotTurn[unitToTurn[doc]] = true
			}
			hitCnt := 0
			for gt := range goldTurns {
				if gotTurn[gt] {
					hitCnt++
				}
			}
			st.total++
			st.turnTot += len(goldTurns)
			st.turnHit += hitCnt
			st.byCatTot[it.Type]++
			if hitCnt > 0 {
				st.any++
			}
			if hitCnt == len(goldTurns) {
				st.all++
				st.byCatHit[it.Type]++
			}
		}

		orderBGE := make([]int, len(rawDenseHits))
		for i, h := range rawDenseHits {
			orderBGE[i] = h.Doc
		}
		orderCPU := make([]int, 0, len(resCPU))
		docBySeqPart := make(map[[2]uint64]int, nUnits)
		for ui, u := range sm.units {
			docBySeqPart[[2]uint64{u.seq, uint64(u.part)}] = ui
		}
		for _, r := range resCPU {
			if di, ok := docBySeqPart[[2]uint64{r.Seq, uint64(r.Part)}]; ok {
				orderCPU = append(orderCPU, di)
			}
		}
		orderHybrid := make([]int, len(fused))
		for i, h := range fused {
			orderHybrid[i] = h.Doc
		}

		for _, b := range budgets {
			evalOrder(orderBGE, b, stats[b]["bgem3_dense_int8"])
			evalOrder(orderCPU, b, stats[b]["tidert_v2_cpu"])
			evalOrder(orderHybrid, b, stats[b]["tidert_v2_centered_int8"])
		}
	}

	var out strings.Builder
	out.WriteString("=== LONGMEMEVAL-S COMPLETE (479/479 EVIDENCE QUESTIONS) - IDENTICAL 800-BYTE CHUNKS vs BGE-M3 GPU & CENTERED INT8 ===\n")
	for _, b := range budgets {
		out.WriteString(fmt.Sprintf("\n--- BUDGET: %d TOKENS ---\n", b))
		for _, m := range methods {
			st := stats[b][m]
			var cparts []string
			for _, c := range cats {
				cparts = append(cparts, fmt.Sprintf("%s=%5.1f%%(%d/%d)", c, 100*float64(st.byCatHit[c])/float64(max(1, st.byCatTot[c])), st.byCatHit[c], st.byCatTot[c]))
			}
			out.WriteString(fmt.Sprintf("%-25s | ALL=%6.2f%% (%3d/%d) | TURN=%6.2f%% | ANY=%6.2f%% | %s\n",
				m,
				100*float64(st.all)/float64(st.total), st.all, st.total,
				100*float64(st.turnHit)/float64(st.turnTot),
				100*float64(st.any)/float64(st.total),
				strings.Join(cparts, " "),
			))
		}
	}
	rep := out.String()
	if outDir != "" {
		_ = os.MkdirAll(filepath.Join(outDir, "data"), 0o755)
		_ = os.WriteFile(filepath.Join(outDir, "data", "lme479_bgem3_int8_report.txt"), []byte(rep), 0o644)
	}
	t.Log("\n" + rep)
}

func paperEvalSWECompactions(t *testing.T, sweSessionPath, workDir, outDir string) {
	if sweSessionPath == "" {
		t.Skip("TIDE_BENCH_SWE_SESSION required")
	}
	raw, err := os.ReadFile(sweSessionPath)
	if err != nil {
		t.Fatal(err)
	}
	var bundle struct {
		TotalMessages       int    `json:"total_messages"`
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
			TaskIdx    int    `json:"task_idx"`
			RawBody    string `json:"raw_body"`
			Content    string `json:"content"`
		} `json:"messages"`
		TaskMeta []struct {
			TaskIdx            int      `json:"task_idx"`
			InstanceID         string   `json:"instance_id"`
			Repo               string   `json:"repo"`
			CompactionsElapsed int      `json:"compactions_elapsed"`
			AllSeqs            []uint64 `json:"all_seqs"`
			GoldEvidenceSeqs   []uint64 `json:"gold_evidence_seqs"`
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

	// Build real disk-backed recall.Memory (recall.seg -> 0 B inline heap text).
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
		part int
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
					part int
					text string
				}{seq: m.Seq, part: int(sm.units[ui].part), text: tx})
			}
		}
	}

	inlineBytes := 0
	for i := range sm.units {
		inlineBytes += len(sm.units[i].inlineText)
	}
	sm.mu.Unlock()
	if inlineBytes != 0 {
		t.Fatalf("expected 0 inline heap bytes with diskSegment active, got %d", inlineBytes)
	}

	_ = os.MkdirAll(workDir, 0o755)
	vecPath := filepath.Join(workDir, "swe_bgem3_vecs.json")
	if customVec := os.Getenv("TIDE_BENCH_SWE_VECS"); customVec != "" {
		vecPath = customVec
	}

	hasDense := false
	var vdata struct {
		UnitVecs  [][]float32 `json:"unit_vecs"`
		QueryVecs [][]float32 `json:"query_vecs"`
	}
	var dv *diskVectors
	if vraw, err := os.ReadFile(vecPath); err == nil {
		if err := json.Unmarshal(vraw, &vdata); err != nil {
			t.Fatal(err)
		}
		dv = openDiskVectors(segDir)
		uids := make([]uint32, len(vdata.UnitVecs))
		for i := range uids {
			uids[i] = uint32(i)
		}
		dv.addBatch(uids, vdata.UnitVecs)
		hasDense = true
	} else {
		var uTexts []string
		for ui := range sm.units {
			uTexts = append(uTexts, sm.textOf(ui))
		}
		var qTexts []string
		for _, q := range bundle.Queries {
			qTexts = append(qTexts, q.Question)
		}
		dump, _ := json.Marshal(map[string]any{"unit_texts": uTexts, "query_texts": qTexts})
		_ = os.WriteFile(filepath.Join(workDir, "swe_texts_to_embed.json"), dump, 0o644)
	}

	var tailBuilder strings.Builder
	for _, tm := range bundle.ActiveTail {
		tailBuilder.WriteString(tm.Content)
		tailBuilder.WriteString("\n\n")
	}
	activeTailText := strings.TrimSpace(tailBuilder.String())
	compactionOnlyView := "[Rolling Session Summary after " + fmt.Sprint(bundle.TotalCompactions) + " Compactions]\n" +
		bundle.FinalRollingSummary + "\n\n[Active Recent Turns]\n" + activeTailText
	targetMatchedTok := len(compactionOnlyView)/4 + 1 + 3200

	var fifoMsgs []string
	fifoUsed := 0
	for i := len(bundle.Messages) - 1; i >= 0; i-- {
		c := bundle.Messages[i].Content
		ct := len(c)/4 + 1
		if len(fifoMsgs) > 0 && fifoUsed+ct > targetMatchedTok {
			break
		}
		fifoMsgs = append(fifoMsgs, c)
		fifoUsed += ct
	}
	for l, r := 0, len(fifoMsgs)-1; l < r; l, r = l+1, r-1 {
		fifoMsgs[l], fifoMsgs[r] = fifoMsgs[r], fifoMsgs[l]
	}
	fifoView := strings.Join(fifoMsgs, "\n\n")

	const recallBudget = 3200
	type candItem struct {
		orderKey int
		seq      uint64
		text     string
	}
	packChrono := func(items []candItem) (string, map[uint64]bool) {
		used := 0
		var picked []candItem
		gotSeq := map[uint64]bool{}
		for _, it := range items {
			ct := len(it.text)/4 + 1
			if used+ct > recallBudget {
				continue
			}
			used += ct
			picked = append(picked, it)
			gotSeq[it.seq] = true
		}
		sort.Slice(picked, func(i, j int) bool { return picked[i].orderKey < picked[j].orderKey })
		var sb strings.Builder
		sb.WriteString(compactionOnlyView)
		sb.WriteString("\n\n<recalled>\n")
		for _, p := range picked {
			sb.WriteString(p.text)
			sb.WriteByte('\n')
		}
		sb.WriteString("</recalled>")
		return sb.String(), gotSeq
	}

	allowArchived := func(doc int) bool {
		if doc < 0 || doc >= len(sm.units) {
			return false
		}
		u := sm.units[doc]
		if u.session == "swe" && u.seq >= bundle.MinActiveSeq {
			return false
		}
		return true
	}

	var fOut *os.File
	if hasDense && outDir != "" {
		_ = os.MkdirAll(filepath.Join(outDir, "data"), 0o755)
		fOut, err = os.Create(filepath.Join(outDir, "data", "swe_compactions_views.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		defer fOut.Close()
	}

	activeMethods := []string{"bm25_800b", "tidert_v2"}
	if hasDense {
		activeMethods = []string{"bm25_800b", "bgem3_dense", "tidert_v2", "tidert_v2_int8"}
	}
	recHits := map[string]int{}
	recByBucket := map[string]map[string][2]int{}
	buckets := []string{"01-10_comp", "11-20_comp", "21-30_comp", "31+_comp"}
	for _, m := range activeMethods {
		recByBucket[m] = map[string][2]int{}
	}
	bucketOf := func(d int) string {
		switch {
		case d <= 10:
			return "01-10_comp"
		case d <= 20:
			return "11-20_comp"
		case d <= 30:
			return "21-30_comp"
		default:
			return "31+_comp"
		}
	}

	docByKey := map[string]int{}
	for ui, u := range sm.units {
		docByKey[fmt.Sprintf("%s:%d:%d", u.session, u.seq, u.part)] = ui
	}
	activeSeqs := map[uint64]bool{}
	for _, am := range bundle.ActiveTail {
		activeSeqs[am.Seq] = true
	}

	for qi, q := range bundle.Queries {
		bmHits := vanillaBM25.Lexical(q.Question, len(vanillaUnits))
		bmCand := make([]candItem, 0, len(bmHits))
		for _, h := range bmHits {
			u := vanillaUnits[h.Doc]
			bmCand = append(bmCand, candItem{h.Doc, u.seq, u.text})
		}
		viewBM25, seqBM25 := packChrono(bmCand)

		sm.vecs = nil
		resCPU, _ := mem.SearchBefore("swe", q.Question, len(sm.units), bundle.MinActiveSeq)
		cpuCand := make([]candItem, 0, len(resCPU))
		for _, r := range resCPU {
			di := docByKey[fmt.Sprintf("%s:%d:%d", r.Session, r.Seq, r.Part)]
			s := r.Seq
			if r.Session != "swe" {
				s = 0
			}
			cpuCand = append(cpuCand, candItem{di, s, r.Text})
		}
		viewCPU, seqCPU := packChrono(cpuCand)

		gotMap := map[string]map[uint64]bool{
			"bm25_800b": seqBM25,
			"tidert_v2": seqCPU,
		}

		var viewBGE, viewI8 string
		if hasDense {
			qv := vdata.QueryVecs[qi]
			var bgeHits []Hit
			for ui := range sm.units {
				if !allowArchived(ui) || sm.units[ui].roleCode == roleCodeEpisode {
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
			bgeCand := make([]candItem, 0, len(bgeHits))
			for _, h := range bgeHits {
				seq := sm.units[h.Doc].seq
				if sm.units[h.Doc].session != "swe" {
					seq = 0
				}
				bgeCand = append(bgeCand, candItem{h.Doc, seq, sm.textOf(h.Doc)})
			}
			var seqBGE map[uint64]bool
			viewBGE, seqBGE = packChrono(bgeCand)
			gotMap["bgem3_dense"] = seqBGE

			sm.vecs = dv
			prag := classifyQueryPragmatics(q.Question)
			depth := max(len(sm.units), 160)
			ownH := pruneLexicalTail(sm.own.LexicalFiltered(q.Question, depth, allowArchived))
			ctxH := pruneLexicalTail(sm.ctx.LexicalFiltered(q.Question, depth, allowArchived))
			denH := dv.search(qv, len(sm.units), depth, allowArchived)
			lists := []weightedHits{
				{weight: 1.30, hits: ownH},
				{weight: 0.90, hits: ctxH},
				{weight: 1.25, hits: denH},
			}
			for _, subQ := range splitRecallSubQueries(q.Question) {
				if sh := pruneLexicalTail(sm.own.LexicalFiltered(subQ, depth, allowArchived)); len(sh) > 0 {
					lists = append(lists, weightedHits{weight: 0.55, hits: sh})
				}
			}
			fused := fuseWeightedWithPragmatics(mem.set.FuseK, sm.units, prag, lists...)
			fused = applySpeakerSubjectBoost(q.Question, fused, sm.units)
			fused = applyRelativeTemporalBoost(q.Question, fused, sm.units, allowArchived)
			if len(fused) > 0 && len(sm.units) >= 16 {
				if ppr := sm.own.CoEpisodicPPR(q.Question, fused, 10, 18, depth, allowArchived); len(ppr) > 0 {
					fused = blendCoEpisodicPPR(fused, ppr, sm.units, prag, q.Question)
				}
			}
			fused = expandCoherentNeighborsWithPragmatics(fused, sm.units, prag, allowArchived)
			fused = submodularDensityPackWithPragmatics(fused, sm.units, sm.own, prag)
			var i8Cand []candItem
			for _, h := range fused {
				if !allowArchived(h.Doc) {
					continue
				}
				s := sm.units[h.Doc].seq
				if sm.units[h.Doc].session != "swe" {
					s = 0
				}
				i8Cand = append(i8Cand, candItem{h.Doc, s, sm.textOf(h.Doc)})
			}
			var seqI8 map[uint64]bool
			viewI8, seqI8 = packChrono(i8Cand)
			gotMap["tidert_v2_int8"] = seqI8
		}

		hasTaskEvidence := func(got map[uint64]bool) bool {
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

		bk := bucketOf(q.MaxCompactionDepth)
		for _, mname := range activeMethods {
			got := gotMap[mname]
			v := recByBucket[mname][bk]
			v[1]++
			if hasTaskEvidence(got) {
				recHits[mname]++
				v[0]++
			}
			recByBucket[mname][bk] = v
		}

		if fOut != nil {
			row := map[string]any{
				"qid":                  q.QID,
				"qtype":                q.QType,
				"question":             q.Question,
				"gold":                 q.Gold,
				"gold_tasks":           q.GoldTasks,
				"max_compaction_depth": q.MaxCompactionDepth,
				"mean_comp_depth":      q.MeanCompDepth,
				"views": map[string]string{
					"fifo_window":     fifoView,
					"compaction_only": compactionOnlyView,
					"bm25_800b":       viewBM25,
					"bgem3_dense":     viewBGE,
					"tidert_v2":       viewCPU,
					"tidert_v2_int8":  viewI8,
				},
			}
			rb, _ := json.Marshal(row)
			_, _ = fOut.Write(rb)
			_, _ = fOut.Write([]byte("\n"))
		}
	}

	var rep strings.Builder
	rep.WriteString(fmt.Sprintf("=== SWE-BENCH %d-COMPACTION SESSION RETRIEVAL RECALL (140 QUERIES, 0 B HEAP STRINGS, %d UNITS) ===\n",
		bundle.TotalCompactions, len(sm.units)))
	for _, m := range activeMethods {
		var bparts []string
		for _, bk := range buckets {
			v := recByBucket[m][bk]
			bparts = append(bparts, fmt.Sprintf("%s=%5.1f%%(%d/%d)", bk, 100*float64(v[0])/float64(max(1, v[1])), v[0], v[1]))
		}
		rep.WriteString(fmt.Sprintf("%-16s | ALL-140=%6.2f%% (%3d/140) | %s\n",
			m, 100*float64(recHits[m])/float64(len(bundle.Queries)), recHits[m], strings.Join(bparts, " ")))
	}
	if hasDense && outDir != "" {
		_ = os.WriteFile(filepath.Join(outDir, "data", "swe_compactions_retrieval.txt"), []byte(rep.String()), 0o644)
	}
	t.Log("\n" + rep.String())
}
