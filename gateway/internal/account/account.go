package account

import (
	"context"
	"fmt"
	"os"

	"github.com/maximhq/bifrost/core/schemas"
)

type StaticAccount struct {
	providers map[schemas.ModelProvider]providerEntry
}

type providerEntry struct {
	config *schemas.ProviderConfig
	keys   []schemas.Key
}

func New() *StaticAccount {
	return &StaticAccount{
		providers: make(map[schemas.ModelProvider]providerEntry),
	}
}

func (a *StaticAccount) AddFromEnv(provider schemas.ModelProvider, envVar string, models []string) error {
	apiKey := os.Getenv(envVar)
	if apiKey == "" {
		return fmt.Errorf("env var %s not set for provider %s", envVar, provider)
	}
	a.providers[provider] = providerEntry{
		config: &schemas.ProviderConfig{},
		keys: []schemas.Key{{
			ID:     fmt.Sprintf("%s-default", provider),
			Value:  schemas.SecretVar{Val: apiKey},
			Models: schemas.WhiteList(models),
			Weight: 1.0,
		}},
	}
	return nil
}

func (a *StaticAccount) GetConfiguredProviders() ([]schemas.ModelProvider, error) {
	out := make([]schemas.ModelProvider, 0, len(a.providers))
	for k := range a.providers {
		out = append(out, k)
	}
	return out, nil
}

func (a *StaticAccount) GetKeysForProvider(ctx context.Context, providerKey schemas.ModelProvider) ([]schemas.Key, error) {
	e, ok := a.providers[providerKey]
	if !ok {
		return nil, fmt.Errorf("provider not configured: %s", providerKey)
	}
	return e.keys, nil
}

func (a *StaticAccount) GetConfigForProvider(providerKey schemas.ModelProvider) (*schemas.ProviderConfig, error) {
	e, ok := a.providers[providerKey]
	if !ok {
		return nil, fmt.Errorf("provider not configured: %s", providerKey)
	}
	return e.config, nil
}
