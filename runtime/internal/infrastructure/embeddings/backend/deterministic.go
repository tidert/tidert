package backend

import (
	"context"
	"hash/fnv"
	"math"
	"strings"

	"github.com/tidert/tidert/runtime/internal/infrastructure/embeddings/models"
)

type Deterministic struct {
	dim  int
	name string
}

func NewDeterministic(dim int) *Deterministic {
	if dim <= 0 {
		dim = 384
	}
	return &Deterministic{dim: dim, name: "deterministic-hash-v1"}
}

func NewDeterministicFor(spec models.Spec) *Deterministic {
	dim := spec.Dim
	if dim <= 0 {
		dim = 384
	}
	name := spec.ID
	if name == "" {
		name = "deterministic-hash-v1"
	}
	return &Deterministic{dim: dim, name: name}
}

func (d *Deterministic) Model() string  { return d.name }
func (d *Deterministic) Dimension() int { return d.dim }
func (d *Deterministic) Close() error   { return nil }

func (d *Deterministic) Embed(_ context.Context, inputs []string, l2norm bool) ([][]float32, error) {
	out := make([][]float32, len(inputs))
	for i, text := range inputs {
		vec := make([]float32, d.dim)
		text = strings.ToLower(strings.TrimSpace(text))
		for _, tok := range strings.Fields(text) {
			for j := 0; j < 4; j++ {
				h := fnv.New32a()
				h.Write([]byte(tok))
				h.Write([]byte{byte(j)})
				slot := int(h.Sum32()) % d.dim
				if slot < 0 {
					slot += d.dim
				}

				sh := fnv.New32a()
				sh.Write([]byte(tok))
				sh.Write([]byte{byte(j ^ 0x80)})
				if sh.Sum32()%2 == 0 {
					vec[slot] += 1
				} else {
					vec[slot] -= 1
				}
			}
		}
		if l2norm {
			normalize(vec)
		}
		out[i] = vec
	}
	return out, nil
}

type deterministicCrossEncoder struct{ name string }

func NewDeterministicCrossEncoder(spec models.Spec) CrossEncoder {
	name := spec.ID
	if name == "" {
		name = "deterministic-rerank"
	}
	return &deterministicCrossEncoder{name: name}
}

func (d *deterministicCrossEncoder) Model() string { return d.name }
func (d *deterministicCrossEncoder) Close() error  { return nil }
func (d *deterministicCrossEncoder) Rerank(_ context.Context, _ string, docs []string) ([]float32, error) {
	out := make([]float32, len(docs))
	for i := range docs {
		out[i] = float32(len(docs) - i)
	}
	return out, nil
}

func normalize(v []float32) {
	var sumSq float64
	for _, x := range v {
		sumSq += float64(x) * float64(x)
	}
	if sumSq == 0 {
		return
	}
	norm := float32(math.Sqrt(sumSq))
	for i := range v {
		v[i] /= norm
	}
}
