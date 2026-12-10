package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/audit"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/tenant"
)

// Every statement made with a transaction's ctx must run in it: reads see
// its uncommitted rows, and a rollback removes everything, including rows
// plugins wrote (audit) and what a savepoint did. A statement on another
// connection would miss the row (PostgreSQL, MySQL) or block (SQLite, one
// connection: the timeout catches that).
func TestStatementsStayInTransaction(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{audit.Plugin(), tenant.Plugin("tenant_id"), orm.WithCache()}
	}, func(t *testing.T, db *orm.DB) {
		base := tenant.With(context.Background(), int64(7))
		m := migrate.New(db, append(migrations(), auditTable))
		_, err := m.Up(base)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(context.Background(), 1) })
		users, posts := orm.For[User](db), orm.For[Post](db)
		mine := q.Eq("name", "tx")
		auditRows := func(ctx context.Context) int {
			t.Helper()
			var ids []int64
			must(t, db.Query(ctx, &ids, "SELECT id FROM audit_log"))
			return len(ids)
		}

		ctx, cancel := context.WithTimeout(base, 10*time.Second)
		defer cancel()
		rollback := errors.New("rollback")
		err = db.Transaction(ctx, func(ctx context.Context) error {
			u := User{Name: "tx", Email: "tx@example.com", Age: 33}
			must(t, users.Insert(ctx, &u))
			must(t, posts.Insert(ctx, &Post{UserID: u.ID, Title: "tx post"}))

			sees := func(name string, ok bool, err error) {
				t.Helper()
				if err != nil || !ok {
					t.Errorf("%s inside the transaction missed its row (err %v)", name, err)
				}
			}
			n, err := users.Count(ctx, mine)
			sees("Count", n == 1, err)
			ok, err := users.Exists(ctx, mine)
			sees("Exists", ok, err)
			all, err := users.FindAll(orm.Cached(ctx, time.Minute), mine)
			sees("FindAll with a Cached ctx", len(all) == 1, err)
			iterated := 0
			for _, err := range users.Iter(ctx, mine) {
				must(t, err)
				iterated++
			}
			sees("Iter", iterated == 1, nil)
			cur, err := users.Cursor(ctx, orm.CursorOpts{}, mine)
			sees("Cursor", len(cur.Items) == 1, err)
			page, err := users.Paginate(ctx, 1, 5, mine)
			sees("Paginate", page.Total == 1 && len(page.Items) == 1, err)
			sum, err := orm.Sum(ctx, users, q.Col[int]("age"), mine)
			sees("Sum", sum == 33, err)
			var ids []int64
			err = db.Query(ctx, &ids, "SELECT id FROM users WHERE name = ?", "tx")
			sees("raw Query", len(ids) == 1, err)
			withPosts := u
			err = users.Preload(ctx, &withPosts, "Posts")
			sees("Preload", len(withPosts.Posts) == 1, err)
			sees("audit rows written by the plugin", auditRows(ctx) == 2, nil)

			// A failed savepoint undoes its own writes, audit included.
			_ = db.Transaction(ctx, func(ctx context.Context) error {
				must(t, users.Insert(ctx, &User{Name: "tx", Email: "inner@example.com"}))
				return rollback
			})
			n, err = users.Count(ctx, mine)
			sees("Count after a rolled-back savepoint", n == 1, err)
			sees("audit after a rolled-back savepoint", auditRows(ctx) == 2, nil)
			return rollback
		})
		if !errors.Is(err, rollback) {
			t.Fatalf("Transaction = %v, want the rollback error", err)
		}
		if n, err := users.Count(base, mine); err != nil || n != 0 {
			t.Errorf("after rollback: %d users, %v", n, err)
		}
		if n := auditRows(base); n != 0 {
			t.Errorf("after rollback: %d audit rows", n)
		}
		if all, err := users.FindAll(orm.Cached(base, time.Minute), mine); err != nil || len(all) != 0 {
			t.Errorf("cache after rollback: %d rows, %v", len(all), err)
		}
	})
}
