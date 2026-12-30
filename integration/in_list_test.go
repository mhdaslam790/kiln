package integration

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// In and NotIn: empty lists, a slice passed whole, and nil in the list,
// which means NULL as with Eq and Ne. Before, a slice was sent as one
// argument (a driver error), and NotIn with a nil matched no row at all.
func TestInLists(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)
		x, y := "x", "y"
		for _, u := range []User{
			{TenantID: 1, Name: "in-a", Email: "in-a@x.io", Bio: &x},
			{TenantID: 1, Name: "in-b", Email: "in-b@x.io", Bio: &y},
			{TenantID: 1, Name: "in-c", Email: "in-c@x.io"}, // Bio NULL
		} {
			must(t, users.Insert(ctx, &u))
		}
		mine := q.Like("email", "in-%")
		check := func(what string, f q.Filter, want string) {
			t.Helper()
			us, err := users.FindAll(ctx, mine, f)
			must(t, err)
			got := make([]string, len(us))
			for i, u := range us {
				got[i] = strings.TrimPrefix(u.Name, "in-")
			}
			sort.Strings(got)
			if g := strings.Join(got, ","); g != want {
				t.Fatalf("%s: %q, want %q", what, g, want)
			}
			n, err := users.Count(ctx, mine, f)
			must(t, err)
			if int(n) != len(got) {
				t.Fatalf("%s: Count %d, FindAll %d", what, n, len(got))
			}
		}
		check("In()", q.In("bio"), "")
		check("NotIn()", q.NotIn("bio"), "a,b,c")
		check("Not(In())", q.Not(q.In("bio")), "a,b,c")
		check("In(slice)", q.In("bio", []string{"x", "y"}), "a,b")
		check("In(empty slice)", q.In("bio", []string{}), "")
		check("NotIn(slice)", q.NotIn("bio", []string{"x"}), "b") // NULL is not "not x"
		check("In(x, nil)", q.In("bio", "x", nil), "a,c")
		check("In(nil)", q.In("bio", nil), "c")
		check("NotIn(x, nil)", q.NotIn("bio", "x", nil), "b")
		check("NotIn(nil)", q.NotIn("bio", nil), "a,b")
		check("Not(In(x, nil))", q.Not(q.In("bio", "x", nil)), "b")

		// A bulk write with an empty list changes nothing.
		n, err := users.DeleteAny(ctx, q.And(mine, q.In("id")))
		must(t, err)
		if n != 0 {
			t.Fatalf("DeleteAny(In()): %d rows", n)
		}
	})
}
