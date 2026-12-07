// connector_hub is the SINGLE, connector-agnostic knowledge-base source driver.
// It indexes any connector the Hub exposes as a source (Notion today, Drive and
// others later) by asking the Hub — over its generic /rpc/source/pull — for the
// user's indexable documents, using the user's existing Hub connection. It never
// knows a specific connector's tools, so adding an indexable connector is a Hub
// change with zero daemon change (the 1500-connector principle).
package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

func init() { Register(&hubConnector{}) }

type hubConnector struct{}

func (*hubConnector) Type() string       { return "connector" }
func (*hubConnector) Capabilities() Caps { return Caps{Walk: true} }
func (*hubConnector) Watch(context.Context, SourceSpec, Sink, Cursor) error {
	return nil // incremental is driven by re-Walk (content-hash dedup); real-time
	// push via connector triggers is a later slice.
}

// HubSourceDoc is one indexable document pulled from the Connector Hub.
type HubSourceDoc struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Text    string `json:"text"`
	URL     string `json:"url"`
	Updated string `json:"updated"`
}

type hubSourceResp struct {
	OK        bool           `json:"ok"`
	Error     string         `json:"error"`
	Documents []HubSourceDoc `json:"documents"`
	Cursor    string         `json:"cursor"`
	HasMore   bool           `json:"hasMore"`
}

// PullHubSource streams a connector's indexable documents over the Hub's generic
// /rpc/source/pull (the user's existing connection). Shared by the KB indexer
// driver (Walk) and the KB-manager ingest action — ONE place for the protocol.
// When `items` is a
// non-empty list of resource ids (Notion pages/databases the user picked), the
// Hub indexes ONLY those; an empty/nil list keeps the previous behaviour (index
// everything the connection can see) — so passing nil is byte-for-byte the same
// request as before.
func PullHubSource(ctx context.Context, connector, owner string, items []string, emit func(HubSourceDoc) error) error {
	base := strings.TrimRight(os.Getenv("FLUXRT_CONNECTORS_URL"), "/")
	secret := strings.TrimSpace(os.Getenv("FLUXRT_CONNECTORS_SECRET"))
	if base == "" || secret == "" {
		return fmt.Errorf("connector KB source needs FLUXRT_CONNECTORS_URL + FLUXRT_CONNECTORS_SECRET")
	}
	connector = strings.TrimSpace(connector)
	if connector == "" {
		return fmt.Errorf("connector KB source: connector is required")
	}
	if strings.TrimSpace(owner) == "" {
		return fmt.Errorf("connector KB source: no owner to resolve the user's connection")
	}
	client := &http.Client{Timeout: 60 * time.Second}
	cursor := ""
	for {
		payload := map[string]any{
			"user_id": owner, "connector": connector, "cursor": cursor, "limit": 50,
		}
		if len(items) > 0 {
			payload["items"] = items
		}
		body, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/rpc/source/pull", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Runtime-Service-Token", secret)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("source pull HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		var pr hubSourceResp
		if err := json.Unmarshal(raw, &pr); err != nil {
			return fmt.Errorf("source pull decode: %w", err)
		}
		if !pr.OK {
			return fmt.Errorf("source pull: %s", pr.Error)
		}
		for _, d := range pr.Documents {
			if strings.TrimSpace(d.Text) == "" {
				continue
			}
			if err := emit(d); err != nil {
				return err
			}
		}
		if !pr.HasMore || pr.Cursor == "" || pr.Cursor == cursor {
			return nil
		}
		cursor = pr.Cursor
	}
}

// Walk enumerates every indexable document for the connector. The KB pipeline
// hashes content, so unchanged pages are skipped on re-sync — incremental for free.
func (*hubConnector) Walk(ctx context.Context, spec SourceSpec, emit func(Document) error) error {
	connector, _ := spec.Opts["connector"].(string)
	var items []string
	if raw, ok := spec.Opts["items"].([]any); ok {
		for _, v := range raw {
			if s, ok := v.(string); ok && s != "" {
				items = append(items, s)
			}
		}
	}
	return PullHubSource(ctx, connector, spec.Owner, items, func(d HubSourceDoc) error {
		return emit(Document{
			ID:   d.ID,
			Text: d.Text,
			Meta: map[string]any{"title": d.Title, "url": d.URL, "updated": d.Updated, "connector": strings.TrimSpace(connector)},
		})
	})
}

// HubSourceItem is one selectable resource a connector can index (a Notion page
// or database, a Drive folder…). Powers the "choose what to index" checklist.
type HubSourceItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Type  string `json:"type"`
}

type hubListResp struct {
	OK      bool            `json:"ok"`
	Error   string          `json:"error"`
	Items   []HubSourceItem `json:"items"`
	Cursor  string          `json:"cursor"`
	HasMore bool            `json:"hasMore"`
}

// ListHubSource returns one page of a connector's selectable items for a user,
// over the Hub's generic /rpc/source/list (the user's existing connection). Same
// auth/secret path as PullHubSource; connector-agnostic.
func ListHubSource(ctx context.Context, connector, owner, cursor string, limit int) ([]HubSourceItem, string, bool, error) {
	base := strings.TrimRight(os.Getenv("FLUXRT_CONNECTORS_URL"), "/")
	secret := strings.TrimSpace(os.Getenv("FLUXRT_CONNECTORS_SECRET"))
	if base == "" || secret == "" {
		return nil, "", false, fmt.Errorf("connector KB source needs FLUXRT_CONNECTORS_URL + FLUXRT_CONNECTORS_SECRET")
	}
	connector = strings.TrimSpace(connector)
	if connector == "" {
		return nil, "", false, fmt.Errorf("connector KB source: connector is required")
	}
	if strings.TrimSpace(owner) == "" {
		return nil, "", false, fmt.Errorf("connector KB source: no owner to resolve the user's connection")
	}
	if limit <= 0 {
		limit = 50
	}
	body, _ := json.Marshal(map[string]any{
		"user_id": owner, "connector": connector, "cursor": cursor, "limit": limit,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/rpc/source/list", bytes.NewReader(body))
	if err != nil {
		return nil, "", false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Runtime-Service-Token", secret)
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", false, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", false, fmt.Errorf("source list HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var lr hubListResp
	if err := json.Unmarshal(raw, &lr); err != nil {
		return nil, "", false, fmt.Errorf("source list decode: %w", err)
	}
	if !lr.OK {
		return nil, "", false, fmt.Errorf("source list: %s", lr.Error)
	}
	return lr.Items, lr.Cursor, lr.HasMore, nil
}

// HubSourceField is a typed column of a source database (connector-agnostic).
type HubSourceField struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Type               string            `json:"type"`
	Options            []HubSourceOption `json:"options,omitempty"`
	RelationDatabaseID string            `json:"relationDatabaseId,omitempty"`
}

type HubSourceOption struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

// HubSourceRecord is one structured row: typed values keyed by field id + body.
type HubSourceRecord struct {
	ID      string         `json:"id"`
	Title   string         `json:"title"`
	URL     string         `json:"url,omitempty"`
	Updated string         `json:"updated,omitempty"`
	Fields  map[string]any `json:"fields"`
	Content string         `json:"content,omitempty"`
}

type hubRecordsResp struct {
	OK       bool   `json:"ok"`
	Error    string `json:"error"`
	Database struct {
		ID     string           `json:"id"`
		Name   string           `json:"name"`
		Fields []HubSourceField `json:"fields"`
	} `json:"database"`
	Records []HubSourceRecord `json:"records"`
	Cursor  string            `json:"cursor"`
	HasMore bool              `json:"hasMore"`
}

// HubRecordsPage is one page of a structured import.
type HubRecordsPage struct {
	DatabaseName string
	Fields       []HubSourceField
	Records      []HubSourceRecord
	Cursor       string
	HasMore      bool
}

// FetchHubRecords pulls a database's typed schema + one page of typed rows over
// the Hub's DEDICATED /rpc/source/records (the user's existing connection). Same
// service-token path as PullHubSource; never touches the agent tools path.
func FetchHubRecords(ctx context.Context, connector, owner, databaseID, cursor string, limit int, withContent bool) (*HubRecordsPage, error) {
	base := strings.TrimRight(os.Getenv("FLUXRT_CONNECTORS_URL"), "/")
	secret := strings.TrimSpace(os.Getenv("FLUXRT_CONNECTORS_SECRET"))
	if base == "" || secret == "" {
		return nil, fmt.Errorf("connector source needs FLUXRT_CONNECTORS_URL + FLUXRT_CONNECTORS_SECRET")
	}
	connector = strings.TrimSpace(connector)
	if connector == "" || strings.TrimSpace(owner) == "" || strings.TrimSpace(databaseID) == "" {
		return nil, fmt.Errorf("source records: connector, owner and database_id are required")
	}
	if limit <= 0 {
		limit = 50
	}
	body, _ := json.Marshal(map[string]any{
		"user_id": owner, "connector": connector, "database_id": databaseID,
		"cursor": cursor, "limit": limit, "with_content": withContent,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/rpc/source/records", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Runtime-Service-Token", secret)
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("source records HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var rr hubRecordsResp
	if err := json.Unmarshal(raw, &rr); err != nil {
		return nil, fmt.Errorf("source records decode: %w", err)
	}
	if !rr.OK {
		return nil, fmt.Errorf("source records: %s", rr.Error)
	}
	return &HubRecordsPage{
		DatabaseName: rr.Database.Name,
		Fields:       rr.Database.Fields,
		Records:      rr.Records,
		Cursor:       rr.Cursor,
		HasMore:      rr.HasMore,
	}, nil
}
