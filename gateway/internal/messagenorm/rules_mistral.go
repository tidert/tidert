package messagenorm

import "encoding/json"

// Mistral quirks:
//   - Tool call `arguments` MUST be a JSON-encoded STRING, not an
//     object. OpenAI accepts both; Mistral's deserialiser strictly
//     expects string. If we leave an object in, the upstream returns
//     "messages[N].tool_calls[K].function.arguments must be a string".
//   - Mistral rejects parallel_tool_calls; some older Codestral
//     versions reject `tool_choice` as object (only accept "auto"
//     or "none" string).
//   - `safe_prompt` is a Mistral-only param; we leave it through.
//   - Tool result content must be string.

func init() {
	registry.setProviderRules(ProviderMistral, []Rule{
		ruleMistralCoerceToolArgsToString,
		ruleMistralStripParallelToolCalls,
		ruleMistralNormaliseToolResultContent,
	})
}

// ruleMistralCoerceToolArgsToString re-serialises any tool_calls[].function.arguments
// that arrived as an object/map into a JSON string. Idempotent: if
// arguments is already a string, no-op.
//
// Allocation: one bytes.Buffer per affected tool_call (via
// json.Marshal). Recyclable in a future optimisation via sync.Pool
// if the metric shows this rule fires hot.
var ruleMistralCoerceToolArgsToString = Rule{
	Name: "mistral_coerce_tool_args_to_string",
	Applies: func(req *Request) bool {
		for i := range req.Messages {
			for _, tc := range req.Messages[i].ToolCalls {
				fn, ok := tc["function"].(map[string]any)
				if !ok {
					continue
				}
				args, present := fn["arguments"]
				if !present {
					continue
				}
				if _, isStr := args.(string); !isStr {
					return true
				}
			}
		}
		return false
	},
	Apply: func(req *Request) {
		for i := range req.Messages {
			for _, tc := range req.Messages[i].ToolCalls {
				fn, ok := tc["function"].(map[string]any)
				if !ok {
					continue
				}
				args, present := fn["arguments"]
				if !present {
					continue
				}
				if _, isStr := args.(string); isStr {
					continue
				}
				if b, err := json.Marshal(args); err == nil {
					fn["arguments"] = string(b)
				}
			}
		}
	},
}

// ruleMistralStripParallelToolCalls removes the param if present.
// Mistral has no notion of parallel tool calls and rejects the field.
var ruleMistralStripParallelToolCalls = Rule{
	Name: "mistral_strip_parallel_tool_calls",
	Applies: func(req *Request) bool {
		if req.Params == nil {
			return false
		}
		_, hasIt := req.Params["parallel_tool_calls"]
		return hasIt
	},
	Apply: func(req *Request) {
		delete(req.Params, "parallel_tool_calls")
	},
}

// ruleMistralNormaliseToolResultContent forces tool-result content to
// string. Mistral rejects object/array tool result content.
var ruleMistralNormaliseToolResultContent = Rule{
	Name: "mistral_normalise_tool_result_content",
	Applies: func(req *Request) bool {
		for i := range req.Messages {
			if req.Messages[i].Role != "tool" {
				continue
			}
			if _, ok := req.Messages[i].Content.(string); !ok {
				return true
			}
		}
		return false
	},
	Apply: func(req *Request) {
		for i := range req.Messages {
			if req.Messages[i].Role != "tool" {
				continue
			}
			if s, ok := req.Messages[i].Content.(string); ok {
				_ = s
				continue
			}
			// Coerce via JSON marshal — preserves the data as a
			// readable string the model can still interpret.
			if b, err := json.Marshal(req.Messages[i].Content); err == nil {
				req.Messages[i].Content = string(b)
			} else {
				req.Messages[i].Content = ""
			}
		}
	},
}
