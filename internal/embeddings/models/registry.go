package models

import "strings"

type Pooling string

const (
	PoolingMean Pooling = "mean"

	PoolingCLS Pooling = "cls"
)

type Tokenizer string

const (
	Unigram Tokenizer = "unigram"

	WordPiece Tokenizer = "wordpiece"
)

type Spec struct {
	ID string

	Dim int

	Pooling Pooling

	Tokenizer Tokenizer

	QueryPrefix string
	DocPrefix   string

	Repo string

	ModelSubpath string

	TokenizerSubpath string

	ExtraFiles []string
}

const Default = "paraphrase-multilingual-MiniLM-L12-v2"

var catalogue = map[string]Spec{
	"paraphrase-multilingual-MiniLM-L12-v2": {
		ID:        "paraphrase-multilingual-MiniLM-L12-v2",
		Dim:       384,
		Pooling:   PoolingMean,
		Tokenizer: Unigram,
		Repo:      "sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2",
	},
	"bge-m3": {
		ID:         "bge-m3",
		Dim:        1024,
		Pooling:    PoolingCLS,
		Tokenizer:  Unigram,
		Repo:       "Xenova/bge-m3",
		ExtraFiles: []string{"model.onnx_data"},
	},
	"paraphrase-multilingual-mpnet-base-v2": {
		ID:        "paraphrase-multilingual-mpnet-base-v2",
		Dim:       768,
		Pooling:   PoolingMean,
		Tokenizer: Unigram,
		Repo:      "Xenova/paraphrase-multilingual-mpnet-base-v2",
	},
	"bge-small-en-v1.5": {
		ID:        "bge-small-en-v1.5",
		Dim:       384,
		Pooling:   PoolingCLS,
		Tokenizer: WordPiece,
		Repo:      "Xenova/bge-small-en-v1.5",
	},
	"nomic-embed-text-v1.5": {
		ID:          "nomic-embed-text-v1.5",
		Dim:         768,
		Pooling:     PoolingMean,
		Tokenizer:   WordPiece,
		QueryPrefix: "search_query: ",
		DocPrefix:   "search_document: ",
		Repo:        "nomic-ai/nomic-embed-text-v1.5",
	},
	"jina-embeddings-v2-base-code": {
		ID:        "jina-embeddings-v2-base-code",
		Dim:       768,
		Pooling:   PoolingMean,
		Tokenizer: WordPiece,
		Repo:      "Xenova/jina-embeddings-v2-base-code",
	},
}

var rerankers = map[string]Spec{
	"bge-reranker-base": {
		ID:        "bge-reranker-base",
		Pooling:   PoolingCLS,
		Tokenizer: Unigram,
		Repo:      "Xenova/bge-reranker-base",
	},
}

var rerankerShortcuts = map[string]string{
	"bge-reranker":      "bge-reranker-base",
	"bge-reranker-base": "bge-reranker-base",
}

const DefaultReranker = "bge-reranker-base"

func ResolveReranker(id string) (Spec, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = DefaultReranker
	}
	if canon, ok := rerankerShortcuts[strings.ToLower(id)]; ok {
		id = canon
	}
	s, ok := rerankers[id]
	return s, ok
}

var shortcuts = map[string]string{
	"minilm-l12": "paraphrase-multilingual-MiniLM-L12-v2",
	"minilm":     "paraphrase-multilingual-MiniLM-L12-v2",
	"bge-m3":     "bge-m3",
	"mpnet":      "paraphrase-multilingual-mpnet-base-v2",
	"bge-small":  "bge-small-en-v1.5",
	"nomic-v1.5": "nomic-embed-text-v1.5",
	"nomic":      "nomic-embed-text-v1.5",
	"jina-code":  "jina-embeddings-v2-base-code",
	"code":       "jina-embeddings-v2-base-code",
}

func Resolve(id string) (Spec, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		s := catalogue[Default]
		return s, true
	}
	if canon, ok := shortcuts[strings.ToLower(id)]; ok {
		id = canon
	}
	s, ok := catalogue[id]
	return s, ok
}

func (s Spec) modelSubpath(modelFile string) string {
	if s.ModelSubpath != "" {
		return s.ModelSubpath
	}
	return "onnx/" + modelFile
}

func (s Spec) tokenizerSubpath() string {
	if s.TokenizerSubpath != "" {
		return s.TokenizerSubpath
	}
	return "tokenizer.json"
}

func (s Spec) URL(subpath string) string {
	return "https://huggingface.co/" + s.Repo + "/resolve/main/" + subpath
}

func (s Spec) ModelURL(modelFile string) string { return s.URL(s.modelSubpath(modelFile)) }

func (s Spec) TokenizerURL() string { return s.URL(s.tokenizerSubpath()) }

func (s Spec) ExtraURL(name string) string {
	dir := s.modelSubpath("model.onnx")
	if i := strings.LastIndex(dir, "/"); i >= 0 {
		dir = dir[:i+1]
	} else {
		dir = ""
	}
	return s.URL(dir + name)
}
