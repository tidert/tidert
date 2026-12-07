package rag

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"strings"
)

// appNS derives a short, deterministic, backend-safe namespace for an app.
// It is a hash rather than the raw app id because app ids are not
// guaranteed to be safe collection/table/index name components on every
// backend, and hashing keeps the prefix a fixed, small size.
func appNS(appID string) string {
	sum := sha1.Sum([]byte(appID))
	return "a" + hex.EncodeToString(sum[:8])
}

// ResolveScopeNS maps an owner scope ("team:<id>" | "user:<id>", extensible) to
// a deterministic backend-safe namespace — the single scope→namespace resolver
// for workspace KBs (Silo per scope). Kept alongside appNS so Team can grow into
// Enterprise (new prefix) without touching the query path.
func ResolveScopeNS(ownerScope string) string {
	sum := sha1.Sum([]byte(ownerScope))
	return "s" + hex.EncodeToString(sum[:8])
}

// nsBackend scopes every kb name passed to the underlying VectorBackend to
// one app's namespace, so two apps that both use (or default to) the same
// kb name never read or write the same physical collection/table/index.
// Without this, apps sharing a backend (the normal cloud deployment) can
// see each other's documents — see zz_tenant_iso_test.go.
type nsBackend struct {
	inner  VectorBackend
	prefix string // e.g. "a1a2b3c4d5e6f708__"
}

// newNamespacedBackend wraps inner so every kb argument is scoped to appID.
func newNamespacedBackend(inner VectorBackend, appID string) VectorBackend {
	return newPrefixedBackend(inner, appNS(appID))
}

// newPrefixedBackend wraps inner with an explicit namespace prefix (appNS or
// ResolveScopeNS). If inner also implements KeywordSearcher, so does the result.
func newPrefixedBackend(inner VectorBackend, ns string) VectorBackend {
	base := nsBackend{inner: inner, prefix: ns + "__"}
	if ks, ok := inner.(KeywordSearcher); ok {
		return &nsKeywordBackend{nsBackend: base, ks: ks}
	}
	return &base
}

func (n *nsBackend) ns(kb string) string { return n.prefix + kb }

// DeleteByIDs forwards to the inner backend when it supports id-based deletion
// (managed). Vector ids are globally unique, so no namespace prefixing applies.
func (n *nsBackend) DeleteByIDs(ctx context.Context, ids []string) error {
	if db, ok := n.inner.(interface {
		DeleteByIDs(context.Context, []string) error
	}); ok {
		return db.DeleteByIDs(ctx, ids)
	}
	return nil
}

// DeleteByIDsNS forwards the namespace (shard key) to the inner backend.
func (n *nsBackend) DeleteByIDsNS(ctx context.Context, ns string, ids []string) error {
	if db, ok := n.inner.(interface {
		DeleteByIDsNS(context.Context, string, []string) error
	}); ok {
		return db.DeleteByIDsNS(ctx, ns, ids)
	}
	return n.DeleteByIDs(ctx, ids)
}

func (n *nsBackend) EnsureKB(ctx context.Context, kb string, dim int) error {
	return n.inner.EnsureKB(ctx, n.ns(kb), dim)
}

func (n *nsBackend) DeleteKB(ctx context.Context, kb string) error {
	return n.inner.DeleteKB(ctx, n.ns(kb))
}

// ListKBs returns only the kb names that belong to this app's namespace,
// with the namespace prefix stripped back off.
func (n *nsBackend) ListKBs(ctx context.Context) ([]string, error) {
	all, err := n.inner.ListKBs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for _, name := range all {
		if rest, ok := strings.CutPrefix(name, n.prefix); ok {
			out = append(out, rest)
		}
	}
	return out, nil
}

func (n *nsBackend) CountKB(ctx context.Context, kb string) (int, error) {
	return n.inner.CountKB(ctx, n.ns(kb))
}

func (n *nsBackend) KBInfo(ctx context.Context, kb string) (KBStats, error) {
	return n.inner.KBInfo(ctx, n.ns(kb))
}

func (n *nsBackend) Upsert(ctx context.Context, kb string, docs []Document) error {
	return n.inner.Upsert(ctx, n.ns(kb), docs)
}

func (n *nsBackend) DeleteBySource(ctx context.Context, kb, source string) error {
	return n.inner.DeleteBySource(ctx, n.ns(kb), source)
}

func (n *nsBackend) Search(ctx context.Context, kb string, vector []float32, topK int, filter Filter) ([]SearchHit, error) {
	return n.inner.Search(ctx, n.ns(kb), vector, topK, filter)
}

func (n *nsBackend) Scan(ctx context.Context, kb string) ([]Document, error) {
	return n.inner.Scan(ctx, n.ns(kb))
}

func (n *nsBackend) Close() error {
	return n.inner.Close()
}

type nsKeywordBackend struct {
	nsBackend
	ks KeywordSearcher
}

func (n *nsKeywordBackend) KeywordSearch(ctx context.Context, kb, query string, topK int, filter Filter) ([]SearchHit, error) {
	return n.ks.KeywordSearch(ctx, n.ns(kb), query, topK, filter)
}
