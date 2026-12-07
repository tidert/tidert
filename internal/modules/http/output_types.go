package http

// Named result shapes used only so module.SchemaFromType can reflect a real
// tool.Spec.Output - handlers keep building their map[string]any Data
// exactly as before (zero behaviour change), these mirror the real keys.

type requestOutput struct {
	Status      int               `json:"status"`
	OK          bool              `json:"ok"`
	Body        string            `json:"body"`
	ContentType string            `json:"content_type"`
	Headers     map[string]string `json:"headers"`
	URL         string            `json:"url"`
	JSON        any               `json:"json,omitempty"`
}

type downloadOutput struct {
	Path        string `json:"path"`
	PathAbs     string `json:"path_abs"`
	SavedTo     string `json:"saved_to"`
	Bytes       int64  `json:"bytes"`
	Status      int    `json:"status"`
	OK          bool   `json:"ok"`
	ContentType string `json:"content_type"`
	URL         string `json:"url"`
	Note        string `json:"note"`
}

type uploadOutput struct {
	Status int    `json:"status"`
	OK     bool   `json:"ok"`
	Body   string `json:"body"`
}
