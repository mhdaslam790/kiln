package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// TestIdentifierInjection: sort fields and SET targets often come from
// request parameters (?sort=, PATCH bodies); SQL in them must be refused.
func TestIdentifierInjection(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)
		must(t, users.Insert(ctx, &User{TenantID: 1, Name: "victim", Email: "v@x.io"}))
		evil := []string{
			"(SELECT 1)",
			"-(SELECT email FROM users LIMIT 1)",
			"name; DROP TABLE posts --",
			"name) OR 1=1 --",
			`name" ; DROP TABLE posts; --`,
			"name` ; DROP TABLE posts; --",
			"name = (SELECT email FROM users LIMIT 1), age",
		}
		for _, e := range evil {
			if _, err := users.FindAll(ctx, q.Sort(e)); err == nil {
				t.Errorf("q.Sort(%q) ran", e)
			}
			if _, err := users.Cursor(ctx, orm.CursorOpts{Sort: e}); err == nil {
				t.Errorf("Cursor sort %q ran", e)
			}
			if _, err := users.UpdateAny(ctx, q.Eq("name", "victim"), q.Set(e, "x")); err == nil {
				t.Errorf("q.Set(%q) ran", e)
			}
		}
		var n int64
		must(t, db.Query(ctx, &n, "SELECT COUNT(*) FROM posts"))
		got, err := users.Find(ctx, q.Eq("name", "victim"))
		must(t, err)
		if got.Email != "v@x.io" {
			t.Fatalf("row changed: %+v", got)
		}
		// Plain names, qualified names and descending still work.
		if _, err := users.FindAll(ctx, q.Sort("-users.name", "id")); err != nil {
			t.Fatal(err)
		}
	})
}

// q.F is a column name, quoted, never SQL: one built from a request
// ("compare with ?col=") can't change which rows match or are written.
// Before, it was written as given, so "email) OR (1=1" matched every row.
func TestColumnRefInjection(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)
		must(t, users.Insert(ctx, &User{TenantID: 1, Name: "same", Email: "same"}))
		must(t, users.Insert(ctx, &User{TenantID: 1, Name: "other", Email: "fi-o@x.io"}))
		for _, e := range []string{"email) OR (1=1", "email OR 1=1", "(SELECT email FROM users LIMIT 1)", `email"; DROP TABLE posts; --`} {
			if us, err := users.FindAll(ctx, q.Eq("name", q.F(e))); err == nil {
				t.Errorf("q.F(%q) ran: %d rows", e, len(us))
			}
			if _, err := users.UpdateAny(ctx, q.Eq("name", "other"), q.Set("name", q.F(e))); err == nil {
				t.Errorf("q.Set(name, q.F(%q)) ran", e)
			}
		}
		us, err := users.FindAll(ctx, q.Eq("name", q.F("users.email")))
		must(t, err)
		if len(us) != 1 || us[0].Name != "same" {
			t.Fatalf("q.F(users.email): %+v", us)
		}
		n, err := users.UpdateAny(ctx, q.Eq("name", "other"), q.Set("name", q.F("email")))
		must(t, err)
		if n != 1 {
			t.Fatalf("Set(q.F(email)) = %d", n)
		}
		if _, err := users.Find(ctx, q.Eq("name", "fi-o@x.io")); err != nil {
			t.Fatal(err)
		}
	})
}

// A JSON path key is data: a key holding quotes or path syntax reads that
// key, and can't reach another one.
func TestJSONPathKeysAreData(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)
		prefs := map[string]any{`a"b`: "quote", `a\`: "backslash", "a": map[string]any{"x": "nested"}, "a.b": "dot", "*": "star"}
		must(t, users.Insert(ctx, &User{TenantID: 1, Name: "jk", Email: "jk@x.io", Prefs: prefs}))
		mine := q.Eq("email", "jk@x.io")
		count := func(f q.Filter) int64 {
			t.Helper()
			n, err := users.Count(ctx, mine, f)
			must(t, err)
			return n
		}
		for k, v := range map[string]string{`a"b`: "quote", `a\`: "backslash", "a.b": "dot", "*": "star"} {
			if count(q.JSON("prefs", k).Eq(v)) != 1 {
				t.Errorf("key %q: no match", k)
			}
		}
		for _, k := range []string{`a"."x`, `a"].x`, `a\"."x`, `a.x`, "*"} {
			if count(q.JSON("prefs", k).Eq("nested")) != 0 {
				t.Errorf("key %q reached a.x", k)
			}
		}
	})
}
