package messagenorm

// Adapter helpers convert between the chat.go-internal openAI shape
// (`openAIChatMessage`, defined in chat.go) and the messagenorm
// canonical types. We keep two separate types instead of sharing one
// across packages so messagenorm has zero outgoing imports — it stays
// a leaf package that can be tested in isolation.
//
// Conversion cost: ~20 ns per message (field copy, no allocation
// beyond the destination slice). At 30 messages that's ~600 ns total
// per request, well within budget.

// OpenAIMessageIn is the minimal shape adapter inputs must expose.
// chat.go's openAIChatMessage satisfies this via a thin wrapper in
// chat.go that copies field-for-field. We don't import openAIChatMessage
// directly to avoid the cycle.
type OpenAIMessageIn struct {
	Role       string
	Content    any
	Name       string
	ToolCallID string
	ToolCalls  []map[string]any
}

// ToInternal converts an external OpenAI message slice into the
// messagenorm internal form. Allocates one slice of len(src).
func ToInternal(src []OpenAIMessageIn) []Message {
	if len(src) == 0 {
		return nil
	}
	out := make([]Message, len(src))
	for i := range src {
		out[i] = Message{
			Role:       src[i].Role,
			Content:    src[i].Content,
			Name:       src[i].Name,
			ToolCallID: src[i].ToolCallID,
			ToolCalls:  src[i].ToolCalls,
		}
	}
	return out
}

// FromInternal copies the normalised messagenorm slice back into
// caller-owned OpenAI shape. Allocates one slice of len(src).
func FromInternal(src []Message) []OpenAIMessageIn {
	if len(src) == 0 {
		return nil
	}
	out := make([]OpenAIMessageIn, len(src))
	for i := range src {
		out[i] = OpenAIMessageIn{
			Role:       src[i].Role,
			Content:    src[i].Content,
			Name:       src[i].Name,
			ToolCallID: src[i].ToolCallID,
			ToolCalls:  src[i].ToolCalls,
		}
	}
	return out
}
