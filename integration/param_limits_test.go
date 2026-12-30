package integration

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// manyKeys is a key count over the most parameters one statement may
// carry: SQLite (kiln keeps to 999), SQL Server 2,100, PostgreSQL and
// MySQL 65,535.
func manyKeys(db *orm.DB) int {
	switch db.Dialect().Kind() {
	case dialect.KindSQLite:
		return 2500
	case dialect.KindMSSQL:
		return 5000
	}
	return 70000
}

// Preload, Link and Unlink build IN lists from the records they are given.
// Before, more keys than the database's parameter limit failed ("too many
// SQL variables", "extended protocol limited to 65535 parameters", MySQL
// error 1390); now they are split over several statements.
func TestPreloadOverParameterLimit(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		n := manyKeys(db)
		us := make([]User, n)
		for i := range us {
			us[i] = User{Name: "pl", Email: fmt.Sprintf("pl%d@x.io", i)}
		}
		must(t, orm.For[User](db).InsertAll(ctx, us))

		// Has-many: a few owners spread over every batch have posts.
		with := []int{0, 1, n / 3, n / 2, n - 2, n - 1}
		var posts []Post
		for _, i := range with {
			for _, title := range []string{"a", "c", "b"} {
				posts = append(posts, Post{UserID: us[i].ID, Title: title})
			}
		}
		must(t, orm.For[Post](db).InsertAll(ctx, posts))
		must(t, db.Preload(ctx, us, "Posts", q.Sort("-title")))
		for i, u := range us {
			got := make([]string, len(u.Posts))
			for j, p := range u.Posts {
				got[j] = p.Title
			}
			want := ""
			if slices.Contains(with, i) {
				want = "c,b,a"
			}
			if g := strings.Join(got, ","); g != want {
				t.Fatalf("user %d: posts %q, want %q", i, g, want)
			}
		}

		// q.Limit would apply to each query, not to the whole preload.
		err := db.Preload(ctx, us, "Posts", q.Limit(5))
		if err == nil || !strings.Contains(err.Error(), "q.Limit") {
			t.Fatalf("Preload with q.Limit over the limit: %v", err)
		}
		must(t, db.Preload(ctx, us[:10], "Posts", q.Limit(5))) // one query: allowed

		// Many-to-many: 10 owners whose roles together need several
		// queries, plus one role they all share.
		roles := make([]Role, n)
		for i := range roles {
			roles[i] = Role{Name: fmt.Sprintf("r%06d", i)}
		}
		must(t, orm.For[Role](db).InsertAll(ctx, roles))
		owners := us[:10]
		per := (n - 1) / len(owners)
		for i := range owners {
			var ts []any
			for j := 1 + i*per; j < 1+(i+1)*per; j++ {
				ts = append(ts, &roles[j])
			}
			ts = append(ts, &roles[0])
			must(t, db.Link(ctx, &owners[i], "Roles", ts...))
		}
		must(t, db.Preload(ctx, owners, "Roles", q.Sort("-name")))
		for i, u := range owners {
			if len(u.Roles) != per+1 {
				t.Fatalf("owner %d: %d roles, want %d", i, len(u.Roles), per+1)
			}
			if !slices.IsSortedFunc(u.Roles, func(a, b Role) int { return strings.Compare(b.Name, a.Name) }) {
				t.Fatalf("owner %d: roles not sorted by -name", i)
			}
			if u.Roles[len(u.Roles)-1].Name != "r000000" {
				t.Fatalf("owner %d: last role %q, want the shared r000000", i, u.Roles[len(u.Roles)-1].Name)
			}
			if first := fmt.Sprintf("r%06d", (i+1)*per); u.Roles[0].Name != first {
				t.Fatalf("owner %d: first role %q, want %q", i, u.Roles[0].Name, first)
			}
		}

		// One owner linked to every role: Link and Unlink split, Preload
		// splits too but can't keep q.Sort across queries.
		all := make([]any, len(roles))
		for i := range roles {
			all[i] = &roles[i]
		}
		one := &us[n-1]
		must(t, db.Link(ctx, one, "Roles", all...))
		must(t, db.Link(ctx, one, "Roles", all...)) // idempotent
		err = db.Preload(ctx, one, "Roles", q.Sort("name"))
		if err == nil || !strings.Contains(err.Error(), "q.Sort") {
			t.Fatalf("Preload sorted, one owner over the limit: %v", err)
		}
		must(t, db.Preload(ctx, one, "Roles"))
		if len(one.Roles) != n {
			t.Fatalf("one owner: %d roles, want %d", len(one.Roles), n)
		}
		must(t, db.Unlink(ctx, one, "Roles", all[:n-1]...))
		must(t, db.Preload(ctx, one, "Roles"))
		if len(one.Roles) != 1 || one.Roles[0].ID != roles[n-1].ID {
			t.Fatalf("after Unlink: %d roles", len(one.Roles))
		}
	})
}
