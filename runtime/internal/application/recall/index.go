package recall

import (
	"container/heap"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
)

type Doc struct {
	Seq     uint64
	Part    int
	Time    int64
	Speaker string
	Text    string
}

type Hit struct {
	Doc   int
	Score float64
}

type Params struct {
	K1 float64
	B  float64
}

func DefaultParams() Params { return Params{K1: 1.2, B: 0.75} }

type posting struct {
	doc int32
	tf  uint16
}

type WeightedTerm struct {
	Term   string
	Weight float64
}

type Index struct {
	mu       sync.RWMutex
	params   Params
	docs     []Doc
	docTerms [][]string
	lens     []int32
	total    int64
	postings map[string][]posting
	analyzer Analyzer
}

func NewIndex(p Params, a Analyzer) *Index {
	if p.K1 <= 0 {
		p.K1 = DefaultParams().K1
	}
	if p.B < 0 || p.B > 1 {
		p.B = DefaultParams().B
	}
	if a == nil {
		a = DefaultAnalyzer()
	}
	return &Index{params: p, postings: map[string][]posting{}, analyzer: a}
}

func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.docs)
}

func (ix *Index) Doc(i int) Doc {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.docs[i]
}

// MaxTermIDF returns the highest unweighted BM25 IDF among the analyzed terms of query
// present in the index (0 if no term matches). Used to distinguish rare entities/identifiers
// from common procedural verbs in short imperative turns.
func (ix *Index) MaxTermIDF(query string) float64 {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	n := len(ix.docs)
	if n == 0 {
		return 0
	}
	maxIDF := 0.0
	for _, t := range ix.analyzer.Terms(query) {
		if strings.HasPrefix(t, "@c_") {
			continue
		}
		plist := ix.postings[t]
		if len(plist) == 0 {
			continue
		}
		df := float64(len(plist))
		idf := math.Log(1 + (float64(n)-df+0.5)/(df+0.5))
		if idf > maxIDF {
			maxIDF = idf
		}
	}
	return maxIDF
}

func stripDocHeader(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") {
		if idx := strings.Index(s, "] "); idx > 0 && idx < 48 {
			s = s[idx+2:]
		}
	}
	for _, prefix := range []string{"user: ", "assistant: ", "tool: ", "episode: "} {
		if strings.HasPrefix(s, prefix) {
			s = s[len(prefix):]
			break
		}
	}
	return s
}

var nonBridgeConversationalWords = map[string]struct{}{
	"user": {}, "assistant": {}, "tool": {}, "episode": {}, "called": {},
	"mon": {}, "tue": {}, "wed": {}, "thu": {}, "fri": {}, "sat": {}, "sun": {},
	"jan": {}, "feb": {}, "mar": {}, "apr": {}, "may": {}, "jun": {},
	"jul": {}, "aug": {}, "sep": {}, "oct": {}, "nov": {}, "dec": {},
	// Generic conversational framing & filler adjectives/verbs that carry zero entity-bridge specificity:
	"really": {}, "super": {}, "awesome": {}, "amazing": {}, "great": {}, "good": {}, "nice": {}, "cool": {},
	"pretty": {}, "totally": {}, "definitely": {}, "actually": {}, "recently": {}, "lately": {}, "especially": {},
	"today": {}, "yesterday": {}, "tomorrow": {}, "tonight": {}, "weekend": {}, "weekends": {},
	"week": {}, "weeks": {}, "month": {}, "months": {}, "year": {}, "years": {}, "time": {}, "times": {},
	"thing": {}, "things": {}, "something": {}, "anything": {}, "everything": {}, "nothing": {},
	"someone": {}, "everyone": {}, "anyone": {}, "people": {}, "way": {}, "ways": {}, "lot": {}, "lots": {},
	"look": {}, "looking": {}, "think": {}, "thinking": {}, "wonder": {}, "wondering": {}, "try": {}, "trying": {},
	"going": {}, "getting": {}, "making": {}, "taking": {}, "having": {}, "doing": {}, "using": {}, "working": {},
	"want": {}, "wanted": {}, "need": {}, "needed": {}, "know": {}, "knew": {}, "feel": {}, "felt": {},
	"recommend": {}, "recommended": {}, "recommendation": {}, "recommendations": {}, "recomend": {},
	"suggest": {}, "suggested": {}, "suggestion": {}, "suggestions": {},
	"tip": {}, "tips": {}, "idea": {}, "ideas": {}, "advice": {}, "help": {}, "helpful": {},
	"question": {}, "questions": {}, "answer": {}, "answers": {}, "info": {}, "information": {},
	"thank": {}, "thanks": {}, "thankful": {}, "appreciate": {}, "glad": {}, "happy": {}, "excited": {},
	"sure": {}, "yeah": {}, "yep": {}, "hey": {}, "wow": {}, "hope": {}, "talk": {}, "soon": {},
}

func isBridgeCandidateTerm(t string) bool {
	if len(t) < 3 || strings.HasPrefix(t, "@c_") {
		return false
	}
	// Never bridge on leading digits / dates / clock stamps ("2026-01-10", "14", "2023").
	if t[0] >= '0' && t[0] <= '9' {
		return false
	}
	if _, skip := nonBridgeConversationalWords[t]; skip {
		return false
	}
	return true
}

func (ix *Index) Add(docs ...Doc) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for _, d := range docs {
		id := int32(len(ix.docs))
		ix.docs = append(ix.docs, d)
		terms := ix.analyzer.Terms(d.Speaker + " " + d.Text)
		tf := make(map[string]int, len(terms))
		for _, t := range terms {
			tf[t]++
		}
		for t, n := range tf {
			if n > math.MaxUint16 {
				n = math.MaxUint16
			}
			ix.postings[t] = append(ix.postings[t], posting{doc: id, tf: uint16(n)})
		}
		bodyTerms := ix.analyzer.Terms(stripDocHeader(d.Text))
		seenBody := make(map[string]struct{}, len(bodyTerms))
		uniq := make([]string, 0, len(bodyTerms))
		for _, t := range bodyTerms {
			if !isBridgeCandidateTerm(t) {
				continue
			}
			if _, dup := seenBody[t]; !dup {
				seenBody[t] = struct{}{}
				uniq = append(uniq, t)
			}
		}
		ix.docTerms = append(ix.docTerms, uniq)
		ix.lens = append(ix.lens, int32(len(terms)))
		ix.total += int64(len(terms))
	}
}

func termQueryWeight(t string) float64 {
	if strings.HasPrefix(t, "@c_") {
		return 0.55
	}
	if len(t) >= 3 && strings.ContainsAny(t, ".-_") {
		return 2.40
	}
	return 1.0
}

func (ix *Index) Lexical(query string, k int) []Hit {
	return ix.LexicalFiltered(query, k, nil)
}

func (ix *Index) LexicalFiltered(query string, k int, allow func(doc int) bool) []Hit {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	n := len(ix.docs)
	if n == 0 || k <= 0 {
		return nil
	}
	avg := float64(ix.total) / float64(n)
	if avg <= 0 {
		avg = 1
	}
	seen := map[string]struct{}{}
	acc := scorePool.Get().(*scoreBuf)
	defer scorePool.Put(acc)
	if cap(acc.scores) < n {
		acc.scores = make([]float64, n)
	}
	scores := acc.scores[:n]
	touched := acc.touched[:0]
	k1, b := ix.params.K1, ix.params.B
	for _, t := range ix.analyzer.Terms(query) {
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		plist := ix.postings[t]
		if len(plist) == 0 {
			continue
		}
		df := float64(len(plist))
		idf := math.Log(1+(float64(n)-df+0.5)/(df+0.5)) * termQueryWeight(t)
		c0, c1 := k1*(1-b), k1*b/avg
		for _, p := range plist {
			if allow != nil && !allow(int(p.doc)) {
				continue
			}
			f := float64(p.tf)
			if scores[p.doc] == 0 {
				touched = append(touched, p.doc)
			}
			scores[p.doc] += idf * f * (k1 + 1) / (f + c0 + c1*float64(ix.lens[p.doc]))
		}
	}
	out := topKSlice(scores, touched, k)
	for _, d := range touched {
		scores[d] = 0
	}
	acc.touched = touched
	return out
}

// extractProperAnchors finds non-initial capitalized proper nouns in query (such as a person,
// service, or place name) without capturing query verbs/predicates that Hop-2 documents omit.
func (ix *Index) extractProperAnchors(query string, n int) []WeightedTerm {
	fields := strings.Fields(query)
	if len(fields) <= 1 {
		return nil
	}
	var out []WeightedTerm
	seen := map[string]struct{}{}
	for i := 1; i < len(fields); i++ {
		tok := strings.Trim(fields[i], "?!.,:;\"'()[]{}")
		if len(tok) < 3 {
			continue
		}
		// Strip trailing possessive 's / ’s.
		tok = strings.TrimSuffix(strings.TrimSuffix(tok, "'s"), "’s")
		r0 := rune(tok[0])
		if r0 < 'A' || r0 > 'Z' {
			continue
		}
		low := strings.ToLower(tok)
		if _, dup := seen[low]; dup || isStopword(low) {
			continue
		}
		seen[low] = struct{}{}
		if plist := ix.postings[low]; len(plist) > 0 {
			df := float64(len(plist))
			idf := math.Log(1 + (float64(n)-df+0.5)/(df+0.5))
			if idf >= 0.35 {
				out = append(out, WeightedTerm{Term: low, Weight: 0.42})
			}
		}
	}
	return out
}

// Hop2BridgeTerms extracts the highest-salience non-query bridge entities/terms
// from the top Hop-1 seed hits (2-hop associative activation), without forcing
// Hop-1 verbs/predicates onto Hop-2 indirect evidence documents.
func (ix *Index) Hop2BridgeTerms(query string, seedHits []Hit, maxSeeds, maxBridges int) []WeightedTerm {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	n := len(ix.docs)
	if n < 8 || len(seedHits) == 0 || maxBridges <= 0 {
		return nil
	}
	qTerms := ix.analyzer.Terms(query)
	qSet := make(map[string]struct{}, len(qTerms))
	qLex := make(map[string]struct{}, len(qTerms))
	var lexAnchors []WeightedTerm
	for _, t := range qTerms {
		qSet[t] = struct{}{}
		if !strings.HasPrefix(t, "@c_") && len(t) >= 3 {
			if _, framing := nonBridgeConversationalWords[t]; framing {
				continue
			}
			if plist := ix.postings[t]; len(plist) > 0 {
				qLex[t] = struct{}{}
				df := float64(len(plist))
				idf := math.Log(1 + (float64(n)-df+0.5)/(df+0.5))
				if idf >= 0.55 {
					lexAnchors = append(lexAnchors, WeightedTerm{Term: t, Weight: idf})
				}
			}
		}
	}
	// Pure concept-only queries (zero literal lexical anchor in index) are 1-hop paraphrases;
	// running 2-hop expansion on them would harvest unrelated words from secondary tail hits.
	if len(qLex) == 0 {
		return nil
	}
	sort.Slice(lexAnchors, func(i, j int) bool { return lexAnchors[i].Weight > lexAnchors[j].Weight })
	properAnchors := ix.extractProperAnchors(query, n)

	candScore := make(map[string]float64, 64)
	limit := min(maxSeeds, len(seedHits))
	topSeed := seedHits[0].Score
	if topSeed <= 0 {
		return nil
	}
	topSeedContributed := false
	for rank := 0; rank < limit; rank++ {
		h := seedHits[rank]
		if h.Doc < 0 || h.Doc >= len(ix.docTerms) {
			continue
		}
		if rank > 0 && h.Score < topSeed*0.55 {
			break
		}
		// Do not harvest 2-hop bridges from compaction recap summaries ("episode:").
		docText := ix.docs[h.Doc].Text
		if strings.HasPrefix(docText, "episode: ") || strings.Contains(docText, "] episode: ") {
			continue
		}
		hasLexOverlap := false
		for _, t := range ix.docTerms[h.Doc] {
			if _, ok := qLex[t]; ok {
				hasLexOverlap = true
				break
			}
		}
		if !hasLexOverlap {
			continue
		}
		docWeight := (1.0 / float64(rank+2)) * min(max(h.Score/topSeed, 0.35), 1.0)
		for _, t := range ix.docTerms[h.Doc] {
			if len(t) < 3 {
				continue
			}
			if _, inQ := qSet[t]; inQ {
				continue
			}
			plist := ix.postings[t]
			df := len(plist)
			if df < 2 || df*100 > n*24 {
				continue
			}
			idf := math.Log(1 + (float64(n)-float64(df)+0.5)/(float64(df)+0.5))
			if idf < 1.65 {
				continue
			}
			candScore[t] += docWeight * idf
			if rank <= 1 {
				topSeedContributed = true
			}
		}
	}
	if !topSeedContributed || len(candScore) == 0 {
		return nil
	}
	bridges := make([]WeightedTerm, 0, len(candScore)+len(properAnchors))
	for t, sc := range candScore {
		bridges = append(bridges, WeightedTerm{Term: t, Weight: sc})
	}
	sort.Slice(bridges, func(i, j int) bool {
		if bridges[i].Weight != bridges[j].Weight {
			return bridges[i].Weight > bridges[j].Weight
		}
		return bridges[i].Term < bridges[j].Term
	})
	if len(bridges) > maxBridges {
		bridges = bridges[:maxBridges]
	}
	maxW := bridges[0].Weight
	if maxW <= 0 {
		return nil
	}
	for i := range bridges {
		bridges[i].Weight = 0.45 + 0.55*(bridges[i].Weight/maxW)
	}
	if len(properAnchors) > 0 {
		bridges = append(bridges, properAnchors[0])
	} else if len(lexAnchors) > 0 {
		bridges = append(bridges, WeightedTerm{Term: lexAnchors[0].Term, Weight: 0.72})
	}
	return bridges
}

// CoEpisodicPPR executes 2-step Bipartite Personalized PageRank (Hippocampal Spreading
// Activation) over the sparse (Unit <-> Salient-Entity/Term) graph without any LLM OpenIE
// extraction at ingestion time. Energy flows from top Hop-1 seeds u into non-header terms t
// proportional to IDF(t)^2, and diffuses back to co-episodic units d inversely weighted by
// term fan-out df(t)^0.35 and document degree sqrt(|T(d)|).
func (ix *Index) CoEpisodicPPR(query string, seedHits []Hit, maxSeeds, maxBridges, k int, allow func(doc int) bool) []Hit {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	n := len(ix.docs)
	if n < 8 || len(seedHits) == 0 || maxBridges <= 0 || k <= 0 {
		return nil
	}
	qTerms := ix.analyzer.Terms(query)
	qSet := make(map[string]struct{}, len(qTerms))
	qLex := make(map[string]struct{}, len(qTerms))
	var lexAnchors []WeightedTerm
	for _, t := range qTerms {
		qSet[t] = struct{}{}
		if !strings.HasPrefix(t, "@c_") && len(t) >= 3 {
			if _, framing := nonBridgeConversationalWords[t]; framing {
				continue
			}
			if plist := ix.postings[t]; len(plist) > 0 {
				qLex[t] = struct{}{}
				df := float64(len(plist))
				idf := math.Log(1 + (float64(n)-df+0.5)/(df+0.5))
				if idf >= 0.55 {
					lexAnchors = append(lexAnchors, WeightedTerm{Term: t, Weight: idf})
				}
			}
		}
	}
	if len(qLex) == 0 {
		return nil
	}
	sort.Slice(lexAnchors, func(i, j int) bool { return lexAnchors[i].Weight > lexAnchors[j].Weight })
	properAnchors := ix.extractProperAnchors(query, n)

	topSeed := seedHits[0].Score
	if topSeed <= 0 {
		return nil
	}
	termEnergy := make(map[string]float64, 96)
	limit := min(maxSeeds, len(seedHits))
	validSeeds := 0
	for rank := 0; rank < limit; rank++ {
		h := seedHits[rank]
		if h.Doc < 0 || h.Doc >= len(ix.docTerms) {
			continue
		}
		if rank > 0 && h.Score < topSeed*0.38 {
			break
		}
		docText := ix.docs[h.Doc].Text
		if strings.HasPrefix(docText, "episode: ") || strings.Contains(docText, "] episode: ") {
			continue
		}
		dTerms := ix.docTerms[h.Doc]
		if len(dTerms) == 0 {
			continue
		}
		// Require at least one real lexical overlap on top-2 seeds so pure concept noise never seeds PPR.
		if validSeeds == 0 {
			hasLex := false
			for _, t := range dTerms {
				if _, ok := qLex[t]; ok {
					hasLex = true
					break
				}
			}
			if !hasLex {
				continue
			}
		}
		var normSq float64
		for _, t := range dTerms {
			plist := ix.postings[t]
			df := len(plist)
			if df < 2 || df*100 > n*22 {
				continue
			}
			idf := math.Log(1 + (float64(n)-float64(df)+0.5)/(float64(df)+0.5))
			if idf >= 1.50 {
				normSq += idf * idf
			}
		}
		if normSq <= 0 {
			continue
		}
		validSeeds++
		seedMass := (1.0 / float64(rank+2)) * min(max(h.Score/topSeed, 0.30), 1.0)
		for _, t := range dTerms {
			if _, inQ := qSet[t]; inQ {
				continue
			}
			plist := ix.postings[t]
			df := len(plist)
			if df < 2 || df*100 > n*22 {
				continue
			}
			idf := math.Log(1 + (float64(n)-float64(df)+0.5)/(float64(df)+0.5))
			if idf < 1.50 {
				continue
			}
			termEnergy[t] += seedMass * ((idf * idf) / normSq)
		}
	}
	if validSeeds == 0 || len(termEnergy) == 0 {
		return nil
	}
	bridges := make([]WeightedTerm, 0, len(termEnergy)+2)
	for t, en := range termEnergy {
		bridges = append(bridges, WeightedTerm{Term: t, Weight: en})
	}
	sort.Slice(bridges, func(i, j int) bool {
		if bridges[i].Weight != bridges[j].Weight {
			return bridges[i].Weight > bridges[j].Weight
		}
		return bridges[i].Term < bridges[j].Term
	})
	if len(bridges) > maxBridges {
		bridges = bridges[:maxBridges]
	}
	maxE := bridges[0].Weight
	if maxE <= 0 {
		return nil
	}
	if len(properAnchors) > 0 {
		bridges = append(bridges, WeightedTerm{Term: properAnchors[0].Term, Weight: maxE * 0.32})
	} else if n > 450 && len(lexAnchors) > 0 {
		bridges = append(bridges, WeightedTerm{Term: lexAnchors[0].Term, Weight: maxE * 0.42})
	}

	acc := scorePool.Get().(*scoreBuf)
	defer scorePool.Put(acc)
	if cap(acc.scores) < n {
		acc.scores = make([]float64, n)
	}
	scores := acc.scores[:n]
	touched := acc.touched[:0]
	hitCounts := make([]uint8, n)
	anchorStart := len(bridges)
	if len(properAnchors) > 0 || (n > 450 && len(lexAnchors) > 0) {
		anchorStart = len(bridges) - 1
	}
	for bi, b := range bridges {
		if b.Weight <= 0 {
			continue
		}
		plist := ix.postings[b.Term]
		df := len(plist)
		if df == 0 {
			continue
		}
		idf := math.Log(1+(float64(n)-float64(df)+0.5)/(float64(df)+0.5)) * termQueryWeight(b.Term)
		fanPenalty := math.Pow(float64(df), 0.35)
		w := (b.Weight * idf) / fanPenalty
		isTrueBridge := bi < anchorStart
		for _, p := range plist {
			docID := int(p.doc)
			if allow != nil && !allow(docID) {
				continue
			}
			deg := math.Sqrt(max(4.0, float64(len(ix.docTerms[docID]))))
			if scores[docID] == 0 {
				touched = append(touched, p.doc)
			}
			scores[docID] += w / deg
			if isTrueBridge && hitCounts[docID] < 8 {
				hitCounts[docID]++
			}
		}
	}
	// Multi-bridge co-activation synergy: documents activated simultaneously by >=2
	// distinct non-query bridge entities ("home" + "country", "coffee" + "table", "pride" + "parade")
	// receive superlinear reinforcement over single-term coincidences.
	for _, d := range touched {
		if hc := hitCounts[d]; hc >= 2 {
			scores[d] *= 1.0 + 0.30*float64(min(int(hc)-1, 3))
		}
	}
	out := topKSlice(scores, touched, k)
	for _, d := range touched {
		scores[d] = 0
	}
	acc.touched = touched
	return out
}

// LexicalWeighted scores documents against explicit weighted expansion terms.
func (ix *Index) LexicalWeighted(terms []WeightedTerm, k int, allow func(doc int) bool) []Hit {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	n := len(ix.docs)
	if n == 0 || k <= 0 || len(terms) == 0 {
		return nil
	}
	avg := float64(ix.total) / float64(n)
	if avg <= 0 {
		avg = 1
	}
	acc := scorePool.Get().(*scoreBuf)
	defer scorePool.Put(acc)
	if cap(acc.scores) < n {
		acc.scores = make([]float64, n)
	}
	scores := acc.scores[:n]
	touched := acc.touched[:0]
	k1, b := ix.params.K1, ix.params.B
	c0, c1 := k1*(1-b), k1*b/avg
	for _, wt := range terms {
		if wt.Weight <= 0 {
			continue
		}
		plist := ix.postings[wt.Term]
		if len(plist) == 0 {
			continue
		}
		df := float64(len(plist))
		idf := math.Log(1+(float64(n)-df+0.5)/(df+0.5)) * wt.Weight * termQueryWeight(wt.Term)
		for _, p := range plist {
			if allow != nil && !allow(int(p.doc)) {
				continue
			}
			f := float64(p.tf)
			if scores[p.doc] == 0 {
				touched = append(touched, p.doc)
			}
			scores[p.doc] += idf * f * (k1 + 1) / (f + c0 + c1*float64(ix.lens[p.doc]))
		}
	}
	out := topKSlice(scores, touched, k)
	for _, d := range touched {
		scores[d] = 0
	}
	acc.touched = touched
	return out
}

// DocTermSlice returns the unique non-concept terms indexed for doc i (read-only view).
func (ix *Index) DocTermSlice(doc int) []string {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	if doc < 0 || doc >= len(ix.docTerms) {
		return nil
	}
	return ix.docTerms[doc]
}

type scoreBuf struct {
	scores  []float64
	touched []int32
}

var scorePool = sync.Pool{New: func() any { return &scoreBuf{} }}

func topKSlice(scores []float64, touched []int32, k int) []Hit {
	h := make(hitHeap, 0, min(k, len(touched)))
	for _, d := range touched {
		s := scores[d]
		if s <= 0 {
			continue
		}
		if len(h) < k {
			heap.Push(&h, Hit{Doc: int(d), Score: s})
			continue
		}
		if s > h[0].Score || (s == h[0].Score && int(d) > h[0].Doc) {
			h[0] = Hit{Doc: int(d), Score: s}
			heap.Fix(&h, 0)
		}
	}
	out := []Hit(h)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Doc > out[j].Doc
	})
	return out
}

type hitHeap []Hit

func (h hitHeap) Len() int { return len(h) }
func (h hitHeap) Less(i, j int) bool {
	if h[i].Score != h[j].Score {
		return h[i].Score < h[j].Score
	}
	return h[i].Doc < h[j].Doc
}
func (h hitHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *hitHeap) Push(x any)   { *h = append(*h, x.(Hit)) }
func (h *hitHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

type Analyzer interface {
	Terms(text string) []string
}

type AnalyzerFunc func(string) []string

func (f AnalyzerFunc) Terms(s string) []string { return f(s) }

func DefaultAnalyzer() Analyzer { return AnalyzerFunc(Words) }

func Words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func Fuse(k float64, lists ...[]Hit) []Hit {
	if k <= 0 {
		k = 60
	}
	acc := map[int]float64{}
	for _, l := range lists {
		for rank, h := range l {
			acc[h.Doc] += 1 / (k + float64(rank))
		}
	}
	out := make([]Hit, 0, len(acc))
	for d, s := range acc {
		out = append(out, Hit{Doc: d, Score: s})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Doc > out[j].Doc
	})
	return out
}
