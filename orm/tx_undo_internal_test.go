package orm

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
)

// A failed COMMIT restores the fields kiln set only when the error says
// the transaction certainly rolled back.
func TestCommitFailureRestoresStructs(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		err     error
		restore bool
	}{
		{errors.New("commit unexpectedly resulted in rollback"), true},
		{errors.New("ERROR: could not serialize access due to read/write dependencies (SQLSTATE 40001)"), true},
		{errors.New(`ERROR: duplicate key value violates unique constraint "u" (SQLSTATE 23505)`), true}, // deferred
		{errors.New("unexpected EOF"), false},                                                            // lost connection: it may have committed
	} {
		sqldb := sql.OpenDB(fakeConnector{&fakeDriver{commitErr: tc.err}})
		db := Open(sqldb, dialect.Postgres())
		u := usersWithIDs(1)[0]
		u.ID = 0 // the fake driver answers RETURNING with id 1
		err := db.Transaction(ctx, func(ctx context.Context) error {
			return For[benchUser](db).Insert(ctx, &u)
		})
		if err == nil {
			t.Fatalf("%v: commit error not returned", tc.err)
		}
		if restored := u.ID == 0 && u.CreatedAt.IsZero(); restored != tc.restore {
			t.Errorf("%v: id %d, created_at %v; restored = %v, want %v", tc.err, u.ID, u.CreatedAt, restored, tc.restore)
		}
		sqldb.Close()
	}
}

// The cache is invalidated after a failed COMMIT unless the transaction
// certainly rolled back: after a lost connection it may have committed.
func TestCommitFailureInvalidatesCache(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		err        error
		invalidate bool
	}{
		{errors.New("commit unexpectedly resulted in rollback"), false},
		{errors.New("unexpected EOF"), true},
	} {
		sqldb := sql.OpenDB(fakeConnector{&fakeDriver{commitErr: tc.err}})
		db := Open(sqldb, dialect.Postgres(), WithCache())
		u := usersWithIDs(1)[0]
		u.ID = 0
		users := For[benchUser](db)
		_ = db.Transaction(ctx, func(ctx context.Context) error { return users.Insert(ctx, &u) })
		_, ok, err := db.cache.store.Get(ctx, db.cache.versionKey(users.m.Table))
		must(t, err)
		if ok != tc.invalidate {
			t.Errorf("%v: invalidated = %v, want %v", tc.err, ok, tc.invalidate)
		}
		sqldb.Close()
	}
}
