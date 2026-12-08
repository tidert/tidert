package runtime

import (
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

const emptyReplyNudge = "Your last reply was empty: you only thought about the answer, so the user saw nothing. Write your answer now as your reply. If you deliberately have nothing to say, reply with an empty message again."

func replyOnlyInReasoning(resp *llm.ChatResponse) bool {
	return resp != nil && len(resp.ToolCalls) == 0 &&
		strings.TrimSpace(resp.Content) == "" && strings.TrimSpace(resp.ReasoningContent) != ""
}
