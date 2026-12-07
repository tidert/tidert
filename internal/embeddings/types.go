package embeddings

import "time"

type EmbedRequest struct {
	Inputs []string `json:"inputs"`

	Model string `json:"model,omitempty"`

	Role string `json:"role,omitempty"`

	Normalize bool `json:"normalize"`

	Timeout time.Duration `json:"timeout,omitempty"`
}

const (
	RoleQuery    = "query"
	RoleDocument = "document"
)

type EmbedResponse struct {
	Vectors [][]float32 `json:"vectors"`

	Model string `json:"model"`

	Dimension int `json:"dimension"`

	ElapsedMs int64 `json:"elapsed_ms"`
}

type RerankRequest struct {
	Model     string        `json:"model,omitempty"`
	Query     string        `json:"query"`
	Documents []string      `json:"documents"`
	Timeout   time.Duration `json:"timeout,omitempty"`
}

type RerankResponse struct {
	Scores []float32 `json:"scores"`
	Model  string    `json:"model"`
}

type InfoRequest struct{}

type InfoResponse struct {
	Model     string `json:"model"`
	Dimension int    `json:"dimension"`

	ReadyAt int64 `json:"ready_at"`
}

const EmbeddingDim = 384

const MaxBatchSize = 256

const DefaultModel = "paraphrase-multilingual-MiniLM-L12-v2"
