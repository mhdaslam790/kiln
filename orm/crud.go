package orm

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/internal/meta"
	"github.com/mhdaslam790/kiln/q"
)

// ---- insert options ---------------------------------------------------------

// InsertOption configures Insert / InsertAll.
type InsertOption func(*insertOpts)

type insertOpts struct {
	conflict  *q.OnConflict
	updateAll bool // OnConflictUpdate with no explicit columns
	cascade   bool
}

// Cascade also inserts associated records: belongs_to parents first (their
// keys are copied into the record), then has_one / has_many children (the
// record's key is copied into them). Records whose primary key is already
// set are linked but not re-inserted. Runs in a transaction.
func Cascade() InsertOption { return func(o *insertOpts) { o.cascade = true } }

// OnConflictDoNothing skips rows that violate a unique constraint on cols.
func OnConflictDoNothing(cols ...string) InsertOption {
	return func(o *insertOpts) { o.conflict = &q.OnConflict{Columns: cols, DoNothing: true} }
}

// OnConflictUpdate upserts: on conflict on cols, overwrite update columns
// (or every inserted non-key column when update is empty).
func OnConflictUpdate(cols []string, update ...string) InsertOption {
	return func(o *insertOpts) {
		o.conflict = &q.OnConflict{Columns: cols, Update: update}
		o.updateAll = len(update) == 0
	}
}

func applyInsertOpts(opts []InsertOption) insertOpts {
	var o insertOpts
	for _, f := range opts {
		f(&o)
	}
	return o
}

// ---- helpers ---------------------------------------------------------------

func structPtr(dst any) (reflect.Value, *meta.Model, error) {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, nil, fmt.Errorf("%w, got %T", meta.ErrNotStruct, dst)
	}
	m, err := meta.Of(rv.Elem().Type())
	if err != nil {
		return reflect.Value{}, nil, err
	}
	return rv.Elem(), m, nil
}

// structSlice returns addressable struct values from []T, []*T, *[]T or *[]*T.
func structSlice(recs any) ([]reflect.Value, *meta.Model, error) {
	rv := reflect.ValueOf(recs)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Slice {
		return nil, nil, fmt.Errorf("orm: expected a slice of structs, got %T", recs)
	}
	et := rv.Type().Elem()
	isPtr := et.Kind() == reflect.Pointer
	if isPtr {
		et = et.Elem()
	}
	m, err := meta.Of(et)
	if err != nil {
		return nil, nil, err
	}
	out := make([]reflect.Value, 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		e := rv.Index(i)
		if isPtr {
			if e.IsNil() {
				return nil, nil, fmt.Errorf("orm: nil element at index %d", i)
			}
			e = e.Elem()
		}
		out = append(out, e)
	}
	return out, m, nil
}

func toDB(f *meta.Field, v reflect.Value) (any, error) {
	if f.JSON {
		switch v.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
			if v.IsNil() {
				return nil, nil
			}
		}
		b, err := json.Marshal(v.Interface())
		if err != nil {
			return nil, fmt.Errorf("orm: marshal %s: %w", f.Name, err)
		}
		return string(b), nil
	}
	// The plain built-in types are boxed directly, keeping their type:
	// reflect's Interface allocates even for a bool or a small int, which
	// Go boxes for free. Named types (enums, Valuers) keep Interface.
	switch v.Kind() {
	case reflect.Bool:
		if v.Type() == typBool {
			return v.Bool(), nil
		}
	case reflect.Int:
		if v.Type() == typInt {
			return int(v.Int()), nil
		}
	case reflect.Int64:
		if v.Type() == typInt64 {
			return v.Int(), nil
		}
	case reflect.String:
		if v.Type() == typString {
			return v.String(), nil
		}
	}
	return v.Interface(), nil
}

var (
	typBool   = reflect.TypeFor[bool]()
	typInt    = reflect.TypeFor[int]()
	typInt64  = reflect.TypeFor[int64]()
	typString = reflect.TypeFor[string]()
)

func setTime(v reflect.Value, t time.Time) {
	if v.CanAddr() { // assign without boxing through reflect.ValueOf
		switch p := v.Addr().Interface().(type) {
		case *time.Time:
			*p = t
			return
		case *sql.NullTime:
			*p = sql.NullTime{Time: t, Valid: true}
			return
		}
	}
	setTimeSlow(v, t)
}

// setTimeSlow handles *time.Time fields and unaddressable values. It is
// separate so that t only escapes to the heap here, not on every call.
func setTimeSlow(v reflect.Value, t time.Time) {
	if v.CanAddr() {
		if p, ok := v.Addr().Interface().(**time.Time); ok {
			*p = &t
			return
		}
	}
	switch v.Type() {
	case reflect.TypeOf(time.Time{}):
		v.Set(reflect.ValueOf(t))
	case reflect.TypeOf(&time.Time{}):
		v.Set(reflect.ValueOf(&t))
	case reflect.TypeOf(sql.NullTime{}):
		v.Set(reflect.ValueOf(sql.NullTime{Time: t, Valid: true}))
	}
}

// savedTime keeps a time field's value so a failed write can put it back,
// without reflection (which would allocate on every Update).
type savedTime struct {
	t  *time.Time
	tv time.Time
	n  *sql.NullTime
	nv sql.NullTime
	p  **time.Time
	pv *time.Time
}

func saveTime(v reflect.Value) (s savedTime) {
	switch p := v.Addr().Interface().(type) {
	case *time.Time:
		s.t, s.tv = p, *p
	case *sql.NullTime:
		s.n, s.nv = p, *p
	case **time.Time:
		s.p, s.pv = p, *p
	}
	return s
}

func (s *savedTime) restore() {
	switch {
	case s.t != nil:
		*s.t = s.tv
	case s.n != nil:
		*s.n = s.nv
	case s.p != nil:
		*s.p = s.pv
	}
}

func setInt(v reflect.Value, id int64) {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(id)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(id))
	}
}

// scoped builds a query on the model's table with automatic scopes applied.
func scoped(m *meta.Model, qs []q.Querier) q.Query {
	qq := q.Apply(q.From(m.Table), qs...)
	if len(qq.Joins) != 0 && qq.RawSQL == "" {
		qualifyOwn(m, &qq)
	}
	if m.DeletedAt != nil && !qq.IsUnscoped && qq.RawSQL == "" {
		qq.WhereCond = q.And(q.Null(qq.Table+"."+m.DeletedAt.Column), qq.WhereCond)
	}
	return qq
}

// qualifyOwn prefixes the model's own column names with its table (or
// alias) in a query with joins, so a column the joined tables also have
// ("id", "name") means the main table's instead of being ambiguous. Names
// already qualified, other tables' columns and expressions are left as
// written. Filters and slices are copied, never changed in place: scopes
// and queriers are reused across calls.
func qualifyOwn(m *meta.Model, qq *q.Query) {
	own := strings.TrimSuffix(ownColumns(qq.Table), "*")
	name := func(field string) string {
		if f := m.Field(field); f != nil && f.Column == field {
			return own + field
		}
		return field
	}
	names := func(in []string) []string {
		if len(in) == 0 {
			return in
		}
		out := make([]string, len(in))
		for i, n := range in {
			out[i] = name(n)
		}
		return out
	}
	qq.Fields = names(qq.Fields)
	qq.GroupBy = names(qq.GroupBy)
	if len(qq.Sorts) != 0 {
		sorts := make([]q.SortField, len(qq.Sorts))
		for i, sf := range qq.Sorts {
			sf.Field = name(sf.Field)
			sorts[i] = sf
		}
		qq.Sorts = sorts
	}
	qq.WhereCond = qualifyFilter(qq.WhereCond, name)
	qq.HavingCond = qualifyFilter(qq.HavingCond, name)
}

func qualifyFilter(f q.Filter, name func(string) string) q.Filter {
	switch x := f.(type) {
	case q.Cond:
		x.Field = name(x.Field)
		return x
	case q.AndFilter:
		return q.AndFilter{Inner: qualifyFilters(x.Inner, name)}
	case q.OrFilter:
		return q.OrFilter{Inner: qualifyFilters(x.Inner, name)}
	case q.NotFilter:
		return q.NotFilter{Inner: qualifyFilter(x.Inner, name)}
	}
	return f // nil, q.Expr: raw SQL, written by the caller
}

func qualifyFilters(in []q.Filter, name func(string) string) []q.Filter {
	out := make([]q.Filter, len(in))
	for i, f := range in {
		out[i] = qualifyFilter(f, name)
	}
	return out
}

// ownColumns returns "table.*" for the query's main table, or "alias.*"
// when the table is given with an alias ("posts p", "posts AS p").
func ownColumns(table string) string {
	if f := strings.Fields(table); len(f) > 1 {
		table = f[len(f)-1]
	}
	return table + ".*"
}

func pkFilter(m *meta.Model, v reflect.Value) (q.Filter, error) {
	if len(m.PKs) == 0 {
		return nil, fmt.Errorf("orm: %s has no primary key", m.Type.Name())
	}
	if m.PK != nil && v.FieldByIndex(m.PK.Index).IsZero() {
		return nil, fmt.Errorf("orm: %s has a zero primary key", m.Type.Name())
	}
	if len(m.PKs) == 1 { // the common case: no slice, no AND
		return q.Eq(m.PKs[0].Column, v.FieldByIndex(m.PKs[0].Index).Interface()), nil
	}
	if zeroKey(m, v) {
		return nil, fmt.Errorf("orm: %s has a zero primary key", m.Type.Name())
	}
	fs := make([]q.Filter, len(m.PKs))
	for i, f := range m.PKs {
		fs[i] = q.Eq(f.Column, v.FieldByIndex(f.Index).Interface())
	}
	return q.And(fs...), nil
}

// zeroKey reports whether every part of v's primary key is zero: a record
// never saved (a part alone may well be 0 or "").
func zeroKey(m *meta.Model, v reflect.Value) bool {
	for _, f := range m.PKs {
		if !v.FieldByIndex(f.Index).IsZero() {
			return false
		}
	}
	return true
}

// pkKey returns v's primary key as a map key: the value itself for a
// single key, the parts joined for a composite one.
func pkKey(m *meta.Model, v reflect.Value) any {
	if len(m.PKs) == 1 {
		return v.FieldByIndex(m.PKs[0].Index).Interface()
	}
	var b strings.Builder
	for _, f := range m.PKs {
		fmt.Fprintf(&b, "%#v\x00", v.FieldByIndex(f.Index).Interface())
	}
	return b.String()
}

func isPK(m *meta.Model, f *meta.Field) bool {
	for _, p := range m.PKs {
		if p == f {
			return true
		}
	}
	return false
}

// hasAfterHooks reports whether a write on v should be wrapped in a
// transaction so that a failing After hook undoes the write.
func hasAfterHooks(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	for _, i := range []reflect.Type{
		reflect.TypeOf((*AfterInserter)(nil)).Elem(),
		reflect.TypeOf((*AfterUpdater)(nil)).Elem(),
		reflect.TypeOf((*AfterDeleter)(nil)).Elem(),
	} {
		if p.Implements(i) {
			return true
		}
	}
	return false
}

func (db *DB) atomic(ctx context.Context, m *meta.Model, fn func(ctx context.Context) error) error {
	if !db.InTransaction(ctx) && (hasAfterHooks(m.Type) || len(db.afterWritePlugins) > 0) {
		return db.Transaction(ctx, fn)
	}
	return fn(ctx)
}

// ---- read ------------------------------------------------------------------

func (db *DB) selectModels(ctx context.Context, m *meta.Model, qq q.Query) (reflect.Value, error) {
	qq, _, err := db.beforeQuery(ctx, ActionSelect, m, qq, nil)
	if err != nil {
		return reflect.Value{}, err
	}
	if len(qq.Joins) > 0 && len(qq.Fields) == 0 && qq.RawSQL == "" {
		// SELECT * would also return the joined tables' columns, and a
		// joined "id" or "name" would overwrite the model's own.
		qq.Fields = []string{ownColumns(qq.Table)}
	}
	st, err := db.dialect.Select(qq)
	if err != nil {
		return reflect.Value{}, err
	}
	ctx, cancel := db.stmtCtx(ctx)
	defer cancel()
	rows, err := db.queryRead(ctx, st, &qq, ActionSelect)
	if err != nil {
		return reflect.Value{}, err
	}
	items, err := scanAll(ctx, rows, m)
	err = db.wrapStream(err)
	if len(db.readPlugins) != 0 && err == nil && items.Len() > 0 {
		err = db.afterRead(ctx, m, items)
	}
	return items, err
}

// Find loads the first matching row into dst (*Struct). Soft-deleted rows
// are skipped unless q.Unscoped() is given.
func (db *DB) Find(ctx context.Context, dst any, qs ...q.Querier) error {
	v, m, err := structPtr(dst)
	if err != nil {
		return err
	}
	qq := scoped(m, qs)
	qq.LimitN = 1
	items, err := db.selectModels(ctx, m, qq)
	if err != nil {
		return err
	}
	if items.Len() == 0 {
		return ErrNotFound
	}
	v.Set(items.Index(0))
	return nil
}

// FindAll loads every matching row into dst (*[]Struct or *[]*Struct).
func (db *DB) FindAll(ctx context.Context, dst any, qs ...q.Querier) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.Elem().Kind() != reflect.Slice {
		return fmt.Errorf("orm: FindAll destination must be a pointer to a slice, got %T", dst)
	}
	et := rv.Elem().Type().Elem()
	if et.Kind() == reflect.Pointer {
		et = et.Elem()
	}
	m, err := meta.Of(et)
	if err != nil {
		return err
	}
	items, err := db.selectModels(ctx, m, scoped(m, qs))
	if err != nil {
		return err
	}
	return assignSlice(rv.Elem(), items)
}

// Count counts rows in table matching the queriers. It takes a table name,
// not a model, so it doesn't skip soft-deleted rows: use Repo.Count for that.
func (db *DB) Count(ctx context.Context, table string, qs ...q.Querier) (int64, error) {
	return db.count(ctx, q.Apply(q.From(table), qs...))
}

func (db *DB) count(ctx context.Context, qq q.Query) (int64, error) {
	qq, _, err := db.beforeQuery(ctx, ActionCount, nil, qq, nil)
	if err != nil {
		return 0, err
	}
	if len(qq.Joins) > 0 && len(qq.Fields) == 0 && qq.RawSQL == "" {
		// Count the rows FindAll returns: the main table's columns. With
		// q.Distinct, SELECT DISTINCT * would tell rows apart by the joined
		// tables' columns too (and MySQL refuses the duplicate names).
		qq.Fields = []string{ownColumns(qq.Table)}
	}
	st, err := db.dialect.Count(qq)
	if err != nil {
		return 0, err
	}
	ctx, cancel := db.stmtCtx(ctx)
	defer cancel()
	rows, err := db.queryRead(ctx, st, &qq, ActionCount)
	if err != nil {
		return 0, err
	}
	var n int64
	if err := scanInto(ctx, rows, &n); err != nil {
		return 0, db.wrapStream(err)
	}
	return n, nil
}

// Select runs an arbitrary query and scans into dst: a struct, slice of
// structs, scalar or slice of scalars. Ideal for joins and aggregates.
func (db *DB) Select(ctx context.Context, dst any, qq q.Query) error {
	qq, _, err := db.beforeQuery(ctx, ActionSelect, nil, qq, nil)
	if err != nil {
		return err
	}
	st, err := db.dialect.Select(qq)
	if err != nil {
		return err
	}
	ctx, cancel := db.stmtCtx(ctx)
	defer cancel()
	rows, err := db.queryRead(ctx, st, &qq, ActionSelect)
	if err != nil {
		return err
	}
	return db.wrapStream(scanInto(ctx, rows, dst))
}

// Query runs raw SQL ('?' placeholders) and scans into dst like Select.
func (db *DB) Query(ctx context.Context, dst any, query string, args ...any) error {
	return db.Select(ctx, dst, q.SQL(query, args...))
}

// ---- insert ----------------------------------------------------------------

func (db *DB) touchCreate(m *meta.Model, v reflect.Value) {
	now := db.now()
	for _, f := range []*meta.Field{m.CreatedAt, m.UpdatedAt} {
		if f != nil {
			if fv := v.FieldByIndex(f.Index); fv.IsZero() {
				setTime(fv, now)
			}
		}
	}
	if m.Version != nil {
		if fv := v.FieldByIndex(m.Version.Index); fv.IsZero() {
			bumpVersion(fv) // new records start at version 1
		}
	}
}

// lockFilter adds the optimistic-lock condition (version = the value the
// record was read with) to where, and returns the SET that bumps it.
func lockFilter(m *meta.Model, v reflect.Value, where q.Filter) (q.Filter, q.Mutation) {
	cur := v.FieldByIndex(m.Version.Index).Interface()
	return q.And(where, q.Eq(m.Version.Column, cur)), q.Inc(m.Version.Column, 1)
}

// settled reads the result of a delete or restore of one record. It
// reports whether the row changed, advancing a lock model's version when
// it did. When no row changed, the record may already be in the wanted
// state: gone (a hard delete, state nil), or a row matching state. For a
// lock model that must be true at the record's version (locked is its key
// and version filter), or the row was changed since it was read: ErrStale.
func (db *DB) settled(ctx context.Context, m *meta.Model, v reflect.Value, res sql.Result, locked, state q.Filter) (bool, error) {
	n, err := res.RowsAffected()
	if err != nil || n > 0 {
		if err == nil && m.Version != nil {
			bumpVersion(v.FieldByIndex(m.Version.Index))
		}
		return err == nil, err
	}
	if m.Version == nil {
		return false, nil
	}
	if state != nil {
		k, err := db.count(ctx, q.Query{Table: m.Table, WhereCond: q.And(locked, state)})
		if err != nil || k > 0 {
			return false, err
		}
	}
	return false, ErrStale
}

// checkLocked turns "no row matched" into ErrStale for a lock model and
// otherwise advances the record's version to match the row.
func checkLocked(m *meta.Model, v reflect.Value, res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrStale
	}
	bumpVersion(v.FieldByIndex(m.Version.Index))
	return nil
}

func bumpVersion(fv reflect.Value) {
	if fv.CanInt() {
		fv.SetInt(fv.Int() + 1)
	} else {
		fv.SetUint(fv.Uint() + 1)
	}
}

func insertColumns(m *meta.Model, v reflect.Value, omitEmpty bool) (cols []string, vals []any, returnPK bool, err error) {
	cols = make([]string, 0, len(m.Fields))
	vals = make([]any, 0, len(m.Fields))
	for _, f := range m.Fields {
		if f.ReadOnly {
			continue
		}
		fv := v.FieldByIndex(f.Index)
		if f.Primary && f.Auto && fv.IsZero() {
			returnPK = true
			continue
		}
		if omitEmpty && f.OmitEmpty && fv.IsZero() {
			continue
		}
		val, err := toDB(f, fv)
		if err != nil {
			return nil, nil, false, err
		}
		cols = append(cols, f.Column)
		vals = append(vals, val)
	}
	return cols, vals, returnPK, nil
}

// insertValues appends v's values for the columns insertColumns(m, v,
// true) returns, without building the column list.
func insertValues(m *meta.Model, v reflect.Value, dst []any) ([]any, error) {
	for _, f := range m.Fields {
		if f.ReadOnly {
			continue
		}
		fv := v.FieldByIndex(f.Index)
		if ((f.Primary && f.Auto) || f.OmitEmpty) && fv.IsZero() {
			continue
		}
		val, err := toDB(f, fv)
		if err != nil {
			return nil, err
		}
		dst = append(dst, val)
	}
	return dst, nil
}

func (db *DB) conflictFor(o insertOpts, m *meta.Model, cols []string) (*q.OnConflict, error) {
	if o.conflict == nil {
		return nil, nil
	}
	c := *o.conflict
	if !o.updateAll && len(c.Update) > 0 {
		// A readonly column is the database's: it is never written, also
		// not from a conflict (its insert value would be the default).
		keep := make([]string, 0, len(c.Update))
		var skipped []string
		for _, n := range c.Update {
			if f := m.Field(n); f != nil && f.ReadOnly {
				skipped = append(skipped, f.Name)
				continue
			}
			keep = append(keep, n)
		}
		if len(keep) == 0 {
			return nil, errReadOnly(m, skipped)
		}
		c.Update = keep
	}
	if o.updateAll {
		for _, col := range cols {
			if f := m.Field(col); f != nil && isPK(m, f) {
				continue
			}
			if m.CreatedAt != nil && col == m.CreatedAt.Column {
				continue
			}
			c.Update = append(c.Update, col)
		}
	} else if u := m.UpdatedAt; u != nil && len(c.Update) > 0 && slices.Contains(cols, u.Column) &&
		!slices.ContainsFunc(c.Update, func(n string) bool { return m.Field(n) == u }) {
		// As Update(ctx, &u, "Name") does: updating a row moves updated_at.
		c.Update = append(c.Update, u.Column)
	}
	if sd := m.DeletedAt; sd != nil && len(c.Columns) > 0 {
		// The live row is the one that conflicts: with a partial unique
		// index on live rows (WHERE deleted_at IS NULL), the target must
		// say so, or PostgreSQL and SQLite find no index to match.
		c.TargetNull = sd.Column
		// A soft-deleted row that holds the key (under a full unique
		// index) is brought back by the update, as writing every column
		// does: an upsert leaves a live row, not a hidden one.
		if !o.updateAll && len(c.Update) > 0 && slices.Contains(cols, sd.Column) &&
			!slices.ContainsFunc(c.Update, func(n string) bool { return m.Field(n) == sd }) {
			c.Update = append(c.Update, sd.Column)
		}
	}
	if !c.DoNothing && len(c.Update) > 0 && len(db.upsertPlugins) > 0 {
		c.Guard = append([]string(nil), c.Guard...)
		for _, p := range db.upsertPlugins {
			for _, g := range p.UpsertGuard(modelInfo(m)) {
				if !slices.Contains(c.Guard, g) && slices.Contains(cols, g) {
					c.Guard = append(c.Guard, g)
				}
			}
		}
	}
	return &c, nil
}

// Insert inserts a record (*Struct), filling in its auto-increment primary
// key and created_at / updated_at timestamps.
func (db *DB) Insert(ctx context.Context, rec any, opts ...InsertOption) error {
	v, m, err := structPtr(rec)
	if err != nil {
		return err
	}
	o := applyInsertOpts(opts)
	fn := func(ctx context.Context) error { return db.insertOne(ctx, m, v, o) }
	if o.cascade && !db.InTransaction(ctx) {
		return db.Transaction(ctx, fn)
	}
	return db.atomic(ctx, m, fn)
}

func (db *DB) insertOne(ctx context.Context, m *meta.Model, v reflect.Value, o insertOpts) error {
	db.remember(ctx, m, v)
	if err := callHook(ctx, v, hookBeforeInsert); err != nil {
		return err
	}
	if o.cascade {
		if err := db.cascadeParents(ctx, m, v); err != nil {
			return err
		}
	}
	db.touchCreate(m, v)
	w, err := db.beforeWrite(ctx, ActionInsert, m, v, nil, true)
	if err != nil {
		return err
	}
	cols, vals, retPK, err := insertColumns(m, v, true)
	if err != nil {
		return err
	}
	conflict, err := db.conflictFor(o, m, cols)
	if err != nil {
		return err
	}
	ins := dialect.Insert{Table: m.Table, Columns: cols, Rows: [][]any{vals}, OnConflict: conflict}
	if retPK {
		ins.Returning = m.PK.Column
	}
	st, err := db.dialect.Insert(ins)
	if err != nil {
		return err
	}
	defer db.touched(ctx, m.Table)
	written := true // false when ON CONFLICT DO NOTHING skipped the row
	if retPK && db.dialect.IDMode() == dialect.IDReturning {
		ids, err := db.queryIDs(ctx, st, op{ActionInsert, m.Table}, 1)
		if err != nil {
			return err
		}
		pk := v.FieldByIndex(m.PK.Index)
		written = len(ids) > 0
		if len(ids) > 0 { // zero rows: skipped by ON CONFLICT DO NOTHING
			if err := assignPK(pk, ids[0]); err != nil {
				return err
			}
		}
	} else {
		res, err := db.execStmt(ctx, st, op{ActionInsert, m.Table})
		if err != nil {
			return err
		}
		if ins.OnConflict != nil && len(db.afterWritePlugins) > 0 {
			n, err := res.RowsAffected()
			written = err != nil || n > 0
		}
		if retPK {
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if id > 0 {
				setInt(v.FieldByIndex(m.PK.Index), id)
			}
		}
	}
	if back := readBackFields(m, v, ins.OnConflict); written && back != nil {
		if err := db.readDefaults(ctx, m, []reflect.Value{v}, back); err != nil {
			return err
		}
	}
	if o.cascade {
		if err := db.cascadeChildren(ctx, m, v); err != nil {
			return err
		}
	}
	if written {
		if err := db.afterWrite(ctx, w, ActionInsert, m, v); err != nil {
			return err
		}
	}
	return callHook(ctx, v, hookAfterInsert)
}

// queryIDs runs an INSERT ... RETURNING statement and reads the ids, about
// n of them (fewer when ON CONFLICT DO NOTHING skips rows).
func (db *DB) queryIDs(ctx context.Context, st dialect.Stmt, o op, n int) ([]any, error) {
	ctx, cancel := db.stmtCtx(ctx)
	defer cancel()
	rows, err := db.queryStmt(ctx, st, o)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]any, 0, n)
	for rows.Next() {
		var id any
		if err := rows.Scan(&id); err != nil {
			return nil, db.wrap(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, db.wrap(err)
	}
	if err := rows.Close(); err != nil {
		return nil, db.wrap(err)
	}
	return ids, nil
}

// omittedFields returns the fields an insert of v leaves to the database:
// readonly fields, and omitempty fields that are zero (their defaults);
// nil when none.
func omittedFields(m *meta.Model, v reflect.Value) []*meta.Field {
	var out []*meta.Field
	for _, f := range m.Fields {
		if isPK(m, f) {
			continue
		}
		if f.ReadOnly || (f.OmitEmpty && v.FieldByIndex(f.Index).IsZero()) {
			out = append(out, f)
		}
	}
	return out
}

// readOnlyFields returns m's readonly fields (nil when none): the
// database may change them on any write, so they are read back.
func readOnlyFields(m *meta.Model) []*meta.Field {
	var out []*meta.Field
	for _, f := range m.Fields {
		if f.ReadOnly && !isPK(m, f) {
			out = append(out, f)
		}
	}
	return out
}

// errReadOnly reports a write that names only readonly fields.
func errReadOnly(m *meta.Model, names []string) error {
	return fmt.Errorf("orm: %s: nothing to write: %s is readonly (the database sets it)", m.Type.Name(), strings.Join(names, ", "))
}

// readBackFields returns the fields to read back after inserting v: the
// whole row after an upsert that may have updated an existing row (which
// keeps its created_at and every column the update leaves alone), else the
// omitempty fields left to their defaults; nil when none.
func readBackFields(m *meta.Model, v reflect.Value, c *q.OnConflict) []*meta.Field {
	if c == nil || c.DoNothing {
		return omittedFields(m, v)
	}
	out := make([]*meta.Field, 0, len(m.Fields))
	for _, f := range m.Fields {
		if !isPK(m, f) {
			out = append(out, f)
		}
	}
	return out
}

// readDefaults reads into the records the columns their insert left out,
// which the database filled (DEFAULT 'active'): without it the struct
// keeps "" while the row holds 'active', and the next Update writes the
// "" back. One query per call, by primary key, on the connection of the
// insert (its transaction, or the primary), matching every key column.
// Records whose key is zero afterwards (skipped by ON CONFLICT DO NOTHING)
// and models without a primary key are left as they are.
func (db *DB) readDefaults(ctx context.Context, m *meta.Model, items []reflect.Value, fields []*meta.Field) error {
	if len(m.PKs) == 0 {
		return nil
	}
	keys := m.PKs
	pks := make([]any, 0, len(items)*len(keys))
	byPK := make(map[any]reflect.Value, len(items))
	for _, v := range items {
		if zeroKey(m, v) {
			continue // skipped by ON CONFLICT DO NOTHING
		}
		for _, f := range keys {
			pks = append(pks, v.FieldByIndex(f.Index).Interface())
		}
		byPK[pkKey(m, v)] = v
	}
	if len(byPK) == 0 {
		return nil
	}
	d := db.dialect
	var b strings.Builder
	b.WriteString("SELECT ")
	for i, f := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(d.QuoteName(f.Column))
	}
	for _, f := range fields {
		b.WriteString(", ")
		b.WriteString(d.QuoteName(f.Column))
	}
	b.WriteString(" FROM ")
	b.WriteString(d.Quote(m.Table))
	b.WriteString(" WHERE ")
	if len(keys) == 1 {
		b.WriteString(d.QuoteName(keys[0].Column))
		b.WriteString(" IN (")
		b.WriteString(strings.Repeat("?, ", len(pks)-1))
		b.WriteString("?)")
	} else {
		// (a = ? AND b = ?) OR ...: row values in IN are not on SQL Server.
		for r := range len(byPK) {
			if r > 0 {
				b.WriteString(" OR ")
			}
			b.WriteString("(")
			for i, f := range keys {
				if i > 0 {
					b.WriteString(" AND ")
				}
				b.WriteString(d.QuoteName(f.Column))
				b.WriteString(" = ?")
			}
			b.WriteString(")")
		}
	}
	st, err := d.Raw(b.String(), pks)
	if err != nil {
		return err
	}
	ctx, cancel := db.stmtCtx(ctx)
	defer cancel()
	rows, err := db.queryStmt(ctx, st, op{ActionSelect, m.Table})
	if err != nil {
		return err
	}
	read, err := scanModels(rows, m) // no AfterFind: these are not records read
	if err != nil {
		return db.wrap(err)
	}
	for i := 0; i < read.Len(); i++ {
		row := read.Index(i)
		if v, ok := byPK[pkKey(m, row)]; ok {
			for _, f := range fields {
				v.FieldByIndex(f.Index).Set(row.FieldByIndex(f.Index))
			}
		}
	}
	return nil
}

// orderIDs puts the ids a multi-row INSERT ... RETURNING gave back in the
// order of its rows. Neither SQLite nor PostgreSQL promises any order for
// RETURNING (SQLite: it may change from one run of a statement to the
// next), but both hand out auto-increment ids in row order, so integer ids
// sorted ascending are the rows' ids in turn (the remedy SQLAlchemy uses).
// Other ids (a UUID default) are left as they came.
func orderIDs(ids []any) {
	sorted := true
	for i, id := range ids {
		x, ok := id.(int64)
		if !ok {
			return
		}
		if i > 0 && x < ids[i-1].(int64) {
			sorted = false
		}
	}
	if !sorted {
		slices.SortFunc(ids, func(a, b any) int { return cmp.Compare(a.(int64), b.(int64)) })
	}
}

// assignPK converts a scanned driver value into the primary key field.
func assignPK(pk reflect.Value, raw any) error {
	switch x := raw.(type) {
	case int64:
		setInt(pk, x)
		return nil
	case []byte:
		raw = string(x)
	}
	rv := reflect.ValueOf(raw)
	if rv.Type().ConvertibleTo(pk.Type()) {
		pk.Set(rv.Convert(pk.Type()))
		return nil
	}
	if s, ok := pk.Addr().Interface().(sql.Scanner); ok {
		return s.Scan(raw)
	}
	return fmt.Errorf("orm: cannot assign %T to primary key of type %s", raw, pk.Type())
}

// InsertAll inserts many records ([]T, []*T, *[]T or *[]*T), filling in
// primary keys. Rows are sent in batches: multi-row INSERT ... RETURNING on
// Postgres and SQLite, multi-row INSERT on MySQL and MERGE ... OUTPUT on SQL
// Server. Every record gets the id the database stored for it.
//
// It is all or nothing. When the records need several statements, they run
// in one transaction. When they fit in one, that statement is atomic by
// itself and no transaction is opened, unless an after-insert hook or an
// after-write plugin must roll back with it (as for Insert).
func (db *DB) InsertAll(ctx context.Context, recs any, opts ...InsertOption) error {
	items, m, err := structSlice(recs)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	o := applyInsertOpts(opts)
	bulk := db.canBulk(m, items, o)
	run := func(ctx context.Context) error {
		if !bulk {
			for _, v := range items {
				if err := db.insertOne(ctx, m, v, o); err != nil {
					return err
				}
			}
			return nil
		}
		return db.insertBulk(ctx, m, items, o)
	}
	// A single INSERT is atomic on its own: open a transaction only when an
	// after hook or plugin must roll back with it, as Insert does. Several
	// statements always share one, so a failure leaves no rows behind.
	if (bulk && db.fitsOneStatement(m, len(items))) || (len(items) == 1 && !o.cascade) {
		return db.atomic(ctx, m, run)
	}
	return db.Transaction(ctx, run)
}

// repeatsTarget reports whether two records have the same values in the
// conflict columns (only those that are fields of m can be compared).
func repeatsTarget(m *meta.Model, items []reflect.Value, cols []string) bool {
	var fields []*meta.Field
	for _, c := range cols {
		if f := m.Field(c); f != nil {
			fields = append(fields, f)
		}
	}
	if len(fields) == 0 {
		return false
	}
	seen := make(map[string]bool, len(items))
	for _, v := range items {
		var key strings.Builder
		for _, f := range fields {
			fmt.Fprintf(&key, "%#v\x00", v.FieldByIndex(f.Index).Interface())
		}
		if seen[key.String()] {
			return true
		}
		seen[key.String()] = true
	}
	return false
}

// fitsOneStatement reports whether n records of m certainly go out as one
// INSERT (it counts every field, more than the columns actually written).
func (db *DB) fitsOneStatement(m *meta.Model, n int) bool {
	maxParams, maxRows := db.bulkLimits()
	return n <= maxRows && n*len(m.Fields) <= maxParams
}

func (db *DB) canBulk(m *meta.Model, items []reflect.Value, o insertOpts) bool {
	if o.cascade || len(items) < 2 {
		return false
	}
	// One multi-row INSERT has one column list: records that leave out
	// different omitempty columns (zero here, set there) go one at a time.
	for _, f := range m.Fields {
		if f.OmitEmpty && !f.ReadOnly {
			zero := items[0].FieldByIndex(f.Index).IsZero()
			for _, v := range items[1:] {
				if v.FieldByIndex(f.Index).IsZero() != zero {
					return false
				}
			}
		}
	}
	if o.conflict != nil && m.PK != nil && m.PK.Auto {
		return false // skipped rows would break the mapping of new ids to rows
	}
	if c := o.conflict; c != nil && !c.DoNothing && repeatsTarget(m, items, c.Columns) {
		// PostgreSQL refuses to update one row twice in a statement;
		// one at a time, the last record wins, as on SQLite and MySQL.
		return false
	}
	if m.PK != nil && m.PK.Auto {
		zero := items[0].FieldByIndex(m.PK.Index).IsZero()
		for _, v := range items[1:] {
			if v.FieldByIndex(m.PK.Index).IsZero() != zero {
				return false
			}
		}
		// Explicit values for an IDENTITY column need IDENTITY_INSERT on
		// SQL Server; the row-by-row path handles that.
		if !zero && db.dialect.Kind() == dialect.KindMSSQL {
			return false
		}
	}
	return true
}

// bulkLimits returns the most parameters and rows one statement may carry.
func (db *DB) bulkLimits() (params, rows int) {
	switch db.dialect.Kind() {
	case dialect.KindSQLite:
		// SQLite runs in-process, so the gain comes from fewer statement
		// executions, and larger statements measured faster (modernc.org/
		// sqlite, 8 columns: 100 rows 201 µs vs 239 µs at 256 parameters,
		// 1,000 rows 1.93 ms vs 2.16 ms). 999 is the lowest limit any
		// SQLite build has, so it is safe with every driver.
		return 999, 1 << 30
	case dialect.KindMSSQL:
		return 2099, 1000
	}
	return 65535, 1 << 30
}

func (db *DB) insertBulk(ctx context.Context, m *meta.Model, items []reflect.Value, o insertOpts) error {
	w := db.newWriteInfo(ActionInsert, m) // nil without write plugins
	for _, v := range items {
		db.remember(ctx, m, v)
		if err := callHook(ctx, v, hookBeforeInsert); err != nil {
			return err
		}
		db.touchCreate(m, v)
		if w != nil {
			if err := db.callWritePlugins(ctx, w, v); err != nil {
				return err
			}
		}
	}
	cols, _, retPK, err := insertColumns(m, items[0], true)
	if err != nil {
		return err
	}
	maxParams, maxRows := db.bulkLimits()
	chunk := min(maxRows, max(1, maxParams/max(1, len(cols))))
	kind := db.dialect.Kind()
	idStep := int64(0) // MySQL: auto_increment_increment, read once
	defer db.touched(ctx, m.Table)
	// One value buffer and one row index, reused for every chunk: the
	// statement copies the values into its own args.
	n := min(chunk, len(items))
	flat := make([]any, 0, n*len(cols))
	rowsBuf := make([][]any, 0, n)
	conflict, err := db.conflictFor(o, m, cols)
	if err != nil {
		return err
	}
	omitted := readBackFields(m, items[0], conflict) // the same for every record (canBulk)
	for start := 0; start < len(items); start += chunk {
		part := items[start:min(start+chunk, len(items))]
		flat, rowsBuf = flat[:0], rowsBuf[:0]
		for _, v := range part {
			from := len(flat)
			if flat, err = insertValues(m, v, flat); err != nil {
				return err
			}
			if len(flat)-from != len(cols) {
				return fmt.Errorf("orm: InsertAll: records of %s have different columns", m.Type.Name())
			}
			rowsBuf = append(rowsBuf, flat[from:len(flat):len(flat)])
		}
		ins := dialect.Insert{Table: m.Table, Columns: cols, Rows: rowsBuf, OnConflict: conflict}
		if retPK {
			ins.Returning = m.PK.Column
		}
		st, err := db.dialect.Insert(ins)
		if err != nil {
			return err
		}
		switch {
		case !retPK:
			if _, err := db.execStmt(ctx, st, op{ActionInsert, m.Table}); err != nil {
				return err
			}
		case kind == dialect.KindMySQL:
			if idStep == 0 {
				if idStep, err = db.mysqlIDStep(ctx); err != nil {
					return err
				}
			}
			if err := db.mysqlBulkIDs(ctx, st, m, part, idStep); err != nil {
				return err
			}
		case kind == dialect.KindMSSQL && len(part) > 1:
			if err := db.mssqlBulkIDs(ctx, st, m, part); err != nil {
				return err
			}
		default:
			ids, err := db.queryIDs(ctx, st, op{ActionInsert, m.Table}, len(part))
			if err != nil {
				return err
			}
			if len(ids) != len(part) {
				return fmt.Errorf("orm: inserted %d rows but got %d ids", len(part), len(ids))
			}
			orderIDs(ids)
			for i, v := range part {
				if err := assignPK(v.FieldByIndex(m.PK.Index), ids[i]); err != nil {
					return err
				}
			}
		}
		if omitted != nil {
			if err := db.readDefaults(ctx, m, part, omitted); err != nil {
				return err
			}
		}
	}
	if len(db.afterWritePlugins) > 0 {
		skipped := conflict != nil && conflict.DoNothing && m.PK != nil // rows ON CONFLICT skipped keep a zero key
		for _, v := range items {
			if skipped && v.FieldByIndex(m.PK.Index).IsZero() {
				continue
			}
			if w.values != nil {
				clear(w.values) // one WriteInfo for the batch: values don't survive per record
			}
			if err := db.afterWrite(ctx, w, ActionInsert, m, v); err != nil {
				return err
			}
		}
	}
	for _, v := range items {
		if err := callHook(ctx, v, hookAfterInsert); err != nil {
			return err
		}
	}
	return nil
}

// ---- update ----------------------------------------------------------------

// Update writes a record by primary key. With no fields every column is
// written; otherwise only the named fields (Go or column names). updated_at
// is always refreshed.
func (db *DB) Update(ctx context.Context, rec any, fields ...string) error {
	v, m, err := structPtr(rec)
	if err != nil {
		return err
	}
	return db.atomic(ctx, m, func(ctx context.Context) error { return db.updateOne(ctx, m, v, fields, nil) })
}

// updateOne writes v's fields (all when fields is empty). With cs (from
// UpdateChanged) the fields are cs's changes, taken after the BeforeUpdate
// hooks, so a field a hook sets is written too; when the hooks undid every
// change nothing is written.
func (db *DB) updateOne(ctx context.Context, m *meta.Model, v reflect.Value, fields []string, cs *Changeset) (err error) {
	where, err := pkFilter(m, v)
	if err != nil {
		return err
	}
	db.remember(ctx, m, v)
	if err := callHook(ctx, v, hookBeforeUpdate); err != nil {
		return err
	}
	if cs != nil {
		if fields = cs.Changed(); len(fields) == 0 {
			return nil
		}
	}
	if m.UpdatedAt != nil {
		// A failed update (ErrStale, a refused statement) leaves the
		// struct's updated_at as it was: the row was not written.
		fv := v.FieldByIndex(m.UpdatedAt.Index)
		old := saveTime(fv)
		defer func() {
			if err != nil {
				old.restore()
			}
		}()
		setTime(fv, db.now())
	}
	var targets []*meta.Field
	if len(fields) == 0 {
		for _, f := range m.Fields {
			if isPK(m, f) || f == m.CreatedAt || f.ReadOnly || f == m.Version {
				continue
			}
			targets = append(targets, f)
		}
	} else {
		seen := map[*meta.Field]bool{}
		var readOnly []string
		for _, name := range fields {
			f := m.Field(name)
			if f == nil {
				return fmt.Errorf("orm: %s has no field %q", m.Type.Name(), name)
			}
			if f.ReadOnly {
				readOnly = append(readOnly, f.Name)
				continue
			}
			if seen[f] || f == m.Version {
				continue // the version is managed by the lock
			}
			seen[f] = true
			targets = append(targets, f)
		}
		if len(targets) == 0 && readOnly != nil {
			return errReadOnly(m, readOnly)
		}
		if m.UpdatedAt != nil && !seen[m.UpdatedAt] {
			targets = append(targets, m.UpdatedAt)
		}
	}
	w, err := db.beforeWrite(ctx, ActionUpdate, m, v, targets, len(fields) == 0)
	if err != nil {
		return err
	}
	muts := make([]q.Mutation, 0, len(targets))
	for _, f := range targets {
		val, err := toDB(f, v.FieldByIndex(f.Index))
		if err != nil {
			return err
		}
		muts = append(muts, q.Set(f.Column, val))
	}
	if m.Version != nil {
		var inc q.Mutation
		where, inc = lockFilter(m, v, where)
		muts = append(muts, inc)
	}
	qq := q.Query{Table: m.Table, WhereCond: where}
	if qq, muts, err = db.beforeQuery(ctx, ActionUpdate, m, qq, muts); err != nil {
		return err
	}
	st, err := db.dialect.Update(m.Table, muts, qq.WhereCond)
	if err != nil {
		return err
	}
	defer db.touched(ctx, m.Table)
	res, err := db.execStmt(ctx, st, op{ActionUpdate, m.Table})
	if err != nil {
		return err
	}
	if m.Version != nil {
		if err := checkLocked(m, v, res); err != nil {
			return err
		}
	}
	if ro := readOnlyFields(m); ro != nil {
		if err := db.readDefaults(ctx, m, []reflect.Value{v}, ro); err != nil {
			return err
		}
	}
	if err := db.afterWrite(ctx, w, ActionUpdate, m, v); err != nil {
		return err
	}
	return callHook(ctx, v, hookAfterUpdate)
}

// UpdateAny applies mutations to every row matched by qq and returns the
// number of affected rows.
func (db *DB) UpdateAny(ctx context.Context, qq q.Query, muts ...q.Mutation) (int64, error) {
	if qq.WhereCond == nil {
		return 0, errNoFilter("UpdateAny")
	}
	return db.updateAny(ctx, ActionUpdate, qq, muts)
}

// updateAny is UpdateAny reporting action to plugins (soft deletes are
// updates in SQL but deletes to plugins).
func (db *DB) updateAny(ctx context.Context, action Action, qq q.Query, muts []q.Mutation) (int64, error) {
	qq, muts, err := db.beforeQuery(ctx, action, nil, qq, muts)
	if err != nil {
		return 0, err
	}
	if err := bulkWritable(qq); err != nil {
		return 0, err
	}
	st, err := db.dialect.Update(qq.Table, muts, qq.WhereCond)
	if err != nil {
		return 0, err
	}
	defer db.touched(ctx, qq.Table)
	res, err := db.execStmt(ctx, st, op{action, qq.Table})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// errNoFilter refuses a bulk write without a filter: a forgotten or nil
// filter must not write the whole table.
func errNoFilter(fn string) error {
	verb := "update"
	if fn == "DeleteAny" {
		verb = "delete"
	}
	return fmt.Errorf("orm: %s without a filter; use q.Expr(\"1=1\") to %s every row", fn, verb)
}

// bulkWritable rejects the parts of a query that UPDATE and DELETE cannot
// carry. Dropping them would change which rows are written: without its
// JOIN or LIMIT, a DeleteAny would delete more rows than its query selects.
func bulkWritable(qq q.Query) error {
	switch {
	case len(qq.Joins) > 0:
		return errors.New("orm: UpdateAny and DeleteAny don't take joins; filter with a sub-query instead, e.g. q.Col[int64](\"user_id\").InQuery(...)")
	case qq.LimitN > 0 || qq.OffsetN > 0:
		// MySQL and MariaDB refuse LIMIT in an IN sub-query, so the portable
		// way is to read the ids first.
		return errors.New("orm: UpdateAny and DeleteAny don't take q.Limit or q.Offset; select the ids first (FindAll or DB.Select with q.Limit), then filter with q.In(\"id\", ids...)")
	case len(qq.GroupBy) > 0 || qq.HavingCond != nil:
		return errors.New("orm: UpdateAny and DeleteAny don't take q.GroupBy or q.Having")
	case qq.RawSQL != "":
		return errors.New("orm: UpdateAny and DeleteAny don't take raw SQL; use DB.Exec")
	}
	return nil
}

// ---- delete ----------------------------------------------------------------

// Delete deletes a record by primary key. Models with a DeletedAt field are
// soft-deleted (deleted_at is set) instead.
func (db *DB) Delete(ctx context.Context, rec any) error {
	return db.deleteRec(ctx, rec, false)
}

// HardDelete permanently deletes a record, even for soft-delete models.
func (db *DB) HardDelete(ctx context.Context, rec any) error {
	return db.deleteRec(ctx, rec, true)
}

func (db *DB) deleteRec(ctx context.Context, rec any, hard bool) error {
	v, m, err := structPtr(rec)
	if err != nil {
		return err
	}
	return db.atomic(ctx, m, func(ctx context.Context) error {
		where, err := pkFilter(m, v)
		if err != nil {
			return err
		}
		db.remember(ctx, m, v)
		if err := callHook(ctx, v, hookBeforeDelete); err != nil {
			return err
		}
		var (
			st   dialect.Stmt
			now  = db.now()
			soft = m.DeletedAt != nil && !hard
			set  []q.Mutation
		)
		if m.Version != nil {
			var inc q.Mutation
			where, inc = lockFilter(m, v, where)
			if soft {
				set = append(set, inc)
			}
		}
		locked := where
		if soft {
			set = append([]q.Mutation{q.Set(m.DeletedAt.Column, now)}, set...)
			// Deleting again must keep the first deletion time.
			where = q.And(where, q.Null(m.DeletedAt.Column))
		}
		qq := q.Query{Table: m.Table, WhereCond: where}
		if qq, set, err = db.beforeQuery(ctx, ActionDelete, m, qq, set); err != nil {
			return err
		}
		if soft {
			st, err = db.dialect.Update(m.Table, set, qq.WhereCond)
		} else {
			st, err = db.dialect.Delete(m.Table, qq.WhereCond)
		}
		if err != nil {
			return err
		}
		defer db.touched(ctx, m.Table)
		res, err := db.execStmt(ctx, st, op{ActionDelete, m.Table})
		if err != nil {
			return err
		}
		var gone q.Filter // what an already deleted row matches
		if soft {
			gone = q.NotNull(m.DeletedAt.Column)
		}
		if changed, err := db.settled(ctx, m, v, res, locked, gone); err != nil || !changed {
			// Already deleted (or, hard, already gone): nothing changed,
			// so no hooks or audit.
			return err
		}
		if soft {
			setTime(v.FieldByIndex(m.DeletedAt.Index), now)
		}
		if err := db.afterWrite(ctx, nil, ActionDelete, m, v); err != nil {
			return err
		}
		return callHook(ctx, v, hookAfterDelete)
	})
}

// DeleteAny permanently deletes every row matched by qq.
func (db *DB) DeleteAny(ctx context.Context, qq q.Query) (int64, error) {
	if qq.WhereCond == nil {
		return 0, errNoFilter("DeleteAny")
	}
	qq, _, err := db.beforeQuery(ctx, ActionDelete, nil, qq, nil)
	if err != nil {
		return 0, err
	}
	if err := bulkWritable(qq); err != nil {
		return 0, err
	}
	st, err := db.dialect.Delete(qq.Table, qq.WhereCond)
	if err != nil {
		return 0, err
	}
	defer db.touched(ctx, qq.Table)
	res, err := db.execStmt(ctx, st, op{ActionDelete, qq.Table})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// mysqlIDStep reads auto_increment_increment (1 unless the server is set
// up for multi-primary replication, e.g. Galera or group replication).
func (db *DB) mysqlIDStep(ctx context.Context) (int64, error) {
	var step int64
	ctx, cancel := db.stmtCtx(ctx)
	defer cancel()
	if err := db.conn(ctx).QueryRowContext(ctx, "SELECT @@auto_increment_increment").Scan(&step); err != nil {
		return 0, db.wrap(err)
	}
	return max(step, 1), nil
}

// mysqlBulkIDs runs a multi-row INSERT and assigns the new ids. MySQL
// reports only the first id; the ids of the rows of a single multi-row
// INSERT are consecutive (step auto_increment_increment) in row order.
func (db *DB) mysqlBulkIDs(ctx context.Context, st dialect.Stmt, m *meta.Model, part []reflect.Value, step int64) error {
	res, err := db.execStmt(ctx, st, op{ActionInsert, m.Table})
	if err != nil {
		return err
	}
	first, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n != int64(len(part)) {
		return fmt.Errorf("orm: inserted %d rows but MySQL reported %d", len(part), n)
	}
	for i, v := range part {
		setInt(v.FieldByIndex(m.PK.Index), first+int64(i)*step)
	}
	return nil
}

// mssqlBulkIDs runs the MERGE built for a multi-row insert on SQL Server and
// assigns ids by the position each output row carries.
func (db *DB) mssqlBulkIDs(ctx context.Context, st dialect.Stmt, m *meta.Model, part []reflect.Value) error {
	ctx, cancel := db.stmtCtx(ctx)
	defer cancel()
	rows, err := db.queryStmt(ctx, st, op{ActionInsert, m.Table})
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var pos int64
		var id any
		if err := rows.Scan(&pos, &id); err != nil {
			return db.wrap(err)
		}
		if pos < 0 || pos >= int64(len(part)) {
			return fmt.Errorf("orm: SQL Server returned row position %d of %d", pos, len(part))
		}
		if err := assignPK(part[pos].FieldByIndex(m.PK.Index), id); err != nil {
			return err
		}
		seen++
	}
	if err := rows.Err(); err != nil {
		return db.wrap(err)
	}
	if seen != len(part) {
		return fmt.Errorf("orm: inserted %d rows but got %d ids", len(part), seen)
	}
	return nil
}
