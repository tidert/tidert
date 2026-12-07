package routes

import "github.com/maximhq/bifrost/core/schemas"

// hasWireCacheMarkers reports whether the client put a cache_control marker
// on a message part or a tool.
func hasWireCacheMarkers(req openAIChatRequest) bool {
	for _, m := range req.Messages {
		if parts, ok := m.Content.([]any); ok {
			for _, p := range parts {
				if pm, ok := p.(map[string]any); ok && pm["cache_control"] != nil {
					return true
				}
			}
		}
	}
	for _, t := range req.Tools {
		if t["cache_control"] != nil {
			return true
		}
	}
	return false
}

// keepWireCacheMarkers sends the messages and tools as the client wrote
// them, markers included, to a provider that takes them: Bifrost's OpenAI
// encoder strips cache_control for every OpenAI-compatible provider but
// OpenRouter, and the extra params it merges last replace those fields.
func keepWireCacheMarkers(params *schemas.ChatParameters, req openAIChatRequest) *schemas.ChatParameters {
	if params == nil {
		params = &schemas.ChatParameters{}
	}
	if params.ExtraParams == nil {
		params.ExtraParams = make(map[string]any, 2)
	}
	params.ExtraParams["messages"] = req.Messages
	if len(req.Tools) > 0 {
		params.ExtraParams["tools"] = req.Tools
	}
	return params
}
