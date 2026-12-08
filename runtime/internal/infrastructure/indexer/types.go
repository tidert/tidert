package indexer

import (
	"context"
	"fmt"
	"sync"
	"time"
)

type Document struct {
	ID   string
	Text string
	// Bytes carries a raw binary payload (e.g. a crawled PDF/DOCX) when Text is
	// empty; the caller extracts text by the type in Meta["ext"]. Nil for text.
	Bytes []byte
	Meta  map[string]any
}

type Trigger struct {
	Type  string         `json:"type"`
	Every time.Duration  `json:"-"`
	Cron  string         `json:"cron,omitempty"`
	Opts  map[string]any `json:"opts,omitempty"`
}

type SourceSpec struct {
	Name      string
	Type      string
	KB        string
	Owner     string
	CursorDSN string
	Opts      map[string]any
	Triggers  []Trigger
}

type Caps struct {
	Walk  bool
	Watch bool
}

type Connector interface {
	Type() string
	Capabilities() Caps
	Walk(ctx context.Context, spec SourceSpec, emit func(Document) error) error
	Watch(ctx context.Context, spec SourceSpec, sink Sink, cur Cursor) error
}

type Sink interface {
	Upsert(ctx context.Context, kb string, docs []Document) error
	Delete(ctx context.Context, kb, id string) error
}

type Cleanupable interface {
	Cleanup(ctx context.Context, spec SourceSpec) error
}

type Cursor interface {
	Load(key string) ([]byte, error)
	Save(key string, state []byte) error
}

type Locker interface {
	Acquire(ctx context.Context, key string) (release func(), ok bool)
}

var (
	regMu    sync.RWMutex
	registry = map[string]Connector{}
)

func Register(c Connector) {
	regMu.Lock()
	registry[c.Type()] = c
	regMu.Unlock()
}

func connectorFor(typ string) (Connector, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	c, ok := registry[typ]
	return c, ok
}

// Walk runs a one-shot crawl/scan of spec's source, emitting each document to
// emit. It exposes the registered connector's Walk to callers outside the
// indexer service loop — e.g. one-shot website ingestion into a knowledge base.
func Walk(ctx context.Context, spec SourceSpec, emit func(Document) error) error {
	conn, ok := connectorFor(spec.Type)
	if !ok {
		return fmt.Errorf("indexer: no connector for source type %q", spec.Type)
	}
	if !conn.Capabilities().Walk {
		return fmt.Errorf("indexer: connector %q does not support one-shot walk", spec.Type)
	}
	return conn.Walk(ctx, spec, emit)
}
