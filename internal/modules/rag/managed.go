package rag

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

// managedBackend is FluxRT's managed vector service, reached over HTTP with a
// shared secret. The service implements a small, stable contract (ensure /
// upsert / query / delete / info); how it stores vectors is entirely on the
// service side and not part of this runtime. Self-hosters use `qdrant` instead.
type managedBackend struct {
	baseURL string
	secret  string
	http    *http.Client
}

func newManagedBackend(cfg Backend) (VectorBackend, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(os.Getenv("FLUXRT_VECTOR_URL")), "/")
	}
	secret := strings.TrimSpace(cfg.APIKey)
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("FLUXRT_VECTOR_SECRET"))
	}
	if base == "" || secret == "" {
		return nil, fmt.Errorf("rag/managed: vector service not configured (need url + secret)")
	}
	return &managedBackend{baseURL: base, secret: secret, http: &http.Client{Timeout: 60 * time.Second}}, nil
}

func (m *managedBackend) call(ctx context.Context, path string, in any, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.http.Do(req)
	if err != nil {
		return fmt.Errorf("rag/managed: %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("rag/managed: %s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("rag/managed: %s: decode: %w", path, err)
		}
	}
	return nil
}

func (m *managedBackend) EnsureKB(ctx context.Context, kb string, dim int) error {
	return m.call(ctx, "/ensure", map[string]any{"kb": kb, "dim": dim}, nil)
}

// DeleteByIDs removes specific chunk vectors. Chunk ids are deterministic
// (<source>:<chunk>) so the control plane, which knows a document's chunk count,
// can delete a whole document precisely without a metadata scan.
func (m *managedBackend) DeleteByIDs(ctx context.Context, ids []string) error {
	return m.DeleteByIDsNS(ctx, "", ids)
}

// DeleteByIDsNS deletes ids, telling the managed service which namespace they
// belong to. The service needs this to pick the right shard once vectors are
// sharded across multiple indexes (a namespace always maps to one shard); with
// a single index the ns is simply ignored.
func (m *managedBackend) DeleteByIDsNS(ctx context.Context, ns string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	body := map[string]any{"ids": ids}
	if ns != "" {
		body["ns"] = ns
	}
	return m.call(ctx, "/delete", body, nil)
}

// DeleteKB: the managed service partitions tenants by namespace and reclaims
// empty ones; per-KB drop is handled by deleting the KB's chunk ids from the
// control plane. No-op here.
func (m *managedBackend) DeleteKB(ctx context.Context, kb string) error { return nil }

// ListKBs is not enumerable on the managed backend (the registry is the source
// of truth for which KBs exist). Returns empty.
func (m *managedBackend) ListKBs(ctx context.Context) ([]string, error) { return nil, nil }

func (m *managedBackend) CountKB(ctx context.Context, kb string) (int, error) {
	info, err := m.KBInfo(ctx, kb)
	if err != nil {
		return 0, err
	}
	return info.Count, nil
}

func (m *managedBackend) KBInfo(ctx context.Context, kb string) (KBStats, error) {
	var out KBStats
	if err := m.call(ctx, "/info", map[string]any{"kb": kb}, &out); err != nil {
		return KBStats{}, err
	}
	return out, nil
}

type managedVector struct {
	ID     string         `json:"id"`
	Vector []float32      `json:"vector"`
	Text   string         `json:"text"`
	Source string         `json:"source"`
	Chunk  int            `json:"chunk"`
	Meta   map[string]any `json:"meta,omitempty"`
}

func (m *managedBackend) Upsert(ctx context.Context, kb string, docs []Document) error {
	if len(docs) == 0 {
		return nil
	}
	vecs := make([]managedVector, len(docs))
	for i, d := range docs {
		vecs[i] = managedVector{ID: d.ID, Vector: d.Vector, Text: d.Text, Source: d.Source, Chunk: d.Chunk, Meta: d.Meta}
	}
	return m.call(ctx, "/upsert", map[string]any{"kb": kb, "vectors": vecs}, nil)
}

// DeleteBySource: the managed backend deletes by explicit chunk ids
// (DeleteByIDs), driven by the control plane which knows a document's chunk
// count. No metadata-scan delete here. No-op.
func (m *managedBackend) DeleteBySource(ctx context.Context, kb, source string) error { return nil }

func (m *managedBackend) Search(ctx context.Context, kb string, vector []float32, topK int, filter Filter) ([]SearchHit, error) {
	req := map[string]any{"kb": kb, "vector": vector, "top_k": topK}
	if !filter.Empty() {
		req["filter"] = filter.Must
	}
	var out struct {
		Hits []struct {
			managedVector
			Score float32 `json:"score"`
		} `json:"hits"`
	}
	if err := m.call(ctx, "/query", req, &out); err != nil {
		return nil, err
	}
	hits := make([]SearchHit, len(out.Hits))
	for i, h := range out.Hits {
		hits[i] = SearchHit{
			Document: Document{ID: h.ID, Text: h.Text, Source: h.Source, Chunk: h.Chunk, Meta: h.Meta},
			Score:    h.Score,
		}
	}
	return hits, nil
}

// Scan is not supported on the managed backend (no full enumeration). Empty.
func (m *managedBackend) Scan(ctx context.Context, kb string) ([]Document, error) {
	return nil, nil
}

func (m *managedBackend) Close() error { return nil }

// --- Text-native path: the service embeds AND stores; the runtime sends text. ---

type managedChunk struct {
	ID     string         `json:"id"`
	Text   string         `json:"text"`
	Source string         `json:"source"`
	Chunk  int            `json:"chunk"`
	Meta   map[string]any `json:"meta,omitempty"`
}

func (m *managedBackend) EmbedUpsert(ctx context.Context, kb string, chunks []managedChunk) error {
	if len(chunks) == 0 {
		return nil
	}
	return m.call(ctx, "/embed_upsert", map[string]any{"kb": kb, "chunks": chunks}, nil)
}

func (m *managedBackend) EmbedQuery(ctx context.Context, kb, query string, topK int, filter Filter) ([]SearchHit, error) {
	req := map[string]any{"kb": kb, "query": query, "top_k": topK}
	if !filter.Empty() {
		req["filter"] = filter.Must
	}
	var out struct {
		Hits []struct {
			managedVector
			Score float32 `json:"score"`
		} `json:"hits"`
	}
	if err := m.call(ctx, "/embed_query", req, &out); err != nil {
		return nil, err
	}
	hits := make([]SearchHit, len(out.Hits))
	for i, h := range out.Hits {
		hits[i] = SearchHit{
			Document: Document{ID: h.ID, Text: h.Text, Source: h.Source, Chunk: h.Chunk, Meta: h.Meta},
			Score:    h.Score,
		}
	}
	return hits, nil
}
