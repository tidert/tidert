package index

import (
	"sort"
	"strings"
)

type SearchResult struct {
	Tool  *IndexedTool
	Score int
	Match string
}

func (i *ToolIndex) Search(query string, limit int) []SearchResult {
	if i == nil || query == "" {
		return nil
	}
	tokens := tokenizeWithCamel(query)
	if len(tokens) == 0 {
		return nil
	}

	scores := make(map[string]int, 32)
	bestMatch := make(map[string]string)
	add := func(fqn, matchedToken string, contribution int) {
		scores[fqn] += contribution
		if contribution > scores[fqn]/2 {
			bestMatch[fqn] = matchedToken
		}
	}

	for _, raw := range tokens {
		variants := i.synonyms.Expand(raw)
		seen := make(map[string]struct{}, len(variants))
		for _, v := range variants {
			if _, dup := seen[v]; dup {
				continue
			}
			seen[v] = struct{}{}
			if fqns, ok := i.keyword[v]; ok {
				for fqn := range fqns {
					add(fqn, v, i.scoreTool(v, raw, fqn))
				}
			}
			if v == raw {
				if fqns, ok := i.prefixes[v]; ok {
					for fqn := range fqns {
						add(fqn, v+"*", scorePrefix)
					}
				}
			}
		}
	}

	if i.Semantic != nil {
		if qVec, err := i.Semantic.EmbedQuery(query); err == nil && len(qVec) > 0 {
			semHits := i.Semantic.SearchVector(qVec, 0)
			for _, h := range semHits {
				if h.Score <= 0 {
					continue
				}
				contribution := int(h.Score * float32(scoreSemanticWeight))
				if contribution == 0 {
					continue
				}
				if _, hadKeyword := scores[h.FQN]; !hadKeyword {
					bestMatch[h.FQN] = "semantic"
				}
				scores[h.FQN] += contribution
			}
		}
	}

	if len(scores) == 0 {
		return nil
	}

	out := make([]SearchResult, 0, len(scores))
	for fqn, score := range scores {
		t := i.Tools[fqn]
		if t == nil {
			continue
		}
		out = append(out, SearchResult{Tool: t, Score: score, Match: bestMatch[fqn]})
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Score != out[b].Score {
			return out[a].Score > out[b].Score
		}
		return out[a].Tool.FQN < out[b].Tool.FQN
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

const scoreSemanticWeight = 10

const (
	scoreExactFQN    = 100
	scoreActionName  = 50
	scoreModuleName  = 20
	scoreAlias       = 25
	scoreTag         = 15
	scoreParam       = 8
	scoreDescription = 5
	scorePrefix      = 3
)

func (i *ToolIndex) scoreTool(v, original, fqn string) int {
	t := i.Tools[fqn]
	if t == nil {
		return 0
	}
	score := 0

	if v == strings.ToLower(fqn) {
		return scoreExactFQN
	}
	if v == strings.ToLower(t.Action) {
		score += scoreActionName
	}
	if v == strings.ToLower(t.Module) {
		score += scoreModuleName
	}
	for _, a := range t.Aliases {
		la := strings.ToLower(a)
		if v == la {
			score += scoreAlias
			break
		}
		for _, tok := range tokenizeWithCamel(a) {
			if v == tok {
				score += scoreAlias / 2
				break
			}
		}
	}
	for _, tag := range t.Tags {
		if v == strings.ToLower(tag) {
			score += scoreTag
			break
		}
		for _, tok := range tokenizeWithCamel(tag) {
			if v == tok {
				score += scoreTag / 2
				break
			}
		}
	}
	for _, tok := range tokenizeWithCamel(t.Description) {
		if v == tok {
			score += scoreDescription
			break
		}
	}
	for _, p := range t.Params {
		if v == strings.ToLower(p.Name) {
			score += scoreParam
			break
		}
	}

	if v != strings.ToLower(original) && score > 0 {
		score = (score * 80) / 100
	}

	return score
}
