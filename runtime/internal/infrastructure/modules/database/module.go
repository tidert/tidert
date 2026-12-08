package database

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/dbaccess"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

var (
	setupMu    sync.Mutex
	globalApps appmgr.Manager
)

// Setup wires the app manager the module needs to describe, in an agent's
// own prompt, which databases *that specific app* has configured -
// PromptSections(scope) only receives a PromptScope (AppID/UserID/...), the
// same constraint mcp.Setup already solves by keeping a
// package-level reference set once at boot.
func Setup(apps appmgr.Manager) {
	setupMu.Lock()
	defer setupMu.Unlock()
	globalApps = apps
}

type Module struct {
	module.Base
	mgr *dbaccess.Manager
}

func New() *Module {
	m := &Module{mgr: dbaccess.NewManager(256, 30*time.Minute)}
	m.Base = module.Base{
		ID:          "database",
		Version:     "1.0.0",
		Description: "Universal database access — connect to and query any SQL or NoSQL database behind a configurable security policy, with decorated schema context.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux, domainmodule.PlatformMacOS, domainmodule.PlatformWindows,
		},
		ConfigSchema: module.SchemaFromType(&Config{}),
	}

	m.RegisterTool(module.Tool{
		Name:        "connect",
		Description: "Open (or reuse) a database connection and return its decorated schema (tables, columns, relationships, business meaning). Pass a configured connection by `name`, or — if the app allows raw DSNs — `kind`+`dsn`. Often unnecessary: configured databases are usable directly via `query`.",
		Params: []tool.ParamSpec{
			{Name: "name", Type: "string", Description: "Name of a database declared in the app config."},
			{Name: "kind", Type: "string", Description: "Engine for a raw connection: postgres|mysql|… (requires allow_raw_dsn)."},
			{Name: "dsn", Type: "string", Description: "Raw DSN for an ad-hoc connection (requires allow_raw_dsn)."},
		},
		RiskLevel: tool.RiskHigh, Tags: []string{"database"}, CLILabel: "DB connect", CLIParam: "name",
		Handler: m.connect,
	})
	m.RegisterTool(module.Tool{
		Name:        "query",
		Description: "Run a query against a connection and return the rows. Write the engine's native language (SQL for SQL databases). The security policy may enforce read-only, row caps, timeouts and PII masking. `connection` defaults to the sole configured database when there is only one.",
		Params: []tool.ParamSpec{
			{Name: "query", Type: "string", Description: "The query to run (e.g. a SELECT statement).", Required: true},
			{Name: "connection", Type: "string", Description: "Connection name or id. Optional when the app has a single configured database."},
		},
		RiskLevel: tool.RiskMedium, Tags: []string{"database"}, CLILabel: "DB query", CLIParam: "query",
		Handler: m.query,
	})
	m.RegisterTool(module.Tool{
		Name:        "disconnect",
		Description: "Close a database connection by name or id.",
		Params:      []tool.ParamSpec{{Name: "connection", Type: "string", Description: "Connection name or id to close.", Required: true}},
		RiskLevel:   tool.RiskLow, Tags: []string{"database"}, CLILabel: "DB disconnect", CLIParam: "connection",
		Handler: m.disconnect,
	})

	return m
}

func (m *Module) Stop(ctx context.Context) error {
	m.mgr.Shutdown()
	return m.Base.Stop(ctx)
}

func (m *Module) DynamicToolPrompts(domainmodule.PromptScope) map[string]string { return nil }

// PromptSections tells the agent, up front, which databases this app has
// configured and which tables it is actually allowed to see - without this,
// the agent only learns about a connection by calling connect/query first,
// which the connect tool's own description discourages doing.
func (m *Module) PromptSections(scope domainmodule.PromptScope) []domainmodule.PromptSection {
	setupMu.Lock()
	apps := globalApps
	setupMu.Unlock()
	if apps == nil || scope.AppID == "" {
		return nil
	}
	cfg, ok := appDatabaseConfig(apps, scope.AppID)
	if !ok || (len(cfg.Databases) == 0 && !cfg.AllowRawDSN) {
		return nil
	}

	var b strings.Builder
	if len(cfg.Databases) > 0 {
		names := make([]string, 0, len(cfg.Databases))
		for _, d := range cfg.Databases {
			names = append(names, d.Name)
		}
		sort.Strings(names)
		b.WriteString("This app is connected to the following database(s) via the `database` module's `query` tool (no need to `connect` first):\n")
		for _, name := range names {
			d, _ := cfg.find(name)
			b.WriteString(fmt.Sprintf("- %q (%s)", d.Name, d.Kind))
			if len(d.Security.AllowedTables) > 0 {
				tables := append([]string(nil), d.Security.AllowedTables...)
				sort.Strings(tables)
				b.WriteString(fmt.Sprintf(" — visible tables: %s", strings.Join(tables, ", ")))
			}
			if d.Security.Mode == "read_only" || d.Security.Mode == "" {
				b.WriteString(" — read-only")
			}
			b.WriteString("\n")
			for tableName, tc := range d.Schema.Tables {
				if strings.TrimSpace(tc.Description) == "" {
					continue
				}
				b.WriteString(fmt.Sprintf("  - %s: %s\n", tableName, tc.Description))
			}
		}
	}

	if cfg.AllowRawDSN {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("This app also lets you open a new ad-hoc database connection yourself with `connect`, passing `kind` and `dsn` (or `dsn_ref`) — use this when a user gives you credentials to a database that isn't pre-configured above. Ad-hoc connections are always read-only and egress-guarded. DSN formats:\n")
		b.WriteString("- postgres: postgres://user:password@host:port/dbname\n")
		b.WriteString("- mysql: mysql://user:password@host:port/dbname (or user:password@tcp(host:port)/dbname)\n")
		b.WriteString("- mongodb: mongodb://user:password@host:port/dbname\n")
		b.WriteString("- redis: redis://[user:]password@host:port[/db]\n")
	}

	if b.Len() == 0 {
		return nil
	}
	return []domainmodule.PromptSection{{
		Title:    "Connected databases",
		Content:  strings.TrimRight(b.String(), "\n"),
		Priority: 40,
	}}
}

func appDatabaseConfig(apps appmgr.Manager, appID string) (Config, bool) {
	rt, err := apps.Get(context.Background(), appID)
	if err != nil || rt == nil || rt.Definition == nil || rt.Definition.Tools == nil {
		return Config{}, false
	}
	blk, ok := rt.Definition.Tools.Modules["database"]
	if !ok {
		return Config{}, false
	}
	cfg, err := ParseConfig(blk.Config)
	if err != nil {
		return Config{}, false
	}
	return cfg, true
}

func (m *Module) connect(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		DSN    string `json:"dsn"`
		DSNRef string `json:"dsn_ref"`
	}
	_ = json.Unmarshal(raw, &p)
	cfg, _ := ParseConfig(module.ModuleConfigFrom(ctx))
	app := module.AppID(ctx)

	if strings.TrimSpace(p.Name) != "" {
		d, ok := cfg.find(p.Name)
		if !ok {
			return fail(fmt.Sprintf("no configured database named %q (have: %s)", p.Name, names(cfg))), nil
		}
		cc, err := d.toConnConfig()
		if err != nil {
			return fail(err.Error()), nil
		}
		db, err := m.mgr.Named(ctx, app, cc)
		if err != nil {
			return fail(err.Error()), nil
		}
		cat, _ := db.Schema(ctx)
		return okData(map[string]any{"connection": p.Name, "kind": cc.Kind, "schema": cat}), nil
	}

	if !cfg.AllowRawDSN {
		return fail("raw DSN connections are disabled (allow_raw_dsn=false); connect by configured name"), nil
	}
	dsn := strings.TrimSpace(p.DSN)
	if p.DSNRef != "" {
		dsn = strings.TrimSpace(os.Getenv(p.DSNRef))
	}
	if strings.TrimSpace(p.Kind) == "" || dsn == "" {
		return fail("kind and dsn (or dsn_ref) are required for a raw connection"), nil
	}
	cc := dbaccess.ConnConfig{
		Kind: p.Kind, DSN: dsn, SampleValues: true,
		Security: dbaccess.SecurityPolicy{Mode: "read_only", Egress: "guarded"},
	}
	id, db, err := m.mgr.Open(ctx, app, cc)
	if err != nil {
		return fail(err.Error()), nil
	}
	cat, _ := db.Schema(ctx)
	return okData(map[string]any{"connection": id, "kind": p.Kind, "schema": cat}), nil
}

func (m *Module) query(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Connection string `json:"connection"`
		Query      string `json:"query"`
	}
	_ = json.Unmarshal(raw, &p)
	if strings.TrimSpace(p.Query) == "" {
		return fail("query is required"), nil
	}
	cfg, _ := ParseConfig(module.ModuleConfigFrom(ctx))
	app := module.AppID(ctx)
	db, err := m.resolve(ctx, app, cfg, p.Connection)
	if err != nil {
		return fail(err.Error()), nil
	}
	res, err := db.Query(ctx, p.Query)
	if err != nil {
		return fail(err.Error()), nil
	}
	return tool.Result{
		Success: true,
		Data:    map[string]any{"columns": res.Columns, "rows": res.Rows, "row_count": res.RowCount, "truncated": res.Truncated},
		Display: &tool.DisplayHint{Type: "json", Title: "DB query"},
	}, nil
}

func (m *Module) disconnect(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Connection string `json:"connection"`
	}
	_ = json.Unmarshal(raw, &p)
	if err := m.mgr.Close(module.AppID(ctx), p.Connection); err != nil {
		return fail(err.Error()), nil
	}
	return okData(map[string]any{"connection": p.Connection, "closed": true}), nil
}

func (m *Module) resolve(ctx context.Context, app string, cfg Config, conn string) (dbaccess.DB, error) {
	conn = strings.TrimSpace(conn)
	if conn == "" {
		if len(cfg.Databases) == 1 {
			conn = cfg.Databases[0].Name
		} else {
			return nil, fmt.Errorf("connection is required (configured: %s)", names(cfg))
		}
	}
	if d, ok := cfg.find(conn); ok {
		cc, err := d.toConnConfig()
		if err != nil {
			return nil, err
		}
		return m.mgr.Named(ctx, app, cc)
	}
	if db, ok := m.mgr.Get(app, conn); ok {
		return db, nil
	}
	return nil, fmt.Errorf("unknown connection %q", conn)
}

func names(cfg Config) string {
	out := make([]string, 0, len(cfg.Databases))
	for _, d := range cfg.Databases {
		out = append(out, d.Name)
	}
	return strings.Join(out, ", ")
}

func okData(data map[string]any) tool.Result { return tool.Result{Success: true, Data: data} }
func fail(msg string) tool.Result            { return tool.Result{Success: false, Error: msg} }
