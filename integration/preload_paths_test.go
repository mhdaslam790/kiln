package integration

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
)

// Preloads run one query per level, never one per record, and paths that
// share a prefix load it once. Before, each path was loaded on its own:
// "Posts.Comments", "Posts.User" read the posts twice, and the second read
// replaced the posts the first had filled with comments.
func TestPreloadSharedPaths(t *testing.T) {
	var queries atomic.Int64
	count := orm.WithHook(func(context.Context, orm.Event) { queries.Add(1) })
	forEachWith(t, func(t *testing.T) []orm.Option { return []orm.Option{count} }, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users, posts, roles := orm.For[User](db), orm.For[Post](db), orm.For[Role](db)
		admin := Role{Name: "admin"}
		must(t, roles.Insert(ctx, &admin))
		for i := range 5 {
			u := User{Name: fmt.Sprint("u", i), Email: fmt.Sprint("u", i, "@x.io")}
			must(t, users.Insert(ctx, &u))
			must(t, users.Link(ctx, &u, "Roles", &admin))
			must(t, db.Insert(ctx, &Profile{UserID: u.ID, Bio: u.Name}))
			for j := range 3 {
				p := Post{UserID: u.ID, Title: fmt.Sprint(i, "-", j)}
				must(t, posts.Insert(ctx, &p))
				must(t, db.Insert(ctx, &Comment{PostID: p.ID, Body: "on " + p.Title}))
			}
		}
		queries.Store(0)
		list, err := users.FindAll(ctx)
		must(t, err)
		ran := func(what string, want int64, f func() error) {
			t.Helper()
			queries.Store(0)
			must(t, f())
			if n := queries.Load(); n != want {
				t.Fatalf("%s: %d queries, want %d", what, n, want)
			}
		}
		full := func(what string, us []User) {
			t.Helper()
			for _, u := range us {
				if len(u.Posts) != 3 || u.Profile == nil || u.Profile.Bio != u.Name {
					t.Fatalf("%s: %s has %d posts, profile %+v", what, u.Name, len(u.Posts), u.Profile)
				}
				for _, p := range u.Posts {
					if len(p.Comments) != 1 || p.Comments[0].Body != "on "+p.Title {
						t.Fatalf("%s: post %s lost its comments: %+v", what, p.Title, p.Comments)
					}
					if p.User == nil || p.User.ID != u.ID || len(p.User.Roles) != 1 {
						t.Fatalf("%s: post %s user %+v", what, p.Title, p.User)
					}
				}
			}
		}
		// posts, comments, posts' users, their roles (join + roles), profiles
		ran("PreloadAll", 6, func() error {
			return users.PreloadAll(ctx, list, "Posts.Comments", "Posts", "Profile", "Posts.User.Roles")
		})
		full("PreloadAll", list)

		one := list[0]
		one.Posts, one.Profile = nil, nil
		ran("Preload", 6, func() error {
			return users.Preload(ctx, &one, "Posts.User.Roles", "Profile", "Posts.Comments")
		})
		full("Preload", []User{one})
		ran("no paths", 0, func() error { return users.PreloadAll(ctx, list) })
		if err := users.PreloadAll(ctx, list, "Posts.Comments", "Posts.Nope"); err == nil {
			t.Fatal("an unknown nested association loaded")
		}

		// db.Preload loads one path per call: a second call reloads it.
		must(t, db.Preload(ctx, list, "Posts.Comments"))
		must(t, db.Preload(ctx, list, "Posts"))
		if list[0].Posts[0].Comments != nil {
			t.Fatalf("a separate db.Preload kept the old posts: %+v", list[0].Posts[0])
		}
	})
}
