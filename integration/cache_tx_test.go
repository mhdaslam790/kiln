package integration

import (
	"context"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/cache"
	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// Cached reads and writes made through db.Begin and WithConn: reads inside
// skip the cache (never filling it with uncommitted rows), and writes
// invalidate when they become visible to others.
func TestResultCacheBeginAndWithConn(t *testing.T) {
	withCache(t, time.Minute, func(t *testing.T, db *orm.DB, h *hits) {
		ctx := context.Background()
		cctx := orm.Cached(ctx, time.Minute)
		users := orm.For[User](db)
		must(t, users.Insert(ctx, &User{Name: "a", Email: "a@x"}))
		count := func(ctx context.Context) int64 {
			t.Helper()
			n, err := users.Count(ctx)
			must(t, err)
			return n
		}
		count(cctx) // fill

		tx, err := db.Begin(cctx, nil)
		must(t, err)
		must(t, users.Insert(tx.Context(), &User{Name: "b", Email: "b@x"}))
		h.expect(t, "read in Begin tx", 1, 0, func() {
			if n := count(tx.Context()); n != 2 {
				t.Errorf("in tx: %d", n)
			}
		})
		// Other requests keep the committed answer while the tx is open
		// (SQLite has one connection here: the tx holds it).
		if db.Dialect().Kind() != dialect.KindSQLite {
			h.expect(t, "other request during tx", 0, 1, func() {
				if n := count(cctx); n != 1 {
					t.Errorf("uncommitted row visible to another request: %d", n)
				}
			})
		}
		must(t, tx.Commit())
		if n := count(cctx); n != 2 {
			t.Fatalf("after Commit: %d", n)
		}

		// A Begin tx rolled back leaves the cache valid.
		tx, err = db.Begin(ctx, nil)
		must(t, err)
		must(t, users.Insert(tx.Context(), &User{Name: "c", Email: "c@x"}))
		must(t, tx.Rollback())
		h.expect(t, "after Rollback", 0, 1, func() {
			if n := count(cctx); n != 2 {
				t.Fatalf("after Rollback: %d", n)
			}
		})

		// WithConn: reads skip the cache; writes invalidate at once.
		must(t, db.WithConn(cctx, func(cc context.Context) error {
			h.expect(t, "read in WithConn", 1, 0, func() { count(cc) })
			must(t, users.Insert(cc, &User{Name: "d", Email: "d@x"}))
			return nil
		}))
		if n := count(cctx); n != 3 {
			t.Fatalf("after WithConn write: %d", n)
		}
	})
}

// ctxStore fails once ctx is done, as Redis does.
type ctxStore struct{ *cache.Memory }

func (s ctxStore) Set(ctx context.Context, k string, v []byte, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.Memory.Set(ctx, k, v, ttl)
}

type cancelKey struct{}

// A request cancelled right after its write committed must still
// invalidate: otherwise the old rows stay cached until the TTL.
func TestResultCacheInvalidatesAfterCancel(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{
			orm.WithCache(orm.CacheStore(ctxStore{cache.NewMemory()})),
			orm.WithHook(func(ctx context.Context, e orm.Event) {
				if cancel, ok := ctx.Value(cancelKey{}).(context.CancelFunc); ok && e.Action == orm.ActionUpdate {
					cancel() // the request ends just after the statement
				}
			}),
		}
	}, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		cctx := orm.Cached(ctx, time.Hour)
		users := orm.For[User](db)
		u := User{TenantID: 1, Name: "old", Email: "cancel@x.io"}
		must(t, users.Insert(ctx, &u))
		_, err := users.FindByID(cctx, u.ID)
		must(t, err)

		req, cancel := context.WithCancel(ctx)
		defer cancel()
		_, err = users.UpdateAny(context.WithValue(req, cancelKey{}, cancel), q.Eq("id", u.ID), q.Set("name", "new"))
		must(t, err)
		got, err := users.FindByID(cctx, u.ID)
		must(t, err)
		if got.Name != "new" {
			t.Fatalf("cached read after a cancelled request's write = %q, want new", got.Name)
		}
	})
}
