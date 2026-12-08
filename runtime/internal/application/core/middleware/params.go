package middleware

type Param struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Enum     []string `json:"enum,omitempty"`
	Required bool     `json:"required,omitempty"`
}

var AppParams = map[string][]Param{
	"mask_secrets": {
		{Name: "replacement", Type: "string"},
		{Name: "patterns", Type: "string_list"},
	},
	"prompt_inject": {
		{Name: "system", Type: "string", Required: true},
		{Name: "position", Type: "string", Enum: []string{"append", "prepend"}},
	},
	"content_filter": {
		{Name: "rejection_message", Type: "string"},
		{Name: "block_patterns", Type: "string_list"},
	},
	"rag_inject": {
		{Name: "max_chunks", Type: "integer"},
		{Name: "max_chars", Type: "integer"},
		{Name: "position", Type: "string", Enum: []string{"append", "prepend"}},
	},
	"response_filter": {
		{Name: "max_length", Type: "integer"},
		{Name: "mask_secrets", Type: "boolean"},
	},
}

func AppNames() []string {
	out := make([]string, 0, len(AppParams))
	for n := range AppParams {
		out = append(out, n)
	}
	return out
}

var ToolCallNames = []string{
	"retry",
	"timeout",
	"circuit_breaker",
	"audit",
	"dedup",
	"semantic_cache",
	"auto_heal",
	"cross_context",
	"budget",
}
