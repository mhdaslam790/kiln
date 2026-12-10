package orm

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// An evicted statement stays usable until the call that took it releases
// it; only then is it closed.
func TestStmtCacheEvictWhileInUse(t *testing.T) {
	ctx := context.Background()
	pool := sql.OpenDB(fakeConnector{&fakeDriver{rows: 1}})
	t.Cleanup(func() { pool.Close() })
	c := &stmtCache{size: 1, pools: map[*sql.DB]*stmtLRU{}}

	inUse, err := c.get(ctx, pool, "SELECT 1")
	must(t, err)
	other, err := c.get(ctx, pool, "SELECT 2") // size 1: evicts SELECT 1
	must(t, err)
	c.release(other)
	if _, err := inUse.stmt.ExecContext(ctx); err != nil {
		t.Fatalf("evicted statement closed while in use: %v", err)
	}
	c.release(inUse)
	if _, err := inUse.stmt.ExecContext(ctx); err == nil {
		t.Fatal("evicted statement still open after its last release")
	}

	// A statement not in use is closed as soon as it is evicted.
	idle, err := c.get(ctx, pool, "SELECT 3") // evicts SELECT 2
	must(t, err)
	c.release(idle)
	if _, err := other.stmt.ExecContext(ctx); err == nil {
		t.Fatal("idle evicted statement left open")
	}
}

func TestStaleStmt(t *testing.T) {
	for msg, want := range map[string]bool{
		"ERROR: cached plan must not change result type (SQLSTATE 0A000)": true,
		"Error 1615 (HY000): Prepared statement needs to be re-prepared":  true,
		`ERROR: relation "nope" does not exist (SQLSTATE 42P01)`:          false,
		"Error 1146 (42S02): Table 'kiln.nope' doesn't exist":             false,
	} {
		if got := staleStmt(errors.New(msg)); got != want {
			t.Errorf("staleStmt(%q) = %v, want %v", msg, got, want)
		}
	}
}
