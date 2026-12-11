package bifrost

import (
	"encoding/json"
	"strings"

	"github.com/maximhq/bifrost/core/providers/openai"
	schemas "github.com/maximhq/bifrost/core/schemas"
)

func carriesAnthropicMarkers(br *schemas.BifrostChatRequest) bool {
	if br == nil || !strings.Contains(strings.ToLower(br.Model), "claude") {
		return false
	}
	switch br.Provider {
	case schemas.OpenAI, schemas.VLLM, schemas.SGL:
	default:
		return false
	}
	if br.Params != nil {
		for i := range br.Params.Tools {
			if br.Params.Tools[i].CacheControl != nil {
				return true
			}
		}
	}
	for i := range br.Input {
		if c := br.Input[i].Content; c != nil {
			for j := range c.ContentBlocks {
				if c.ContentBlocks[j].CacheControl != nil {
					return true
				}
			}
		}
	}
	return false
}

func keepCacheMarkersOnWire(bc *schemas.BifrostContext, br *schemas.BifrostChatRequest) {
	if !carriesAnthropicMarkers(br) {
		return
	}
	wire := openai.ToOpenAIChatRequest(bc, br)
	if wire == nil {
		return
	}
	wire.Provider = schemas.OpenRouter
	body, err := json.Marshal(wire)
	if err != nil {
		return
	}
	var fields struct {
		Messages json.RawMessage `json:"messages"`
		Tools    json.RawMessage `json:"tools"`
	}
	if json.Unmarshal(body, &fields) != nil || len(fields.Messages) == 0 {
		return
	}
	params := schemas.ChatParameters{}
	if br.Params != nil {
		params = *br.Params
	}
	extra := make(map[string]any, len(params.ExtraParams)+2)
	for k, v := range params.ExtraParams {
		extra[k] = v
	}
	extra["messages"] = fields.Messages
	if len(fields.Tools) > 0 {
		extra["tools"] = fields.Tools
	}
	params.ExtraParams = extra
	br.Params = &params
	bc.SetValue(schemas.BifrostContextKeyPassthroughExtraParams, true)
}
