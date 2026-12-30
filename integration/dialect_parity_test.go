package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

type Flag struct {
	ID      int64
	Code    string
	Alt     string
	Enabled bool
	Hidden  bool
	Maybe   *bool
	Hits    int
}

func (Flag) TableName() string { return "flags_t" }

func flagsTable(t *testing.T, db *orm.DB) *orm.Repo[Flag] {
	t.Helper()
	ctx := context.Background()
	mig := migrate.Migration{Version: 20990112000001, Name: "flags",
		Up: func(s *schema.Schema) {
			s.CreateTable("flags_t", func(t *schema.Table) {
				t.ID("id")
				t.String("code", schema.Unique())
				t.String("alt", schema.Unique())
				t.Bool("enabled", schema.Default(true))
				t.Bool("hidden", schema.Default(false))
				t.Bool("maybe")
				t.Int("hits", schema.Default(0))
			})
		},
		Down: func(s *schema.Schema) { s.DropTable("flags_t") },
	}
	m := migrate.New(db, append(migrations(), mig))
	_, err := m.Up(ctx)
	must(t, err)
	t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
	return orm.For[Flag](db)
}

// Booleans: defaults, filters, NULL and updates read the same everywhere
// (BOOLEAN on PostgreSQL, TINYINT(1) on MySQL, BIT on SQL Server, INTEGER
// on SQLite).
func TestBooleansAcrossDatabases(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		fl := flagsTable(t, db)
		_, err := db.Exec(ctx, "INSERT INTO flags_t (code, alt) VALUES (?, ?)", "d", "d")
		must(t, err)
		d, err := fl.Find(ctx, q.Eq("code", "d"))
		must(t, err)
		if !d.Enabled || d.Hidden || d.Maybe != nil {
			t.Fatalf("defaults: %+v", d)
		}
		yes := true
		must(t, fl.Insert(ctx, &Flag{Code: "a", Alt: "a", Enabled: true, Maybe: &yes}))
		must(t, fl.Insert(ctx, &Flag{Code: "b", Alt: "b"}))
		for _, c := range []struct {
			what string
			f    q.Filter
			want int64
		}{
			{"enabled = true", q.Eq("enabled", true), 2},
			{"enabled = false", q.Eq("enabled", false), 1},
			{"maybe = true", q.Eq("maybe", true), 1},
			{"maybe IS NULL", q.Null("maybe"), 2},
			{"NOT hidden = true", q.Not(q.Eq("hidden", true)), 3},
			{"hidden IN (false)", q.In("hidden", false), 3},
		} {
			n, err := fl.Count(ctx, c.f)
			must(t, err)
			if n != c.want {
				t.Fatalf("%s: %d rows, want %d", c.what, n, c.want)
			}
		}
		_, err = fl.UpdateAny(ctx, q.Eq("code", "b"), q.Set("maybe", false), q.Set("hidden", true))
		must(t, err)
		b, err := fl.Find(ctx, q.Eq("code", "b"))
		must(t, err)
		if !b.Hidden || b.Maybe == nil || *b.Maybe {
			t.Fatalf("after update: %+v", b)
		}
	})
}

// Upserts report the row's id and change only the row they conflict
// with. Before, MySQL returned id 0 when the update changed no value, and
// a duplicate on another unique key (alt) updated that other row, because
// ON DUPLICATE KEY UPDATE takes no conflict target.
func TestUpsertParity(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		if db.Dialect().Kind() == dialect.KindMSSQL {
			t.Skip("no OnConflict on SQL Server")
		}
		ctx := context.Background()
		fl := flagsTable(t, db)
		a := Flag{Code: "a", Alt: "a"}
		b := Flag{Code: "b", Alt: "b"}
		must(t, fl.Insert(ctx, &a))
		must(t, fl.Insert(ctx, &b))
		byCode := orm.OnConflictUpdate([]string{"code"}, "hits")

		up := Flag{Code: "a", Alt: "a-new", Hits: 5}
		must(t, fl.Insert(ctx, &up, byCode))
		if up.ID != a.ID {
			t.Fatalf("upsert: id %d, want %d", up.ID, a.ID)
		}
		same := Flag{Code: "a", Alt: "a-other", Hits: 5}
		must(t, fl.Insert(ctx, &same, byCode))
		if same.ID != a.ID {
			t.Fatalf("upsert changing nothing: id %d, want %d", same.ID, a.ID)
		}
		skip := Flag{Code: "a", Alt: "a-skip"}
		must(t, fl.Insert(ctx, &skip, orm.OnConflictDoNothing("code")))
		if skip.ID != 0 {
			t.Fatalf("do nothing: id %d, want 0", skip.ID)
		}

		// A duplicate alt, not code: SQLite and PostgreSQL refuse it, MySQL
		// skips it; the row with that alt is never changed.
		other := Flag{Code: "new", Alt: "b", Hits: 9}
		err := fl.Insert(ctx, &other, byCode)
		if db.Dialect().Kind() == dialect.KindMySQL {
			must(t, err)
		} else if !orm.IsUniqueViolation(err) {
			t.Fatalf("conflict on another key: %v, want a unique violation", err)
		}
		if other.ID != 0 {
			t.Fatalf("conflict on another key: id %d, want 0", other.ID)
		}
		got, err := fl.FindByID(ctx, b.ID)
		must(t, err)
		if got.Hits != 0 || got.Code != "b" {
			t.Fatalf("the row with that alt changed: %+v", got)
		}
		if n, _ := fl.Count(ctx); n != 2 {
			t.Fatalf("%d rows, want 2", n)
		}
	})
}

// LIMIT, OFFSET and DISTINCT without a sort: TOP and OFFSET ... FETCH on
// SQL Server (which needs an ORDER BY for OFFSET), LIMIT elsewhere.
func TestPagingWithoutSort(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		fl := flagsTable(t, db)
		for i := range 5 {
			c := string(rune('p' + i))
			must(t, fl.Insert(ctx, &Flag{Code: c, Alt: c, Enabled: i%2 == 0}))
		}
		for _, c := range []struct {
			what string
			qs   []q.Querier
			want int
		}{
			{"limit", []q.Querier{q.Limit(2)}, 2},
			{"offset", []q.Querier{q.Offset(3)}, 2},
			{"offset + limit", []q.Querier{q.Offset(2), q.Limit(2)}, 2},
			{"limit + lock", []q.Querier{q.Limit(1), q.ForUpdate()}, 1},
		} {
			rs, err := fl.FindAll(ctx, c.qs...)
			must(t, err)
			if len(rs) != c.want {
				t.Fatalf("%s: %d rows, want %d", c.what, len(rs), c.want)
			}
		}
		var vals []struct{ Enabled bool }
		must(t, db.Select(ctx, &vals, fl.Query().Select("enabled").Distinct().Offset(1)))
		if len(vals) != 1 {
			t.Fatalf("distinct + offset: %v", vals)
		}
		must(t, db.Select(ctx, &vals, fl.Query().Select("enabled").Distinct().Limit(1)))
		if len(vals) != 1 {
			t.Fatalf("distinct + limit: %v", vals)
		}
		if n, err := fl.Count(ctx, q.Limit(1), q.Offset(1)); err != nil || n != 5 {
			t.Fatalf("Count ignores limit and offset: %d, %v", n, err)
		}
	})
}
