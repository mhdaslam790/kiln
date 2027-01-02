package integration

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// failNth refuses the nth round trip after it is armed (GuardPlugin).
type failNth struct{ left atomic.Int64 }

func (*failNth) Name() string  { return "failNth" }
func (f *failNth) arm(n int64) { f.left.Store(n) }
func (f *failNth) Allow(context.Context) error {
	if f.left.Load() > 0 && f.left.Add(-1) == 0 {
		return errInjected
	}
	return nil
}
func (*failNth) Done(context.Context, error) {}

// plUser and plPost read users and posts with a nullable key on the post.
type plUser struct {
	ID    int64
	Posts []plPost `ref:"id" fk:"user_id"`
}

func (plUser) TableName() string { return "users" }

type plPost struct {
	ID     int64
	UserID *int64
	Title  string
}

func (plPost) TableName() string { return "posts" }

// A split preload, Link or Unlink stops at the first failing statement and
// reports it. SQLite only: kiln keeps it to 999 parameters, so about 1,000
// keys already need two statements.
func TestSplitStatementsReportErrors(t *testing.T) {
	f := &failNth{}
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{orm.Use(f)}
	}, func(t *testing.T, db *orm.DB) {
		if db.Dialect().Kind() != dialect.KindSQLite {
			t.Skip("SQLite only")
		}
		ctx := context.Background()
		const n = 1000
		us := make([]User, n)
		roles := make([]Role, n)
		for i := range us {
			us[i] = User{Name: "pf", Email: fmt.Sprintf("pf%d@x.io", i)}
			roles[i] = Role{Name: fmt.Sprintf("pf%04d", i)}
		}
		must(t, orm.For[User](db).InsertAll(ctx, us))
		must(t, orm.For[Role](db).InsertAll(ctx, roles))
		all := make([]any, n)
		for i := range roles {
			all[i] = &roles[i]
		}
		injected := func(what string, err error) {
			t.Helper()
			if !errors.Is(err, errInjected) {
				t.Fatalf("%s: %v, want the injected failure", what, err)
			}
		}

		f.arm(2) // the second posts query
		injected("Preload Posts", db.Preload(ctx, us, "Posts"))
		f.arm(2) // the second join-table query
		injected("Preload Roles", db.Preload(ctx, us, "Roles"))
		f.arm(3) // BEGIN, first SELECT + INSERT is 3 more: fail the first INSERT
		injected("Link", db.Link(ctx, &us[0], "Roles", all...))
		f.arm(0)
		must(t, db.Link(ctx, &us[0], "Roles", all...))
		f.arm(3) // BEGIN, first DELETE, then the second DELETE
		injected("Unlink", db.Unlink(ctx, &us[0], "Roles", all...))
		f.arm(0)

		// An invalid filter is reported when kiln counts its parameters
		// to size the split, for has-many and many-to-many.
		bad := q.Expr("1 = ?")
		if err := db.Preload(ctx, us, "Posts", bad); err == nil {
			t.Fatal("Preload Posts with a bad filter: no error")
		}
		if err := db.Preload(ctx, &us[0], "Roles", bad); err == nil {
			t.Fatal("Preload Roles with a bad filter: no error")
		}
		if err := db.Unlink(ctx, &us[0], "Roles", &Role{Name: "never inserted"}); err == nil {
			t.Fatal("Unlink with a record that has no key: no error")
		}

		// A q.Select that leaves out the children's key still reads it,
		// so each child finds its owner.
		must(t, orm.For[Post](db).Insert(ctx, &Post{UserID: us[0].ID, Title: "t"}))
		owners := []plUser{{ID: us[0].ID}}
		must(t, db.Preload(ctx, owners, "Posts", q.Select("id", "title")))
		if len(owners[0].Posts) != 1 {
			t.Fatalf("child without its key in q.Select: %d posts", len(owners[0].Posts))
		}
	})
}
