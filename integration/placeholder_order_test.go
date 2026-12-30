package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/tenant"
)

// One statement with arguments in a join, a sub-query, a raw Expr, a JSON
// path, the tenant filter and Having: each placeholder gets its own
// argument, on every database, in FindAll, Count, Exists and Paginate.
// Every argument is needed for the right answer, so a shifted one shows.
func TestPlaceholderOrder(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{tenant.Plugin("tenant_id")}
	}, func(t *testing.T, db *orm.DB) {
		ctx := tenant.With(context.Background(), int64(1))
		users, posts := orm.For[User](db), orm.For[Post](db)
		mk := func(name string, age int, prefs map[string]any, titles ...string) {
			u := User{Name: name, Email: name + "@po.io", Age: age, Prefs: prefs}
			must(t, users.Insert(ctx, &u))
			for _, ti := range titles {
				must(t, posts.Insert(ctx, &Post{UserID: u.ID, Title: ti}))
			}
		}
		mk("po-a", 30, map[string]any{"lang": "go"}, "go-1", "go-2", "rs-1")
		mk("po-b", 40, map[string]any{"lang": "go"}, "go-3")
		mk("po-c", 50, map[string]any{"lang": "rs"}, "go-4", "go-5")
		mk("po-d", 20, map[string]any{"lang": "go"}, "go-6", "go-7")

		// po-a and po-c are the only users with two go-% posts; po-d is too
		// young and po-c writes rs.
		sub := q.From("users").Select("id").Where(q.Gte("age", 25), q.Like("email", "%@po.io"))
		parts := []q.Querier{
			q.Join("posts", "posts.user_id = users.id AND posts.title LIKE ?", "go-%"),
			q.In("id", sub),
			q.Expr("users.name <> ?", "po-x"),
			q.JSON("prefs", "lang").Eq("go"),
			q.Group("users.id", "users.name"),
			q.Having(q.Expr("COUNT(*) >= ?", 2)),
			q.Select("users.id", "users.name"),
		}
		us, err := users.FindAll(ctx, parts...)
		must(t, err)
		if len(us) != 1 || us[0].Name != "po-a" {
			t.Fatalf("FindAll: %+v", us)
		}
		n, err := users.Count(ctx, parts...)
		must(t, err)
		if n != 1 {
			t.Fatalf("Count = %d, want 1", n)
		}
		ok, err := users.Exists(ctx, parts...)
		must(t, err)
		if !ok {
			t.Fatal("Exists = false")
		}
		pg, err := users.Paginate(ctx, 1, 10, append(parts, q.Sort("users.name"))...)
		must(t, err)
		if pg.Total != 1 || len(pg.Items) != 1 || pg.Items[0].Name != "po-a" {
			t.Fatalf("Paginate: %+v", pg)
		}
	})
}

// Raw SQL with a '?' in a comment, a string or a quoted body runs as
// written. Before, each such '?' was taken as a placeholder: an argument
// count error, or (in E” strings) a $1 written into the text.
func TestRawQuestionMarksInText(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)
		must(t, users.Insert(ctx, &User{TenantID: 1, Name: "rq?", Email: "rq@x.io"}))
		one := func(what, query string, args ...any) {
			t.Helper()
			var got []struct{ Name string }
			if err := db.Query(ctx, &got, query, args...); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if len(got) != 1 || got[0].Name != "rq?" {
				t.Fatalf("%s: %+v", what, got)
			}
		}
		one("comments", "SELECT name FROM users -- which one?\nWHERE email = ? /* why? */", "rq@x.io")
		one("string", "SELECT name FROM users WHERE name = 'rq?' AND email = ?", "rq@x.io")
		switch db.Dialect().Kind() {
		case dialect.KindPostgres:
			one("dollar", "SELECT name FROM users WHERE name = $$rq?$$ AND email = ?", "rq@x.io")
			one("E string", `SELECT name FROM users WHERE name = E'rq\?' AND email = ?`, "rq@x.io")
			if err := db.Query(ctx, &[]User{}, "SELECT * FROM users WHERE id = $1 AND email = ?", 1); err == nil {
				t.Fatal("$1 accepted")
			}
		case dialect.KindMySQL:
			one("backslash", `SELECT name FROM users WHERE name = 'rq\?' AND email = ?`, "rq@x.io")
			one("hash", "SELECT name FROM users # which one?\nWHERE email = ?", "rq@x.io")
		case dialect.KindMSSQL:
			one("brackets", "SELECT [u?].name FROM users AS [u?] WHERE [u?].email = ?", "rq@x.io")
		}
	})
}
