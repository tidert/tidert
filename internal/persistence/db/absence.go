package db

import (
	"context"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	absenceLoadTimeout = 2 * time.Second
	absenceMaxValues   = 1_000_000
)

var absenceColumns = map[string][]string{
	"channel_member_sessions": {"member_session"},
	"whatsapp_threads":        {"session_id"},
	"telegram_threads":        {"session_id"},
	"meta_threads":            {"session_id"},
	"session_identities":      {"session_id"},
	"message_quotes":          {"session_id"},
	"agent_msg_correlations":  {"target_session"},
	"team_members":            {"user_id"},
	"kb_grants":               {"app_id"},
	"user_preferences":        {"user_id"},
	"user_credentials":        {"user_id"},
	"user_app_model_default":  {"user_id"},
	"managed_mcp_servers":     {"user_id"},
}

const absencePlugin = "fluxrt:absence"

type absenceFilter struct {
	root    *gorm.DB
	armed   atomic.Bool
	dsn     string
	logger  *slog.Logger
	trusted sync.Once
	read    func(*gorm.DB)
	write   func(*gorm.DB)
	begin   func(*gorm.DB)
	columns map[string]map[string]*absenceColumn
}

type absenceColumn struct {
	mu      sync.RWMutex
	loaded  bool
	off     bool
	blind   bool
	writing int
	values  map[string]struct{}
}

func useAbsenceFilter(root *gorm.DB) error {
	f := &absenceFilter{root: root, columns: make(map[string]map[string]*absenceColumn, len(absenceColumns))}
	for table, names := range absenceColumns {
		f.columns[table] = make(map[string]*absenceColumn, len(names))
		for _, name := range names {
			f.columns[table][name] = &absenceColumn{values: map[string]struct{}{}}
		}
	}
	cb := root.Callback()
	f.begin = cb.Update().Get("gorm:begin_transaction")
	f.read, f.write = cb.Query().Get("gorm:query"), cb.Update().Get("gorm:update")
	if err := cb.Create().After("gorm:before_create").Before("gorm:create").Register("absence:create", f.onCreate); err != nil {
		return err
	}
	if err := cb.Update().After("gorm:before_update").Before("gorm:update").Register("absence:update", f.onUpdate); err != nil {
		return err
	}
	if err := cb.Raw().Before("gorm:raw").Register("absence:raw", f.onRaw); err != nil {
		return err
	}
	if err := cb.Raw().After("gorm:raw").Register("absence:raw_done", f.onRawDone); err != nil {
		return err
	}
	if err := cb.Update().Replace("gorm:begin_transaction", f.beginUpdate); err != nil {
		return err
	}
	if err := cb.Update().Replace("gorm:update", f.update); err != nil {
		return err
	}
	if err := cb.Query().Replace("gorm:query", f.query); err != nil {
		return err
	}
	return root.Use(f)
}

func (f *absenceFilter) Name() string { return absencePlugin }

func (f *absenceFilter) Initialize(*gorm.DB) error { return nil }

func Absent(conn *gorm.DB, table, column, value string) bool {
	if conn == nil || conn.Config == nil {
		return false
	}
	f, ok := conn.Config.Plugins[absencePlugin].(*absenceFilter)
	if !ok || !f.armed.Load() {
		return false
	}
	c := f.columns[table][column]
	return c != nil && c.absent(f.root, table, column, value)
}

func TrustAbsence(root *gorm.DB) {
	if root == nil || root.Config == nil {
		return
	}
	if f, ok := root.Config.Plugins[absencePlugin].(*absenceFilter); ok {
		f.trusted.Do(func() {
			if f.dsn != "" {
				startChangeFeed(root, f, f.dsn, f.logger)
				return
			}
			f.armed.Store(true)
		})
	}
}

func (f *absenceFilter) beginUpdate(db *gorm.DB) {
	if !f.updatesNothing(db) {
		f.begin(db)
	}
}

func (f *absenceFilter) updatesNothing(db *gorm.DB) bool {
	return db.Error == nil && !db.DryRun && db.Statement.SQL.Len() == 0 && f.provesEmpty(db.Statement)
}

func (f *absenceFilter) update(db *gorm.DB) {
	if f.updatesNothing(db) {
		db.RowsAffected = 0
		return
	}
	f.write(db)
}

func (f *absenceFilter) query(db *gorm.DB) {
	if db.Error == nil && !db.DryRun {
		if db.Statement.SQL.Len() > 0 {
			f.onRaw(db)
			f.read(db)
			f.onRawDone(db)
			return
		}
		if f.provesEmpty(db.Statement) {
			emptyResult(db)
			return
		}
	}
	f.read(db)
}

func emptyResult(db *gorm.DB) {
	db.RowsAffected = 0
	if n, ok := db.Statement.Dest.(*int64); ok && selectsExpression(db.Statement) {
		*n, db.RowsAffected = 0, 1
		return
	}
	if v := reflect.Indirect(reflect.ValueOf(db.Statement.Dest)); v.Kind() == reflect.Slice && v.CanSet() && v.Type().Elem().Kind() != reflect.Map {
		v.Set(reflect.MakeSlice(v.Type(), 0, 0))
	}
	if db.Statement.RaiseErrorOnNotFound {
		db.AddError(gorm.ErrRecordNotFound)
	}
}

func (f *absenceFilter) provesEmpty(stmt *gorm.Statement) bool {
	tracked := f.columns[stmt.Table]
	if tracked == nil || !f.armed.Load() || stmt.TableExpr != nil || !keepsBase(stmt) || !plainSelect(stmt) {
		return false
	}
	for _, name := range []string{"FROM", "GROUP BY"} {
		if c, ok := stmt.Clauses[name]; ok && c.Expression != nil {
			return false
		}
	}
	where, ok := stmt.Clauses["WHERE"].Expression.(clause.Where)
	if !ok {
		return false
	}
	for _, expr := range where.Exprs {
		if _, or := expr.(clause.OrConditions); or {
			return false
		}
	}
	for _, expr := range where.Exprs {
		name, value, ok := equality(stmt.Table, expr)
		if !ok {
			continue
		}
		if column := tracked[name]; column != nil && column.absent(f.root, stmt.Table, name, value) {
			return true
		}
	}
	return false
}

func keepsBase(stmt *gorm.Statement) bool {
	for _, join := range stmt.Joins {
		name := strings.ToUpper(strings.TrimSpace(join.Name))
		if strings.HasPrefix(name, "RIGHT") || strings.HasPrefix(name, "FULL") || strings.HasPrefix(name, "NATURAL") || join.JoinType == clause.RightJoin {
			return false
		}
	}
	return true
}

func selectsExpression(stmt *gorm.Statement) bool {
	switch e := stmt.Clauses["SELECT"].Expression.(type) {
	case clause.Expr:
		return true
	case clause.Select:
		return e.Expression != nil
	}
	return false
}

func plainSelect(stmt *gorm.Statement) bool {
	for _, s := range stmt.Selects {
		if strings.ContainsRune(s, '(') {
			return false
		}
	}
	c, ok := stmt.Clauses["SELECT"]
	if !ok {
		return true
	}
	expression := c.Expression
	if sel, ok := expression.(clause.Select); ok {
		if sel.Expression == nil {
			return true
		}
		expression = sel.Expression
	}
	expr, ok := expression.(clause.Expr)
	if !ok {
		return false
	}
	_, counts := stmt.Dest.(*int64)
	return counts && strings.HasPrefix(strings.ToLower(expr.SQL), "count(")
}

var equalityPattern = regexp.MustCompile("(?i)^\\s*\\(?\\s*(?:[`\"]?(\\w+)[`\"]?\\.)?[`\"]?(\\w+)[`\"]?\\s*=\\s*\\?\\s*(?:$|\\)\\s*$|and\\s)")
var orPattern = regexp.MustCompile(`(?i)\bor\b`)

func equality(table string, expr clause.Expression) (column, value string, ok bool) {
	switch e := expr.(type) {
	case clause.Expr:
		if len(e.Vars) == 0 || parsedEquality(e.SQL).or {
			return "", "", false
		}
		m := parsedEquality(e.SQL)
		if m.column == "" || (m.table != "" && m.table != table) {
			return "", "", false
		}
		value, ok = text(e.Vars[0])
		return m.column, value, ok
	case clause.Eq:
		switch c := e.Column.(type) {
		case string:
			column = c
		case clause.Column:
			if c.Raw || (c.Table != "" && c.Table != clause.CurrentTable && c.Table != table) {
				return "", "", false
			}
			column = c.Name
		default:
			return "", "", false
		}
		value, ok = text(e.Value)
		return column, value, ok
	}
	return "", "", false
}

type equalityShape struct {
	table, column string
	or            bool
}

const maxParsedEqualities = 4096

var parsedEqualities sync.Map

func parsedEquality(sql string) equalityShape {
	if v, ok := parsedEqualities.Load(sql); ok {
		return v.(equalityShape)
	}
	shape := equalityShape{or: orPattern.MatchString(sql)}
	if m := equalityPattern.FindStringSubmatch(sql); m != nil {
		shape.table, shape.column = m[1], m[2]
	}
	if parsedCount.Add(1) <= maxParsedEqualities {
		parsedEqualities.Store(sql, shape)
	}
	return shape
}

var parsedCount atomic.Int64

func text(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok && s != ""
}

func (c *absenceColumn) absent(root *gorm.DB, table, name, value string) bool {
	c.mu.RLock()
	loaded, off := c.loaded, c.off || c.blind || c.writing > 0
	_, present := c.values[value]
	c.mu.RUnlock()
	if off || present {
		return false
	}
	if loaded {
		return true
	}
	c.load(root, table, name)
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, present = c.values[value]
	return c.loaded && !c.off && !c.blind && c.writing == 0 && !present
}

func (c *absenceColumn) load(root *gorm.DB, table, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded || c.off || c.blind || c.writing > 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), absenceLoadTimeout)
	defer cancel()
	var found []string
	err := root.Session(&gorm.Session{NewDB: true, Context: ctx}).
		Raw("SELECT DISTINCT "+name+" FROM "+table+" WHERE "+name+" IS NOT NULL AND "+name+" <> '' LIMIT ?", absenceMaxValues+1).
		Scan(&found).Error
	if err != nil || len(found) > absenceMaxValues {
		c.off = true
		c.values = nil
		return
	}
	for _, v := range found {
		c.values[v] = struct{}{}
	}
	c.loaded = true
}

func (c *absenceColumn) add(v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.off {
		return
	}
	switch s := v.(type) {
	case nil:
	case string:
		if s != "" {
			c.values[s] = struct{}{}
		}
	case *string:
		if s != nil && *s != "" {
			c.values[*s] = struct{}{}
		}
	default:
		c.off = true
		c.values = nil
	}
	if len(c.values) > absenceMaxValues {
		c.off = true
		c.values = nil
	}
}

func (f *absenceFilter) onCreate(db *gorm.DB) {
	f.record(db.Statement, db.Statement.ReflectValue)
	if conflict, ok := db.Statement.Clauses["ON CONFLICT"].Expression.(clause.OnConflict); ok {
		for _, set := range conflict.DoUpdates {
			if column := f.columns[db.Statement.Table][set.Column.Name]; column != nil {
				if _, excluded := set.Value.(clause.Column); !excluded {
					column.add(set.Value)
				}
			}
		}
	}
}

func (f *absenceFilter) onUpdate(db *gorm.DB) {
	tracked := f.columns[db.Statement.Table]
	if tracked == nil {
		return
	}
	if _, ok := db.Statement.Clauses["SET"]; ok {
		f.disable(db.Statement.Table)
		return
	}
	f.record(db.Statement, reflect.ValueOf(db.Statement.Dest))
	f.record(db.Statement, db.Statement.ReflectValue)
}

func (f *absenceFilter) record(stmt *gorm.Statement, v reflect.Value) {
	tracked := f.columns[stmt.Table]
	if tracked == nil {
		return
	}
	for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
		v = v.Elem()
	}
	if !v.IsValid() {
		return
	}
	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			f.record(stmt, v.Index(i))
		}
	case reflect.Map:
		values, ok := v.Interface().(map[string]any)
		if !ok {
			f.disable(stmt.Table)
			return
		}
		for name, column := range tracked {
			for key, value := range values {
				if strings.EqualFold(key, name) || sameField(stmt, key, name) {
					column.add(value)
				}
			}
		}
	case reflect.Struct:
		if stmt.Schema == nil || v.Type() != stmt.Schema.ModelType {
			f.disable(stmt.Table)
			return
		}
		for name, column := range tracked {
			if field := stmt.Schema.LookUpField(name); field != nil {
				value, _ := field.ValueOf(stmt.Context, v)
				column.add(value)
			}
		}
	default:
		f.disable(stmt.Table)
	}
}

func sameField(stmt *gorm.Statement, key, name string) bool {
	if stmt.Schema == nil {
		return false
	}
	field := stmt.Schema.LookUpField(key)
	return field != nil && field.DBName == name
}

func (f *absenceFilter) rawTables(db *gorm.DB) []string {
	if !f.armed.Load() {
		return nil
	}
	sql := strings.ToLower(strings.TrimSpace(db.Statement.SQL.String()))
	if strings.HasPrefix(sql, "select") && !strings.Contains(sql, ";") {
		return nil
	}
	var out []string
	for table := range f.columns {
		if strings.Contains(sql, table) {
			out = append(out, table)
		}
	}
	return out
}

func (f *absenceFilter) onRaw(db *gorm.DB) {
	_, transaction := db.Statement.ConnPool.(gorm.TxCommitter)
	for _, table := range f.rawTables(db) {
		if transaction {
			f.disable(table)
			continue
		}
		for _, column := range f.columns[table] {
			column.mu.Lock()
			column.writing++
			column.loaded = false
			column.mu.Unlock()
		}
	}
}

func (f *absenceFilter) onRawDone(db *gorm.DB) {
	if _, transaction := db.Statement.ConnPool.(gorm.TxCommitter); transaction {
		return
	}
	for _, table := range f.rawTables(db) {
		for _, column := range f.columns[table] {
			column.mu.Lock()
			column.writing--
			column.mu.Unlock()
		}
	}
}

func (f *absenceFilter) disable(table string) {
	for _, column := range f.columns[table] {
		column.mu.Lock()
		column.off = true
		column.values = nil
		column.mu.Unlock()
	}
}
