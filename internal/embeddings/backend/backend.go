package backend

import "context"

type CrossEncoder interface {
	Rerank(ctx context.Context, query string, docs []string) ([]float32, error)
	Model() string
	Close() error
}

type Backend interface {
	Embed(ctx context.Context, inputs []string, normalize bool) ([][]float32, error)

	Model() string

	Dimension() int

	Close() error
}
