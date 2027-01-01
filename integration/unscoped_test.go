package integration

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/tenant"
)

// q.Unscoped() lifts only the soft-delete filter: a tenant's rows, a
// Scope(...) and a sub-query's own filter stay. It applies to the query it
// is given to: an unscoped sub-query leaves the outer query scoped, and
// the other way round; a preload hides a deleted parent unless the preload
// itself is unscoped.
func TestUnscopedReach(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option { return []orm.Option{tenant.Plugin("tenant_id")} }, func(t *testing.T, db *orm.DB) {
		acme := tenant.With(context.Background(), int64(1))
		globex := tenant.With(context.Background(), int64(2))
		users, posts := orm.For[User](db), orm.For[Post](db)
		add := func(ctx context.Context, name string, age int, deleted bool) User {
			u := User{Name: name, Email: name + "@x.io", Age: age}
			must(t, users.Insert(ctx, &u))
			if deleted {
				must(t, users.Delete(ctx, &u))
			}
			return u
		}
		add(acme, "a", 10, false)
		d := add(acme, "d", 20, true)
		add(acme, "c", 30, false)
		add(globex, "g", 40, false)
		add(globex, "gd", 50, true)

		check := func(what string, got, want int64, err error) {
			t.Helper()
			must(t, err)
			if got != want {
				t.Fatalf("%s: %d, want %d", what, got, want)
			}
		}
		all, err := users.FindAll(acme, q.Unscoped())
		check("FindAll", int64(len(all)), 3, err)
		for _, u := range all {
			if u.TenantID != 1 {
				t.Fatalf("Unscoped let another tenant's row through: %+v", u)
			}
		}
		n, err := users.Count(acme, q.Unscoped())
		check("Count", n, 3, err)
		ex, err := users.Exists(acme, q.Unscoped(), q.Eq("name", "gd"))
		check("Exists of another tenant's deleted row", map[bool]int64{true: 1}[ex], 0, err)
		pg, err := users.Paginate(acme, 1, 10, q.Unscoped())
		check("Paginate", pg.Total, 3, err)
		cp, err := users.Cursor(acme, orm.CursorOpts{}, q.Unscoped())
		check("Cursor", int64(len(cp.Items)), 3, err)
		k := int64(0)
		for _, err := range users.Iter(acme, q.Unscoped()) {
			must(t, err)
			k++
		}
		check("Iter", k, 3, nil)
		age := q.Col[int]("age")
		s, err := orm.Sum(acme, users, age)
		check("Sum", int64(s), 40, err)
		s, err = orm.Sum(acme, users, age, q.Unscoped())
		check("Sum unscoped", int64(s), 60, err)

		young := users.Scope(q.Lt("age", 25))
		n, err = young.Count(acme, q.Unscoped())
		check("Scope(...) with Unscoped", n, 2, err)

		inner, err := users.FindAll(acme, q.In("id", users.Query(q.Unscoped()).Select("id")))
		check("unscoped sub-query, scoped outer", int64(len(inner)), 2, err)
		outer, err := users.FindAll(acme, q.Unscoped(), q.In("id", users.Query().Select("id")))
		check("unscoped outer, scoped sub-query", int64(len(outer)), 2, err)

		if _, err := users.FindByID(acme, d.ID); !errors.Is(err, orm.ErrNotFound) {
			t.Fatalf("FindByID of a deleted row: %v", err)
		}
		got, err := users.FindByID(acme, d.ID, q.Unscoped())
		must(t, err)
		if got.Name != "d" {
			t.Fatalf("FindByID unscoped: %+v", got)
		}

		p := Post{UserID: d.ID, Title: "by a deleted user"}
		must(t, posts.Insert(acme, &p))
		ps, err := posts.FindAll(acme)
		must(t, err)
		must(t, posts.PreloadAll(acme, ps, "User"))
		if ps[0].User != nil {
			t.Fatalf("preload showed a deleted parent: %+v", ps[0].User)
		}
		must(t, db.Preload(acme, ps, "User", q.Unscoped()))
		if ps[0].User == nil || ps[0].User.ID != d.ID {
			t.Fatalf("unscoped preload: %+v", ps[0].User)
		}

		nu, err := users.UpdateAny(acme, q.Eq("name", "d"), q.Set("age", 5))
		check("UpdateAny on a deleted row", nu, 0, err)
		nu, err = users.UpdateAny(acme, q.Eq("name", "g"), q.Set("age", 5))
		check("UpdateAny on another tenant's row", nu, 0, err)
		nd, err := users.DeleteAny(acme, q.Eq("name", "g"))
		check("DeleteAny on another tenant's row", nd, 0, err)
	})
}

// DeleteAny on a soft-delete model marks rows deleted, also on an unscoped
// repository; rows already deleted keep their first deletion time. Before,
// an unscoped repository (made to list deleted rows) deleted them for good.
// db.DeleteAny with the repository's query is the explicit hard delete.
func TestUnscopedDeleteAnyStaysSoft(t *testing.T) {
	var tick atomic.Int64
	clock := func() time.Time {
		return time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(tick.Add(1)) * time.Hour)
	}
	forEachWith(t, func(t *testing.T) []orm.Option { return []orm.Option{orm.WithClock(clock)} }, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)
		live, gone := User{Name: "live", Email: "l@x.io"}, User{Name: "gone", Email: "g@x.io"}
		must(t, users.Insert(ctx, &live))
		must(t, users.Insert(ctx, &gone))
		must(t, users.Delete(ctx, &gone))
		first := *gone.DeletedAt

		withDeleted := users.Scope(q.Unscoped())
		n, err := withDeleted.DeleteAny(ctx, q.In("name", "live", "gone"))
		must(t, err)
		rows, err := withDeleted.FindAll(ctx)
		must(t, err)
		if n != 1 || len(rows) != 2 {
			t.Fatalf("unscoped DeleteAny: %d marked, %d rows left, want 1 and 2", n, len(rows))
		}
		for _, r := range rows {
			switch {
			case r.DeletedAt == nil:
				t.Fatalf("%s not marked deleted", r.Name)
			case r.Name == "gone" && !r.DeletedAt.Equal(first):
				t.Fatalf("already deleted row moved: %v, first %v", r.DeletedAt, first)
			}
		}

		n, err = db.DeleteAny(ctx, users.Query(q.Unscoped(), q.Eq("name", "gone")))
		must(t, err)
		if left, _ := withDeleted.Count(ctx); n != 1 || left != 1 {
			t.Fatalf("db.DeleteAny: %d deleted, %d left", n, left)
		}
	})
}
