package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
)

// lockConn is a driver connection whose "fail" statement errors; it counts
// how often it was closed.
type lockConn struct{ closed *atomic.Int32 }

func (c lockConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (c lockConn) Close() error                        { c.closed.Add(1); return nil }
func (c lockConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }
func (c lockConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if query == "fail" {
		return nil, errors.New("unlock failed")
	}
	return driver.RowsAffected(0), nil
}

type lockConnector struct{ closed *atomic.Int32 }

func (c lockConnector) Connect(context.Context) (driver.Conn, error) { return lockConn(c), nil }
func (c lockConnector) Driver() driver.Driver                        { return nil }

func TestReleaseLock(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		unlock     string
		wantClosed int32
	}{
		{"unlock", 0}, // released: the connection goes back to the pool
		{"fail", 1},   // not released: closing the connection ends the session and its lock
	} {
		var closed atomic.Int32
		db := sql.OpenDB(lockConnector{&closed})
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		releaseLock(ctx, conn, tc.unlock)
		_ = conn.Close()
		if got := closed.Load(); got != tc.wantClosed {
			t.Errorf("unlock %q: connection closed %d times, want %d", tc.unlock, got, tc.wantClosed)
		}
		_ = db.Close()
	}
}
