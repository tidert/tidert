package server

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/embeddings"
	ctxembed "github.com/fluxrt/fluxrt/runtime/internal/runtime/context/embeddings"
)

// kbEmbedder hands the daemon's embeddings client to the knowledge base
// ingestors (pkg/module.Embedder).
type kbEmbedder struct{ c *embeddings.Client }

func (b kbEmbedder) EmbedModel(ctx context.Context, model, role string, texts []string) ([][]float32, int, error) {
	vecs, dim, err := b.c.EmbedModel(ctx, model, role, texts)
	if err != nil {
		return nil, 0, err
	}
	out := make([][]float32, len(vecs))
	for i, v := range vecs {
		out[i] = []float32(ctxembed.Vector(v))
	}
	return out, dim, nil
}
