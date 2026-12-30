package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// q.Distinct with a join: users that have posts, each once.
//
// Before, Count and Paginate's total counted DISTINCT * over the joined
// columns too (10 instead of 5; MySQL refused the duplicate "id"), and a
// sort on a nullable field (Iter, Each, Cursor) failed on PostgreSQL: its
// CASE WHEN ... IS NULL term wasn't in the select list.
func TestDistinctWithJoin(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users, posts := orm.For[User](db), orm.For[Post](db)
		bios := []string{"c", "", "a", "", "b"} // "" is NULL
		for i, bio := range bios {
			u := User{Name: fmt.Sprint("u", i), Email: fmt.Sprintf("dj%d@x.io", i)}
			if bio != "" {
				u.Bio = &bio
			}
			must(t, users.Insert(ctx, &u))
			for j := range 2 {
				must(t, posts.Insert(ctx, &Post{UserID: u.ID, Title: fmt.Sprint("t", j)}))
			}
		}
		must(t, users.Insert(ctx, &User{Name: "no posts", Email: "dj-none@x.io"}))
		j := q.Join("posts", "posts.user_id = users.id")

		n, err := users.Count(ctx, j, q.Distinct())
		must(t, err)
		if n != 5 {
			t.Fatalf("Count: %d, want 5", n)
		}
		if n, err = db.Count(ctx, "users", j, q.Distinct()); err != nil || n != 5 {
			t.Fatalf("DB.Count: %d, %v; want 5", n, err)
		}
		if n, err = users.Count(ctx, j); err != nil || n != 10 {
			t.Fatalf("Count without Distinct: %d, %v; want one per post, 10", n, err)
		}
		p, err := users.Paginate(ctx, 3, 2, j, q.Distinct(), q.Sort("name"))
		must(t, err)
		if p.Total != 5 || p.TotalPages != 3 || len(p.Items) != 1 || p.Items[0].Name != "u4" {
			t.Fatalf("Paginate: total %d, pages %d, items %d", p.Total, p.TotalPages, len(p.Items))
		}

		names := func(us []User) string {
			s := make([]string, len(us))
			for i, u := range us {
				s[i] = u.Name
			}
			return strings.Join(s, ",")
		}
		// NULL bios sort last ascending and first descending, ties by id.
		for _, c := range []struct{ sort, want string }{
			{"bio", "u2,u4,u0,u1,u3"},
			{"-bio", "u3,u1,u0,u4,u2"},
		} {
			var got []User
			for u, err := range users.Iter(ctx, j, q.Distinct(), q.Sort(c.sort)) {
				must(t, err)
				got = append(got, u)
			}
			if g := names(got); g != c.want {
				t.Fatalf("Iter %s: %s, want %s", c.sort, g, c.want)
			}

			got = got[:0]
			must(t, users.Each(ctx, 2, func(u User) error { got = append(got, u); return nil }, j, q.Distinct(), q.Sort(c.sort)))
			if g := names(got); g != c.want {
				t.Fatalf("Each %s: %s, want %s", c.sort, g, c.want)
			}

			got = got[:0]
			o := orm.CursorOpts{Limit: 2, Sort: c.sort}
			for {
				pg, err := users.Cursor(ctx, o, j, q.Distinct())
				must(t, err)
				got = append(got, pg.Items...)
				if !pg.HasNext {
					break
				}
				o.After = pg.Next
			}
			if g := names(got); g != c.want {
				t.Fatalf("Cursor %s: %s, want %s", c.sort, g, c.want)
			}
		}
	})
}
