package modal

import (
	"context"
	"encoding/json"
	"fmt"
)

type DecideRequest struct {
	State     json.RawMessage
	Questions json.RawMessage
	Images    json.RawMessage
	BaseURL   string
}

const MaxDecisionImages = 4

type DecideResponse struct {
	Model        string
	Answers      json.RawMessage
	InputTokens  int
	OutputTokens int
}

type DecisionProvider interface {
	Decide(ctx context.Context, model, apiKey string, req DecideRequest) (*DecideResponse, error)
}

type ResolvedDecision struct {
	Provider    DecisionProvider
	RealModelID string
	APIKey      string
	BaseURL     string
}

func (r *Registry) RegisterDecision(providerSlug string, p DecisionProvider) {
	if r.decision == nil {
		r.decision = map[string]DecisionProvider{}
	}
	r.decision[providerSlug] = p
}

func (r *Registry) RegisterWorkersAIDecision(p DecisionProvider) {
	r.RegisterDecision(workersAI, p)
}

func (r *Registry) ResolveDecision(ctx context.Context, alias string) (*ResolvedDecision, error) {
	res, err := r.resolveCreds(ctx, alias)
	if err != nil {
		return nil, fmt.Errorf("model %q: %w", alias, err)
	}
	p, ok := implFor(r.decision, res.ProviderSlug, res.Compat)
	if native, has := r.decision[workersAI]; has && isWorkersAI(res.BaseURL) {
		p, ok = native, true
	}
	if !ok {
		return nil, ErrUnsupported("decisions", res.ProviderSlug)
	}
	return &ResolvedDecision{Provider: p, RealModelID: res.RealModelID, APIKey: res.APIKey, BaseURL: res.BaseURL}, nil
}
