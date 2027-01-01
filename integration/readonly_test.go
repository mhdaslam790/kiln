package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

// RoRow's code and seq belong to the database (a default here; a trigger
// or generated column in real life).
type RoRow struct {
	ID   int64
	Key  string `db:"k"`
	Name string
	Code string `db:"code,readonly"`
	Seq  int    `db:"seq,readonly"`
}

func (RoRow) TableName() string { return "ro_t" }

type autoField struct {
	ID  int64
	Seq int `db:"seq,auto"`
}

func (autoField) TableName() string { return "ro_t" }

// readonly fields are never written and are read back after each write, so
// the struct shows the database's value. Before, the struct kept whatever
// the caller had put there; an upsert naming a readonly column wrote its
// default over the row; Update naming only readonly fields failed with
// "update without SET"; and auto on a field other than the key did nothing
// (its zero was written over the default).
func TestReadOnlyFields(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		mig := migrate.Migration{Version: 20990121000001, Name: "ro",
			Up: func(s *schema.Schema) {
				s.CreateTable("ro_t", func(t *schema.Table) {
					t.ID("id")
					t.String("k", schema.Unique())
					t.String("name")
					t.String("code", schema.Default("gen"))
					t.Int("seq", schema.Default(42))
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("ro_t") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		r := orm.For[RoRow](db)
		sameAsRow := func(what string, x RoRow) {
			t.Helper()
			got, err := r.FindByID(ctx, x.ID)
			must(t, err)
			if x != got {
				t.Fatalf("%s: struct %+v, row %+v", what, x, got)
			}
		}

		a := RoRow{Key: "a", Name: "n", Code: "mine", Seq: 7}
		must(t, r.Insert(ctx, &a))
		sameAsRow("Insert", a)
		if a.Code != "gen" || a.Seq != 42 {
			t.Fatalf("Insert wrote readonly fields: %+v", a)
		}
		many := []RoRow{{Key: "b", Code: "x"}, {Key: "c", Code: "y"}}
		must(t, r.InsertAll(ctx, many))
		sameAsRow("InsertAll", many[0])
		sameAsRow("InsertAll", many[1])

		// The database changes code; an Update of other fields reads it back.
		_, err = db.Exec(ctx, "UPDATE ro_t SET code = ? WHERE id = ?", "custom", a.ID)
		must(t, err)
		a.Name, a.Code = "n2", "stale"
		must(t, r.Update(ctx, &a))
		sameAsRow("Update", a)
		a.Name = "n3"
		must(t, r.Update(ctx, &a, "Name", "Code"))
		sameAsRow("Update of a list naming a readonly field", a)

		err = r.Update(ctx, &a, "Code", "Seq")
		if err == nil || !strings.Contains(err.Error(), "Code, Seq is readonly") {
			t.Fatalf("Update of readonly fields only: %v", err)
		}

		if db.Dialect().Kind() != dialect.KindMSSQL {
			u := RoRow{Key: "a", Name: "up"}
			must(t, r.Insert(ctx, &u, orm.OnConflictUpdate([]string{"k"}, "name", "code")))
			sameAsRow("upsert naming a readonly column", u)
			if u.Code != "custom" || u.Name != "up" {
				t.Fatalf("upsert wrote the readonly column: %+v", u)
			}
			err := r.Insert(ctx, &RoRow{Key: "a"}, orm.OnConflictUpdate([]string{"k"}, "code"))
			if err == nil || !strings.Contains(err.Error(), "Code is readonly") {
				t.Fatalf("upsert of readonly columns only: %v", err)
			}
		}

		err = db.Insert(ctx, &autoField{})
		if err == nil || !strings.Contains(err.Error(), "auto applies to the primary key") {
			t.Fatalf("auto on another field: %v", err)
		}
	})
}

// roNoAuto sets its own ids, so InsertAll sends one multi-row statement.
type roNoAuto struct {
	ID   int64  `db:"id,noauto"`
	Key  string `db:"k"`
	Code string `db:"code,readonly"`
}

func (roNoAuto) TableName() string { return "ro_t" }

// The read-back is part of the write: a failure is reported. A bulk upsert
// naming only readonly columns is refused like a single one.
func TestReadOnlyErrors(t *testing.T) {
	f := &failNth{}
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{orm.Use(f)}
	}, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		mig := migrate.Migration{Version: 20990121000001, Name: "ro",
			Up: func(s *schema.Schema) {
				s.CreateTable("ro_t", func(t *schema.Table) {
					t.ID("id")
					t.String("k", schema.Unique())
					t.String("name")
					t.String("code", schema.Default("gen"))
					t.Int("seq", schema.Default(42))
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("ro_t") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		r := orm.For[RoRow](db)
		a := RoRow{Key: "a", Name: "n"}
		must(t, r.Insert(ctx, &a))
		a.Name = "n2"
		f.arm(2) // the UPDATE, then the read-back
		err = r.Update(ctx, &a)
		f.arm(0)
		if !errors.Is(err, errInjected) {
			t.Fatalf("Update, read-back refused: %v", err)
		}
		if db.Dialect().Kind() != dialect.KindMSSQL {
			err := orm.For[roNoAuto](db).InsertAll(ctx, []roNoAuto{{ID: 10, Key: "x"}, {ID: 11, Key: "y"}},
				orm.OnConflictUpdate([]string{"k"}, "code"))
			if err == nil || !strings.Contains(err.Error(), "Code is readonly") {
				t.Fatalf("bulk upsert of readonly columns only: %v", err)
			}
		}
	})
}
