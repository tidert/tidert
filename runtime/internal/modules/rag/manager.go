package rag

import (
	"context"

	pkgmodule "github.com/fluxrt/fluxrt/runtime/pkg/module"
)

// NewScopedEngine builds a RAG engine for a workspace-scoped KB, used by the KB
// control plane (daemon-side ingestion). The backend comes from cfg (managed in
// cloud, qdrant self-host); the namespace is the workspace scope, so the
// collection is shared across the workspace and isolated from other tenants.
// Heavy embedding still runs in the embeddings worker via emb.
func NewScopedEngine(cfg Config, emb pkgmodule.Embedder, ownerScope string) (*Engine, error) {
	be, err := newBackend(cfg)
	if err != nil {
		return nil, err
	}
	be = newPrefixedBackend(be, ResolveScopeNS(ownerScope))
	return NewEngine(cfg, be, emb, nil), nil
}

// textNative is a backend that embeds server-side (the managed cloud service):
// the runtime sends text, not vectors — nothing embeds locally.
type textNative interface {
	EmbedUpsert(ctx context.Context, kb string, chunks []managedChunk) error
	EmbedQuery(ctx context.Context, kb, query string, topK int, filter Filter) ([]SearchHit, error)
}

// Ingestor is the KB control-plane's single entry point for ingest/query/delete,
// scoped to a workspace. It hides which path is used: text-native (managed cloud,
// no local embedding) or the local-embedding engine (self-host qdrant/pg/es).
type Ingestor struct {
	scope string
	kbNS  string
	cfg   Config
	eng   *Engine       // local-embedding path (nil when text-native)
	tn    textNative    // text-native path (nil when local)
	tnBE  VectorBackend // underlying backend for text-native deletes
}

// NewScopedIngestor builds the right path from cfg. If the backend embeds
// server-side, emb is unused (may be nil) and nothing embeds locally.
func NewScopedIngestor(cfg Config, emb pkgmodule.Embedder, ownerScope string) (*Ingestor, error) {
	be, err := newBackend(cfg)
	if err != nil {
		return nil, err
	}
	ns := ResolveScopeNS(ownerScope)
	prefixed := newPrefixedBackend(be, ns)
	ing := &Ingestor{scope: ownerScope, kbNS: ns, cfg: cfg, tnBE: prefixed}
	if tn, ok := be.(textNative); ok {
		ing.tn = tn
		return ing, nil
	}
	ing.eng = NewEngine(cfg, prefixed, emb, nil)
	return ing, nil
}

// Ingest chunks text and stores it under kb, source = the document id (so chunk
// ids are deterministic for precise deletes). Returns the chunk count.
func (ing *Ingestor) Ingest(ctx context.Context, kb, source, text string) (int, error) {
	if ing.eng != nil {
		return ing.eng.Ingest(ctx, kb, text, source)
	}
	chunks := Chunkize(text, ing.cfg.Chunking.Strategy, ing.cfg.Chunking.Size, ing.cfg.Chunking.Overlap)
	if len(chunks) == 0 {
		return 0, nil
	}
	// The managed service scopes by namespace; kb here is the prefixed namespace
	// value so tenant isolation matches the vector store.
	nk := ing.kbNS + "__" + kb
	out := make([]managedChunk, len(chunks))
	for i, c := range chunks {
		out[i] = managedChunk{ID: docID(nk, source, c.Index), Text: c.Text, Source: source, Chunk: c.Index}
	}
	if err := ing.tn.EmbedUpsert(ctx, nk, out); err != nil {
		return 0, err
	}
	return len(out), nil
}

// IngestAs is Ingest with a separate id key and citation label: chunk ids are
// derived from idKey (so two documents that share a page URL never collide),
// while the stored citation shows label (the clean URL). Delete with DeleteDoc
// using the SAME idKey.
func (ing *Ingestor) IngestAs(ctx context.Context, kb, idKey, label, text string) (int, error) {
	if ing.eng != nil {
		// Self-host (local qdrant) path keys citations by the id; acceptable — the
		// managed cloud path below is what production uses.
		return ing.eng.Ingest(ctx, kb, text, idKey)
	}
	chunks := Chunkize(text, ing.cfg.Chunking.Strategy, ing.cfg.Chunking.Size, ing.cfg.Chunking.Overlap)
	if len(chunks) == 0 {
		return 0, nil
	}
	nk := ing.kbNS + "__" + kb
	out := make([]managedChunk, len(chunks))
	for i, c := range chunks {
		out[i] = managedChunk{ID: docID(nk, idKey, c.Index), Text: c.Text, Source: label, Chunk: c.Index}
	}
	if err := ing.tn.EmbedUpsert(ctx, nk, out); err != nil {
		return 0, err
	}
	return len(out), nil
}

// Query searches the KB and returns hits.
func (ing *Ingestor) Query(ctx context.Context, kb, query string, topK int) ([]SearchHit, error) {
	if ing.eng != nil {
		return ing.eng.Query(ctx, kb, query, topK)
	}
	return ing.tn.EmbedQuery(ctx, ing.kbNS+"__"+kb, query, topK, Filter{})
}

// DeleteDoc removes a document's chunks precisely by deterministic ids.
func (ing *Ingestor) DeleteDoc(ctx context.Context, kb, source string, chunks int) error {
	if ing.eng != nil {
		return ing.eng.DeleteChunks(ctx, kb, source, chunks)
	}
	nk := ing.kbNS + "__" + kb
	ids := make([]string, chunks)
	for i := 0; i < chunks; i++ {
		ids[i] = docID(nk, source, i)
	}
	// Prefer the namespace-aware delete so the managed service routes to the right
	// shard; fall back to plain id delete for backends that don't shard.
	if db, ok := ing.tnBE.(interface {
		DeleteByIDsNS(context.Context, string, []string) error
	}); ok {
		return db.DeleteByIDsNS(ctx, nk, ids)
	}
	if db, ok := ing.tnBE.(interface {
		DeleteByIDs(context.Context, []string) error
	}); ok {
		return db.DeleteByIDs(ctx, ids)
	}
	return nil
}

// ChunkIDs returns the deterministic vector ids for a document's chunks in a KB,
// so the control plane can delete a whole document precisely (no metadata scan).
// Must match IngestWithMeta, which sets source = the document id.
func ChunkIDs(kb, source string, chunks int) []string {
	ids := make([]string, chunks)
	for i := 0; i < chunks; i++ {
		ids[i] = docID(kb, source, i)
	}
	return ids
}

// DeleteChunks removes a document's chunk vectors by id when the backend supports
// it (managed). Falls back to DeleteBySource otherwise (qdrant/pg/es).
func (e *Engine) DeleteChunks(ctx context.Context, kb, source string, chunks int) error {
	if db, ok := e.backend.(interface {
		DeleteByIDs(context.Context, []string) error
	}); ok {
		return db.DeleteByIDs(ctx, ChunkIDs(kb, source, chunks))
	}
	return e.backend.DeleteBySource(ctx, kb, source)
}
