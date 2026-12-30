// Package orm is a repository-style ORM on top of database/sql.
//
//	sqldb, _ := sql.Open("pgx", dsn)
//	db := orm.Open(sqldb, dialect.Postgres())
//
//	users := orm.For[User](db)
//	u, err := users.Find(ctx, q.Eq("email", "a@b.c"))
//	err = db.Transaction(ctx, func(ctx context.Context) error {
//		return users.Insert(ctx, &User{Name: "Ann"})
//	})
//
// Transactions travel in the context: every call made with the ctx passed
// to the Transaction callback runs inside that transaction.
package orm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

// ErrNotFound is returned by Find-style methods when no row matches.
var ErrNotFound = errors.New("orm: record not found")

// ErrStale is returned by Update and Delete on a model with a lock field
// (“Version int `db:"version,lock"` “) when the row's version is no longer
// the one the record was read with: someone else changed or deleted it in
// the meantime. Reload the record and apply the change again, or report a
// conflict to the user. Nothing was written.
var ErrStale = errors.New("orm: record was changed or deleted since it was read")

// ConstraintError wraps a driver error caused by a constraint violation.
type ConstraintError struct {
	Kind dialect.ErrorKind
	Err  error
}

func (e *ConstraintError) Error() string { return fmt.Sprintf("orm: %s constraint: %v", e.Kind, e.Err) }
func (e *ConstraintError) Unwrap() error { return e.Err }

// IsUniqueViolation reports whether err is a unique/primary key violation.
func IsUniqueViolation(err error) bool { return isKind(err, dialect.ErrUnique) }

// IsForeignKeyViolation reports whether err is a foreign key violation.
func IsForeignKeyViolation(err error) bool { return isKind(err, dialect.ErrForeignKey) }

func isKind(err error, k dialect.ErrorKind) bool {
	var ce *ConstraintError
	return errors.As(err, &ce) && ce.Kind == k
}

// Event describes one executed statement, for logging and metrics.
type Event struct {
	SQL      string
	Args     []any
	Duration time.Duration
	Err      error
	InTx     bool
	// Cached is true when the result came from the query cache and the
	// database was not contacted.
	Cached bool
	// Table is the table the ORM call worked on ("" for raw SQL) and
	// Action what it did (ActionRaw for db.Query, db.Exec and q.SQL). Use
	// them to label metrics and spans without parsing SQL.
	Table  string
	Action Action
}

// op describes the ORM call a statement belongs to, for Event.
type op struct {
	action Action
	table  string
}

// Option configures a DB.
type Option func(*DB)

// WithHook registers a function called after every statement (and every
// cache hit). It is called from whichever goroutine ran the statement, so it
// must be safe for concurrent use.
func WithHook(fn func(ctx context.Context, e Event)) Option {
	return Use(hookFunc(fn))
}

// WithLogger logs every statement at debug level, and statements slower
// than slow (if > 0) or failing at warn level.
func WithLogger(l *slog.Logger, slow time.Duration) Option {
	return WithHook(func(ctx context.Context, e Event) {
		attrs := []any{"sql", e.SQL, "duration", e.Duration}
		if e.Cached {
			attrs = append(attrs, "cached", true)
		}
		switch {
		case e.Err != nil && !errors.Is(e.Err, sql.ErrNoRows):
			l.WarnContext(ctx, "query failed", append(attrs, "error", e.Err)...)
		case slow > 0 && e.Duration >= slow:
			l.WarnContext(ctx, "slow query", attrs...)
		default:
			l.DebugContext(ctx, "query", attrs...)
		}
	})
}

// WithReplicas routes reads (Find, FindAll, Count, Select, Query, Preload)
// to the given read replicas, round-robin. Reads inside a transaction, and
// reads made with a context from UsePrimary, always go to the primary.
func WithReplicas(replicas ...*sql.DB) Option {
	return func(db *DB) { db.replicas = append(db.replicas, replicas...) }
}

type primaryKey struct{}

// UsePrimary returns a context whose reads go to the primary database, e.g.
// right after a write when replica lag would matter.
func UsePrimary(ctx context.Context) context.Context {
	return context.WithValue(ctx, primaryKey{}, true)
}

// WithQueryTimeout gives every statement at most d to finish, so one stuck
// query (a lock wait, a missing index) cannot hold a connection forever
// and exhaust the pool. A context deadline that is earlier wins. The
// timeout covers one statement including reading its rows; InsertAll
// applies it to each batch. Starting a transaction is never limited: the
// transaction lives as long as your function. A timed-out statement
// returns an error matching context.DeadlineExceeded.
//
// The MySQL driver does not stop a statement on the server when its ctx
// ends: it only drops the connection, and the statement runs on (a write
// still commits). So on MySQL/MariaDB the server is given the limit too,
// and the client waits a little longer (d, at most 1s, more) for its
// answer: MariaDB stops any statement (max_statement_time), MySQL only
// SELECTs (MAX_EXECUTION_TIME; it has no limit for writes).
func WithQueryTimeout(d time.Duration) Option { return func(db *DB) { db.timeout = d } }

// noCancel is returned by stmtCtx when no timeout applies (no allocation).
var noCancel context.CancelFunc = func() {}

// stmtCtx returns the context for one statement: ctx with the query
// timeout, unless there is none or ctx already ends sooner. Always call
// the cancel function once the statement and its rows are done.
func (db *DB) stmtCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	d := db.timeout
	if d <= 0 {
		return ctx, noCancel
	}
	if db.serverLimit != "" {
		d += min(d, time.Second) // let the server's own limit answer first
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= d {
		return ctx, noCancel
	}
	return context.WithTimeout(ctx, d)
}

// limitSQL adds the server-side statement limit (MySQL/MariaDB with
// WithQueryTimeout) to query. MariaDB runs the /*M! comment and ignores the
// /*+ hint; MySQL does the reverse.
func (db *DB) limitSQL(query string) string {
	if db.serverLimit == "" || strings.Contains(query, ";") {
		return query
	}
	trimmed := strings.TrimLeft(query, " \t\r\n")
	if len(trimmed) > 7 && strings.EqualFold(trimmed[:6], "SELECT") && isSpace(trimmed[6]) {
		return db.serverLimit + trimmed[:6] + db.serverHint + trimmed[6:]
	}
	return db.serverLimit + query
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// wrapStream maps an error met while reading rows: the server's statement
// limit can stop a SELECT after its first rows were sent.
func (db *DB) wrapStream(err error) error {
	if err != nil && db.serverLimit != "" && statementTimeout(err) {
		return fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
	}
	return err
}

// statementTimeout reports MariaDB's and MySQL's "statement stopped by its
// time limit" errors (1969, 3024).
func statementTimeout(err error) bool {
	m := err.Error()
	return strings.Contains(m, "Error 1969") || strings.Contains(m, "Error 3024")
}

// WithRetry runs a top-level Transaction again, up to n more times, when
// the database aborts it on purpose: a deadlock, a serialization failure
// (SERIALIZABLE / REPEATABLE READ conflicts), a lock wait timeout on MySQL
// or a busy SQLite database. These are expected under load and the
// database's advice is to retry; without retrying, users see random
// errors.
//
// The whole function runs again in a new transaction, never a single
// statement inside one (that would apply half a transaction twice), so it
// must be safe to repeat: keep side effects such as sending email or
// calling other services outside it. Attempts wait 10ms, 20ms, 40ms ...
// (with jitter, at most 1s) and stop early when ctx is done. Nested
// Transactions, db.Begin and statements outside a transaction are not
// retried. The last error is returned if every attempt fails.
func WithRetry(n int) Option { return func(db *DB) { db.retries = n } }

// WithClock overrides time.Now for timestamps (useful in tests). Its times
// are cut to whole microseconds, as the default clock's are.
func WithClock(now func() time.Time) Option {
	return func(db *DB) { db.now = func() time.Time { return now().Truncate(time.Microsecond) } }
}

// Now returns the current time from the DB's clock (WithClock, or
// time.Now in UTC), as used for created_at and updated_at. Plugins that
// record times use it too, so a fixed clock in tests applies everywhere.
//
// It has whole microseconds, the precision PostgreSQL, MySQL (DATETIME(6))
// and SQL Server keep: a record holds the time the database stored, so it
// equals the one read back and finds its row with q.Eq.
func (db *DB) Now() time.Time { return db.now() }

// DB is the entry point of the ORM. It is safe for concurrent use.
type DB struct {
	sql          *sql.DB
	dialect      dialect.Dialect
	hooks        []func(context.Context, Event) // ObservePlugin.AfterQuery, incl. WithHook
	guards       []GuardPlugin
	routes       []RoutePlugin
	queryPlugins []QueryPlugin
	writePlugins []WritePlugin // CheckPlugins last
	checkPlugins int           // how many of writePlugins are CheckPlugins
	readPlugins  []ReadPlugin
	// upsertPlugins add guard columns to upserts (UpsertPlugin)
	upsertPlugins []UpsertPlugin
	txPlugins     []TxPlugin
	// afterWritePlugins: AfterWritePlugin; makes single-record writes transactional
	afterWritePlugins []AfterWritePlugin
	now               func() time.Time
	spSeq             atomic.Int64
	replicas          []*sql.DB
	rr                atomic.Uint64
	timeout           time.Duration // per statement; 0 = none (WithQueryTimeout)
	serverLimit       string        // MySQL/MariaDB: statement prefix enforcing timeout on the server
	serverHint        string        // MySQL: hint after SELECT enforcing timeout on the server
	cache             *resultCache  // nil unless WithCache
	stmts             *stmtCache    // nil unless WithStmtCache
	retries           int           // WithRetry
}

// Open wraps an existing *sql.DB.
func Open(db *sql.DB, d dialect.Dialect, opts ...Option) *DB {
	o := &DB{sql: db, dialect: d, now: func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }}
	for _, opt := range opts {
		opt(o)
	}
	if o.timeout > 0 && d.Kind() == dialect.KindMySQL {
		secs := strconv.FormatFloat(o.timeout.Seconds(), 'f', -1, 64)
		o.serverLimit = "/*M!100100 SET STATEMENT max_statement_time=" + secs + " FOR */ "
		o.serverHint = " /*+ MAX_EXECUTION_TIME(" + strconv.FormatInt(max(o.timeout.Milliseconds(), 1), 10) + ") */"
	}
	return o
}

// Connect opens a database with the given driver name and DSN and pings it.
func Connect(ctx context.Context, driver, dsn string, d dialect.Dialect, opts ...Option) (*DB, error) {
	s, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	if err := s.PingContext(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return Open(s, d, opts...), nil
}

// SQL returns the underlying *sql.DB.
func (db *DB) SQL() *sql.DB { return db.sql }

// Dialect returns the dialect in use.
func (db *DB) Dialect() dialect.Dialect { return db.dialect }

// Close closes the underlying *sql.DB and any replicas.
func (db *DB) Close() error {
	db.stmts.closeAll()
	errs := []error{db.sql.Close()}
	for _, r := range db.replicas {
		errs = append(errs, r.Close())
	}
	return errors.Join(errs...)
}

// Ping verifies the connection.
func (db *DB) Ping(ctx context.Context) error { return db.sql.PingContext(ctx) }

type conn interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type txKey struct{ db *DB }

type txState struct {
	tx      *sql.Tx
	mu      sync.Mutex
	touched map[string]bool // tables written, invalidated in the cache on commit
	wrote   atomic.Bool     // a write ran (route plugins are told again on commit)
	undo    []undoField     // struct fields to restore on rollback (tx_undo.go)
}

func (db *DB) txFrom(ctx context.Context) *txState {
	st, _ := ctx.Value(txKey{db}).(*txState)
	return st
}

type connKey struct{ db *DB }

func (db *DB) pinned(ctx context.Context) *sql.Conn {
	c, _ := ctx.Value(connKey{db}).(*sql.Conn)
	return c
}

func (db *DB) conn(ctx context.Context) conn {
	if st := db.txFrom(ctx); st != nil {
		return st.tx
	}
	if c := db.pinned(ctx); c != nil {
		return c
	}
	return db.sql
}

// WithConn pins one pooled connection for every call made with the ctx
// passed to fn (including transactions started inside it). Use it for
// session state: SET statements, temporary tables, PRAGMAs, locks.
//
// That state must not reach whoever uses the connection next, so on
// PostgreSQL and MySQL/MariaDB the connection is closed afterwards instead
// of going back to the pool (their drivers do not reset sessions). SQL
// Server's driver resets the session itself. SQLite keeps the connection:
// closing it would lose an in-memory database and PRAGMAs set at startup,
// so undo what you change there.
func (db *DB) WithConn(ctx context.Context, fn func(ctx context.Context) error) error {
	if db.pinned(ctx) != nil || db.txFrom(ctx) != nil {
		return fn(ctx)
	}
	c, err := db.sql.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if k := db.dialect.Kind(); k == dialect.KindPostgres || k == dialect.KindMySQL {
		// Runs on a panic or runtime.Goexit too. Returning ErrBadConn
		// from Raw makes database/sql close the connection.
		defer c.Raw(func(any) error { return driver.ErrBadConn }) //nolint:errcheck
	}
	return fn(context.WithValue(ctx, connKey{db}, c))
}

// InTransaction reports whether ctx carries a transaction of this DB.
func (db *DB) InTransaction(ctx context.Context) bool { return db.txFrom(ctx) != nil }

// Transaction runs fn in a transaction, committing if fn returns nil and
// rolling back on error or panic. Nested calls use savepoints, so an inner
// failure rolls back only the inner block.
func (db *DB) Transaction(ctx context.Context, fn func(ctx context.Context) error) error {
	return db.TransactionOpts(ctx, nil, fn)
}

// TransactionOpts is Transaction with explicit isolation / read-only options
// (ignored for nested transactions).
func (db *DB) TransactionOpts(ctx context.Context, opts *sql.TxOptions, fn func(ctx context.Context) error) error {
	if st := db.txFrom(ctx); st != nil {
		return db.savepoint(ctx, st, fn)
	}
	err := db.runTx(ctx, opts, fn)
	for i := 0; err != nil && i < db.retries && db.dialect.Classify(err) == dialect.ErrRetryable; i++ {
		if !backoff(ctx, i) {
			return err
		}
		err = db.runTx(ctx, opts, fn)
	}
	return err
}

// backoff waits before retry attempt i (10ms doubling, at most 1s, with
// full jitter) and reports false if ctx ended first.
func backoff(ctx context.Context, i int) bool {
	d := min(10*time.Millisecond<<i, time.Second)
	t := time.NewTimer(d/2 + rand.N(d/2+1))
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// runTx runs fn in one new transaction: commit on nil, roll back on an
// error, a panic or runtime.Goexit.
func (db *DB) runTx(ctx context.Context, opts *sql.TxOptions, fn func(ctx context.Context) error) (err error) {
	st, tctx, err := db.begin(ctx, opts)
	if err != nil {
		return err
	}
	returned := false
	defer func() {
		// fn panicked (the panic goes on after this) or called
		// runtime.Goexit, as t.Fatal does in a test: neither recovers a
		// value, so test for "fn did not return". Left open, the
		// transaction would keep its connection and locks for good.
		if !returned {
			_ = st.tx.Rollback()
			st.revert(0)
		}
	}()
	err = fn(tctx)
	returned = true
	if err != nil {
		st.revert(0)
		if rbErr := st.tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(err, rbErr)
		}
		return err
	}
	return db.commit(ctx, st)
}

// begin starts a transaction and returns its state and the context that
// carries it. Transaction uses it directly (no Tx allocation).
func (db *DB) begin(ctx context.Context, opts *sql.TxOptions) (*txState, context.Context, error) {
	var (
		tx  *sql.Tx
		err error
	)
	if len(db.guards) != 0 {
		if err := db.allow(ctx); err != nil {
			return nil, nil, err
		}
	}
	if c := db.pinned(ctx); c != nil {
		tx, err = c.BeginTx(ctx, opts)
	} else {
		tx, err = db.sql.BeginTx(ctx, opts)
	}
	if len(db.guards) != 0 {
		db.done(ctx, err)
	}
	if err != nil {
		return nil, nil, err
	}
	for _, p := range db.txPlugins {
		if err := p.AfterBegin(ctx, tx); err != nil {
			_ = tx.Rollback()
			return nil, nil, fmt.Errorf("orm: plugin %s: %w", p.Name(), err)
		}
	}
	st := &txState{tx: tx}
	return st, context.WithValue(ctx, txKey{db}, st), nil
}

// commit commits st, then invalidates cached results for the tables it
// wrote. Invalidating only after commit means concurrent readers never
// cache rows that might still be rolled back.
func (db *DB) commit(ctx context.Context, st *txState) error {
	err := st.tx.Commit()
	if err != nil && db.commitRolledBack(err) {
		st.revert(0)
	} else {
		st.forget() // committed, or unknown (a lost connection): keep the values
	}
	// Invalidate unless the transaction certainly rolled back: after a
	// lost connection it may have committed, and a needless invalidation
	// only costs a refill.
	if db.cache != nil && (err == nil || !db.commitRolledBack(err)) {
		_ = db.cache.bump(ctx, st.touchedTables())
	}
	// Route plugins were told at each write; tell them again now, as the
	// changes only become visible (and replicate) from the commit on. A
	// transaction longer than kilnrw's window would otherwise end it early.
	if err == nil && len(db.routes) != 0 && st.wrote.Load() {
		db.wrote(ctx)
	}
	return err
}

// Tx is a transaction started with Begin.
type Tx struct {
	db     *DB
	st     *txState
	parent context.Context
	ctx    context.Context
}

// ErrNestedBegin is returned by Begin when ctx already carries a
// transaction of the same DB. Use Transaction for nested work: it creates
// a savepoint.
var ErrNestedBegin = errors.New("orm: Begin called inside a transaction; use Transaction for a savepoint")

// Begin starts a transaction and returns it without committing or rolling
// back. Most code should use Transaction, which does both for you; Begin
// is for lifetimes that do not fit a callback, such as test helpers that
// roll back when the test ends.
//
// Every call made with tx.Context() runs in the transaction, including
// Transaction (as a savepoint). Call Commit or Rollback exactly once.
func (db *DB) Begin(ctx context.Context, opts *sql.TxOptions) (*Tx, error) {
	if db.txFrom(ctx) != nil {
		return nil, ErrNestedBegin
	}
	st, tctx, err := db.begin(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &Tx{db: db, st: st, parent: ctx, ctx: tctx}, nil
}

// Context returns the context that carries the transaction.
func (t *Tx) Context() context.Context { return t.ctx }

// Commit commits the transaction, then invalidates cached results for the
// tables it wrote.
func (t *Tx) Commit() error { return t.db.commit(t.parent, t.st) }

// Rollback discards the transaction. It returns sql.ErrTxDone if the
// transaction was already committed or rolled back.
func (t *Tx) Rollback() error {
	err := t.st.tx.Rollback()
	if err == nil {
		t.st.revert(0)
	}
	return err
}

func (db *DB) savepoint(ctx context.Context, st *txState, fn func(ctx context.Context) error) (err error) {
	name := fmt.Sprintf("orm_sp_%d", db.spSeq.Add(1))
	if _, err := st.tx.ExecContext(ctx, db.dialect.Savepoint(name)); err != nil {
		return err
	}
	mark := st.undoMark()
	rollback := func() error {
		st.revert(mark)
		_, e := st.tx.ExecContext(ctx, db.dialect.RollbackTo(name))
		return e
	}
	returned := false
	defer func() {
		if !returned { // a panic or runtime.Goexit, as in runTx
			_ = rollback()
		}
	}()
	err = fn(ctx)
	returned = true
	if err != nil {
		if rbErr := rollback(); rbErr != nil {
			return errors.Join(err, rbErr)
		}
		return err
	}
	if rel := db.dialect.Release(name); rel != "" {
		_, err = st.tx.ExecContext(ctx, rel)
	}
	return err
}

func (db *DB) emit(ctx context.Context, s dialect.Stmt, o op, start time.Time, err error) {
	if len(db.hooks) == 0 {
		return
	}
	e := Event{SQL: s.SQL, Args: s.Args, Duration: time.Since(start), Err: err, InTx: db.InTransaction(ctx), Table: o.table, Action: o.action}
	for _, h := range db.hooks {
		h(ctx, e)
	}
}

func (db *DB) wrap(err error) error {
	if err == nil {
		return nil
	}
	if k := db.dialect.Classify(err); k != dialect.ErrOther {
		return &ConstraintError{Kind: k, Err: err}
	}
	return db.wrapStream(err)
}

// reader picks the connection for a read-only statement.
func (db *DB) reader(ctx context.Context) conn {
	if st := db.txFrom(ctx); st != nil {
		return st.tx
	}
	if c := db.pinned(ctx); c != nil {
		return c
	}
	if len(db.replicas) == 0 || ctx.Value(primaryKey{}) != nil {
		return db.sql
	}
	if len(db.routes) != 0 && db.readPrimary(ctx) {
		return db.sql
	}
	return db.replicas[int(db.rr.Add(1)%uint64(len(db.replicas)))]
}

// queryRead runs a read-only statement built from qq (nil for statements
// that do not come from a q.Query), through the result cache when the
// context asks for it.
func (db *DB) queryRead(ctx context.Context, s dialect.Stmt, qq *q.Query, a Action) (*sql.Rows, error) {
	o := op{a, ""}
	if qq != nil {
		o.table = qq.Table
		if qq.RawSQL != "" {
			o = op{ActionRaw, ""}
		}
	}
	if co, tables, ok := db.cachedRead(ctx, qq); ok {
		rows, err := db.queryCached(ctx, s, co, tables, o)
		return rows, db.wrapStream(err) // rows are read into the cache here
	}
	return db.queryReadDirect(ctx, s, o)
}

func (db *DB) queryReadDirect(ctx context.Context, s dialect.Stmt, o op) (*sql.Rows, error) {
	start := time.Now()
	rows, err := db.query(ctx, db.reader(ctx), s)
	db.emit(ctx, s, o, start, err)
	return rows, db.wrap(err)
}

func (db *DB) execStmt(ctx context.Context, s dialect.Stmt, o op) (sql.Result, error) {
	ctx, cancel := db.stmtCtx(ctx)
	defer cancel()
	start := time.Now()
	res, err := db.exec(ctx, db.conn(ctx), s)
	db.emit(ctx, s, o, start, err)
	if len(db.routes) != 0 && err == nil {
		db.wrote(ctx)
	}
	return res, db.wrap(err)
}

func (db *DB) queryStmt(ctx context.Context, s dialect.Stmt, o op) (*sql.Rows, error) {
	start := time.Now()
	rows, err := db.query(ctx, db.conn(ctx), s)
	db.emit(ctx, s, o, start, err)
	if len(db.routes) != 0 && err == nil && o.action != ActionSelect {
		db.wrote(ctx)
	}
	return rows, db.wrap(err)
}

func (db *DB) wrote(ctx context.Context) {
	if st := db.txFrom(ctx); st != nil {
		st.wrote.Store(true)
	}
	for _, r := range db.routes {
		r.Wrote(ctx)
	}
}

func (db *DB) readPrimary(ctx context.Context) bool {
	for _, r := range db.routes {
		if r.ReadPrimary(ctx) {
			return true
		}
	}
	return false
}

// Exec runs a raw statement ('?' placeholders are rewritten for the dialect).
func (db *DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	s, err := db.dialect.Raw(query, args)
	if err != nil {
		return nil, err
	}
	return db.execStmt(ctx, s, op{ActionRaw, ""})
}

// Executor returns the active transaction or the pool, as a raw
// database/sql executor (useful for migrations and third-party code).
func (db *DB) Executor(ctx context.Context) schema.Executor {
	return db.conn(ctx)
}
