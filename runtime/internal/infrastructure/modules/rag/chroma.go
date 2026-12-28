package rag

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/tidert/tidert/runtime/internal/platform/safehttp"
)

const chromaPageSize = 256

type chromaBackend struct {
	root   string
	apiKey string
	client *http.Client
}

func newChromaBackend(cfg Backend) (VectorBackend, error) {
	raw := strings.TrimSpace(cfg.URL)
	if raw == "" {
		return nil, fmt.Errorf("rag/chroma: url is required")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("rag/chroma: invalid HTTP(S) URL")
	}
	tenant, database := cfg.Tenant, cfg.Database
	if tenant == "" {
		tenant = "default_tenant"
	}
	if database == "" {
		database = "default_database"
	}
	if !chromaSafeSegment(tenant) || !chromaSafeSegment(database) {
		return nil, fmt.Errorf("rag/chroma: invalid tenant/database")
	}
	return &chromaBackend{
		root:   strings.TrimRight(u.String(), "/") + "/api/v2/tenants/" + url.PathEscape(tenant) + "/databases/" + url.PathEscape(database) + "/collections",
		apiKey: cfg.APIKey,
		client: &http.Client{Timeout: 30 * time.Second, Transport: safehttp.Transport(true), CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

type chromaHTTPError struct{ status int }

func (e *chromaHTTPError) Error() string { return fmt.Sprintf("Chroma HTTP %d", e.status) }
func chromaNotFound(err error) bool {
	var e *chromaHTTPError
	return errors.As(err, &e) && e.status == http.StatusNotFound
}

func (c *chromaBackend) request(ctx context.Context, method, path string, body, result any) error {
	var rd io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.root+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set("x-chroma-token", c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &chromaHTTPError{status: resp.StatusCode}
	}
	if result == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(result)
}

type chromaCollection struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Dimension     *int           `json:"dimension"`
	Metadata      map[string]any `json:"metadata"`
	Configuration struct {
		HNSW struct {
			Space string `json:"space"`
		} `json:"hnsw"`
	} `json:"configuration_json"`
}

func chromaSafeSegment(value string) bool {
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, "/\\")
}

func (col chromaCollection) tideDimension() (int, error) {
	if _, err := uuid.Parse(col.ID); err != nil {
		return 0, fmt.Errorf("rag/chroma: invalid collection ID")
	}
	dim, ok := col.Metadata["tide_dimension"].(float64)
	if !ok || dim <= 0 || dim != float64(int(dim)) {
		return 0, fmt.Errorf("rag/chroma: collection %q missing TideRT dimension metadata", col.Name)
	}
	if col.Dimension != nil && *col.Dimension != int(dim) {
		return 0, fmt.Errorf("rag/chroma: collection %q has mismatched dimension", col.Name)
	}
	if col.Configuration.HNSW.Space != "cosine" {
		return 0, fmt.Errorf("rag/chroma: collection %q does not use cosine distance", col.Name)
	}
	return int(dim), nil
}

func (c *chromaBackend) collection(ctx context.Context, kb string) (chromaCollection, error) {
	var col chromaCollection
	if !chromaSafeSegment(kb) {
		return col, fmt.Errorf("rag/chroma: invalid collection name")
	}
	err := c.request(ctx, http.MethodGet, "/"+url.PathEscape(kb), nil, &col)
	if err == nil && col.Name != kb {
		err = fmt.Errorf("rag/chroma: unexpected collection name")
	}
	if err == nil {
		_, err = col.tideDimension()
	}
	return col, err
}
func (c *chromaBackend) EnsureKB(ctx context.Context, kb string, dim int) error {
	if !chromaSafeSegment(kb) {
		return fmt.Errorf("rag/chroma: invalid collection name")
	}
	if dim <= 0 {
		return fmt.Errorf("rag/chroma: invalid dimension %d", dim)
	}
	var col chromaCollection
	err := c.request(ctx, http.MethodPost, "", map[string]any{"name": kb, "get_or_create": true, "metadata": map[string]any{"tide_dimension": dim}, "configuration": map[string]any{"hnsw": map[string]any{"space": "cosine"}}}, &col)
	if err != nil {
		return fmt.Errorf("rag/chroma: ensure %q: %w", kb, err)
	}
	if col.Name != kb {
		return fmt.Errorf("rag/chroma: unexpected collection name")
	}
	actual, err := col.tideDimension()
	if err != nil {
		return err
	}
	if actual != dim {
		return fmt.Errorf("rag/chroma: collection %q dimension %d, want %d", kb, actual, dim)
	}
	return nil
}
func (c *chromaBackend) DeleteKB(ctx context.Context, kb string) error {
	if _, err := c.collection(ctx, kb); chromaNotFound(err) {
		return nil
	} else if err != nil {
		return err
	}
	return c.request(ctx, http.MethodDelete, "/"+url.PathEscape(kb), nil, nil)
}
func (c *chromaBackend) ListKBs(ctx context.Context) ([]string, error) {
	var names []string
	for offset := 0; ; offset += chromaPageSize {
		var cols []chromaCollection
		if err := c.request(ctx, http.MethodGet, "?limit="+strconv.Itoa(chromaPageSize)+"&offset="+strconv.Itoa(offset), nil, &cols); err != nil {
			return nil, err
		}
		for _, col := range cols {
			if _, err := col.tideDimension(); err == nil {
				names = append(names, col.Name)
			}
		}
		if len(cols) < chromaPageSize {
			return names, nil
		}
	}
}
func (c *chromaBackend) count(ctx context.Context, id string) (int, error) {
	var n int
	err := c.request(ctx, http.MethodGet, "/"+url.PathEscape(id)+"/count", nil, &n)
	return n, err
}
func (c *chromaBackend) CountKB(ctx context.Context, kb string) (int, error) {
	col, err := c.collection(ctx, kb)
	if err != nil {
		return 0, err
	}
	return c.count(ctx, col.ID)
}
func (c *chromaBackend) KBInfo(ctx context.Context, kb string) (KBStats, error) {
	col, err := c.collection(ctx, kb)
	if chromaNotFound(err) {
		return KBStats{}, nil
	}
	if err != nil {
		return KBStats{}, err
	}
	n, err := c.count(ctx, col.ID)
	if err != nil {
		return KBStats{}, err
	}
	dim, _ := col.tideDimension()
	return KBStats{Exists: true, Dim: dim, Count: n}, nil
}

// Store the full metadata and a single replaceable membership array. Chroma merges
// individual metadata keys during upsert; replacing one array avoids stale ACL
// entries surviving after metadata is removed or ownership changes.
func chromaMembershipKey(field, value string) string {
	raw, _ := json.Marshal([2]string{field, value})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func chromaMembership(meta map[string]any) []string {
	out := []string{"v1"}
	for field, val := range meta {
		switch x := val.(type) {
		case string:
			out = append(out, chromaMembershipKey(field, x))
		case []string:
			for _, s := range x {
				out = append(out, chromaMembershipKey(field, s))
			}
		case []any:
			for _, v := range x {
				if s, ok := v.(string); ok {
					out = append(out, chromaMembershipKey(field, s))
				}
			}
		}
	}
	return out
}
func chromaJoin(op string, clauses []map[string]any) map[string]any {
	if len(clauses) == 1 {
		return clauses[0]
	}
	return map[string]any{op: clauses}
}
func chromaWhere(filter Filter) map[string]any {
	var all []map[string]any
	for field, values := range filter.Must {
		var alternatives []map[string]any
		for _, v := range values {
			alternatives = append(alternatives, map[string]any{"tide_membership": map[string]any{"$contains": chromaMembershipKey(field, v)}})
		}
		if len(alternatives) == 0 {
			return map[string]any{"tide_membership": map[string]any{"$contains": "never-match-empty-filter"}}
		}
		all = append(all, chromaJoin("$or", alternatives))
	}
	if len(all) == 0 {
		return nil
	}
	return chromaJoin("$and", all)
}
func (c *chromaBackend) Upsert(ctx context.Context, kb string, docs []Document) error {
	if len(docs) == 0 {
		return nil
	}
	col, err := c.collection(ctx, kb)
	if err != nil {
		return err
	}
	const batchSize = 128
	for start := 0; start < len(docs); start += batchSize {
		end := min(start+batchSize, len(docs))
		ids := make([]string, 0, end-start)
		embeddings := make([][]float32, 0, end-start)
		texts := make([]string, 0, end-start)
		metadata := make([]map[string]any, 0, end-start)
		for _, d := range docs[start:end] {
			raw, err := json.Marshal(d.Meta)
			if err != nil {
				return fmt.Errorf("rag/chroma: encode metadata: %w", err)
			}
			ids = append(ids, d.ID)
			embeddings = append(embeddings, d.Vector)
			texts = append(texts, d.Text)
			metadata = append(metadata, map[string]any{"source": d.Source, "chunk": d.Chunk, "tide_meta": string(raw), "tide_membership": chromaMembership(d.Meta)})
		}
		if err := c.request(ctx, http.MethodPost, "/"+url.PathEscape(col.ID)+"/upsert", map[string]any{"ids": ids, "embeddings": embeddings, "documents": texts, "metadatas": metadata}, nil); err != nil {
			return fmt.Errorf("rag/chroma: upsert %q: %w", kb, err)
		}
	}
	return nil
}
func chromaDocument(id, text string, meta map[string]any) (Document, error) {
	source, sourceOK := meta["source"].(string)
	chunk, chunkOK := meta["chunk"].(float64)
	raw, metaOK := meta["tide_meta"].(string)
	if !sourceOK || !chunkOK || !metaOK {
		return Document{}, fmt.Errorf("rag/chroma: missing citation or metadata for document %q", id)
	}
	d := Document{ID: id, Text: text, Source: source, Chunk: int(chunk)}
	if err := json.Unmarshal([]byte(raw), &d.Meta); err != nil {
		return Document{}, fmt.Errorf("rag/chroma: decode metadata for %q: %w", id, err)
	}
	return d, nil
}

type chromaQueryResult struct {
	IDs       [][]string         `json:"ids"`
	Documents [][]string         `json:"documents"`
	Metadatas [][]map[string]any `json:"metadatas"`
	Distances [][]float32        `json:"distances"`
}

func (c *chromaBackend) Search(ctx context.Context, kb string, vector []float32, topK int, filter Filter) ([]SearchHit, error) {
	if topK <= 0 {
		return nil, nil
	}
	col, err := c.collection(ctx, kb)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"query_embeddings": [][]float32{vector}, "n_results": topK, "include": []string{"documents", "metadatas", "distances"}}
	if where := chromaWhere(filter); where != nil {
		body["where"] = where
	}
	var result chromaQueryResult
	if err := c.request(ctx, http.MethodPost, "/"+url.PathEscape(col.ID)+"/query", body, &result); err != nil {
		return nil, err
	}
	if len(result.IDs) != 1 || len(result.Documents) != 1 || len(result.Metadatas) != 1 || len(result.Distances) != 1 {
		return nil, fmt.Errorf("rag/chroma: unexpected query result shape")
	}
	n := len(result.IDs[0])
	if len(result.Documents[0]) != n || len(result.Metadatas[0]) != n || len(result.Distances[0]) != n {
		return nil, fmt.Errorf("rag/chroma: unaligned query result")
	}
	hits := make([]SearchHit, 0, n)
	for i, id := range result.IDs[0] {
		d, err := chromaDocument(id, result.Documents[0][i], result.Metadatas[0][i])
		if err != nil {
			return nil, err
		}
		if !metaMatches(d.Meta, filter) {
			continue
		}
		hits = append(hits, SearchHit{Document: d, Score: 1 - result.Distances[0][i]})
	}
	return hits, nil
}
func (c *chromaBackend) DeleteBySource(ctx context.Context, kb, source string) error {
	col, err := c.collection(ctx, kb)
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodPost, "/"+url.PathEscape(col.ID)+"/delete", map[string]any{"where": map[string]any{"source": map[string]string{"$eq": source}}}, nil)
}
func (c *chromaBackend) DeleteByIDs(ctx context.Context, kb string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	col, err := c.collection(ctx, kb)
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodPost, "/"+url.PathEscape(col.ID)+"/delete", map[string]any{"ids": ids}, nil)
}

type chromaGetResult struct {
	IDs       []string         `json:"ids"`
	Documents []string         `json:"documents"`
	Metadatas []map[string]any `json:"metadatas"`
}

func (c *chromaBackend) Scan(ctx context.Context, kb string) ([]Document, error) {
	col, err := c.collection(ctx, kb)
	if err != nil {
		return nil, err
	}
	var docs []Document
	for offset := 0; ; offset += chromaPageSize {
		var page chromaGetResult
		body := map[string]any{"limit": chromaPageSize, "offset": offset, "include": []string{"documents", "metadatas"}}
		if err := c.request(ctx, http.MethodPost, "/"+url.PathEscape(col.ID)+"/get", body, &page); err != nil {
			return nil, err
		}
		if len(page.Documents) != len(page.IDs) || len(page.Metadatas) != len(page.IDs) {
			return nil, fmt.Errorf("rag/chroma: unaligned scan result")
		}
		for i, id := range page.IDs {
			d, err := chromaDocument(id, page.Documents[i], page.Metadatas[i])
			if err != nil {
				return nil, err
			}
			docs = append(docs, d)
		}
		if len(page.IDs) < chromaPageSize {
			return docs, nil
		}
	}
}
func (c *chromaBackend) Close() error { c.client.CloseIdleConnections(); return nil }
