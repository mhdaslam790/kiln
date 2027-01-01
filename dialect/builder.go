package dialect

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mhdaslam790/kiln/q"
)

type sqlDialect struct {
	kind Kind
	// quoted caches Quote results; identifiers are few and reused on every
	// query. Bounded so dynamic identifiers cannot grow it without limit.
	quoted  sync.Map
	nQuoted atomic.Int32
}

const maxQuoteCache = 4096

func (d *sqlDialect) Kind() Kind { return d.kind }

func (d *sqlDialect) IDMode() IDMode {
	if d.kind == KindMySQL {
		return IDLastInsertID
	}
	return IDReturning
}

func (d *sqlDialect) placeholder(n int) string {
	switch d.kind {
	case KindPostgres:
		return "$" + strconv.Itoa(n)
	case KindMSSQL:
		return "@p" + strconv.Itoa(n)
	}
	return "?"
}

func (d *sqlDialect) quoteOne(s string) string {
	switch d.kind {
	case KindMySQL, KindSQLite:
		// SQLite: a "double-quoted" name that is not a column silently
		// becomes a string literal; a `backquoted` one is an error.
		return "`" + strings.ReplaceAll(s, "`", "``") + "`"
	case KindMSSQL:
		return "[" + strings.ReplaceAll(s, "]", "]]") + "]"
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// Quote quotes an identifier. Dotted names are quoted per part, '*' is kept,
// and anything that looks like an expression (parens, spaces, quotes) is
// passed through untouched so callers can select e.g. "COUNT(*) AS n".
func (d *sqlDialect) Quote(ident string) string {
	if q, ok := d.quoted.Load(ident); ok { // only names are cached
		return q.(string)
	}
	if ident == "*" || ident == "" || isExpr(ident) {
		return ident
	}
	parts := strings.Split(ident, ".")
	for i, p := range parts {
		if p != "*" {
			parts[i] = d.quoteOne(p)
		}
	}
	q := strings.Join(parts, ".")
	if d.nQuoted.Load() < maxQuoteCache {
		if _, loaded := d.quoted.LoadOrStore(ident, q); !loaded {
			d.nQuoted.Add(1)
		}
	}
	return q
}

// isExpr reports whether Quote passes s through as SQL: it has expression
// syntax (parens, spaces, quotes, operators) or is a number.
func isExpr(s string) bool {
	for i := 0; i < len(s); i++ {
		if exprByte[s[i]] {
			return true
		}
	}
	return isNumber(s)
}

var exprByte = func() (t [256]bool) {
	for _, c := range []byte("() '\"`[]+/,:\t\n\r") {
		t[c] = true
	}
	return t
}()

// ident quotes a name in a position that can only hold a name (sort field,
// SET target, insert/returning column, column definition): always quoted
// and escaped, so it is safe for any input and works for any column name.
func (d *sqlDialect) ident(s string) string {
	if q, ok := d.quoted.Load(s); ok {
		return q.(string)
	}
	if !isExpr(s) {
		return d.Quote(s) // quotes and caches
	}
	parts := strings.Split(s, ".")
	for i, p := range parts {
		parts[i] = d.quoteOne(p)
	}
	return strings.Join(parts, ".")
}

func (d *sqlDialect) QuoteName(name string) string { return d.ident(name) }

func (d *sqlDialect) Rebind(sql string) string {
	b := d.newBuf()
	// Rebind on its own does not validate arg counts; feed nil args.
	_ = b.raw(sql, nil, false)
	return b.sb.String()
}

func (d *sqlDialect) Savepoint(name string) string {
	if d.kind == KindMSSQL {
		return "SAVE TRANSACTION " + name
	}
	return "SAVEPOINT " + name
}

func (d *sqlDialect) RollbackTo(name string) string {
	if d.kind == KindMSSQL {
		return "ROLLBACK TRANSACTION " + name
	}
	return "ROLLBACK TO SAVEPOINT " + name
}

func (d *sqlDialect) Release(name string) string {
	if d.kind == KindMSSQL {
		return ""
	}
	return "RELEASE SAVEPOINT " + name
}

// ---- buffer ---------------------------------------------------------------

type buf struct {
	d    *sqlDialect
	sb   strings.Builder
	args []any
}

func (b *buf) w(s ...string) {
	for _, x := range s {
		b.sb.WriteString(x)
	}
}

func (b *buf) arg(v any) {
	if b.d.kind == KindSQLite || b.d.kind == KindMSSQL {
		v = utcArg(v)
	}
	if b.d.kind == KindMSSQL {
		switch x := v.(type) {
		case int8:
			// The SQL Server driver sends an int8 as TINYINT, which is
			// unsigned there (0 to 255): -100 would be stored as 156.
			v = int64(x)
		case json.RawMessage:
			// JSON is text, but the driver sends bytes as VARBINARY, which
			// SQL Server reads as UTF-16 when it stores them in NVARCHAR.
			if x != nil {
				v = string(x)
			}
		}
	}
	b.args = append(b.args, v)
	n := len(b.args)
	switch b.d.kind {
	case KindPostgres:
		b.sb.WriteByte('$')
	case KindMSSQL:
		b.sb.WriteString("@p")
	default:
		b.sb.WriteByte('?')
		return
	}
	// Append the number without allocating a string.
	var tmp [20]byte
	b.sb.Write(strconv.AppendInt(tmp[:0], int64(n), 10))
}

// newBuf returns a builder sized for a typical statement, so building it
// does not grow (and copy) the buffer several times.
func (d *sqlDialect) newBuf() *buf {
	b := &buf{d: d, args: make([]any, 0, 8)}
	b.sb.Grow(256)
	return b
}

// reserve makes room for n more args and about bytes more SQL, so large
// statements (multi-row inserts) do not grow their buffers step by step.
func (b *buf) reserve(n, bytes int) {
	if need := len(b.args) + n; need > cap(b.args) {
		args := make([]any, len(b.args), need)
		copy(args, b.args)
		b.args = args
	}
	b.sb.Grow(bytes)
}

func (b *buf) stmt() Stmt { return Stmt{SQL: b.sb.String(), Args: b.args} }

// raw copies a SQL fragment, turning each '?' into a placeholder and
// appending args. '??' yields a literal '?'. A '?' inside a string, a quoted
// name or a comment is text, by the database's own rules (see opaque).
func (b *buf) raw(sql string, args []any, check bool) error {
	n, from := 0, 0 // from: start of the text not yet copied
	for i := 0; i < len(sql); i++ {
		c := sql[i]
		if !rawSpecial[c] {
			continue
		}
		if j := b.d.opaque(sql, i); j > i {
			i = j - 1
			continue
		}
		if c == '$' && check && b.d.kind == KindPostgres && i+1 < len(sql) && sql[i+1] >= '0' && sql[i+1] <= '9' &&
			(i == 0 || !identByte(sql[i-1])) {
			// kiln numbers the arguments itself: a $1 here would name
			// whichever argument came first in the whole statement.
			return fmt.Errorf("dialect: write ? placeholders, not $%c, in %q", sql[i+1], sql)
		}
		if c != '?' {
			continue
		}
		b.sb.WriteString(sql[from:i])
		if i+1 < len(sql) && sql[i+1] == '?' {
			b.sb.WriteByte('?')
			i++
			from = i + 1
			continue
		}
		from = i + 1
		if check {
			if n >= len(args) {
				return fmt.Errorf("dialect: not enough arguments for %q", sql)
			}
			b.arg(args[n])
		} else {
			b.args = append(b.args, nil)
			b.sb.WriteString(b.d.placeholder(len(b.args)))
		}
		n++
	}
	b.sb.WriteString(sql[from:])
	if check && n != len(args) {
		return fmt.Errorf("dialect: %d placeholders but %d arguments in %q", n, len(args), sql)
	}
	return nil
}

// rawSpecial marks the bytes raw must look at: '?' and those that can open
// something opaque. Every other byte is copied as is.
var rawSpecial = [256]bool{'?': true, '\'': true, '"': true, '`': true, '[': true, '-': true, '#': true, '/': true, '$': true}

// opaque returns the end of the string, quoted name or comment that starts
// at sql[i], or i if none does. Nothing in one is a placeholder:
//   - 'strings', "names" and `names`, with a doubled quote inside; on MySQL
//     a backslash escapes the next character, and on PostgreSQL in E'...'
//   - -- comments to the end of the line (on MySQL, "--" then a space, as
//     there "a--b" is a minus a minus), # comments on MySQL, /* comments */
//   - $$...$$ and $tag$...$tag$ on PostgreSQL; [names] on SQL Server
//
// Left open at the end, it runs to the end of sql, as the database reads it.
func (d *sqlDialect) opaque(sql string, i int) int {
	c := sql[i]
	next := byte(0)
	if i+1 < len(sql) {
		next = sql[i+1]
	}
	switch {
	case c == '\'' || c == '"' || c == '`':
		esc := d.kind == KindMySQL ||
			(d.kind == KindPostgres && c == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e') && (i < 2 || !identByte(sql[i-2])))
		for j := i + 1; j < len(sql); j++ {
			switch {
			case esc && sql[j] == '\\':
				j++
			case sql[j] == c:
				return j + 1 // a doubled quote reads as two strings, which is the same
			}
		}
		return len(sql)
	case c == '[' && d.kind == KindMSSQL:
		for j := i + 1; j < len(sql); j++ {
			if sql[j] == ']' {
				if j+1 < len(sql) && sql[j+1] == ']' {
					j++
					continue
				}
				return j + 1
			}
		}
		return len(sql)
	case c == '-' && next == '-':
		if d.kind == KindMySQL && i+2 < len(sql) && !isSpace(sql[i+2]) {
			return i
		}
		return lineEnd(sql, i)
	case c == '#' && d.kind == KindMySQL:
		return lineEnd(sql, i)
	case c == '/' && next == '*':
		if j := strings.Index(sql[i+2:], "*/"); j >= 0 {
			return i + 2 + j + 2
		}
		return len(sql)
	case c == '$' && d.kind == KindPostgres && (i == 0 || !identByte(sql[i-1])):
		j := i + 1
		for j < len(sql) && sql[j] != '$' && identByte(sql[j]) && (j > i+1 || sql[j] < '0' || sql[j] > '9') {
			j++
		}
		if j >= len(sql) || sql[j] != '$' {
			return i // $1, or a $ that opens nothing
		}
		tag := sql[i : j+1]
		if k := strings.Index(sql[j+1:], tag); k >= 0 {
			return j + 1 + k + len(tag)
		}
		return len(sql)
	}
	return i
}

func lineEnd(sql string, i int) int {
	if j := strings.IndexByte(sql[i:], '\n'); j >= 0 {
		return i + j + 1
	}
	return len(sql)
}

func identByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// ---- filters --------------------------------------------------------------

var opSQL = map[q.Op]string{
	q.OpEq: " = ", q.OpNe: " <> ", q.OpLt: " < ", q.OpLte: " <= ",
	q.OpGt: " > ", q.OpGte: " >= ", q.OpLike: " LIKE ", q.OpNotLike: " NOT LIKE ",
}

func (b *buf) value(v any) error {
	switch x := v.(type) {
	case q.F:
		// Always a column name, quoted whatever it holds: q.F built from a
		// request ("compare with ?col=") can't carry SQL.
		b.w(b.d.ident(string(x)))
	case q.Query:
		b.w("(")
		if err := b.selectQuery(x); err != nil {
			return err
		}
		b.w(")")
	default:
		b.arg(v)
	}
	return nil
}

func (b *buf) filter(f q.Filter) error {
	switch x := f.(type) {
	case nil:
		b.w("1=1")
	case q.Cond:
		return b.cond(x)
	case q.AndFilter:
		return b.join(x.Inner, " AND ")
	case q.OrFilter:
		return b.join(x.Inner, " OR ")
	case q.NotFilter:
		b.w("NOT (")
		if err := b.filter(x.Inner); err != nil {
			return err
		}
		b.w(")")
	case q.ExprFilter:
		return b.raw(x.SQL, x.Args, true)
	case q.JSONCond:
		return b.jsonCond(x)
	case q.JSONContainsCond:
		return b.jsonContains(x)
	default:
		return fmt.Errorf("dialect: unsupported filter %T", f)
	}
	return nil
}

func (b *buf) join(fs []q.Filter, sep string) error {
	b.w("(")
	for i, f := range fs {
		if i > 0 {
			b.w(sep)
		}
		// A raw fragment may hold its own OR: "a = 1 OR b = 2" next to a
		// soft-delete or tenant filter would read a = 1 OR (b = 2 AND ...),
		// letting every a = 1 row through. Its own parentheses keep it whole.
		_, raw := f.(q.ExprFilter)
		if raw {
			b.w("(")
		}
		if err := b.filter(f); err != nil {
			return err
		}
		if raw {
			b.w(")")
		}
	}
	b.w(")")
	return nil
}

func (b *buf) cond(c q.Cond) error {
	field := b.d.Quote(c.Field)
	switch c.Op {
	case q.OpNull:
		b.w(field, " IS NULL")
		return nil
	case q.OpNotNull:
		b.w(field, " IS NOT NULL")
		return nil
	case q.OpIn, q.OpNotIn:
		not := c.Op == q.OpNotIn
		if len(c.Values) == 1 {
			if sub, ok := c.Values[0].(q.Query); ok {
				b.w(field)
				if not {
					b.w(" NOT")
				}
				b.w(" IN ")
				return b.value(sub)
			}
		}
		vs, hasNull := withoutNull(c.Values)
		switch {
		case len(vs) == 0 && hasNull:
			if not {
				b.w(field, " IS NOT NULL")
			} else {
				b.w(field, " IS NULL")
			}
			return nil
		case len(vs) == 0:
			if not {
				b.w("1=1")
			} else {
				b.w("1=0")
			}
			return nil
		}
		// A NULL in the list never compares equal, and makes NOT IN match
		// nothing at all; it means IS NULL instead, as with Eq and Ne.
		if hasNull {
			b.w("(")
		}
		b.w(field)
		if not {
			b.w(" NOT")
		}
		b.w(" IN (")
		for i, v := range vs {
			if i > 0 {
				b.w(", ")
			}
			if err := b.value(v); err != nil {
				return err
			}
		}
		b.w(")")
		if hasNull {
			if not {
				b.w(" AND ", field, " IS NOT NULL)")
			} else {
				b.w(" OR ", field, " IS NULL)")
			}
		}
		return nil
	}
	if isNull(c.Value) {
		switch c.Op {
		case q.OpEq:
			b.w(field, " IS NULL")
			return nil
		case q.OpNe:
			b.w(field, " IS NOT NULL")
			return nil
		}
	}
	op, ok := opSQL[c.Op]
	if !ok {
		return fmt.Errorf("dialect: unknown operator %d", c.Op)
	}
	b.w(field, op)
	return b.value(c.Value)
}

// withoutNull returns vs without its nil values, and whether it had any.
// It allocates only when there is one to take out.
func withoutNull(vs []any) ([]any, bool) {
	for i, v := range vs {
		if !isNull(v) {
			continue
		}
		out := append([]any(nil), vs[:i]...)
		for _, v := range vs[i+1:] {
			if !isNull(v) {
				out = append(out, v)
			}
		}
		return out, true
	}
	return vs, false
}

// isNull reports whether v is sent as NULL: nil, a nil pointer, or a
// driver.Valuer whose value is nil (sql.NullString{}, an invalid
// sql.Null[T], a nil array). Compared with =, NULL matches no row, so Eq and
// In turn it into IS NULL. A Valuer is asked only if it is a struct or a nil
// slice or map: those are cheap to ask, and other kinds are never NULL.
func isNull(v any) bool {
	switch v.(type) {
	case nil:
		return true
	case string, int, int64, int32, bool, float64, []byte, time.Time, q.Query, q.F:
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer:
		return rv.IsNil()
	case reflect.Struct:
	case reflect.Slice, reflect.Map:
		if !rv.IsNil() {
			return false
		}
	default:
		return false
	}
	dv, ok := v.(driver.Valuer)
	if !ok {
		return false
	}
	x, err := dv.Value()
	return err == nil && x == nil
}

// ---- select ---------------------------------------------------------------

func (d *sqlDialect) Select(qq q.Query) (Stmt, error) {
	b := d.newBuf()
	if err := b.selectQuery(qq); err != nil {
		return Stmt{}, err
	}
	return b.stmt(), nil
}

func (d *sqlDialect) Count(qq q.Query) (Stmt, error) {
	b := d.newBuf()
	if qq.RawSQL != "" {
		b.w("SELECT COUNT(*) FROM (")
		if err := b.raw(qq.RawSQL, qq.RawArgs, true); err != nil {
			return Stmt{}, err
		}
		b.w(") ", d.Quote("t"))
		return b.stmt(), nil
	}
	qq.Sorts, qq.LimitN, qq.OffsetN, qq.Lock = nil, 0, 0, false
	if qq.IsDistinct || len(qq.GroupBy) > 0 {
		b.w("SELECT COUNT(*) FROM (")
		if err := b.selectQuery(qq); err != nil {
			return Stmt{}, err
		}
		b.w(") ", d.Quote("t"))
		return b.stmt(), nil
	}
	qq.Fields = []string{"COUNT(*)"}
	if err := b.selectQuery(qq); err != nil {
		return Stmt{}, err
	}
	return b.stmt(), nil
}

func (b *buf) selectQuery(qq q.Query) error {
	d := b.d
	if qq.RawSQL != "" {
		return b.raw(qq.RawSQL, qq.RawArgs, true)
	}
	if qq.Table == "" {
		return errors.New("dialect: query has no table")
	}
	b.w("SELECT ")
	if qq.IsDistinct {
		b.w("DISTINCT ")
	}
	mssqlTop := d.kind == KindMSSQL && qq.LimitN > 0 && qq.OffsetN == 0
	if mssqlTop {
		b.w("TOP (", strconv.Itoa(qq.LimitN), ") ")
	}
	if len(qq.Fields) == 0 {
		b.w("*")
	} else {
		for i, f := range qq.Fields {
			if i > 0 {
				b.w(", ")
			}
			b.w(d.Quote(f))
		}
	}
	// MySQL and SQL Server have no NULLS LAST, so a NullsLarge sort orders
	// by a CASE first. With DISTINCT an ORDER BY term must be selected
	// (SQL Server), so the CASE is selected under an alias and ordered by
	// that; it depends on a selected column only, so the rows stay distinct.
	nullsAlias := qq.IsDistinct && (d.kind == KindMySQL || d.kind == KindMSSQL)
	if nullsAlias {
		for i, s := range qq.Sorts {
			if s.NullsLarge {
				b.w(", ", nullsCase(d, s.Field), " AS ", d.ident(nullsName(i)))
			}
		}
	}
	b.w(" FROM ", d.Quote(qq.Table))
	if qq.Lock && d.kind == KindMSSQL {
		b.w(" WITH (UPDLOCK, ROWLOCK)")
	}
	for _, j := range qq.Joins {
		b.w(" ", string(j.Kind), " ", d.Quote(j.Table), " ON ")
		if err := b.raw(j.On, j.Args, true); err != nil {
			return err
		}
	}
	if qq.WhereCond != nil {
		b.w(" WHERE ")
		if err := b.filter(qq.WhereCond); err != nil {
			return err
		}
	}
	if len(qq.GroupBy) > 0 {
		b.w(" GROUP BY ")
		for i, g := range qq.GroupBy {
			if i > 0 {
				b.w(", ")
			}
			b.w(d.Quote(g))
		}
	}
	if qq.HavingCond != nil {
		b.w(" HAVING ")
		if err := b.filter(qq.HavingCond); err != nil {
			return err
		}
	}
	if len(qq.Sorts) > 0 {
		b.w(" ORDER BY ")
		for i, s := range qq.Sorts {
			if i > 0 {
				b.w(", ")
			}
			dir := " ASC"
			if s.Desc {
				dir = " DESC"
			}
			switch {
			case !s.NullsLarge:
				b.w(d.ident(s.Field), dir)
			case d.kind == KindPostgres || d.kind == KindSQLite:
				// Native, and valid with DISTINCT. SQLite has it since 3.30
				// (kiln needs 3.35 for RETURNING).
				nulls := " NULLS LAST"
				if s.Desc {
					nulls = " NULLS FIRST"
				}
				b.w(d.ident(s.Field), dir, nulls)
			case nullsAlias:
				b.w(d.ident(nullsName(i)), dir, ", ", d.ident(s.Field), dir)
			default:
				b.w(nullsCase(d, s.Field), dir, ", ", d.ident(s.Field), dir)
			}
		}
	}
	switch {
	case d.kind == KindMSSQL:
		if qq.OffsetN > 0 {
			// OFFSET needs an ORDER BY. With DISTINCT every ORDER BY term
			// must be selected, so order by the first selected column.
			switch {
			case len(qq.Sorts) > 0:
			case qq.IsDistinct:
				b.w(" ORDER BY 1")
			default:
				b.w(" ORDER BY (SELECT NULL)")
			}
			b.w(" OFFSET ", strconv.Itoa(qq.OffsetN), " ROWS")
			if qq.LimitN > 0 {
				b.w(" FETCH NEXT ", strconv.Itoa(qq.LimitN), " ROWS ONLY")
			}
		}
	default:
		if qq.LimitN > 0 {
			b.w(" LIMIT ", strconv.Itoa(qq.LimitN))
		} else if qq.OffsetN > 0 && d.kind != KindPostgres {
			// MySQL and SQLite require LIMIT before OFFSET.
			if d.kind == KindMySQL {
				b.w(" LIMIT 18446744073709551615")
			} else {
				b.w(" LIMIT -1")
			}
		}
		if qq.OffsetN > 0 {
			b.w(" OFFSET ", strconv.Itoa(qq.OffsetN))
		}
	}
	if qq.Lock && (d.kind == KindPostgres || d.kind == KindMySQL) {
		b.w(" FOR UPDATE")
	}
	return nil
}

// nullsCase is 1 for a NULL field and 0 otherwise: ordering by it first
// puts NULLs after every value.
func nullsCase(d *sqlDialect, field string) string {
	return "CASE WHEN " + d.ident(field) + " IS NULL THEN 1 ELSE 0 END"
}

// nullsName is the alias of sort term i's nullsCase in a DISTINCT select.
func nullsName(i int) string { return "kiln_nulls_" + strconv.Itoa(i) }

// ---- insert / update / delete --------------------------------------------

func (d *sqlDialect) Insert(ins Insert) (Stmt, error) {
	b := d.newBuf()
	oc := ins.OnConflict
	if oc != nil && d.kind == KindMSSQL {
		return Stmt{}, errors.New("dialect: OnConflict is not supported on SQL Server; use a MERGE via raw SQL")
	}
	if oc != nil && (d.kind == KindPostgres || d.kind == KindSQLite) && len(oc.Columns) == 0 && !oc.DoNothing {
		return Stmt{}, errors.New("dialect: OnConflict.Update requires conflict Columns on this database")
	}
	if len(ins.Rows) > 1 {
		n := len(ins.Rows) * len(ins.Columns)
		b.reserve(n, n*6+len(ins.Columns)*24) // "$123, " per value, quoted column list
	}
	b.w("INSERT INTO ", d.Quote(ins.Table))

	ret := ins.Returning
	if d.kind == KindMySQL {
		ret = ""
	}
	if d.kind == KindMSSQL && ret != "" && len(ins.Rows) > 1 && len(ins.Columns) > 0 {
		return d.mssqlMergeInsert(ins)
	}

	if len(ins.Columns) == 0 {
		switch d.kind {
		case KindMySQL:
			b.w(" () VALUES ()")
		case KindMSSQL:
			if ret != "" {
				b.w(" OUTPUT INSERTED.", d.ident(ret))
			}
			b.w(" DEFAULT VALUES")
		default:
			b.w(" DEFAULT VALUES")
		}
	} else {
		b.w(" (")
		for i, c := range ins.Columns {
			if i > 0 {
				b.w(", ")
			}
			b.w(d.ident(c))
		}
		b.w(")")
		if d.kind == KindMSSQL && ret != "" {
			b.w(" OUTPUT INSERTED.", d.ident(ret))
		}
		b.w(" VALUES ")
		for r, row := range ins.Rows {
			if len(row) != len(ins.Columns) {
				return Stmt{}, fmt.Errorf("dialect: row %d has %d values, want %d", r, len(row), len(ins.Columns))
			}
			if r > 0 {
				b.w(", ")
			}
			b.w("(")
			for i, v := range row {
				if i > 0 {
					b.w(", ")
				}
				b.arg(v)
			}
			b.w(")")
		}
	}

	if oc != nil {
		switch d.kind {
		case KindMySQL:
			if oc.DoNothing || len(oc.Update) == 0 {
				// A self-assignment ignores only duplicate-key conflicts,
				// unlike INSERT IGNORE which also hides other errors.
				c := ""
				if len(oc.Columns) > 0 {
					c = oc.Columns[0]
				} else if len(ins.Columns) > 0 {
					c = ins.Columns[0]
				}
				if c == "" {
					return Stmt{}, errors.New("dialect: OnConflict needs at least one column on MySQL")
				}
				qc := d.ident(c)
				b.w(" ON DUPLICATE KEY UPDATE ", qc, " = ", qc)
			} else {
				b.w(" ON DUPLICATE KEY UPDATE ")
				// MySQL has no WHERE here: each column keeps its value unless
				// every guard column matches. Assignments run left to right,
				// but a guard column never changes value (it is kept, or set to
				// the equal incoming value), so every IF sees the same answer.
				//
				// MySQL also takes no conflict target: a duplicate on any
				// unique key lands here. The conflict columns join the guard,
				// so a duplicate on another key leaves that row alone instead
				// of updating it.
				guard := ""
				for i, g := range oc.Columns {
					if slices.Contains(oc.Columns[:i], g) {
						continue
					}
					guard += " AND " + d.ident(g) + " <=> VALUES(" + d.ident(g) + ")"
				}
				for _, g := range oc.Guard {
					if !slices.Contains(oc.Columns, g) {
						guard += " AND " + d.ident(g) + " <=> VALUES(" + d.ident(g) + ")"
					}
				}
				guard = strings.TrimPrefix(guard, " AND ")
				for i, c := range oc.Update {
					if i > 0 {
						b.w(", ")
					}
					qc := d.ident(c)
					if guard == "" {
						b.w(qc, " = VALUES(", qc, ")")
					} else {
						b.w(qc, " = IF(", guard, ", VALUES(", qc, "), ", qc, ")")
					}
				}
				if ins.Returning != "" {
					// The id of the updated row, also when no value changed:
					// MySQL reports it only through LAST_INSERT_ID(expr).
					qr := d.ident(ins.Returning)
					if guard == "" {
						b.w(", ", qr, " = LAST_INSERT_ID(", qr, ")")
					} else {
						b.w(", ", qr, " = IF(", guard, ", LAST_INSERT_ID(", qr, "), ", qr, ")")
					}
				}
			}
		default:
			b.w(" ON CONFLICT")
			if len(oc.Columns) > 0 {
				b.w(" (")
				for i, c := range oc.Columns {
					if i > 0 {
						b.w(", ")
					}
					b.w(d.ident(c))
				}
				b.w(")")
				if oc.TargetNull != "" {
					b.w(" WHERE ", d.ident(oc.TargetNull), " IS NULL")
				}
			}
			if oc.DoNothing || len(oc.Update) == 0 {
				b.w(" DO NOTHING")
			} else {
				b.w(" DO UPDATE SET ")
				for i, c := range oc.Update {
					if i > 0 {
						b.w(", ")
					}
					qc := d.ident(c)
					b.w(qc, " = EXCLUDED.", qc)
				}
				for i, g := range oc.Guard {
					if i == 0 {
						b.w(" WHERE ")
					} else {
						b.w(" AND ")
					}
					qg := d.ident(g)
					b.w(d.Quote(ins.Table), ".", qg, " = EXCLUDED.", qg)
				}
			}
		}
	}

	if ret != "" && d.kind != KindMSSQL {
		b.w(" RETURNING ", d.ident(ret))
	}
	return b.stmt(), nil
}

func (d *sqlDialect) Update(table string, set []q.Mutation, where q.Filter) (Stmt, error) {
	if len(set) == 0 {
		return Stmt{}, errors.New("dialect: update without SET")
	}
	b := d.newBuf()
	b.w("UPDATE ", d.Quote(table), " SET ")
	for i, m := range set {
		if i > 0 {
			b.w(", ")
		}
		f := d.ident(m.Field)
		b.w(f, " = ")
		switch m.Kind {
		case q.MutSet:
			if err := b.value(m.Value); err != nil {
				return Stmt{}, err
			}
		case q.MutInc:
			b.w(f, " + ")
			b.arg(m.Value)
		case q.MutExpr:
			if err := b.raw(m.SQL, m.Args, true); err != nil {
				return Stmt{}, err
			}
		}
	}
	if where != nil {
		b.w(" WHERE ")
		if err := b.filter(where); err != nil {
			return Stmt{}, err
		}
	}
	return b.stmt(), nil
}

func (d *sqlDialect) Delete(table string, where q.Filter) (Stmt, error) {
	b := d.newBuf()
	b.w("DELETE FROM ", d.Quote(table))
	if where != nil {
		b.w(" WHERE ")
		if err := b.filter(where); err != nil {
			return Stmt{}, err
		}
	}
	return b.stmt(), nil
}

// mssqlMergeInsert inserts several rows and returns (position, id) pairs:
//
//	MERGE INTO [t] USING (VALUES (@p1, @p2, 0), (@p3, @p4, 1)) AS s ([a], [b], [kiln_pos])
//	ON 1 = 0 WHEN NOT MATCHED THEN INSERT ([a], [b]) VALUES (s.[a], s.[b])
//	OUTPUT s.[kiln_pos], INSERTED.[id];
//
// A plain INSERT ... OUTPUT does not guarantee that rows come back in
// VALUES order; MERGE can output the source position next to the new id.
func (d *sqlDialect) mssqlMergeInsert(ins Insert) (Stmt, error) {
	b := d.newBuf()
	n := len(ins.Rows) * len(ins.Columns)
	b.reserve(n, n*8+len(ins.Columns)*48)
	pos := d.ident(PositionColumn)
	b.w("MERGE INTO ", d.Quote(ins.Table), " USING (VALUES ")
	for r, row := range ins.Rows {
		if len(row) != len(ins.Columns) {
			return Stmt{}, fmt.Errorf("dialect: row %d has %d values, want %d", r, len(row), len(ins.Columns))
		}
		if r > 0 {
			b.w(", ")
		}
		b.w("(")
		for _, v := range row {
			b.arg(v)
			b.w(", ")
		}
		b.w(strconv.Itoa(r), ")")
	}
	b.w(") AS s (")
	for _, c := range ins.Columns {
		b.w(d.ident(c), ", ")
	}
	b.w(pos, ") ON 1 = 0 WHEN NOT MATCHED THEN INSERT (", d.quoteList(ins.Columns), ") VALUES (")
	for i, c := range ins.Columns {
		if i > 0 {
			b.w(", ")
		}
		b.w("s.", d.ident(c))
	}
	b.w(") OUTPUT s.", pos, ", INSERTED.", d.ident(ins.Returning), ";")
	return b.stmt(), nil
}

// utcArg sends times in UTC (the same instant) where the column keeps no
// zone. SQLite stores text: the driver can't read back a fixed-offset zone
// (what time.Parse returns for "...+05:00", e.g. from JSON), and mixed
// offsets sort wrongly. SQL Server's DATETIME2 drops the offset, so a
// +05:00 time would read back 5 hours off. (PostgreSQL uses TIMESTAMPTZ;
// the MySQL driver converts to its connection zone itself.)
func utcArg(v any) any {
	switch t := v.(type) {
	case time.Time:
		if t.Location() != time.UTC {
			return t.UTC()
		}
	case *time.Time:
		if t != nil && t.Location() != time.UTC {
			u := t.UTC()
			return &u
		}
	case sql.NullTime:
		if t.Valid && t.Time.Location() != time.UTC {
			return sql.NullTime{Time: t.Time.UTC(), Valid: true}
		}
	}
	return v
}

// isNumber reports whether s is a numeric literal such as 1 or 2.5 (kept
// unquoted, e.g. in a select list); "3d_model" is an identifier.
func isNumber(s string) bool {
	if len(s) > 1 && s[0] == '-' {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if (s[i] < '0' || s[i] > '9') && s[i] != '.' {
			return false
		}
	}
	return true
}
