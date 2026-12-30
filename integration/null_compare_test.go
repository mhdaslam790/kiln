package integration

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// Eq, Ne, In and NotIn with a value sent as NULL (a nil pointer, an
// invalid sql.Null*, a typed column's nil) mean IS NULL / IS NOT NULL, as
// an untyped nil does. Before, they compared with = NULL and matched no row.
func TestTypedNullComparisons(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)
		x := "x"
		must(t, users.Insert(ctx, &User{TenantID: 1, Name: "nc-a", Email: "nc-a@x.io", Bio: &x}))
		must(t, users.Insert(ctx, &User{TenantID: 1, Name: "nc-b", Email: "nc-b@x.io"}))
		mine := q.Like("email", "nc-%")
		check := func(what string, f q.Filter, want string) {
			t.Helper()
			us, err := users.FindAll(ctx, mine, f)
			must(t, err)
			got := make([]string, len(us))
			for i, u := range us {
				got[i] = strings.TrimPrefix(u.Name, "nc-")
			}
			sort.Strings(got)
			if g := strings.Join(got, ","); g != want {
				t.Fatalf("%s: %q, want %q", what, g, want)
			}
		}
		var np *string
		bio := q.Col[*string]("bio")
		check("Eq(nil ptr)", q.Eq("bio", np), "b")
		check("Ne(nil ptr)", q.Ne("bio", np), "a")
		check("Eq(&x)", q.Eq("bio", &x), "a")
		check("Eq(NullString{})", q.Eq("bio", sql.NullString{}), "b")
		check("Ne(NullString{})", q.Ne("bio", sql.NullString{}), "a")
		check("Eq(NullString x)", q.Eq("bio", sql.NullString{String: "x", Valid: true}), "a")
		check("Col.Eq(nil)", bio.Eq(nil), "b")
		check("Col.Ne(nil)", bio.Ne(nil), "a")
		check("Col.In(&x, nil)", bio.In(&x, nil), "a,b")
		check("NotIn(nil ptr)", q.NotIn("bio", np), "a")

		// A bulk write by a nil pointer reaches the NULL row.
		y := "y"
		n, err := users.UpdateAny(ctx, q.And(mine, q.Eq("bio", np)), q.Set("bio", &y))
		must(t, err)
		if n != 1 {
			t.Fatalf("UpdateAny(Eq(nil ptr)): %d rows, want 1", n)
		}
		check("after update", q.Eq("bio", "y"), "b")
	})
}
