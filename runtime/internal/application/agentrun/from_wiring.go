package agentrun

import (
	"context"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"

	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
)

type AvailableActions interface {
	ForApp(appID, userID string) []policy.AvailableAction
}

// ConnectorResolver returns the connector tools usable by (userID, appID),
// already gated by the Connector Hub (associated∩connected). It is the single
// source of connector tools at runtime, resolved live per turn per user — never
// baked into the per-app context cache, which is keyed without the user and
// would otherwise leak one user's connectors to another and never refresh.
type ConnectorResolver interface {
	ForUserApp(ctx context.Context, appID, userID string) []policy.AvailableAction
}

type PromptContributors interface {
	Gather(scope domainmodule.PromptScope, authorizedModules []string) ([]domainmodule.PromptSection, map[string]string)
}

type KnowledgeGrants interface {
	HasKnowledge(ctx context.Context, userID, appID string) bool
}
