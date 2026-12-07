package meta

import "sort"

func FairMerge(groups [][]KnowledgeHit, topK int) []KnowledgeHit {
	if topK <= 0 {
		return nil
	}
	for _, g := range groups {
		sort.SliceStable(g, func(i, j int) bool { return g[i].Score > g[j].Score })
	}
	var bests []KnowledgeHit
	for _, g := range groups {
		if len(g) > 0 {
			bests = append(bests, g[0])
		}
	}
	sort.SliceStable(bests, func(i, j int) bool { return bests[i].Score > bests[j].Score })
	if len(bests) > topK {
		bests = bests[:topK]
	}
	type key struct{ text, source string }
	seen := map[key]bool{}
	out := make([]KnowledgeHit, 0, topK)
	for _, h := range bests {
		k := key{h.Text, h.Source}
		if !seen[k] {
			seen[k] = true
			out = append(out, h)
		}
	}
	var rest []KnowledgeHit
	for _, g := range groups {
		for i := 1; i < len(g); i++ {
			rest = append(rest, g[i])
		}
	}
	sort.SliceStable(rest, func(i, j int) bool { return rest[i].Score > rest[j].Score })
	for _, h := range rest {
		if len(out) >= topK {
			break
		}
		k := key{h.Text, h.Source}
		if !seen[k] {
			seen[k] = true
			out = append(out, h)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}
