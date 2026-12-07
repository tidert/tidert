package pricecatalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/fluxrt/fluxrt/gateway/internal/background"
	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/metrics"
	"github.com/fluxrt/fluxrt/gateway/internal/models"
	"github.com/fluxrt/fluxrt/gateway/internal/safego"
)

type Source struct {
	Name   string `json:"name"`
	Format string `json:"format"`
	URL    string `json:"url"`
}

var DefaultSources = []Source{
	{Name: "litellm", Format: FormatLiteLLM, URL: "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"},
	{Name: "openrouter", Format: FormatOpenRouter, URL: "https://openrouter.ai/api/v1/models"},
}

func ParseSources(v string) ([]Source, error) {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "", "off", "none", "0", "false":
		return nil, nil
	case "on", "public", "1", "true":
		return DefaultSources, nil
	}
	var out []Source
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, rest, ok := strings.Cut(part, "=")
		if !ok {
			found := false
			for _, d := range DefaultSources {
				if d.Name == part {
					out = append(out, d)
					found = true
				}
			}
			if !found {
				return nil, fmt.Errorf("price catalog %q: use on, litellm, openrouter, or name=format:url", part)
			}
			continue
		}
		format, url, ok := strings.Cut(rest, ":")
		if !ok || (format != FormatLiteLLM && format != FormatOpenRouter) || !strings.HasPrefix(url, "http") {
			return nil, fmt.Errorf("price catalog %q: use name=litellm:https://... or name=openrouter:https://...", part)
		}
		out = append(out, Source{Name: strings.TrimSpace(name), Format: format, URL: url})
	}
	return out, nil
}

type SourceStatus struct {
	Source
	OK        bool      `json:"ok"`
	Error     string    `json:"error,omitempty"`
	Models    int       `json:"models"`
	FetchedAt time.Time `json:"fetched_at"`
}

type Report struct {
	CheckedAt    time.Time      `json:"checked_at"`
	DriftPercent float64        `json:"drift_percent"`
	Sources      []SourceStatus `json:"sources"`
	Counts       map[string]int `json:"counts"`
	Models       []ModelCheck   `json:"models"`
}

type Checker struct {
	DB           *db.Pool
	Sources      []Source
	DriftPercent float64
	CacheFor     time.Duration
	Client       *http.Client

	mu        sync.Mutex
	catalogs  []Catalog
	statuses  []SourceStatus
	fetchedAt time.Time

	lastMu sync.Mutex
	last   *Report
}

const maxCatalogBytes = 64 << 20

func (c *Checker) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Checker) fetch(ctx context.Context, s Source) (map[string]Price, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCatalogBytes {
		return nil, errors.New("catalog larger than 64 MB")
	}
	return Parse(s.Format, s.Name, data)
}

func (c *Checker) Catalogs(ctx context.Context, refresh bool) ([]Catalog, []SourceStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cacheFor := c.CacheFor
	if cacheFor <= 0 {
		cacheFor = time.Hour
	}
	if !refresh && c.catalogs != nil && time.Since(c.fetchedAt) < cacheFor {
		return c.catalogs, c.statuses
	}
	cats := make([]Catalog, 0, len(c.Sources))
	statuses := make([]SourceStatus, 0, len(c.Sources))
	for _, s := range c.Sources {
		st := SourceStatus{Source: s, FetchedAt: time.Now().UTC()}
		entries, err := c.fetch(ctx, s)
		if err != nil {
			st.Error = err.Error()
			for _, old := range c.catalogs {
				if old.Name == s.Name {
					cats = append(cats, old)
					st.Models = len(old.Entries)
					st.Error += " (using the copy from the last check)"
				}
			}
		} else {
			st.OK = true
			st.Models = len(entries)
			cats = append(cats, Catalog{Name: s.Name, Format: s.Format, Entries: entries})
		}
		statuses = append(statuses, st)
	}
	c.catalogs, c.statuses, c.fetchedAt = cats, statuses, time.Now()
	return cats, statuses
}

func (c *Checker) models(ctx context.Context, aliases []string) ([]Model, error) {
	rows, err := c.DB.Query(ctx, `
		SELECT m.alias, m.provider_slug, m.real_model_id, COALESCE(m.kind, 'chat'),
		       COALESCE(p.base_url, ''), COALESCE(p.compat, ''), COALESCE(m.pricing_source, 'auto'),
		       COALESCE(m.cost_per_1k_input_tokens, 0)::float8, COALESCE(m.cost_per_1k_output_tokens, 0)::float8,
		       COALESCE(m.cost_per_1k_cache_read_tokens, 0)::float8, COALESCE(m.cost_per_1k_cache_write_tokens, 0)::float8,
		       COALESCE(m.cost_per_web_search, 0)::float8, CAST(COALESCE(m.price_tiers, '[]'::jsonb) AS TEXT),
		       COALESCE(m.max_context_tokens, 0)
		FROM gateway_models m
		LEFT JOIN gateway_providers p ON p.slug = m.provider_slug
		WHERE m.archived_at IS NULL
		ORDER BY m.alias
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	want := map[string]bool{}
	for _, a := range aliases {
		want[a] = true
	}
	var out []Model
	for rows.Next() {
		var m Model
		var tiers string
		if err := rows.Scan(&m.Alias, &m.ProviderSlug, &m.RealModelID, &m.Kind, &m.BaseURL, &m.Compat, &m.PricingSource,
			&m.Input, &m.Output, &m.CacheRead, &m.CacheWrite, &m.WebSearch, &tiers, &m.MaxContext); err != nil {
			return nil, err
		}
		if len(want) > 0 && !want[m.Alias] {
			continue
		}
		_ = json.Unmarshal([]byte(tiers), &m.Tiers)
		if m.Tiers == nil {
			m.Tiers = []models.PriceTier{}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func checkable(kind string) bool {
	return kind == "" || kind == "chat" || kind == "embedding"
}

func (c *Checker) Check(ctx context.Context, refresh bool) (Report, error) {
	cats, statuses := c.Catalogs(ctx, refresh)
	ms, err := c.models(ctx, nil)
	if err != nil {
		return Report{}, err
	}
	r := Report{CheckedAt: time.Now().UTC(), DriftPercent: c.drift(), Sources: statuses, Counts: map[string]int{}, Models: []ModelCheck{}}
	for _, m := range ms {
		if !checkable(m.Kind) {
			continue
		}
		mc := Check(m, cats, c.drift())
		r.Counts[mc.Status]++
		r.Models = append(r.Models, mc)
	}
	c.lastMu.Lock()
	c.last = &r
	c.lastMu.Unlock()
	for _, s := range []string{StatusOK, StatusMissingPrice, StatusDiffers, StatusIncomplete, StatusNotFound} {
		metrics.PriceCheckModels.WithLabelValues(s).Set(float64(r.Counts[s]))
	}
	return r, nil
}

func (c *Checker) drift() float64 {
	if c.DriftPercent <= 0 {
		return 5
	}
	return c.DriftPercent
}

func (c *Checker) Last() *Report {
	c.lastMu.Lock()
	defer c.lastMu.Unlock()
	return c.last
}

type Imported struct {
	Alias string `json:"alias"`
	Price Price  `json:"price"`
}

type Skipped struct {
	Alias  string `json:"alias"`
	Reason string `json:"reason"`
}

func (c *Checker) Import(ctx context.Context, aliases []string) ([]Imported, []Skipped, error) {
	if len(aliases) == 0 {
		return nil, nil, errors.New("no model to import")
	}
	cats, _ := c.Catalogs(ctx, false)
	ms, err := c.models(ctx, aliases)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	var done []Imported
	var skipped []Skipped
	for _, m := range ms {
		seen[m.Alias] = true
		if !checkable(m.Kind) {
			skipped = append(skipped, Skipped{m.Alias, "not priced per token"})
			continue
		}
		p, ok := Lookup(m, cats)
		if !ok {
			skipped = append(skipped, Skipped{m.Alias, "not in the price catalogs"})
			continue
		}
		tiers := p.Tiers
		if tiers == nil {
			tiers = []models.PriceTier{}
		}
		tiersJSON, _ := json.Marshal(tiers)
		maxContext := m.MaxContext
		if maxContext == 0 {
			maxContext = p.MaxContext
		}
		if _, err := c.DB.Exec(ctx, `
			UPDATE gateway_models SET
			  cost_per_1k_input_tokens = $1, cost_per_1k_output_tokens = $2,
			  cost_per_1k_cache_read_tokens = $3, cost_per_1k_cache_write_tokens = $4,
			  cost_per_web_search = $5, price_tiers = $6::jsonb,
			  max_context_tokens = NULLIF($7, 0), updated_at = NOW()
			WHERE alias = $8`,
			p.Input, p.Output, p.CacheRead, p.CacheWrite, p.WebSearch, string(tiersJSON), maxContext, m.Alias); err != nil {
			return done, skipped, err
		}
		background.Notify(ctx, c.DB, background.ChannelConfigCache, "model:"+m.Alias)
		done = append(done, Imported{Alias: m.Alias, Price: p})
	}
	for _, a := range aliases {
		if !seen[a] {
			skipped = append(skipped, Skipped{a, "no such model"})
		}
	}
	return done, skipped, nil
}

func (c *Checker) Run(ctx context.Context, every time.Duration) {
	if every <= 0 || len(c.Sources) == 0 {
		return
	}
	safego.GoForever(ctx, "pricecatalog.check", func() {
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			r, err := c.Check(ctx, true)
			if err != nil {
				log.Warn().Err(err).Msg("price check failed")
			} else {
				for _, s := range r.Sources {
					if !s.OK {
						log.Warn().Str("catalog", s.Name).Str("error", s.Error).Msg("price catalog unreachable")
					}
				}
				for _, m := range r.Models {
					if m.Status == StatusMissingPrice || m.Status == StatusDiffers {
						log.Warn().Str("model", m.Model.Alias).Str("status", m.Status).Interface("diffs", m.Diffs).Msg("model price differs from the public catalogs")
					}
				}
			}
			t.Reset(every)
		}
	})
}
