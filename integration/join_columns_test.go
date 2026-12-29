package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// With a join, a field naming one of the model's own columns means the main
// table's column, even when a joined table has a column of that name
// ("id" here); before, the database rejected it as ambiguous.
func TestJoinOwnColumnsNotAmbiguous(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users, posts := orm.For[User](db), orm.For[Post](db)
		ann := User{TenantID: 1, Name: "ann", Email: "jc-ann@x.io", Age: 30}
		bob := User{TenantID: 1, Name: "bob", Email: "jc-bob@x.io", Age: 40}
		must(t, users.Insert(ctx, &ann))
		must(t, users.Insert(ctx, &bob))
		p1 := Post{UserID: ann.ID, Title: "hello"}
		must(t, posts.Insert(ctx, &p1))
		must(t, posts.Insert(ctx, &Post{UserID: bob.ID, Title: "world"}))
		join := q.Join("posts", "posts.user_id = users.id")

		names := func(us []User, err error) []string {
			t.Helper()
			must(t, err)
			out := make([]string, len(us))
			for i, u := range us {
				out[i] = u.Name
			}
			return out
		}
		want := func(what string, got []string, w ...string) {
			t.Helper()
			if len(got) != len(w) {
				t.Fatalf("%s: %v, want %v", what, got, w)
			}
			for i := range w {
				if got[i] != w[i] {
					t.Fatalf("%s: %v, want %v", what, got, w)
				}
			}
		}

		want("Eq(id)", names(users.FindAll(ctx, join, q.Eq("id", ann.ID))), "ann")
		want("Or/Not", names(users.FindAll(ctx, join, q.Or(q.Eq("id", bob.ID), q.Not(q.Gte("age", 0))))), "bob")
		want("In(id) + sort", names(users.FindAll(ctx, join, q.In("id", ann.ID, bob.ID), q.Sort("-id"))), "bob", "ann")
		// A joined table's column, qualified or not, is left alone.
		want("joined column", names(users.FindAll(ctx, join, q.Eq("title", "world"))), "bob")
		want("qualified", names(users.FindAll(ctx, join, q.Eq("posts.id", p1.ID))), "ann")
		// An aliased join.
		want("alias", names(users.FindAll(ctx, q.Join("posts p", "p.user_id = users.id"), q.Eq("id", bob.ID))), "bob")

		got, err := users.FindAll(ctx, join, q.Select("id", "name"), q.Eq("id", ann.ID))
		must(t, err)
		if len(got) != 1 || got[0].ID != ann.ID || got[0].Name != "ann" || got[0].Email != "" {
			t.Fatalf("Select(id, name): %+v", got)
		}
		if n, err := users.Count(ctx, join, q.Eq("id", ann.ID)); err != nil || n != 1 {
			t.Fatalf("Count: %d, %v", n, err)
		}
	})
}
