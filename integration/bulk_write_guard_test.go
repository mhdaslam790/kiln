package integration

import (
	"context"
	"fmt"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// A bulk write needs a filter: from the caller, or a Scope on the
// repository. The soft-delete filter doesn't count: without this,
// users.DeleteAny(ctx, nil) soft-deleted every user.
func TestBulkWritesNeedAFilter(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db) // soft delete
		posts := orm.For[Post](db) // hard delete
		for i := range 3 {
			u := User{Name: "guard", Email: fmt.Sprintf("guard%d@example.com", i)}
			must(t, users.Insert(ctx, &u))
			must(t, posts.Insert(ctx, &Post{UserID: u.ID, Title: "guard"}))
		}
		scoped := posts.Scope(q.Eq("title", "guard"))
		for name, run := range map[string]func() (int64, error){
			"Repo.UpdateAny(nil)":          func() (int64, error) { return users.UpdateAny(ctx, nil, q.Set("age", 1)) },
			"Repo.DeleteAny(nil), soft":    func() (int64, error) { return users.DeleteAny(ctx, nil) },
			"Repo.DeleteAny(nil), hard":    func() (int64, error) { return posts.DeleteAny(ctx, nil) },
			"Repo.DeleteAny(q.And())":      func() (int64, error) { return posts.DeleteAny(ctx, q.And()) },
			"DB.UpdateAny without a WHERE": func() (int64, error) { return db.UpdateAny(ctx, q.From("posts"), q.Set("views", 1)) },
			"DB.DeleteAny without a WHERE": func() (int64, error) { return db.DeleteAny(ctx, q.From("posts")) },
		} {
			if n, err := run(); err == nil {
				t.Errorf("%s: no error, %d rows written", name, n)
			}
		}
		if n, err := users.Count(ctx, q.Eq("name", "guard"), q.Eq("age", 0)); err != nil || n != 3 {
			t.Fatalf("users left untouched = %d, %v; want 3", n, err)
		}
		if n, err := posts.Count(ctx, q.Eq("title", "guard"), q.Eq("views", 0)); err != nil || n != 3 {
			t.Fatalf("posts left untouched = %d, %v; want 3", n, err)
		}
		// A scope is a filter: nil writes the whole scope.
		n, err := scoped.UpdateAny(ctx, nil, q.Set("views", 1))
		must(t, err)
		if n != 3 {
			t.Fatalf("scoped UpdateAny(nil) = %d rows, want 3", n)
		}
		// Writing every row stays possible, on purpose.
		if _, err := posts.UpdateAny(ctx, q.Expr("1=1"), q.Set("views", 2)); err != nil {
			t.Fatalf("UpdateAny(q.Expr(\"1=1\")): %v", err)
		}
	})
}
