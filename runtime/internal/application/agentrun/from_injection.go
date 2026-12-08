package agentrun

type FocusRequest struct {
	Required  []string `json:"required,omitempty"`
	Preferred []string `json:"preferred,omitempty"`
	Skills    []string `json:"skills,omitempty"`
}
