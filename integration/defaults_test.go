package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

type DefRow struct {
	ID     int64
	Code   string `db:"code"`
	Status string `db:"status,omitempty"`
	N      int    `db:"n,omitempty"`
	On     bool   `db:"on_flag,omitempty"`
	Plain  int    `db:"plain"`
	Flag   bool   `db:"flag"`
}

func (DefRow) TableName() string { return "defs_t" }

func defaultsTable(t *testing.T, db *orm.DB) *orm.Repo[DefRow] {
	t.Helper()
	ctx := context.Background()
	mig := migrate.Migration{Version: 20990117000001, Name: "defs",
		Up: func(s *schema.Schema) {
			s.CreateTable("defs_t", func(t *schema.Table) {
				t.ID("id")
				t.String("code", schema.Unique())
				t.String("status", schema.Default("active"))
				t.Int("n", schema.Default(5))
				t.Bool("on_flag", schema.Default(true))
				t.Int("plain", schema.Default(7))
				t.Bool("flag", schema.Default(true))
				t.String("bad", schema.Default("x"))
			})
			s.CreateTable("defs_pair", func(t *schema.Table) {
				t.BigInt("a")
				t.BigInt("b")
				t.String("status", schema.Default("active"))
				t.PrimaryKey("a", "b")
			})
		},
		Down: func(s *schema.Schema) {
			s.DropTable("defs_pair")
			s.DropTable("defs_t")
		},
	}
	m := migrate.New(db, append(migrations(), mig))
	_, err := m.Up(ctx)
	must(t, err)
	t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
	return orm.For[DefRow](db)
}

// A zero omitempty field is left out of the INSERT so the database default
// applies, and the default is read back into the struct. Before, InsertAll
// wrote "" / 0 / false over the defaults, and Insert left the struct with
// the zeros, so the next Update wrote them back over the defaults. Fields
// without omitempty write their zero: it was set, as a value.
func TestOmitEmptyDefaults(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		r := defaultsTable(t, db)
		isDefault := func(ctx context.Context, what string, d DefRow) {
			t.Helper()
			got, err := r.FindByID(ctx, d.ID)
			must(t, err)
			want := DefRow{ID: d.ID, Code: d.Code, Status: "active", N: 5, On: true}
			if d != want || got != want {
				t.Fatalf("%s: struct %+v, row %+v, want %+v", what, d, got, want)
			}
		}

		a := DefRow{Code: "a"}
		must(t, r.Insert(ctx, &a))
		isDefault(ctx, "Insert", a)
		a.Code = "a2"
		must(t, r.Update(ctx, &a))
		isDefault(ctx, "Insert then Update", a)

		many := make([]DefRow, 300) // several statements on SQLite and SQL Server
		for i := range many {
			many[i].Code = "m" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		}
		must(t, r.InsertAll(ctx, many))
		isDefault(ctx, "InsertAll", many[0])
		isDefault(ctx, "InsertAll, last statement", many[len(many)-1])

		mixed := []DefRow{{Code: "x1", Status: "set", N: 9, On: true}, {Code: "x2"}}
		must(t, r.InsertAll(ctx, mixed))
		isDefault(ctx, "InsertAll, mixed", mixed[1])
		if got, _ := r.FindByID(ctx, mixed[0].ID); got.Status != "set" || got.N != 9 || mixed[0].Status != "set" {
			t.Fatalf("explicit values: struct %+v, row %+v", mixed[0], got)
		}

		must(t, db.Transaction(ctx, func(ctx context.Context) error {
			tx := DefRow{Code: "tx"}
			if err := r.Insert(ctx, &tx); err != nil {
				return err
			}
			isDefault(ctx, "Insert in a transaction", tx)
			return nil
		}))

		if db.Dialect().Kind() != dialect.KindMSSQL {
			skipped := DefRow{Code: "a2"}
			must(t, r.Insert(ctx, &skipped, orm.OnConflictDoNothing("code")))
			if skipped != (DefRow{Code: "a2"}) {
				t.Fatalf("row skipped by DO NOTHING: %+v", skipped)
			}
		}
	})
}

// badDef reads a text column whose default ("x") is no number.
type badDef struct {
	ID   int64
	Code string `db:"code"`
	Bad  int    `db:"bad,omitempty"`
}

func (badDef) TableName() string { return "defs_t" }

// pairDef has a composite key: its defaults are read back too.
type pairDef struct {
	A      int64  `db:"a,primary"`
	B      int64  `db:"b,primary"`
	Status string `db:"status,omitempty"`
}

func (pairDef) TableName() string { return "defs_pair" }

// Reading the defaults back is part of the insert: when it fails (the
// query, or a default that does not fit the field), Insert and InsertAll
// say so. A composite key is read back by all its columns.
func TestOmitEmptyDefaultsErrors(t *testing.T) {
	f := &failNth{}
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{orm.Use(f)}
	}, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		r := defaultsTable(t, db)
		count := func(code string) int64 {
			n, err := r.Count(ctx, q.Eq("code", code))
			must(t, err)
			return n
		}

		f.arm(2) // the INSERT, then the read-back
		err := r.Insert(ctx, &DefRow{Code: "f1"})
		f.arm(0)
		if !errors.Is(err, errInjected) || count("f1") != 1 {
			t.Fatalf("Insert, read-back refused: %v (rows %d)", err, count("f1"))
		}

		f.arm(2) // the multi-row INSERT, then one read-back for it
		err = r.InsertAll(ctx, []DefRow{{Code: "f2"}, {Code: "f3"}})
		f.arm(0)
		if !errors.Is(err, errInjected) || count("f2") != 1 {
			t.Fatalf("InsertAll, read-back refused: %v (rows %d)", err, count("f2"))
		}

		err = orm.For[badDef](db).Insert(ctx, &badDef{Code: "bad"})
		if err == nil || !strings.Contains(err.Error(), "bad") {
			t.Fatalf("default that does not fit the field: %v", err)
		}

		p := pairDef{A: 1, B: 2}
		must(t, orm.For[pairDef](db).Insert(ctx, &p))
		got, err := orm.For[pairDef](db).Find(ctx, q.Eq("a", 1), q.Eq("b", 2))
		must(t, err)
		if p.Status != "active" || got.Status != "active" {
			t.Fatalf("composite key: struct %+v, row %+v", p, got)
		}
	})
}
