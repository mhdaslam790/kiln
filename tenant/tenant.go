// Package tenant keeps each customer's rows separate in a shared database
// (multi-tenancy by a tenant column).
//
// Turn it on with one line, and put the tenant in the request's context,
// usually in the middleware that authenticates the request:
//
//	db := orm.Open(sqlDB, dialect.Postgres(), tenant.Plugin("tenant_id"))
//
//	ctx = tenant.With(ctx, "acme")
//	users.FindAll(ctx)                  // ... WHERE users.tenant_id = 'acme'
//	users.Insert(ctx, &u)               // sets u.TenantID = "acme"
//	users.FindAll(context.Background()) // tenant.ErrNoTenant
//
// It applies to every table with the tenant column, whatever struct reads
// it: joined tables and sub-queries are filtered too, and upserts only
// update rows of the same tenant. Other tables are not touched. It fails
// safe: without a tenant in the context, queries on tenant tables return
// ErrNoTenant instead of running unfiltered. Use Bypass for admin tools and
// background jobs that work across tenants.
//
// Not filtered: raw SQL (db.Query, db.Exec, q.SQL, q.Expr) and
// many-to-many join tables. The added condition is part of the SQL, so it
// shows up in logs and query plans.
package tenant

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

var (
	// ErrNoTenant is returned for a query or write on a tenant table when
	// the context has no tenant and is not a Bypass context.
	ErrNoTenant = errors.New("tenant: no tenant in context")
	// ErrCrossTenant is returned when a write would put a record in, or
	// move it to, a tenant other than the context's.
	ErrCrossTenant = errors.New("tenant: record belongs to another tenant")
	// ErrNoTransaction is returned with WithRLS for a query on a tenant
	// table outside a transaction: the database only knows the tenant
	// inside one, so the query would see no rows.
	ErrNoTransaction = errors.New("tenant: row-level security needs a transaction; wrap the work in db.Transaction")
)

type ctxKey struct{}

// bypass is stored under ctxKey by Bypass.
type bypass struct{}

// With returns a context for the given tenant id. The id may be any value
// the tenant column accepts (string, integer, UUID type, ...).
func With(ctx context.Context, id any) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// From returns the tenant id carried by ctx.
func From(ctx context.Context) (id any, ok bool) {
	v := ctx.Value(ctxKey{})
	if v == nil {
		return nil, false
	}
	if _, isBypass := v.(bypass); isBypass {
		return nil, false
	}
	return v, true
}

// Bypass returns a context in which tenant filtering is off, for admin
// tools and background jobs that work across tenants. Inserts made with it
// must set the tenant column themselves.
func Bypass(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxKey{}, bypass{})
}

// Option configures the plugin.
type Option func(*plugin)

// WithRLS adds PostgreSQL row-level security as a second line of defence:
// every transaction tells the database its tenant, and policies on the
// tenant tables (generated into your migrations by `kiln tenant rls`)
// make PostgreSQL itself refuse other tenants' rows, even for raw SQL and
// code paths that forget the filter.
//
// With RLS the database only knows the tenant inside a transaction, so
// queries on tenant tables must run in one (typically one per request in
// your middleware); outside one they return ErrNoTransaction. Policies do
// not apply to superusers or roles with BYPASSRLS: connect the app as an
// ordinary role. PostgreSQL only; Plugin panics with another dialect.
//
// The policies have no bypass switch, so Bypass needs a connection as a
// role with BYPASSRLS: open a second *orm.DB for admin tools and jobs,
//
//	db := orm.Open(appSQL, dialect.Postgres(), tenant.Plugin("tenant_id", tenant.WithRLS()))
//	admin := orm.Open(adminSQL, dialect.Postgres(), tenant.Plugin("tenant_id")) // BYPASSRLS role
//
// and Bypass on db returns ErrBypassRole. What RLS guards against: queries
// that forget the tenant (raw SQL, missed code paths). What it doesn't:
// SQL that sets app.tenant_id to another tenant's id itself, such as
// injected SQL that knows or guesses that id.
func WithRLS() Option { return func(p *plugin) { p.rls = true } }

// Plugin returns the option that enables tenant filtering on every model
// with the given column.
func Plugin(column string, opts ...Option) orm.Option {
	p := &plugin{column: column}
	for _, o := range opts {
		o(p)
	}
	return func(db *orm.DB) {
		p.db = db
		if !p.rls {
			orm.Use(p)(db)
			return
		}
		if db.Dialect().Kind() != dialect.KindPostgres {
			panic("tenant: WithRLS needs PostgreSQL, not " + string(db.Dialect().Kind()))
		}
		orm.Use(&rlsPlugin{plugin: p})(db)
	}
}

type plugin struct {
	column    string
	qualified sync.Map // table -> "table.column"; bounded by the number of tables
	tables    sync.Map // table -> bool: has the column (asked once, for tables whose model lacks it)
	rls       bool
	db        *orm.DB
}

func (p *plugin) Name() string { return "tenant" }

// lookup returns the context's tenant: (id, false, nil), (nil, true, nil)
// for a Bypass context, or ErrNoTenant.
func lookup(ctx context.Context) (id any, bypassed bool, err error) {
	switch v := ctx.Value(ctxKey{}).(type) {
	case nil:
		return nil, false, ErrNoTenant
	case bypass:
		return nil, true, nil
	default:
		return v, false, nil
	}
}

func (p *plugin) applies(m *orm.ModelInfo) bool {
	if m == nil {
		return false
	}
	_, ok := m.Column(p.column)
	return ok
}

// tenantTable reports whether table has the tenant column. A model with
// the column answers at no cost. Otherwise (a struct without the tenant
// field, such as a read model, or a query on a table no model was loaded
// for) the database is asked once per table: the filter is SQL and needs
// no struct field, so such reads must be filtered too.
func (p *plugin) tenantTable(ctx context.Context, table string, m *orm.ModelInfo) (bool, error) {
	if p.applies(m) {
		return true, nil
	}
	if table == "" {
		return false, nil
	}
	if v, ok := p.tables.Load(table); ok {
		return v.(bool), nil
	}
	has, err := p.hasColumn(ctx, table)
	if err != nil {
		return false, fmt.Errorf("tenant: checking whether %s has %s: %w", table, p.column, err)
	}
	p.tables.Store(table, has)
	return has, nil
}

// hasColumn asks the database whether table (optionally schema.table) has
// the tenant column.
func (p *plugin) hasColumn(ctx context.Context, table string) (bool, error) {
	schemaName, name := "", table
	if i := strings.LastIndexByte(table, '.'); i >= 0 {
		schemaName, name = table[:i], table[i+1:]
	}
	var query string
	args := []any{name, p.column}
	switch p.db.Dialect().Kind() {
	case dialect.KindSQLite:
		query = "SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?"
		if schemaName != "" {
			query = "SELECT COUNT(*) FROM pragma_table_info(?, ?) WHERE name = ?"
			args = []any{name, schemaName, p.column}
		}
	case dialect.KindPostgres:
		query = "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?"
		if schemaName != "" {
			query = "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = ? AND table_name = ? AND column_name = ?"
			args = []any{schemaName, name, p.column}
		}
	case dialect.KindMySQL:
		query = "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?"
		if schemaName != "" {
			query = "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = ? AND table_name = ? AND column_name = ?"
			args = []any{schemaName, name, p.column}
		}
	case dialect.KindMSSQL:
		query = "SELECT CASE WHEN COL_LENGTH(?, ?) IS NULL THEN 0 ELSE 1 END"
		args = []any{table, p.column}
	default:
		return false, fmt.Errorf("unsupported dialect %s", p.db.Dialect().Kind())
	}
	var n int64
	if err := p.db.Query(ctx, &n, query, args...); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (p *plugin) qualify(table string) string {
	if v, ok := p.qualified.Load(table); ok {
		return v.(string)
	}
	v, _ := p.qualified.LoadOrStore(table, table+"."+p.column)
	return v.(string)
}

func (p *plugin) BeforeQuery(ctx context.Context, info *orm.QueryInfo) error {
	main, err := p.tenantTable(ctx, info.Table, info.Model)
	if err != nil {
		return err
	}
	if !main && len(info.Query.Joins) == 0 && !hasSubquery(info.Query.WhereCond) && !hasSubquery(info.Query.HavingCond) {
		return nil // the common case for other tables: nothing to filter
	}
	id, bypassed, lerr := lookup(ctx)
	if main && p.rls && !p.db.InTransaction(ctx) {
		return fmt.Errorf("%w (%s %s)", ErrNoTransaction, info.Action, info.Table)
	}
	if bypassed {
		return nil
	}
	// Joined tables and sub-queries on tenant tables are filtered too.
	joins, jt, err := p.scopeJoins(ctx, info.Query.Joins, id)
	if err != nil {
		return err
	}
	where, wt, err := p.scopeFilter(ctx, info.Query.WhereCond, id)
	if err != nil {
		return err
	}
	having, ht, err := p.scopeFilter(ctx, info.Query.HavingCond, id)
	if err != nil {
		return err
	}
	if !main && !jt && !wt && !ht {
		return nil
	}
	if lerr != nil {
		return fmt.Errorf("%w (%s %s)", lerr, info.Action, info.Table)
	}
	info.Query.Joins, info.Query.WhereCond, info.Query.HavingCond = joins, where, having
	if !main {
		return nil
	}
	for _, m := range info.Set {
		if m.Field != p.column && m.Field != p.qualify(info.Table) {
			continue
		}
		// Setting the column to the context's own tenant changes nothing (a
		// full Update of a record writes every column; BeforeWrite already
		// checked its value). Anything else would move rows to another tenant.
		if m.Kind != q.MutSet || !sameTenant(m.Value, id) {
			return fmt.Errorf("%w: %s cannot be changed by an update", ErrCrossTenant, p.column)
		}
	}
	info.Where(q.Eq(p.qualify(info.Table), id))
	return nil
}

// scopeJoins adds the tenant condition to the ON clause of every join to a
// tenant table (in ON, not WHERE, so a LEFT JOIN stays a LEFT JOIN). It
// returns a copy when it changed anything.
func (p *plugin) scopeJoins(ctx context.Context, joins []q.JoinClause, id any) ([]q.JoinClause, bool, error) {
	var out []q.JoinClause
	for i, j := range joins {
		name, qual := tableAndQualifier(j.Table)
		ok, err := p.tenantTable(ctx, name, nil)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			continue
		}
		if out == nil {
			out = append([]q.JoinClause(nil), joins...)
		}
		j.On = "(" + j.On + ") AND " + p.db.Dialect().QuoteName(qual+"."+p.column) + " = ?"
		j.Args = append(append([]any(nil), j.Args...), id)
		out[i] = j
	}
	if out == nil {
		return joins, false, nil
	}
	return out, true, nil
}

// scopeFilter filters the tenant tables of the sub-queries in f
// (col.InQuery(...), or a sub-query compared to a column). It returns a
// copy when it changed anything.
func (p *plugin) scopeFilter(ctx context.Context, f q.Filter, id any) (q.Filter, bool, error) {
	switch x := f.(type) {
	case q.Cond:
		if s, ok := x.Value.(q.Query); ok {
			s, changed, err := p.scopeQuery(ctx, s, id)
			if err != nil || !changed {
				return f, false, err
			}
			x.Value = s
			return x, true, nil
		}
		if len(x.Values) == 1 {
			if s, ok := x.Values[0].(q.Query); ok {
				s, changed, err := p.scopeQuery(ctx, s, id)
				if err != nil || !changed {
					return f, false, err
				}
				x.Values = []any{s}
				return x, true, nil
			}
		}
	case q.AndFilter:
		inner, changed, err := p.scopeFilters(ctx, x.Inner, id)
		if err != nil || !changed {
			return f, false, err
		}
		return q.AndFilter{Inner: inner}, true, nil
	case q.OrFilter:
		inner, changed, err := p.scopeFilters(ctx, x.Inner, id)
		if err != nil || !changed {
			return f, false, err
		}
		return q.OrFilter{Inner: inner}, true, nil
	case q.NotFilter:
		inner, changed, err := p.scopeFilter(ctx, x.Inner, id)
		if err != nil || !changed {
			return f, false, err
		}
		return q.NotFilter{Inner: inner}, true, nil
	}
	return f, false, nil
}

func (p *plugin) scopeFilters(ctx context.Context, fs []q.Filter, id any) ([]q.Filter, bool, error) {
	var out []q.Filter
	for i, f := range fs {
		g, changed, err := p.scopeFilter(ctx, f, id)
		if err != nil {
			return nil, false, err
		}
		if changed {
			if out == nil {
				out = append([]q.Filter(nil), fs...)
			}
			out[i] = g
		}
	}
	if out == nil {
		return fs, false, nil
	}
	return out, true, nil
}

// scopeQuery filters a sub-query: its own table, its joins and its own
// sub-queries.
func (p *plugin) scopeQuery(ctx context.Context, s q.Query, id any) (q.Query, bool, error) {
	if s.RawSQL != "" {
		return s, false, nil // raw SQL is never rewritten
	}
	name, qual := tableAndQualifier(s.Table)
	main, err := p.tenantTable(ctx, name, nil)
	if err != nil {
		return s, false, err
	}
	joins, jt, err := p.scopeJoins(ctx, s.Joins, id)
	if err != nil {
		return s, false, err
	}
	where, wt, err := p.scopeFilter(ctx, s.WhereCond, id)
	if err != nil {
		return s, false, err
	}
	having, ht, err := p.scopeFilter(ctx, s.HavingCond, id)
	if err != nil {
		return s, false, err
	}
	if !main && !jt && !wt && !ht {
		return s, false, nil
	}
	s.Joins, s.WhereCond, s.HavingCond = joins, where, having
	if main {
		s.WhereCond = q.And(s.WhereCond, q.Eq(qual+"."+p.column, id))
	}
	return s, true, nil
}

// hasSubquery reports whether f contains a sub-query, without allocating.
func hasSubquery(f q.Filter) bool {
	switch x := f.(type) {
	case q.Cond:
		if _, ok := x.Value.(q.Query); ok {
			return true
		}
		if len(x.Values) == 1 {
			_, ok := x.Values[0].(q.Query)
			return ok
		}
	case q.AndFilter:
		for _, g := range x.Inner {
			if hasSubquery(g) {
				return true
			}
		}
	case q.OrFilter:
		for _, g := range x.Inner {
			if hasSubquery(g) {
				return true
			}
		}
	case q.NotFilter:
		return hasSubquery(x.Inner)
	}
	return false
}

// tableAndQualifier splits "users", "users u" or "users AS u" into the
// table name and the name its columns are qualified with.
func tableAndQualifier(t string) (name, qual string) {
	f := strings.Fields(t)
	switch len(f) {
	case 0:
		return "", ""
	case 1:
		return f[0], f[0]
	default:
		return f[0], f[len(f)-1]
	}
}

// UpsertGuard makes an upsert on a tenant table update only a row of the
// same tenant. A unique key such as email may be shared by every tenant;
// without the guard, a conflict with another tenant's row would overwrite it.
func (p *plugin) UpsertGuard(m *orm.ModelInfo) []string {
	if !p.applies(m) {
		return nil
	}
	return []string{p.column}
}

func (p *plugin) BeforeWrite(ctx context.Context, w *orm.WriteInfo) error {
	if !p.applies(w.Model) {
		if w.Action != orm.ActionInsert {
			return nil // updates and deletes are filtered by BeforeQuery
		}
		if ok, err := p.tenantTable(ctx, w.Table, w.Model); err != nil || !ok {
			return err
		}
		return fmt.Errorf("%w: the struct for %s has no %s field, so an insert can't set the tenant", ErrNoTenant, w.Table, p.column)
	}
	if w.Action == orm.ActionUpdate && w.Fields != nil && !contains(w.Fields, p.column) {
		return nil // the column is not written
	}
	if p.rls && !p.db.InTransaction(ctx) {
		return fmt.Errorf("%w (%s %s)", ErrNoTransaction, w.Action, w.Table)
	}
	cur, _ := w.Get(p.column)
	id, bypassed, err := lookup(ctx)
	if bypassed {
		if w.Action == orm.ActionInsert && isZero(cur) {
			return fmt.Errorf("%w: insert into %s under Bypass must set %s", ErrNoTenant, w.Table, p.column)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w (%s %s)", err, w.Action, w.Table)
	}
	if isZero(cur) {
		return w.Set(p.column, id) // fill in (insert) or keep it (full update)
	}
	// The record names a tenant: it must be the context's. Compare after
	// converting id to the field's type (an int context id vs an int64 field).
	if err := w.Set(p.column, id); err != nil {
		return err
	}
	if now, _ := w.Get(p.column); !equal(cur, now) {
		_ = w.Set(p.column, cur) // leave the record as it was
		return fmt.Errorf("%w: %s %v, context %v", ErrCrossTenant, p.column, cur, id)
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func isZero(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		return rv.IsNil() || rv.Elem().IsZero()
	}
	return rv.IsZero()
}

// sameTenant reports whether a value set on the tenant column is the
// context's tenant id, converting between number types (an int context id
// and an int64 column) and comparing other types by their text.
func sameTenant(v, id any) bool {
	v, id = deref(v), deref(id)
	if v == nil || id == nil {
		return false
	}
	if equal(v, id) {
		return true
	}
	rv, rid := reflect.ValueOf(v), reflect.ValueOf(id)
	if num(rv.Kind()) && num(rid.Kind()) && rid.CanConvert(rv.Type()) {
		return equal(v, rid.Convert(rv.Type()).Interface()) && equal(id, rv.Convert(rid.Type()).Interface())
	}
	return fmt.Sprint(v) == fmt.Sprint(id)
}

func num(k reflect.Kind) bool {
	return (k >= reflect.Int && k <= reflect.Uint64) || k == reflect.Float32 || k == reflect.Float64
}

// equal compares two values of the tenant field, looking through pointers.
func equal(a, b any) bool {
	a, b = deref(a), deref(b)
	if a == nil || b == nil {
		return a == b
	}
	if reflect.TypeOf(a).Comparable() && reflect.TypeOf(b).Comparable() {
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

func deref(v any) any {
	rv := reflect.ValueOf(v)
	for rv.IsValid() && rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return nil
	}
	return rv.Interface()
}
