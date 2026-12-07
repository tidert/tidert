package meta

import "testing"

func TestFairMerge_EveryBaseKeepsItsBestHit(t *testing.T) {
	own := []KnowledgeHit{{Text: "doc 1", Score: 0.7}, {Text: "doc 2", Score: 0.69}, {Text: "doc 3", Score: 0.68}, {Text: "doc 4", Score: 0.67}, {Text: "doc 5", Score: 0.66}}
	channel := []KnowledgeHit{{Text: "Moreau-7 repose 38 heures", Score: 0.52}}
	got := FairMerge([][]KnowledgeHit{own, channel}, 5)
	if len(got) != 5 {
		t.Fatalf("len = %d", len(got))
	}
	found := false
	for _, h := range got {
		if h.Text == "Moreau-7 repose 38 heures" {
			found = true
		}
	}
	if !found {
		t.Fatalf("a base whose best hit scores lower must still be heard: %+v", got)
	}
	if got[0].Text != "doc 1" {
		t.Fatalf("results stay ordered by score, got %+v", got)
	}
}

func TestFairMerge_NoDuplicatesAndTopKHolds(t *testing.T) {
	a := []KnowledgeHit{{Text: "x", Source: "s", Score: 0.9}, {Text: "y", Score: 0.8}}
	b := []KnowledgeHit{{Text: "x", Source: "s", Score: 0.9}}
	got := FairMerge([][]KnowledgeHit{a, b}, 3)
	if len(got) != 2 {
		t.Fatalf("duplicates must collapse, got %+v", got)
	}
	if FairMerge([][]KnowledgeHit{a}, 0) != nil {
		t.Fatal("topK 0 returns nothing")
	}
}
