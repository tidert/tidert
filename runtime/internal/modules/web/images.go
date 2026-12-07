package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

// search_images returns REAL, valid stock-photo URLs from Pexels for a plain
// description ("artisanal coffee"), so the agent never has to guess an image
// URL (which 404s). The agent then http.download's the returned URL into the
// project. Credentials follow the module's api_keys convention: a literal
// `pexels_key` (dev) or the NAME of an env var in `pexels_key_env` (durable).
const pexelsSearchEndpoint = "https://api.pexels.com/v1/search"

var braveImagesEndpoint = "https://api.search.brave.com/res/v1/images/search"

type imagesParams struct {
	Query       string `json:"query"`
	Count       int    `json:"count"`
	Orientation string `json:"orientation"`
	Source      string `json:"source"`
}

type imageResult struct {
	URL             string `json:"url"`
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	Alt             string `json:"alt"`
	Photographer    string `json:"photographer,omitempty"`
	PhotographerURL string `json:"photographer_url,omitempty"`
	PexelsURL       string `json:"pexels_url,omitempty"`
	Thumbnail       string `json:"thumbnail,omitempty"`
	Page            string `json:"page,omitempty"`
	Site            string `json:"site,omitempty"`
}

type braveImagesResponse struct {
	Results []struct {
		Title      string               `json:"title"`
		URL        string               `json:"url"`
		Source     string               `json:"source"`
		Thumbnail  struct{ Src string } `json:"thumbnail"`
		Properties struct {
			URL    string `json:"url"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"properties"`
	} `json:"results"`
}

// searchWebImages finds images of the web itself (a brand's product, a place,
// a logo) through Brave: what stock photos never show.
func (m *Module) searchWebImages(ctx context.Context, p imagesParams, count int) (tool.Result, error) {
	cfg, _, backend, _ := m.snapshot()
	key := credFromConfig(cfg.APIKeys, "brave", "brave_env")
	if key == "" {
		err := fmt.Errorf("web image search is not configured: set api_keys.brave_env to the name of the env var holding the Brave Search key")
		return errResult(err), err
	}
	q := url.Values{}
	q.Set("q", p.Query)
	q.Set("count", fmt.Sprintf("%d", count))
	q.Set("safesearch", "strict")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, braveImagesEndpoint+"?"+q.Encode(), nil)
	if err != nil {
		return errResult(err), err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", key)
	resp, err := backend.Do(req)
	if err != nil {
		return errResult(err), err
	}
	var br braveImagesResponse
	if err := readJSON(resp, &br); err != nil {
		err = fmt.Errorf("web image search failed: %w", err)
		return errResult(err), err
	}
	out := imagesOutput{Query: p.Query, Attribution: "Images found on the web: each belongs to its site (page); use one only with the user's agreement."}
	for _, r := range br.Results {
		img := strings.TrimSpace(r.Properties.URL)
		if !strings.HasPrefix(img, "https://") {
			continue
		}
		out.Results = append(out.Results, imageResult{URL: img, Width: r.Properties.Width, Height: r.Properties.Height, Alt: r.Title,
			Thumbnail: r.Thumbnail.Src, Page: r.URL, Site: r.Source})
	}
	out.Count = len(out.Results)
	return tool.Result{Success: true, Data: out, Display: &tool.DisplayHint{Type: "json", Title: "Web images: " + p.Query}}, nil
}

type imagesOutput struct {
	Query       string        `json:"query"`
	Count       int           `json:"count"`
	Results     []imageResult `json:"results"`
	Attribution string        `json:"attribution"`
}

// pexels API response (only the fields we use).
type pexelsResponse struct {
	Photos []struct {
		Width           int    `json:"width"`
		Height          int    `json:"height"`
		URL             string `json:"url"`
		Photographer    string `json:"photographer"`
		PhotographerURL string `json:"photographer_url"`
		Alt             string `json:"alt"`
		Src             struct {
			Original string `json:"original"`
			Large2x  string `json:"large2x"`
			Large    string `json:"large"`
		} `json:"src"`
	} `json:"photos"`
}

func (m *Module) searchImages(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p imagesParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	p.Query = strings.TrimSpace(p.Query)
	if len(p.Query) < 2 {
		err := fmt.Errorf("query must be at least 2 characters")
		return errResult(err), err
	}
	count := p.Count
	if count <= 0 {
		count = 8
	}
	if count > 24 {
		count = 24
	}
	if strings.EqualFold(strings.TrimSpace(p.Source), "web") {
		return m.searchWebImages(ctx, p, count)
	}

	cfg, _, backend, _ := m.snapshot()
	key := credFromConfig(cfg.APIKeys, "pexels_key", "pexels_key_env")
	if key == "" {
		err := fmt.Errorf("image search is not configured: set api_keys.pexels_key_env to the name of the env var holding the Pexels API key")
		return errResult(err), err
	}

	q := url.Values{}
	q.Set("query", p.Query)
	q.Set("per_page", fmt.Sprintf("%d", count))
	switch strings.ToLower(strings.TrimSpace(p.Orientation)) {
	case "landscape", "portrait", "square":
		q.Set("orientation", strings.ToLower(strings.TrimSpace(p.Orientation)))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pexelsSearchEndpoint+"?"+q.Encode(), nil)
	if err != nil {
		return errResult(err), err
	}
	req.Header.Set("Authorization", key)

	resp, err := backend.Do(req)
	if err != nil {
		return errResult(err), err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		err := fmt.Errorf("pexels rate limit reached (200/hour); try again shortly")
		return errResult(err), err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		err := fmt.Errorf("pexels rejected the API key (401); check PEXELS_API_KEY")
		return errResult(err), err
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("pexels search failed: HTTP %d", resp.StatusCode)
		return errResult(err), err
	}

	var pr pexelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		return errResult(err), err
	}

	out := imagesOutput{
		Query:       p.Query,
		Attribution: "Photos provided by Pexels",
	}
	for _, ph := range pr.Photos {
		// Prefer a high-res but not enormous variant for web use.
		imgURL := ph.Src.Large2x
		if imgURL == "" {
			imgURL = ph.Src.Large
		}
		if imgURL == "" {
			imgURL = ph.Src.Original
		}
		if imgURL == "" {
			continue
		}
		out.Results = append(out.Results, imageResult{
			URL:             imgURL,
			Width:           ph.Width,
			Height:          ph.Height,
			Alt:             ph.Alt,
			Photographer:    ph.Photographer,
			PhotographerURL: ph.PhotographerURL,
			PexelsURL:       ph.URL,
		})
	}
	out.Count = len(out.Results)

	if out.Count == 0 {
		return tool.Result{
			Success: true,
			Data:    out,
			Display: &tool.DisplayHint{Type: "json", Title: "Images: no match for " + p.Query},
		}, nil
	}
	return tool.Result{
		Success: true,
		Data:    out,
		Display: &tool.DisplayHint{Type: "json", Title: "Images: " + p.Query},
	}, nil
}
