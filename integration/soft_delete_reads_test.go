package integration

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// A soft-deleted record must be invisible to every repository read, and
// deleting it again must not move its deletion time.
func TestSoftDeletedRowsStayHidden(t *testing.T) {
	// A clock that moves on every call, so a second deletion time differs.
	ticking := func(t *testing.T) []orm.Option {
		var tick atomic.Int64
		return []orm.Option{orm.WithClock(func() time.Time {
			return clock.Add(time.Duration(tick.Add(1)) * time.Second)
		})}
	}
	forEachWith(t, ticking, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users, posts := orm.For[User](db), orm.For[Post](db)
		gone := User{Name: "sd", Email: "gone@sd.example", Age: 50}
		live := User{Name: "sd", Email: "live@sd.example", Age: 10}
		must(t, users.Insert(ctx, &gone))
		must(t, users.Insert(ctx, &live))
		goneP := Post{UserID: gone.ID, Title: "sd-gone"}
		must(t, posts.Insert(ctx, &goneP))
		must(t, posts.Insert(ctx, &Post{UserID: live.ID, Title: "sd-live"}))
		must(t, users.Delete(ctx, &gone))

		sd := q.Eq("name", "sd")
		eq := func(name string, got, want any) {
			t.Helper()
			if got != want {
				t.Errorf("%s = %v, want %v", name, got, want)
			}
		}
		val := func(n any, err error) any { must(t, err); return n }

		eq("Count", val(users.Count(ctx, sd)), int64(1))
		eq("Exists", val(users.Exists(ctx, q.Eq("email", gone.Email))), false)
		all, err := users.FindAll(ctx, sd)
		eq("FindAll", val(len(all), err), 1)
		_, err = users.FindByID(ctx, gone.ID)
		eq("FindByID", errors.Is(err, orm.ErrNotFound), true)
		_, err = users.FindByPK(ctx, gone.ID)
		eq("FindByPK", errors.Is(err, orm.ErrNotFound), true)
		var one User
		eq("DB.Find", errors.Is(db.Find(ctx, &one, q.Eq("email", gone.Email)), orm.ErrNotFound), true)
		page, err := users.Paginate(ctx, 1, 10, sd)
		must(t, err)
		eq("Paginate total", page.Total, int64(1))
		eq("Paginate items", len(page.Items), 1)
		n := 0
		for _, err := range users.Iter(ctx, sd) {
			must(t, err)
			n++
		}
		eq("Iter", n, 1)
		cur, err := users.Cursor(ctx, orm.CursorOpts{}, sd)
		eq("Cursor", val(len(cur.Items), err), 1)
		eq("Sum", val(orm.Sum(ctx, users, q.Col[int]("age"), sd)), 10)
		eq("Max", val(orm.Max(ctx, users, q.Col[int]("age"), sd)), 10)
		by, err := orm.CountBy(ctx, users, q.Col[string]("name"), sd)
		eq("CountBy", val(by["sd"], err), int64(1))
		var ids []int64
		must(t, db.Select(ctx, &ids, users.Query(q.Select("id"), sd)))
		eq("DB.Select(users.Query)", len(ids), 1)
		owned, err := posts.FindAll(ctx, q.Col[int64]("user_id").InQuery(users.Query(q.Select("id"), sd)))
		eq("InQuery(users.Query)", val(len(owned), err), 1)
		p := goneP
		must(t, posts.Preload(ctx, &p, "User"))
		eq("Preload of a deleted owner", p.User == nil, true)
		eq("Unscoped Count", val(users.Count(ctx, sd, q.Unscoped())), int64(2))

		// Deleting again keeps the first deletion time and changes nothing.
		again, err := users.FindByID(ctx, gone.ID, q.Unscoped())
		must(t, err)
		deletedAt := *again.DeletedAt // a copy: Delete writes through the pointer
		must(t, users.Delete(ctx, &again))
		if !again.DeletedAt.Equal(deletedAt) {
			t.Errorf("second Delete set DeletedAt to %v, want %v", *again.DeletedAt, deletedAt)
		}
		after, err := users.FindByID(ctx, gone.ID, q.Unscoped())
		must(t, err)
		if !after.DeletedAt.Equal(deletedAt) {
			t.Errorf("second Delete stored deleted_at %v, want %v", *after.DeletedAt, deletedAt)
		}
	})
}
