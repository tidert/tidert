package runtime

import (
	"context"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	pkgmodule "github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type approvalCardKey struct{}

func (e *Engine) serverApprovalCard(ctx context.Context, sessionID, appID, userID, agentID, toolName, callID, module string, args map[string]any) (context.Context, *ToolOutcome) {
	if !strings.HasPrefix(module, "mcp_") || e.Dispatcher == nil {
		return ctx, nil
	}
	out := e.Dispatcher.Dispatch(pkgmodule.WithApprovalCard(ctx), ToolInvocation{
		CallID: callID, Name: toolName, Args: args, AppID: appID, AgentID: agentID,
		UserID: userID, SessionID: sessionID, UserJWT: llm.UserJWTFromContext(ctx),
	})
	text, _ := out.Metadata["text"].(string)
	switch out.Metadata["approval_card"] {
	case "card":
		return context.WithValue(ctx, approvalCardKey{}, text), nil
	case "refused":
		return ctx, &ToolOutcome{Status: "errored", Error: text}
	}
	return ctx, nil
}

func approvalCardFrom(ctx context.Context) string {
	card, _ := ctx.Value(approvalCardKey{}).(string)
	return card
}
