package modulescope

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

type Module struct {
	ID     string
	Hosts  []string `json:"hosts"`
	Apps   []string `json:"apps"`
	Tables []string `json:"tables"`
}

type Registry struct {
	modules []Module
	byHost  map[string]string
	appOf   map[string]string
}

func Parse(raw string) (*Registry, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var in map[string]Module
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return nil, err
	}
	reg := &Registry{byHost: map[string]string{}, appOf: map[string]string{}}
	ids := make([]string, 0, len(in))
	for id := range in {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		m := in[id]
		m.ID = id
		for _, h := range m.Hosts {
			reg.byHost[strings.ToLower(strings.TrimSpace(h))] = id
		}
		for _, a := range m.Apps {
			reg.appOf[strings.TrimSpace(a)] = id
		}
		reg.modules = append(reg.modules, m)
	}
	return reg, nil
}

func (r *Registry) ModuleForRequest(req *http.Request) string {
	if r == nil || req == nil {
		return ""
	}
	for _, raw := range []string{req.Header.Get("Origin"), req.Header.Get("Referer")} {
		if raw == "" {
			continue
		}
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			return r.byHost[strings.ToLower(u.Hostname())]
		}
	}
	return ""
}

func (r *Registry) tableOwner(table string) string {
	for _, m := range r.modules {
		for _, pattern := range m.Tables {
			if ok, _ := path.Match(pattern, table); ok {
				return m.ID
			}
		}
	}
	return ""
}

func (r *Registry) appOwner(app string) string {
	return r.appOf[app]
}

type moduleKey struct{}

func WithModule(ctx context.Context, module string) context.Context {
	return context.WithValue(ctx, moduleKey{}, module)
}

func ModuleOf(ctx context.Context) string {
	v, _ := ctx.Value(moduleKey{}).(string)
	return v
}

func (r *Registry) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if m := r.ModuleForRequest(req); m != "" {
			req = req.WithContext(WithModule(req.Context(), m))
		}
		next.ServeHTTP(w, req)
	})
}

type Hit struct {
	Module string
	Table  string
	Route  string
	Owner  string
	Rows   int64
}

type Observer struct {
	reg    *Registry
	mu     sync.Mutex
	counts map[[4]string]int64
}

func NewObserver(reg *Registry) *Observer {
	return &Observer{reg: reg, counts: map[[4]string]int64{}}
}

func (o *Observer) Register(gdb *gorm.DB) error {
	return gdb.Callback().Query().After("gorm:query").Register("modulescope:observe", o.afterQuery)
}

func (o *Observer) afterQuery(db *gorm.DB) {
	defer func() { _ = recover() }()
	st := db.Statement
	if st == nil || st.Context == nil || db.Error != nil {
		return
	}
	module := ModuleOf(st.Context)
	if module == "" {
		return
	}
	table := st.Table
	if table == "" && st.Schema != nil {
		table = st.Schema.Table
	}
	if table == "" {
		return
	}
	route := ""
	if rc := chi.RouteContext(st.Context); rc != nil {
		route = rc.RoutePattern()
	}
	if owner := o.reg.tableOwner(table); owner != "" {
		if owner != module && db.RowsAffected > 0 {
			o.add(module, table, route, owner, db.RowsAffected)
		}
		return
	}
	if st.Schema == nil || st.Schema.LookUpField("AppID") == nil {
		return
	}
	field := st.Schema.LookUpField("AppID")
	foreign := map[string]int64{}
	visit := func(v reflect.Value) {
		app, zero := field.ValueOf(st.Context, v)
		if zero {
			return
		}
		s, _ := app.(string)
		if owner := o.reg.appOwner(s); owner != "" && owner != module {
			foreign[owner]++
		}
	}
	rv := st.ReflectValue
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			visit(reflect.Indirect(rv.Index(i)))
		}
	case reflect.Struct:
		if db.RowsAffected > 0 {
			visit(rv)
		}
	}
	for owner, n := range foreign {
		o.add(module, table, route, owner, n)
	}
}

func (o *Observer) add(module, table, route, owner string, n int64) {
	o.mu.Lock()
	o.counts[[4]string{module, table, route, owner}] += n
	o.mu.Unlock()
}

func (o *Observer) Drain() []Hit {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]Hit, 0, len(o.counts))
	for k, n := range o.counts {
		out = append(out, Hit{Module: k[0], Table: k[1], Route: k[2], Owner: k[3], Rows: n})
	}
	o.counts = map[[4]string]int64{}
	sort.Slice(out, func(i, j int) bool { return out[i].Rows > out[j].Rows })
	return out
}

func (o *Observer) Report(ctx context.Context, every time.Duration, logger *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, h := range o.Drain() {
				logger.Warn("module scope: would hide", "module", h.Module, "table", h.Table, "route", h.Route, "owner", h.Owner, "rows", h.Rows)
			}
		}
	}
}
