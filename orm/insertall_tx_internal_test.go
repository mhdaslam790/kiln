package orm

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
)

type hookedUser struct {
	ID   int64  `db:"id,primary"`
	Name string `db:"name"`
}

func (*hookedUser) AfterInsert(context.Context) error { return nil }

// usersWithIDs returns n records whose ids are set, so the insert needs no
// RETURNING and the fake driver can answer it.
func usersWithIDs(n int) []benchUser {
	us := make([]benchUser, n)
	for i := range us {
		us[i] = benchUser{ID: int64(i + 1), Name: "Ada", Email: "ada@example.com"}
	}
	return us
}

func TestInsertAllTransaction(t *testing.T) {
	ctx := context.Background()
	open := func(d dialect.Dialect, opts ...Option) (*DB, *fakeDriver) {
		fd := &fakeDriver{}
		sqldb := sql.OpenDB(fakeConnector{fd})
		t.Cleanup(func() { sqldb.Close() })
		opts = append(opts, WithClock(func() time.Time { return benchTime }))
		return Open(sqldb, d, opts...), fd
	}
	for _, tc := range []struct {
		name   string
		run    func(t *testing.T) int64
		begins int64
	}{
		{"one statement needs no transaction", func(t *testing.T) int64 {
			db, fd := open(dialect.Postgres())
			must(t, For[benchUser](db).InsertAll(ctx, usersWithIDs(100)))
			return fd.begins.Load()
		}, 0},
		{"one record needs no transaction", func(t *testing.T) int64 {
			db, fd := open(dialect.Postgres())
			must(t, For[benchUser](db).InsertAll(ctx, usersWithIDs(1)))
			return fd.begins.Load()
		}, 0},
		{"several statements share one", func(t *testing.T) int64 {
			// SQLite: at most 999 values per statement, so 200 rows of 8 columns need 2
			db, fd := open(dialect.SQLite())
			must(t, For[benchUser](db).InsertAll(ctx, usersWithIDs(200)))
			return fd.begins.Load()
		}, 1},
		{"after hook rolls back with the insert", func(t *testing.T) int64 {
			db, fd := open(dialect.Postgres())
			must(t, For[hookedUser](db).InsertAll(ctx, []hookedUser{{ID: 1}, {ID: 2}}))
			return fd.begins.Load()
		}, 1},
		{"after-write plugin rolls back with the insert", func(t *testing.T) int64 {
			p := &afterRec{}
			db, fd := open(dialect.Postgres(), Use(p))
			p.db = db
			must(t, For[benchUser](db).InsertAll(ctx, usersWithIDs(10)))
			for i, in := range p.inTx {
				if !in {
					t.Errorf("AfterWrite %d ran outside a transaction", i)
				}
			}
			return fd.begins.Load()
		}, 1},
		{"no savepoint inside a transaction", func(t *testing.T) int64 {
			db, fd := open(dialect.Postgres())
			must(t, db.Transaction(ctx, func(ctx context.Context) error {
				return For[benchUser](db).InsertAll(ctx, usersWithIDs(100))
			}))
			return fd.begins.Load() // the outer transaction only
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.run(t); got != tc.begins {
				t.Errorf("transactions started = %d, want %d", got, tc.begins)
			}
		})
	}
}
