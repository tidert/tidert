package rss

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter/poll"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

const (
	maxFeedBytes = 8 << 20
	maxItems     = 200
)

type Provider struct {
	AppID     string
	Name      string
	URL       string
	CursorKey string
	Interval  time.Duration
}

type Adapter struct {
	mu        sync.Mutex
	providers []poll.Provider
	armed     map[string]context.CancelFunc
	ctx       context.Context
	sink      adapter.Sink

	hc      *http.Client
	cursors poll.CursorStore
	log     *slog.Logger
}

func New(providers []Provider, cursors poll.CursorStore, log *slog.Logger) *Adapter {
	hc := &http.Client{Timeout: 20 * time.Second}
	pp := make([]poll.Provider, 0, len(providers))
	for _, p := range providers {
		pp = append(pp, toPollProvider(p, hc))
	}
	return &Adapter{providers: pp, armed: map[string]context.CancelFunc{}, hc: hc, cursors: cursors, log: log}
}

func toPollProvider(p Provider, hc *http.Client) poll.Provider {
	return poll.Provider{
		AppID:     p.AppID,
		Name:      p.Name,
		Adapter:   "rss",
		CursorKey: p.CursorKey,
		Interval:  p.Interval,
		Fetcher:   &feedFetcher{url: p.URL, hc: hc},
	}
}

func (a *Adapter) Name() string { return "rss" }

func (a *Adapter) Send(context.Context, map[string]any, string) error { return nil }

func (a *Adapter) Start(ctx context.Context, sink adapter.Sink) error {
	a.mu.Lock()
	a.ctx, a.sink = ctx, sink
	for _, p := range a.providers {
		if _, ok := a.armed[p.Name]; !ok {
			pctx, cancel := context.WithCancel(ctx)
			a.armed[p.Name] = cancel
			safego.Go("rss.RunOne", func() { poll.RunOne(pctx, p, a.cursors, sink, a.log) })
		}
	}
	a.mu.Unlock()
	<-ctx.Done()
	return nil
}

func (a *Adapter) Arm(p Provider) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("rss: provider has no name")
	}
	pp := toPollProvider(p, a.hc)
	a.mu.Lock()
	replaced := false
	for i := range a.providers {
		if a.providers[i].Name == pp.Name {
			a.providers[i] = pp
			replaced = true
			break
		}
	}
	if !replaced {
		a.providers = append(a.providers, pp)
	}
	baseCtx, sink := a.ctx, a.sink
	spawn := false
	var pctx context.Context
	if baseCtx != nil && sink != nil {
		// Re-arming an already-running provider must restart its poll
		// goroutine, not just update the config slice: poll.RunOne takes
		// the provider by value, captured once at the original `go
		// poll.RunOne(...)` call, so a feed-URL/interval change saved after
		// that point was silently never picked up. Same fix as
		// telegram.Adapter.Arm / discord.Adapter.Arm.
		if oldCancel, ok := a.armed[pp.Name]; ok {
			oldCancel()
		}
		var cancel context.CancelFunc
		pctx, cancel = context.WithCancel(baseCtx)
		a.armed[pp.Name] = cancel
		spawn = true
	}
	a.mu.Unlock()
	if spawn {
		safego.Go("rss.RunOne", func() { poll.RunOne(pctx, pp, a.cursors, sink, a.log) })
	}
	return nil
}

func (a *Adapter) Disarm(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cancel, ok := a.armed[name]
	if !ok {
		return false
	}
	cancel()
	delete(a.armed, name)
	for i := range a.providers {
		if a.providers[i].Name == name {
			a.providers = append(a.providers[:i], a.providers[i+1:]...)
			break
		}
	}
	return true
}

type feedFetcher struct {
	url string
	hc  *http.Client
}

func (f *feedFetcher) Fetch(ctx context.Context) ([]poll.Item, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml")
	resp, err := f.hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("rss: %s returned %d", f.url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes))
	if err != nil {
		return nil, "", err
	}
	return parseFeed(body)
}

type xmlFeed struct {
	Channel struct {
		Title string    `xml:"title"`
		Items []xmlItem `xml:"item"`
	} `xml:"channel"`
	Title   string    `xml:"title"`
	Entries []xmlItem `xml:"entry"`
}

type xmlItem struct {
	GUID      string    `xml:"guid"`
	ID        string    `xml:"id"`
	Title     string    `xml:"title"`
	Links     []xmlLink `xml:"link"`
	Desc      string    `xml:"description"`
	Summary   string    `xml:"summary"`
	PubDate   string    `xml:"pubDate"`
	Updated   string    `xml:"updated"`
	Published string    `xml:"published"`
}

type xmlLink struct {
	Href string `xml:"href,attr"`
	Text string `xml:",chardata"`
}

func parseFeed(body []byte) ([]poll.Item, string, error) {
	var f xmlFeed
	if err := xml.Unmarshal(body, &f); err != nil {
		return nil, "", fmt.Errorf("rss: parse: %w", err)
	}
	raw := f.Channel.Items
	if len(raw) == 0 {
		raw = f.Entries
	}
	if len(raw) > maxItems {
		raw = raw[:maxItems]
	}
	items := make([]poll.Item, 0, len(raw))
	for _, it := range raw {
		link := itemLink(it.Links)
		id := firstNonEmpty(strings.TrimSpace(it.GUID), strings.TrimSpace(it.ID), link, strings.TrimSpace(it.Title))
		if id == "" {
			continue
		}
		items = append(items, poll.Item{
			ID:     id,
			Source: link,
			Payload: map[string]any{
				"title":     strings.TrimSpace(it.Title),
				"link":      link,
				"summary":   firstNonEmpty(strings.TrimSpace(it.Desc), strings.TrimSpace(it.Summary)),
				"published": firstNonEmpty(strings.TrimSpace(it.PubDate), strings.TrimSpace(it.Published), strings.TrimSpace(it.Updated)),
				"id":        id,
			},
		})
	}
	newest := ""
	if len(items) > 0 {
		newest = items[0].ID
	}
	return items, newest, nil
}

func itemLink(ls []xmlLink) string {
	for _, l := range ls {
		if h := strings.TrimSpace(l.Href); h != "" {
			return h
		}
		if t := strings.TrimSpace(l.Text); t != "" {
			return t
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
