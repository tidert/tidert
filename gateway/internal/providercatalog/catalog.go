package providercatalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

//go:embed providers.json
var raw []byte

type Provider struct {
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Group   string `json:"group"`
	Compat  string `json:"compat"`
	BaseURL string `json:"base_url"`
	EnvVar  string `json:"env_var"`
	KeysURL string `json:"keys_url"`
	DocsURL string `json:"docs_url"`
	Auth    string `json:"auth"`
}

var (
	all    []Provider
	bySlug map[string]Provider
)

func init() {
	ps, err := parse(raw)
	if err != nil {
		panic(err)
	}
	all = ps
	bySlug = make(map[string]Provider, len(ps))
	for _, p := range ps {
		bySlug[p.Slug] = p
	}
}

var (
	groups  = map[string]bool{"lab": true, "inference": true, "aggregator": true, "cloud": true, "local": true}
	compats = map[string]bool{"openai": true, "anthropic": true, "gemini": true, "openai_compat": true}
	auths   = map[string]bool{"api_key": true, "none": true}
)

func parse(b []byte) ([]Provider, error) {
	var ps []Provider
	if err := json.Unmarshal(b, &ps); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, p := range ps {
		switch {
		case p.Slug == "" || p.Name == "":
			return nil, fmt.Errorf("provider catalogue: an entry has no slug or name")
		case seen[p.Slug]:
			return nil, fmt.Errorf("provider catalogue: %s twice", p.Slug)
		case !groups[p.Group]:
			return nil, fmt.Errorf("provider catalogue: %s has an unknown group %q", p.Slug, p.Group)
		case !compats[p.Compat]:
			return nil, fmt.Errorf("provider catalogue: %s has an unknown compat %q", p.Slug, p.Compat)
		case !auths[p.Auth]:
			return nil, fmt.Errorf("provider catalogue: %s has an unknown auth %q", p.Slug, p.Auth)
		case (p.Auth == "none") != (p.Group == "local"):
			return nil, fmt.Errorf("provider catalogue: %s: only a local server needs no key", p.Slug)
		case p.Auth == "api_key" && p.EnvVar == "":
			return nil, fmt.Errorf("provider catalogue: %s needs an env_var", p.Slug)
		}
		u, err := url.Parse(p.BaseURL)
		if err != nil || u.Host == "" || strings.HasSuffix(p.BaseURL, "/") {
			return nil, fmt.Errorf("provider catalogue: %s has a bad base_url %q", p.Slug, p.BaseURL)
		}
		if p.Group != "local" && u.Scheme != "https" {
			return nil, fmt.Errorf("provider catalogue: %s must use https", p.Slug)
		}
		for _, l := range []string{p.KeysURL, p.DocsURL} {
			if l != "" && !strings.HasPrefix(l, "https://") {
				return nil, fmt.Errorf("provider catalogue: %s has a link that is not https: %q", p.Slug, l)
			}
		}
		seen[p.Slug] = true
	}
	return ps, nil
}

func All() []Provider {
	out := make([]Provider, len(all))
	copy(out, all)
	return out
}

func Find(slug string) (Provider, bool) {
	p, ok := bySlug[slug]
	return p, ok
}

func BaseURL(slug string) string {
	return bySlug[slug].BaseURL
}
