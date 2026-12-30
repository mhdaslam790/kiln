package integration

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/tenant"
)

// A raw q.Expr holding an OR keeps its own parentheses next to other
// filters. Before, "name = 'a' OR name = 'b'" beside the soft-delete and
// tenant filters read name = 'a' OR (name = 'b' AND ...), so the 'a' rows of
// every tenant came back, soft-deleted ones too.
func TestExprOrKeepsScopes(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{tenant.Plugin("tenant_id")}
	}, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		acme, globex := tenant.With(ctx, int64(1)), tenant.With(ctx, int64(2))
		users := orm.For[User](db)
		mk := func(ctx context.Context, name, email string) *User {
			u := &User{Name: name, Email: email}
			must(t, users.Insert(ctx, u))
			return u
		}
		mk(acme, "ep-a", "ep-a1@x.io")
		mk(acme, "ep-b", "ep-b1@x.io")
		gone := mk(acme, "ep-a", "ep-a2@x.io")
		must(t, users.Delete(acme, gone))
		mk(globex, "ep-a", "ep-a3@x.io")

		either := q.Expr("name = ? OR name = ?", "ep-a", "ep-b")
		emails := func(us []User, err error) string {
			t.Helper()
			must(t, err)
			out := make([]string, len(us))
			for i, u := range us {
				out[i] = u.Email
			}
			sort.Strings(out)
			return strings.Join(out, ",")
		}
		if got := emails(users.FindAll(acme, either)); got != "ep-a1@x.io,ep-b1@x.io" {
			t.Fatalf("FindAll(Expr OR): %s", got)
		}
		if n, err := users.Count(acme, either); err != nil || n != 2 {
			t.Fatalf("Count(Expr OR) = %d, %v", n, err)
		}
		// Inside an explicit And and Or too.
		if got := emails(users.FindAll(acme, q.Or(either, q.Eq("name", "none")), q.Like("email", "ep-%"))); got != "ep-a1@x.io,ep-b1@x.io" {
			t.Fatalf("Or(Expr OR): %s", got)
		}
		// A bulk write stays in its tenant and skips soft-deleted rows.
		n, err := users.UpdateAny(acme, either, q.Set("age", 7))
		must(t, err)
		if n != 2 {
			t.Fatalf("UpdateAny(Expr OR): %d rows, want 2", n)
		}
		g, err := users.FindAll(globex, q.Eq("name", "ep-a"))
		must(t, err)
		if len(g) != 1 || g[0].Age != 0 {
			t.Fatalf("other tenant changed: %+v", g)
		}
	})
}
