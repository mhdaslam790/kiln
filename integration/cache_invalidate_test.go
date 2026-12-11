package integration

import (
	"context"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// A write to a joined table or a sub-query's table invalidates cached reads
// of the main table.
func TestCacheInvalidatesJoinedAndSubqueryTables(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option { return []orm.Option{orm.WithCache()} }, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		cctx := orm.Cached(ctx, time.Hour)
		users, posts := orm.For[User](db), orm.For[Post](db)
		u := User{TenantID: 1, Name: "a", Email: "j@x.io"}
		must(t, users.Insert(ctx, &u))
		join := func() int64 {
			n, err := users.Count(cctx, q.Join("posts p", "p.user_id = users.id"), q.Eq("p.title", "hot"))
			must(t, err)
			return n
		}
		sub := func() int64 {
			n, err := users.Count(cctx, q.In("id", q.From("posts").Select("user_id").Where(q.Eq("title", "hot"))))
			must(t, err)
			return n
		}
		if join() != 0 || sub() != 0 {
			t.Fatal("start")
		}
		p := Post{UserID: u.ID, Title: "hot"}
		must(t, posts.Insert(ctx, &p))
		if j, s := join(), sub(); j != 1 || s != 1 {
			t.Fatalf("after inserting a post: join %d, sub-query %d, want 1, 1", j, s)
		}
		_, err := posts.UpdateAny(ctx, q.Eq("id", p.ID), q.Set("title", "cold"))
		must(t, err)
		if j, s := join(), sub(); j != 0 || s != 0 {
			t.Fatalf("after updating the post: join %d, sub-query %d, want 0, 0", j, s)
		}
	})
}
