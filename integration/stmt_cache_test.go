package integration

import (
	"context"
	"sync"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// A statement cache much smaller than the number of distinct statements
// evicts constantly. A statement evicted while another goroutine is about
// to run it must not be closed under it ("sql: statement is closed").
func TestStmtCacheEvictionUnderLoad(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{orm.WithStmtCache(2)}
	}, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)
		must(t, users.Insert(ctx, &User{Name: "cache", Email: "cache@example.com"}))
		var wg sync.WaitGroup
		errs := make(chan error, 1)
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 200; i++ {
					// Different LIMITs and IN sizes are different SQL.
					_, err := users.FindAll(ctx, q.Eq("name", "cache"), q.Limit(i%6+1))
					if err == nil {
						_, err = users.Count(ctx, q.In("id", make([]any, i%4+1)...))
					}
					if err != nil {
						select {
						case errs <- err:
						default:
						}
						return
					}
				}
			}()
		}
		wg.Wait()
		select {
		case err := <-errs:
			t.Fatal(err)
		default:
		}
	})
}

// After a schema change, a cached statement whose result columns changed is
// rejected by PostgreSQL ("cached plan must not change result type"). The
// call must still succeed.
func TestStmtCacheAfterSchemaChange(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{orm.WithStmtCache(16)}
	}, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		posts := orm.For[Post](db)
		users := orm.For[User](db)
		u := User{Name: "schema", Email: "schema@example.com"}
		must(t, users.Insert(ctx, &u))
		must(t, posts.Insert(ctx, &Post{UserID: u.ID, Title: "one"}))
		var ids []struct {
			ID int64 `db:"id"`
		}
		const execSQL = "SELECT * FROM posts WHERE id > ?"
		must(t, db.Query(ctx, &ids, "SELECT * FROM posts")) // prepared and cached
		_, err := db.Exec(ctx, execSQL, 0)                  // the same through Exec
		must(t, err)
		_, err = db.Exec(ctx, "ALTER TABLE posts ADD zz_extra int")
		must(t, err)
		t.Cleanup(func() { _, _ = db.Exec(context.Background(), "ALTER TABLE posts DROP COLUMN zz_extra") })
		for i := range 2 {
			if err := db.Query(ctx, &ids, "SELECT * FROM posts"); err != nil || len(ids) != 1 {
				t.Fatalf("query %d after ALTER TABLE: %d rows, %v", i+1, len(ids), err)
			}
		}
		if _, err := db.Exec(ctx, execSQL, 0); err != nil {
			t.Fatalf("Exec after ALTER TABLE: %v", err)
		}
	})
}

// A prepared statement that fails for any other reason returns its error
// as is (no retry) and is prepared again on the next call.
func TestStmtCacheOtherErrors(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{orm.WithStmtCache(16)}
	}, func(t *testing.T, db *orm.DB) {
		if db.Dialect().Kind() != dialect.KindPostgres {
			t.Skip("division by zero is an error only on PostgreSQL (NULL elsewhere)")
		}
		ctx := context.Background()
		const query = "SELECT 1 / (CAST(? AS int) - 1)" // fails only when run with 1
		var n int64
		for _, arg := range []int{2, 1, 2} {
			err := db.Query(ctx, &n, query, arg)
			if (arg == 1) != (err != nil) {
				t.Errorf("Query with %d: %v", arg, err)
			}
			_, err = db.Exec(ctx, query+" AS x", arg)
			if (arg == 1) != (err != nil) {
				t.Errorf("Exec with %d: %v", arg, err)
			}
		}
	})
}
