package tui

import (
	"sort"
	"strings"
)

func fuzzyScore(query, target string) (int, bool) {
	if query == "" {
		return 0, true
	}
	q := []rune(strings.ToLower(query))
	t := []rune(strings.ToLower(target))
	score, qi, prev := 0, 0, -2
	for ti := 0; ti < len(t) && qi < len(q); ti++ {
		if t[ti] != q[qi] {
			continue
		}
		if ti == prev+1 {
			score += 6
		} else {
			score++
		}
		if ti == 0 || isWordBoundary(t[ti-1]) {
			score += 4
		}
		prev = ti
		qi++
	}
	if qi < len(q) {
		return 0, false
	}
	score -= len(t) / 20
	return score, true
}

func isWordBoundary(r rune) bool {
	switch r {
	case ' ', '\t', '-', '_', '/', '\\', '.', ':', '@':
		return true
	}
	return false
}

func fuzzyFilter(query string, labels []string) []int {
	type hit struct {
		idx, score, ord int
	}
	var hits []hit
	for i, l := range labels {
		if s, ok := fuzzyScore(query, l); ok {
			hits = append(hits, hit{i, s, i})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool {
		if hits[a].score != hits[b].score {
			return hits[a].score > hits[b].score
		}
		return hits[a].ord < hits[b].ord
	})
	out := make([]int, len(hits))
	for i, h := range hits {
		out[i] = h.idx
	}
	return out
}
