package orm

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
)

func TestServerStatementLimit(t *testing.T) {
	sqldb := sql.OpenDB(fakeConnector{&fakeDriver{rows: 1}})
	t.Cleanup(func() { sqldb.Close() })

	db := Open(sqldb, dialect.MySQL(), WithQueryTimeout(1500*time.Millisecond))
	const pre = "/*M!100100 SET STATEMENT max_statement_time=1.5 FOR */ "
	for in, want := range map[string]string{
		"SELECT * FROM `users`":        pre + "SELECT /*+ MAX_EXECUTION_TIME(1500) */ * FROM `users`",
		"\n  select id from users":     pre + "select /*+ MAX_EXECUTION_TIME(1500) */ id from users",
		"UPDATE `users` SET `age` = ?": pre + "UPDATE `users` SET `age` = ?",
		"SELECTED":                     pre + "SELECTED",     // not the SELECT keyword
		"SELECT 1; SELECT 2":           "SELECT 1; SELECT 2", // several statements: left alone
	} {
		if got := db.limitSQL(in); got != want {
			t.Errorf("limitSQL(%q)\n got %q\nwant %q", in, got, want)
		}
	}

	// The client waits d plus a grace period for the server's answer.
	ctx, cancel := db.stmtCtx(context.Background())
	dl, _ := ctx.Deadline()
	cancel()
	if left := time.Until(dl); left < 2400*time.Millisecond || left > 2500*time.Millisecond {
		t.Errorf("client deadline in %v, want 2.5s (1.5s + 1s grace)", left)
	}

	// The server's "stopped by its time limit" errors match DeadlineExceeded.
	for _, msg := range []string{
		"Error 1969 (70100): Query execution was interrupted (max_statement_time exceeded)",
		"Error 3024 (HY000): Query execution was interrupted, maximum statement execution time exceeded",
	} {
		if err := db.wrap(errors.New(msg)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("wrap(%q) = %v, want DeadlineExceeded", msg, err)
		}
	}
	if err := db.wrap(errors.New("Error 1146: no such table")); errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("an unrelated error matched DeadlineExceeded: %v", err)
	}

	// Other databases, or no timeout: SQL untouched, no grace.
	for _, other := range []*DB{
		Open(sqldb, dialect.Postgres(), WithQueryTimeout(time.Second)),
		Open(sqldb, dialect.MySQL()),
	} {
		if got := other.limitSQL("SELECT 1"); got != "SELECT 1" {
			t.Errorf("%s: limitSQL changed the SQL: %q", other.dialect.Kind(), got)
		}
		if err := errors.New("Error 1969"); other.wrap(err) != err {
			t.Errorf("%s: wrap changed the error", other.dialect.Kind())
		}
	}
}
