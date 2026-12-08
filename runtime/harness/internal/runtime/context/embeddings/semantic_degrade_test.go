package embeddings_test

import (
	"errors"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/index"
)

type downSemantic struct{}

func (downSemantic) SearchVector(_ []float32, _ int) []index.SemanticHit { return nil }
func (downSemantic) EmbedQuery(_ string) ([]float32, error) {
	return nil, errors.New("embeddings worker unavailable")
}

func TestSemanticSearch_WorkerDown_FallsBackToKeyword(t *testing.T) {
	idx := buildIndex(t)
	idx.Semantic = downSemantic{}

	hits := idx.Search("read", 5)
	if len(hits) == 0 {
		t.Fatal("expected keyword hits when the semantic side is down")
	}
	if hits[0].Tool.FQN != "filesystem.read" {
		t.Errorf("keyword fallback top = %s, want filesystem.read", hits[0].Tool.FQN)
	}
}

func TestSemanticSearch_WorkerDown_NoQueryStillKeyword(t *testing.T) {
	idx := buildIndex(t)
	idx.Semantic = downSemantic{}

	hits := idx.Search("fetch URL", 5)
	if len(hits) == 0 {
		t.Fatal("expected keyword hits for 'fetch URL' with semantic down")
	}
	found := false
	for _, h := range hits {
		if h.Tool.FQN == "http.get" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected http.get among keyword hits, got %v", hits)
	}
}
