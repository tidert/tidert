package appdb

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type SQLResult struct {
	Rows        []map[string]any `json:"rows,omitempty"`
	RowsWritten int64            `json:"rows_written,omitempty"`
}

type Resolvers struct {
	RunSQL func(ctx context.Context, appID, sessionID, userID, sql string) (*SQLResult, error)
}

var (
	setupMu   sync.Mutex
	resolvers Resolvers
)

func Setup(r Resolvers) {
	setupMu.Lock()
	defer setupMu.Unlock()
	resolvers = r
}

func currentResolvers() Resolvers {
	setupMu.Lock()
	defer setupMu.Unlock()
	return resolvers
}

type Module struct {
	module.Base
}

func New() *Module {
	m := &Module{}
	m.Base = module.Base{
		ID:          "appdb",
		Version:     "1.0.0",
		Description: "Run SQL against the app's own database: a SQLite file the runtime keeps with the app. Nothing to connect.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux, domainmodule.PlatformMacOS, domainmodule.PlatformWindows,
		},
	}
	m.RegisterTool(module.Tool{
		Name:        "run_sql",
		Description: "Run SQL against THIS app's own database, a SQLite file the runtime keeps with the app (nothing for the user to connect: no account, no keys, no URL). Use it for everything: CREATE/ALTER/DROP TABLE, indexes, and reads/writes (INSERT/UPDATE/DELETE/SELECT). Full SQLite (joins, indexes, transactions, JSON, full-text search). SELECT returns the rows. The database is created on first use and is shared with the app's functions (ctx.db). Several statements separated by ';' are allowed for schema work.",
		Params: []tool.ParamSpec{
			{Name: "sql", Type: "string", Description: "The SQL to run. Several statements separated by ';' are allowed for schema work.", Required: true},
		},
		RiskLevel: tool.RiskHigh, Tags: []string{"appdb", "database"},
		CLILabel: "App database SQL", CLIParam: "sql",
		Handler: m.runSQL,
	})
	return m
}

func (m *Module) DynamicToolPrompts(domainmodule.PromptScope) map[string]string { return nil }

func (m *Module) PromptSections(scope domainmodule.PromptScope) []domainmodule.PromptSection {
	if scope.AppID == "" {
		return nil
	}
	return []domainmodule.PromptSection{{
		Title:    "Built-in database (zero setup)",
		Content:  "This app has its OWN database: a SQLite file the runtime keeps with the app, created on first use by `appdb.run_sql`. There is NOTHING for the user to connect: no account, no API keys, no URL. NEVER ask the user for database credentials. Use `appdb.run_sql` to create tables and read/write data; the app's functions reach the same database with `ctx.db.query`.",
		Priority: 40,
	}}
}

func (m *Module) runSQL(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		SQL   string `json:"sql"`
		Query string `json:"query"`
	}
	_ = json.Unmarshal(raw, &p)
	sql := strings.TrimSpace(p.SQL)
	if sql == "" {
		sql = strings.TrimSpace(p.Query)
	}
	if sql == "" {
		return fail("sql is required"), nil
	}
	id, _ := tool.IdentityFromContext(ctx)
	if id.SessionID == "" {
		return fail("no session in context"), nil
	}
	r := currentResolvers()
	if r.RunSQL == nil {
		return fail("appdb module is not wired on this daemon"), nil
	}
	res, err := r.RunSQL(ctx, id.AppID, id.SessionID, id.UserID, sql)
	if err != nil {
		return fail(err.Error()), nil
	}
	data := map[string]any{}
	if res != nil {
		data["rows"] = res.Rows
		data["rows_written"] = res.RowsWritten
	}
	return tool.Result{
		Success: true,
		Data:    data,
		Display: &tool.DisplayHint{Type: "json", Title: "App database"},
	}, nil
}

func fail(msg string) tool.Result { return tool.Result{Success: false, Error: msg} }
