package recall

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// artifactIndex maintains a zero-heap-passage-string sparse bipartite map from
// canonical engineering artifacts (owner/repo, module/file.ext, Class::method,
// pytest node IDs, CI receipts, and 7..12-char hex commit SHAs) to unit indices.
// Used by V3 Causal Artifact-Graph Spreading (C9) to connect bug diagnosis turns,
// intermediate patches, and final verification turns across dozens of compactions.
type artifactIndex struct {
	byArtifact map[string][]int32
	unitArts   [][]string
}

func newArtifactIndex() *artifactIndex {
	return &artifactIndex{
		byArtifact: make(map[string][]int32, 256),
	}
}

var (
	rePathOrRepo   = regexp.MustCompile(`(?i)\b([a-z0-9_.-]+/[a-z0-9_./-]+)\b`)
	rePytestSymbol = regexp.MustCompile(`\b([A-Za-z0-9_./-]+::[A-Za-z0-9_:-]+)\b`)
	reFileExt      = regexp.MustCompile(`(?i)\b([a-z0-9_-]{2,48}\.(?:py|go|ts|tsx|js|jsx|rs|java|rb|cpp|c|h|hpp|sql|toml|yaml|yml|json))\b`)
	reCIReceipt    = regexp.MustCompile(`\b(CI-[A-Z0-9-]{4,32})\b`)
	reHexCommit    = regexp.MustCompile(`\b([0-9a-f]{7,12})\b`)
)

func isHexCommitCandidate(s string) bool {
	hasDigit, hasHexAlpha := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
		} else if c >= 'a' && c <= 'f' {
			hasHexAlpha = true
		} else {
			return false
		}
	}
	return hasDigit && hasHexAlpha
}

func extractArtifactAnchors(text string) []string {
	if text == "" {
		return nil
	}
	body := stripDocHeader(text)
	seen := make(map[string]struct{}, 12)
	var out []string
	add := func(k string) {
		k = strings.ToLower(strings.Trim(k, ".,:;\"'()[]{}<>`"))
		if len(k) < 4 || len(k) > 96 {
			return
		}
		if strings.HasPrefix(k, "http/") || strings.HasPrefix(k, "https/") || k == "a/dev/null" || k == "b/dev/null" {
			return
		}
		// Reject date strings like 2023/05/20.
		if k[0] >= '0' && k[0] <= '9' && strings.Contains(k, "/") {
			return
		}
		if _, dup := seen[k]; !dup {
			seen[k] = struct{}{}
			out = append(out, k)
		}
	}

	for _, m := range rePytestSymbol.FindAllStringSubmatch(body, 16) {
		sym := m[1]
		add(sym)
		if idx := strings.LastIndex(sym, "::"); idx > 0 {
			add(sym[idx+2:])
		}
	}
	for _, m := range rePathOrRepo.FindAllStringSubmatch(body, 24) {
		p := strings.TrimPrefix(strings.TrimPrefix(m[1], "a/"), "b/")
		parts := strings.Split(p, "/")
		var clean []string
		for _, seg := range parts {
			if seg != "" && seg != "." && seg != ".." {
				clean = append(clean, seg)
			}
		}
		if len(clean) >= 2 {
			full := strings.Join(clean, "/")
			add(full)
			// Also emit trailing 2-segment suffix (e.g. "flask/blueprints.py" or "_pytest/compat.py").
			if len(clean) >= 3 {
				add(clean[len(clean)-2] + "/" + clean[len(clean)-1])
			}
			// Emit basename if it has an extension.
			last := clean[len(clean)-1]
			if strings.Contains(last, ".") {
				add(last)
			}
		}
	}
	for _, m := range reFileExt.FindAllStringSubmatch(body, 16) {
		add(m[1])
	}
	for _, m := range reCIReceipt.FindAllStringSubmatch(body, 8) {
		add(m[1])
	}
	for _, m := range reHexCommit.FindAllStringSubmatch(body, 12) {
		if isHexCommitCandidate(m[1]) {
			add("sha:" + m[1])
		}
	}
	return out
}

func (ai *artifactIndex) addUnit(docID int, text string) {
	if ai == nil {
		return
	}
	for len(ai.unitArts) <= docID {
		ai.unitArts = append(ai.unitArts, nil)
	}
	arts := extractArtifactAnchors(text)
	if len(arts) == 0 {
		return
	}
	ai.unitArts[docID] = arts
	id32 := int32(docID)
	for _, a := range arts {
		plist := ai.byArtifact[a]
		if len(plist) == 0 || plist[len(plist)-1] != id32 {
			ai.byArtifact[a] = append(plist, id32)
		}
	}
}

// isEngineeringVerificationUnit identifies compact tool/assistant turns that carry
// concrete patch diffs, commit hashes, pytest executions, or task completion receipts
// within the same causal episode as an issue/diagnosis hit.
func (ai *artifactIndex) hasVerificationSignature(docID int, u unitEntry) bool {
	if u.roleCode == roleCodeEpisode {
		return false
	}
	if ai != nil && docID >= 0 && docID < len(ai.unitArts) {
		for _, a := range ai.unitArts[docID] {
			if strings.HasPrefix(a, "ci-") || strings.HasPrefix(a, "sha:") || strings.Contains(a, "::") {
				return true
			}
		}
	}
	return false
}

// applyCausalArtifactSpreading (C9) propagates activation across shared engineering
// artifacts (owner/repo, module path, symbol, commit SHA) AND forward within a bounded
// causal task episode ([seq .. seq+40]) so matching an opening bug report automatically
// activates the patch diff and pytest verification turns that resolved that exact bug.
func applyCausalArtifactSpreading(query string, fused []Hit, facetLists [][]Hit, units []unitEntry, ai *artifactIndex, allow func(doc int) bool) []Hit {
	if len(fused) == 0 || len(units) < 6 || ai == nil || len(ai.byArtifact) == 0 {
		return fused
	}
	n := len(units)
	idxByDoc := make(map[int]int, len(fused)+32)
	for i, h := range fused {
		idxByDoc[h.Doc] = i
	}
	changed := false
	addOrBoost := func(doc int, bonus float64, floorScore float64) {
		if doc < 0 || doc >= n {
			return
		}
		if allow != nil && !allow(doc) {
			return
		}
		if units[doc].roleCode == roleCodeEpisode {
			return
		}
		if pos, ok := idxByDoc[doc]; ok {
			newSc := max(fused[pos].Score+bonus, floorScore)
			if newSc > fused[pos].Score {
				fused[pos].Score = newSc
				changed = true
			}
		} else {
			sc := max(bonus, floorScore)
			idxByDoc[doc] = len(fused)
			fused = append(fused, Hit{Doc: doc, Score: sc})
			changed = true
		}
	}

	// 1. Direct query artifact exact-match boost (e.g., query names "pallets/flask" or "_pytest/compat.py").
	qArts := extractArtifactAnchors(query)
	topScore := fused[0].Score
	for _, qa := range qArts {
		plist := ai.byArtifact[qa]
		if len(plist) == 0 || len(plist)*10 > n*4 {
			continue
		}
		idfScale := math.Log(1.0 + float64(n)/float64(len(plist))) / math.Log(1.0+float64(n))
		for _, d32 := range plist {
			d := int(d32)
			bonus := topScore * 0.16 * idfScale
			if ai.hasVerificationSignature(d, units[d]) {
				bonus *= 1.35
			}
			addOrBoost(d, bonus, 0)
		}
	}

	// 2. Collect top seed hits from both global fused ranking and each decomposed query facet
	// so multi-repo queries ("Compare (1) repoA and (2) repoB") spread to verification turns of BOTH tasks!
	var seeds []Hit
	seenSeed := map[int]bool{}
	for i := 0; i < min(6, len(fused)); i++ {
		seeds = append(seeds, fused[i])
		seenSeed[fused[i].Doc] = true
	}
	for _, fl := range facetLists {
		for i := 0; i < min(3, len(fl)); i++ {
			if !seenSeed[fl[i].Doc] {
				seeds = append(seeds, fl[i])
				seenSeed[fl[i].Doc] = true
			}
		}
	}

	for rank, sh := range seeds {
		if sh.Doc < 0 || sh.Doc >= n || sh.Score <= 0 {
			continue
		}
		su := units[sh.Doc]
		if su.roleCode == roleCodeEpisode {
			continue
		}
		decay := 1.0 / (1.0 + 0.18*float64(rank))

		// 2a. Artifact-edge spreading to selective co-artifact units (df <= 28).
		if sh.Doc < len(ai.unitArts) {
			for _, art := range ai.unitArts[sh.Doc] {
				plist := ai.byArtifact[art]
				if len(plist) <= 1 || len(plist) > 28 {
					continue
				}
				edgeW := 0.14 * decay / math.Pow(float64(len(plist)), 0.30)
				for _, d32 := range plist {
					d := int(d32)
					if d == sh.Doc || units[d].session != su.session {
						continue
					}
					// Strongly favor causal episode mates within +/- 45 turns that carry verification receipts/commits.
					seqDist := int64(units[d].seq) - int64(su.seq)
					if seqDist < 0 {
						seqDist = -seqDist
					}
					if seqDist <= 45 {
						mult := 1.25
						if ai.hasVerificationSignature(d, units[d]) {
							mult = 1.85
						}
						addOrBoost(d, sh.Score*edgeW*mult, sh.Score*0.64*decay)
					}
				}
			}
		}

		// 2b. Forward & backward intra-task verification horizon scan:
		// In coding trajectories, an issue opens at seq S (user) and concludes at seq S+k (k <= 38)
		// within the same task timestamp window (<= 6 hours) with a git diff / pytest / summary turn.
		if su.time > 0 {
			const maxTaskWindow = int64(6 * time.Hour)
			for scan := sh.Doc + 1; scan < min(n, sh.Doc+64); scan++ {
				cu := units[scan]
				if cu.session != su.session {
					break
				}
				if cu.time > 0 && (cu.time-su.time > maxTaskWindow || cu.time < su.time) {
					break
				}
				// Stop at the boundary of the next user engineering task if a new task opened.
				if cu.seq > su.seq+1 && cu.roleCode == roleCodeUser && cu.part == 0 && ai.hasVerificationSignature(scan-1, units[scan-1]) {
					break
				}
				if ai.hasVerificationSignature(scan, cu) {
					floor := sh.Score * 0.72 * decay
					if cu.roleCode == roleCodeAssistant {
						floor = sh.Score * 0.78 * decay
					}
					addOrBoost(scan, sh.Score*0.18*decay, floor)
				}
			}
		}
	}

	if changed {
		sort.Slice(fused, func(i, j int) bool {
			if fused[i].Score != fused[j].Score {
				return fused[i].Score > fused[j].Score
			}
			return fused[i].Doc > fused[j].Doc
		})
	}
	return fused
}

var reNumberedClause = regexp.MustCompile(`\(\d+\)\s*`)

// extractQueryFacets (C8) decomposes multi-entity, comparative, numbered, and temporal-bridge
// queries into 2..4 distinct sub-queries so no single verbose episode can starve the others.
func extractQueryFacets(q string) []string {
	q = strings.TrimSpace(q)
	if len(q) < 24 {
		return nil
	}

	// 1. Explicit numbered clauses: "Compare ... (1) clauseA and (2) clauseB. State ..."
	locs := reNumberedClause.FindAllStringIndex(q, 6)
	if len(locs) >= 2 {
		var clauses []string
		for i := 0; i < len(locs); i++ {
			start := locs[i][1]
			end := len(q)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			seg := strings.TrimSpace(q[start:end])
			// Trim trailing shared instruction sentence after period if this is the last numbered clause.
			if i+1 == len(locs) {
				if dot := strings.Index(seg, ". "); dot > 12 {
					seg = strings.TrimSpace(seg[:dot])
				}
			}
			seg = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(seg), "and"), ";")
			if len(analyzeText(seg, false)) >= 2 {
				clauses = append(clauses, strings.TrimSpace(seg))
			}
		}
		if len(clauses) >= 2 {
			return clauses[:min(len(clauses), 4)]
		}
	}

	// 2. "between X and Y" comparative / temporal span queries
	low := strings.ToLower(q)
	if bIdx := strings.Index(low, " between "); bIdx >= 0 {
		rest := q[bIdx+len(" between "):]
		restLow := strings.ToLower(rest)
		if aIdx := strings.Index(restLow, " and "); aIdx > 6 {
			left := strings.TrimSpace(rest[:aIdx])
			right := strings.TrimSpace(rest[aIdx+5:])
			if len(analyzeText(left, false)) >= 2 && len(analyzeText(right, false)) >= 2 {
				return []string{left, right}
			}
		}
	}

	// 3. Contrastive "X vs Y", "X versus Y", "first, X or Y", "first: X or Y"
	for _, sep := range []string{" versus ", " vs. ", " vs "} {
		if idx := strings.Index(low, sep); idx > 4 {
			left := strings.TrimSpace(q[:idx])
			right := strings.TrimSpace(q[idx+len(sep):])
			if len(analyzeText(left, false)) >= 2 && len(analyzeText(right, false)) >= 2 {
				return []string{left, right}
			}
		}
	}
	if strings.Contains(low, " first") || strings.Contains(low, " earlier") || strings.Contains(low, " more ") {
		if idx := strings.LastIndex(low, " or "); idx > 10 {
			// Extract tail after comma/colon before " or " if present ("Which did I start first, pottery or rock climbing?")
			prefix := q[:idx]
			if cIdx := strings.LastIndexAny(prefix, ",:"); cIdx >= 0 && cIdx+1 < len(prefix) {
				prefix = prefix[cIdx+1:]
			}
			left := strings.TrimSpace(prefix)
			right := strings.Trim(strings.TrimSpace(q[idx+4:]), "?!.")
			if len(analyzeText(left, false)) >= 1 && len(analyzeText(right, false)) >= 1 {
				return []string{left, right}
			}
		}
	}

	// 4. General multi-clause temporal & coordinating pivots
	return splitRecallSubQueries(q)
}

// applyEventAnchoredTemporalBridge (C10) performs 2-pass temporal anchoring:
//   - Case A ("N days/weeks before/after <Anchor>" or "before/after <Anchor>"):
//     uses the top-scoring hit of the anchor facet to locate t_anchor, then boosts
//     target-facet candidates occurring in the causal direction (t <= t_anchor for "before",
//     t >= t_anchor for "after", tighter boost within the requested delta window).
//   - Case B ("consecutive days" / "in a row"):
//     identifies pairs of candidate hits from the same session/user occurring on
//     adjacent calendar days (12h..42h apart) and mutually reinforces both episodes!
func applyEventAnchoredTemporalBridge(query string, fused []Hit, facetLists [][]Hit, units []unitEntry, allow func(doc int) bool) []Hit {
	if len(fused) < 2 || len(units) < 4 {
		return fused
	}
	low := " " + strings.ToLower(query) + " "
	const day = int64(24 * time.Hour)
	changed := false

	// Case B: Consecutive-day episodic pattern detection ("two X in a row", "consecutive days", "back-to-back days").
	if strings.Contains(low, "consecutive day") || strings.Contains(low, "in a row") || strings.Contains(low, "back-to-back") || strings.Contains(low, "jours consecutifs") || strings.Contains(low, "jours consécutifs") {
		limit := min(48, len(fused))
		paired := make(map[int]bool, 8)
		for i := 0; i < limit; i++ {
			di := fused[i].Doc
			if di < 0 || di >= len(units) || units[di].time <= 0 {
				continue
			}
			ti := units[di].time
			dayI := ti / day
			for j := i + 1; j < limit; j++ {
				dj := fused[j].Doc
				if dj < 0 || dj >= len(units) || units[dj].time <= 0 {
					continue
				}
				if units[di].seq == units[dj].seq {
					continue
				}
				dayJ := units[dj].time / day
				diffDays := dayI - dayJ
				if diffDays < 0 {
					diffDays = -diffDays
				}
				if diffDays == 1 {
					paired[i] = true
					paired[j] = true
				}
			}
		}
		for idx := range paired {
			fused[idx].Score *= 1.38
			changed = true
		}
	}

	// Case A: Directional anchor ("before <Anchor>" or "after <Anchor>") when 2 facets exist.
	if len(facetLists) >= 2 && len(facetLists[len(facetLists)-1]) > 0 {
		isBefore := strings.Contains(low, " before ") || strings.Contains(low, " prior to ") || strings.Contains(low, " avant ")
		isAfter := !isBefore && (strings.Contains(low, " after ") || strings.Contains(low, " following ") || strings.Contains(low, " apres ") || strings.Contains(low, " après "))
		if isBefore || isAfter {
			anchorHits := facetLists[len(facetLists)-1]
			var anchorTime int64
			for _, ah := range anchorHits {
				if ah.Doc >= 0 && ah.Doc < len(units) && units[ah.Doc].time > 0 {
					anchorTime = units[ah.Doc].time
					break
				}
			}
			if anchorTime > 0 {
				window := int64(45) * day
				if strings.Contains(low, "day before") || strings.Contains(low, "day after") {
					window = 4 * day
				} else if strings.Contains(low, "two weeks") || strings.Contains(low, "2 weeks") {
					window = 21 * day
				} else if strings.Contains(low, "week before") || strings.Contains(low, "week after") || strings.Contains(low, "a week") {
					window = 12 * day
				} else if strings.Contains(low, "month") {
					window = 45 * day
				}
				for i := range fused {
					d := fused[i].Doc
					if d < 0 || d >= len(units) || units[d].time <= 0 {
						continue
					}
					ts := units[d].time
					if isBefore && ts <= anchorTime {
						if anchorTime-ts <= window {
							fused[i].Score *= 1.24
						} else {
							fused[i].Score *= 1.08
						}
						changed = true
					} else if isAfter && ts >= anchorTime {
						if ts-anchorTime <= window {
							fused[i].Score *= 1.24
						} else {
							fused[i].Score *= 1.08
						}
						changed = true
					}
				}
			}
		}
	}

	if changed {
		sort.Slice(fused, func(i, j int) bool {
			if fused[i].Score != fused[j].Score {
				return fused[i].Score > fused[j].Score
			}
			return fused[i].Doc > fused[j].Doc
		})
	}
	return fused
}

// applyCrossModalConsensus (C11a) boosts units corroborated simultaneously by
// both lexical/cognitive indices (own/ctx) and centered int8 semantic vectors (vecs).
func applyCrossModalConsensus(fused []Hit, ownHits, ctxHits, denseHits []Hit) []Hit {
	if len(fused) == 0 || len(denseHits) == 0 || (len(ownHits) == 0 && len(ctxHits) == 0) {
		return fused
	}
	lexRel := make(map[int]float64, len(ownHits)+len(ctxHits))
	if len(ownHits) > 0 && ownHits[0].Score > 0 {
		top := ownHits[0].Score
		for i, h := range ownHits {
			if i >= 64 {
				break
			}
			lexRel[h.Doc] = max(lexRel[h.Doc], min(h.Score/top, 1.0))
		}
	}
	if len(ctxHits) > 0 && ctxHits[0].Score > 0 {
		top := ctxHits[0].Score
		for i, h := range ctxHits {
			if i >= 64 {
				break
			}
			lexRel[h.Doc] = max(lexRel[h.Doc], 0.85*min(h.Score/top, 1.0))
		}
	}
	denRel := make(map[int]float64, min(64, len(denseHits)))
	if denseHits[0].Score > 0 {
		top := denseHits[0].Score
		for i, h := range denseHits {
			if i >= 64 {
				break
			}
			if h.Score > 0 {
				denRel[h.Doc] = min(h.Score/top, 1.0)
			}
		}
	}
	changed := false
	for i := range fused {
		lr := lexRel[fused[i].Doc]
		dr := denRel[fused[i].Doc]
		if lr >= 0.25 && dr >= 0.25 {
			fused[i].Score *= 1.0 + 0.18*math.Sqrt(lr*dr)
			changed = true
		}
	}
	if changed {
		sort.Slice(fused, func(i, j int) bool {
			if fused[i].Score != fused[j].Score {
				return fused[i].Score > fused[j].Score
			}
			return fused[i].Doc > fused[j].Doc
		})
	}
	return fused
}

func hasPluralSetOrInferentialPattern(norm string) bool {
	fields := strings.FieldsFunc(norm, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '\''
	})
	if len(fields) < 4 {
		return false
	}
	if fields[0] == "would" || fields[0] == "might" {
		return true
	}
	if fields[0] == "what" || fields[0] == "which" {
		aux := map[string]bool{
			"have": true, "has": true, "had": true, "did": true, "do": true, "does": true,
			"are": true, "were": true, "can": true, "could": true, "might": true, "would": true,
		}
		for i := 1; i < min(5, len(fields)); i++ {
			if aux[fields[i]] {
				prev := fields[i-1]
				if len(prev) >= 4 && strings.HasSuffix(prev, "s") && !strings.HasSuffix(prev, "ss") && prev != "this" && prev != "his" {
					return true
				}
				break
			}
		}
	}
	return false
}

// AdaptiveSelectResults (C11b) applies Salience-Knee & Pragmatic Horizon Gating around
// nominalBudgetTok (e.g. 3,200 tokens):
//   - On personalizedAdvice queries, prunes low-salience distractor hobbies after the
//     primary preference episode(s) so the reader never blends unrelated user hobbies.
//   - On aggregation / ordinalSequence / multi-facet queries, expands up to 1.65x budget
//     across distinct high-salience episodes so 5-session and 6-session counts never truncate.
//   - On standard single-hop / abstention queries, respects nominalBudgetTok while cutting
//     off steep post-knee noise tails.
func AdaptiveSelectResults(query string, results []Result, nominalBudgetTok int) []Result {
	if len(results) == 0 || nominalBudgetTok <= 0 {
		return nil
	}
	prag := classifyQueryPragmatics(query)
	facets := extractQueryFacets(query)
	multiFacet := len(facets) >= 2

	maxBudget := nominalBudgetTok
	kneeRatio := 0.22
	minKeep := 4

	switch {
	case prag.aggregation || prag.ordinalSequence || multiFacet:
		// Allow wider horizon across distinct episodes for 4..7-session counting/ordering/synthesis.
		maxBudget = int(float64(nominalBudgetTok) * 1.65)
		kneeRatio = 0.16
		minKeep = 10
	case prag.personalizedAdvice:
		maxBudget = nominalBudgetTok
		kneeRatio = 0.24
		minKeep = 6
	case prag.currentState:
		maxBudget = int(float64(nominalBudgetTok) * 1.15)
		kneeRatio = 0.22
		minKeep = 6
	}

	topScore := results[0].Score
	usedTok := 0
	var out []Result
	for i, r := range results {
		if i >= minKeep && topScore > 0 && r.Score < topScore*kneeRatio {
			break
		}
		cost := len(r.Text)/4 + 1
		if usedTok+cost > maxBudget {
			continue
		}
		usedTok += cost
		out = append(out, r)
	}
	return out
}

// resolveDeicticAnchors computes deterministic zero-LLM calendar hints for relative
// temporal words ("yesterday", "tomorrow", "last week", "last year", "two days ago",
// weekday references) appearing inside an episode stamped at epTime.
func resolveDeicticAnchors(epTime time.Time, text string) string {
	low := " " + strings.ToLower(text) + " "
	var hints []string
	add := func(h string) {
		for _, ex := range hints {
			if ex == h {
				return
			}
		}
		hints = append(hints, h)
	}

	if strings.Contains(low, " yesterday") || strings.Contains(low, " hier") {
		add("yesterday=" + epTime.AddDate(0, 0, -1).Format("2 January 2006"))
	}
	if strings.Contains(low, " tomorrow") || strings.Contains(low, " demain") {
		add("tomorrow=" + epTime.AddDate(0, 0, 1).Format("2 January 2006"))
	}
	if strings.Contains(low, " day before yesterday") || strings.Contains(low, " two days ago") || strings.Contains(low, " 2 days ago") {
		add("2_days_ago=" + epTime.AddDate(0, 0, -2).Format("2 January 2006"))
	}
	if strings.Contains(low, " three days ago") || strings.Contains(low, " 3 days ago") {
		add("3_days_ago=" + epTime.AddDate(0, 0, -3).Format("2 January 2006"))
	}
	if strings.Contains(low, " four days ago") || strings.Contains(low, " 4 days ago") {
		add("4_days_ago=" + epTime.AddDate(0, 0, -4).Format("2 January 2006"))
	}
	if strings.Contains(low, " last week") || strings.Contains(low, " a week ago") || strings.Contains(low, " semaine derniere") || strings.Contains(low, " semaine dernière") {
		add("last_week=week before " + epTime.Format("2 January 2006"))
	}
	if strings.Contains(low, " next week") || strings.Contains(low, " semaine prochaine") {
		add("next_week=week after " + epTime.Format("2 January 2006"))
	}
	if strings.Contains(low, " last month") || strings.Contains(low, " mois dernier") {
		prevM := epTime.AddDate(0, -1, 0)
		add("last_month=" + prevM.Format("January 2006"))
	}
	if strings.Contains(low, " next month") || strings.Contains(low, " mois prochain") {
		nextM := epTime.AddDate(0, 1, 0)
		add("next_month=" + nextM.Format("January 2006"))
	}
	if strings.Contains(low, " last year") || strings.Contains(low, " annee derniere") || strings.Contains(low, " année dernière") {
		add(fmt.Sprintf("last_year=%d", epTime.Year()-1))
	}
	if strings.Contains(low, " next year") {
		add(fmt.Sprintf("next_year=%d", epTime.Year()+1))
	}

	// Resolve explicit "last <Weekday>" / "on <Weekday>" within the preceding 7 days.
	weekdays := []struct {
		name string
		wd   time.Weekday
	}{
		{"monday", time.Monday}, {"tuesday", time.Tuesday}, {"wednesday", time.Wednesday},
		{"thursday", time.Thursday}, {"friday", time.Friday}, {"saturday", time.Saturday}, {"sunday", time.Sunday},
	}
	for _, w := range weekdays {
		if strings.Contains(low, "last "+w.name) {
			diff := (int(epTime.Weekday()) - int(w.wd) + 7) % 7
			if diff == 0 {
				diff = 7
			}
			add("last_" + w.name + "=" + epTime.AddDate(0, 0, -diff).Format("2 January 2006"))
		} else if strings.Contains(low, "next "+w.name) {
			diff := (int(w.wd) - int(epTime.Weekday()) + 7) % 7
			if diff == 0 {
				diff = 7
			}
			add("next_" + w.name + "=" + epTime.AddDate(0, 0, diff).Format("2 January 2006"))
		}
	}

	if len(hints) == 0 {
		return ""
	}
	return strings.Join(hints, "; ")
}

// FormatGroundedView (C12) formats chronologically ordered recalled units into
// structured, human-like episodic blocks with:
//  1. Seamless multi-part turn stitching (merging adjacent (seq, part) chunks).
//  2. Chronological episode progression headers ([Episode 1/M] .. [Episode M/M (Latest)]).
//  3. Deterministic calendar delta tags relative to refUnixNano (when > 0) and exact
//     deictic relative-date resolutions ("yesterday=2 July 2023") computed in microseconds
//     via pure Go time.Time arithmetic (zero LLM calls).
func FormatGroundedView(selected []Result, refUnixNano int64) (string, int) {
	if len(selected) == 0 {
		return "", 0
	}
	ordered := make([]Result, len(selected))
	copy(ordered, selected)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Time != ordered[j].Time && ordered[i].Time > 0 && ordered[j].Time > 0 {
			if ordered[i].Session != ordered[j].Session {
				return ordered[i].Time < ordered[j].Time
			}
		}
		if ordered[i].Session != ordered[j].Session {
			return ordered[i].Session < ordered[j].Session
		}
		if ordered[i].Seq != ordered[j].Seq {
			return ordered[i].Seq < ordered[j].Seq
		}
		return ordered[i].Part < ordered[j].Part
	})

	// Group into chronological episodes (same session & same timestamp / 30-min bucket).
	type epGroup struct {
		timeNano int64
		session  string
		items    []Result
	}
	var groups []epGroup
	for _, r := range ordered {
		ts := r.Time
		if ts == 0 {
			ts = parseLeadingTimestamp(r.Text)
		}
		if len(groups) > 0 {
			last := &groups[len(groups)-1]
			sameEp := last.session == r.Session && ((ts > 0 && last.timeNano == ts) || (ts == 0 && last.timeNano == 0 && r.Seq <= last.items[len(last.items)-1].Seq+3))
			if sameEp {
				last.items = append(last.items, r)
				continue
			}
		}
		groups = append(groups, epGroup{timeNano: ts, session: r.Session, items: []Result{r}})
	}

	var refDay time.Time
	hasRef := refUnixNano > 0
	if hasRef {
		rt := time.Unix(0, refUnixNano).UTC()
		refDay = time.Date(rt.Year(), rt.Month(), rt.Day(), 0, 0, 0, 0, time.UTC)
	}

	var sb strings.Builder
	for gi, g := range groups {
		if gi > 0 {
			sb.WriteString("\n\n")
		}
		var combined strings.Builder
		for ii, it := range g.items {
			if ii > 0 && it.Seq == g.items[ii-1].Seq && it.Part == g.items[ii-1].Part+1 {
				// Seamless continuation of multi-part turn: strip repeated "[date] role: " header.
				combined.WriteByte('\n')
				combined.WriteString(stripDocHeader(it.Text))
			} else {
				if ii > 0 {
					combined.WriteByte('\n')
				}
				combined.WriteString(it.Text)
			}
		}
		epBody := combined.String()

		// Build deterministic chronesthetic header when timestamp is available.
		if g.timeNano > 0 {
			et := time.Unix(0, g.timeNano).UTC()
			epDay := time.Date(et.Year(), et.Month(), et.Day(), 0, 0, 0, 0, time.UTC)
			latestTag := ""
			if len(groups) > 1 && gi == len(groups)-1 {
				latestTag = " (Most Recent Retrieved)"
			}
			fmt.Fprintf(&sb, "[Episode %d/%d%s | Date: %s", gi+1, len(groups), latestTag, et.Format("2006-01-02 (Mon), 2 January 2006"))
			if hasRef {
				daysAgo := int(math.Round(refDay.Sub(epDay).Hours() / 24.0))
				if daysAgo >= 0 {
					fmt.Fprintf(&sb, " | %d days before current date", daysAgo)
				}
			}
			if deictic := resolveDeicticAnchors(epDay, epBody); deictic != "" {
				fmt.Fprintf(&sb, " | Resolved relative dates: %s", deictic)
			}
			sb.WriteString("]\n")
		}
		sb.WriteString(epBody)
	}
	out := sb.String()
	return out, len(out)/4 + 1
}
