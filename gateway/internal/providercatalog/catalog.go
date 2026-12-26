package providercatalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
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
	Prices  string `json:"prices,omitempty"`
	Proven  *Proof `json:"proven,omitempty"`
}

type Proof struct {
	Date     string   `json:"date"`
	Model    string   `json:"model"`
	Features []string `json:"features"`
}

const (
	FeatureChat       = "chat"
	FeatureStream     = "stream"
	FeatureTools      = "tools"
	FeatureVision     = "vision"
	FeatureCacheRead  = "cache_read"
	FeatureCacheWrite = "cache_write"
)

var Features = []string{FeatureChat, FeatureStream, FeatureTools, FeatureVision, FeatureCacheRead, FeatureCacheWrite}

func (p Provider) Tested() bool {
	return p.Proven != nil && p.Proven.Has(FeatureChat) && p.Proven.Has(FeatureStream)
}

func (p *Proof) Has(f string) bool {
	if p == nil {
		return false
	}
	for _, x := range p.Features {
		if x == f {
			return true
		}
	}
	return false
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
	priceName = regexp.MustCompile(`^[a-z0-9_]+$`)
	param     = regexp.MustCompile(`\{[a-z_]+\}`)
)

func (p Provider) Params() []string {
	var out []string
	for _, m := range param.FindAllString(p.BaseURL, -1) {
		out = append(out, strings.Trim(m, "{}"))
	}
	return out
}

func (p Provider) Fill(values map[string]string) string {
	return param.ReplaceAllStringFunc(p.BaseURL, func(m string) string {
		return values[strings.Trim(m, "{}")]
	})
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
		filled := param.ReplaceAllString(p.BaseURL, "x")
		if strings.ContainsAny(filled, "{}") {
			return nil, fmt.Errorf("provider catalogue: %s has a bad placeholder in %q", p.Slug, p.BaseURL)
		}
		u, err := url.Parse(filled)
		if err == nil && param.MatchString(u.Host) {
			err = fmt.Errorf("placeholder in host")
		}
		if u2, _ := url.Parse(p.BaseURL); err == nil && (u2 == nil || u2.Host != u.Host) {
			err = fmt.Errorf("placeholder in host")
		}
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
		if p.Prices != "" && !priceName.MatchString(p.Prices) {
			return nil, fmt.Errorf("provider catalogue: %s has a bad prices name %q", p.Slug, p.Prices)
		}
		if p.Proven != nil {
			if _, err := time.Parse("2006-01-02", p.Proven.Date); err != nil || p.Proven.Model == "" {
				return nil, fmt.Errorf("provider catalogue: %s: a proof needs its date and the model it was made with", p.Slug)
			}
			for _, f := range p.Proven.Features {
				if !slices.Contains(Features, f) {
					return nil, fmt.Errorf("provider catalogue: %s: unknown feature %q", p.Slug, f)
				}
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

func Listed() []Provider {
	out := make([]Provider, 0, len(all))
	for _, p := range all {
		if p.Tested() {
			out = append(out, p)
		}
	}
	for _, p := range all {
		if !p.Tested() {
			out = append(out, p)
		}
	}
	return out
}

func Find(slug string) (Provider, bool) {
	p, ok := bySlug[slug]
	return p, ok
}

func ByHost(host string) (Provider, bool) {
	host = strings.ToLower(host)
	for _, p := range all {
		if u, err := url.Parse(p.BaseURL); err == nil && host != "" && strings.ToLower(u.Hostname()) == host {
			return p, true
		}
	}
	return Provider{}, false
}

func BaseURL(slug string) string {
	p := bySlug[slug]
	if len(p.Params()) > 0 {
		return ""
	}
	return p.BaseURL
}
