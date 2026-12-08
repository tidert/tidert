package agentrun

type RunSnapshot struct {
	RunID         string `json:"run_id"`
	AgentID       string `json:"agent_id"`
	RootSession   string `json:"root_session"`
	ParentRunID   string `json:"parent_run_id,omitempty"`
	Status        string `json:"status"`
	Depth         int    `json:"depth"`
	StartedAtUnix int64  `json:"started_at"`
	DurationMs    int64  `json:"duration_ms"`
	ToolCalls     int64  `json:"tool_calls"`
	LLMCalls      int64  `json:"llm_calls"`
	TokensIn      int64  `json:"tokens_in"`
	TokensOut     int64  `json:"tokens_out"`
	Children      int64  `json:"children"`
	Content       string `json:"content,omitempty"`
	Error         string `json:"error,omitempty"`
}
