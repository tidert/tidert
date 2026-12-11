package mcp

import (
	"context"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/infrastructure/mcphub"
)

func featuredToCatalogEntry(e mcphub.FeaturedEntry) catalogEntry {
	return catalogEntry{
		DisplayName:              e.DisplayName,
		Description:              e.Description,
		Transport:                e.Transport,
		Command:                  e.Command,
		Args:                     e.Args,
		Runtime:                  e.Runtime,
		Package:                  e.Package,
		EnvMapping:               e.EnvMapping,
		DefaultEnv:               e.DefaultEnv,
		OAuthProvider:            e.OAuthProvider,
		OAuthEnvTokenVar:         e.OAuthEnvTokenVar,
		OAuthScopes:              e.OAuthScopes,
		OAuthStyle:               e.OAuthStyle,
		OAuthKeyfileEnv:          e.OAuthKeyfileEnv,
		OAuthCredentialsEnv:      e.OAuthCredentialsEnv,
		OAuthCredentialsFilename: e.OAuthCredentialsFilename,
		SmitherySlug:             e.SmitherySlug,
		BinaryName:               e.BinaryName,
		Timeout:                  e.Timeout,
	}
}

func HubCatalogInfo(e mcphub.FeaturedEntry) CatalogInfo {
	info := catalogInfoOf(e.ServerID, featuredToCatalogEntry(e))
	info.Source = "hub"
	info.Verified = e.Verified()
	info.Hosted = e.Hosted()
	info.Icon = e.Icon
	info.Category = e.Category
	return info
}

func HubRequirements(e mcphub.FeaturedEntry) ServerRequirements {
	entry := featuredToCatalogEntry(e)
	req := requirementsFromCatalog(e.ServerID, entry)
	req.Source = "hub"
	for i := range req.Credentials {
		if d := e.KeyDescriptions[req.Credentials[i].Key]; d != "" {
			req.Credentials[i].Description = d
		}
	}
	return req
}

func ResolveInstallHub(ctx context.Context, e mcphub.FeaturedEntry, credentials map[string]string) (Resolution, bool) {
	if e.ServerID == "" {
		return Resolution{}, false
	}

	if e.Hosted() {
		return Resolution{
			ServerID: e.ServerID, DisplayName: firstNonEmpty(e.DisplayName, e.ServerID), Source: "hub",
			Transport: "streamable_http", URL: *e.HostedURL,
			Secrets: e.TideRTProvided, AuthType: "hosted",
		}, true
	}
	entry := featuredToCatalogEntry(e)
	extra := make(map[string]any, len(credentials))
	for k, v := range credentials {
		extra[k] = v
	}
	spec := resolveFromCatalog(entry, schema.MCPServerConfig{Extra: extra}, false)

	secretVars := map[string]bool{}
	for _, envVar := range entry.EnvMapping {
		if envVar != argAppend {
			secretVars[envVar] = true
		}
	}
	env := map[string]string{}
	secrets := map[string]string{}
	for k, v := range spec.Env {
		if secretVars[k] {
			secrets[k] = v
		} else {
			env[k] = v
		}
	}
	authType := ""
	switch {
	case e.OAuthProvider != "":
		authType = "oauth2"
	case len(secrets) > 0:
		authType = "token"
	}
	return Resolution{
		ServerID: e.ServerID, DisplayName: firstNonEmpty(e.DisplayName, e.ServerID), Source: "hub",
		Transport: normTransport(spec.Transport), Command: spec.Command, Args: spec.Args, URL: spec.URL,
		Env: env, Secrets: secrets, AuthType: authType, Package: e.Package,
	}, true
}
