package probing

import (
	"context"
	"sync"
	"time"
)

type RouteHealth struct {
	RouteID         string
	OK              bool
	LatencyMS       int64
	LastError       string
	LastSuccessAt   time.Time
	LastCheckAt     time.Time
	ConsecutiveFail int
}

type CredentialHealth struct {
	CredentialID string
	OK           bool
	LastError    string
	LastCheckAt  time.Time
}

type HealthRegistry struct {
	mu          sync.RWMutex
	routes      map[string]RouteHealth
	credentials map[string]CredentialHealth
}

func NewRegistry() *HealthRegistry {
	return &HealthRegistry{
		routes:      make(map[string]RouteHealth),
		credentials: make(map[string]CredentialHealth),
	}
}

func (r *HealthRegistry) RecordRoute(h RouteHealth) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if prev, ok := r.routes[h.RouteID]; ok && !h.OK {
		h.ConsecutiveFail = prev.ConsecutiveFail + 1
	}
	if h.OK {
		h.LastSuccessAt = time.Now()
		h.ConsecutiveFail = 0
	}
	h.LastCheckAt = time.Now()
	r.routes[h.RouteID] = h
}

func (r *HealthRegistry) GetRoute(routeID string) (RouteHealth, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, ok := r.routes[routeID]
	return h, ok
}

func (r *HealthRegistry) ListRoutes() []RouteHealth {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]RouteHealth, 0, len(r.routes))
	for _, h := range r.routes {
		out = append(out, h)
	}
	return out
}

func (r *HealthRegistry) RecordCredential(h CredentialHealth) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h.LastCheckAt = time.Now()
	r.credentials[h.CredentialID] = h
}

func (r *HealthRegistry) GetCredential(id string) (CredentialHealth, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, ok := r.credentials[id]
	return h, ok
}

type Prober struct {
	Registry *HealthRegistry
	Probe    func(ctx context.Context, routeID string) RouteHealth
	Interval time.Duration
	List     func(ctx context.Context) []string
}

func (p *Prober) Run(ctx context.Context) {
	if p.Probe == nil || p.List == nil || p.Registry == nil {
		return
	}
	if p.Interval <= 0 {
		p.Interval = 5 * time.Minute
	}
	ticker := time.NewTicker(p.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, id := range p.List(ctx) {
				h := p.Probe(ctx, id)
				p.Registry.RecordRoute(h)
			}
		}
	}
}
