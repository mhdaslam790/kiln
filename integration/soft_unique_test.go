package integration

import (
	"context"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

type SdAcct struct {
	ID        int64
	Email     string
	Name      string
	DeletedAt *time.Time
}

func (SdAcct) TableName() string { return "sd_accts" }

// Soft-deleted rows and unique keys. Under a full unique index a deleted
// row still holds its key: a plain insert is a unique violation, and an
// upsert brings that row back (before, an upsert with a column list
// updated the hidden row and reported success, so the record could not be
// found). Under a partial unique index on live rows, the key is free again
// and upserts work (before, PostgreSQL and SQLite found no index to match
// ON CONFLICT); restoring a row whose key is taken is a unique violation.
func TestSoftDeleteUniqueKeys(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		kind := db.Dialect().Kind()
		users := orm.For[User](db)
		a := User{Name: "a", Email: "same@x.io"}
		must(t, users.Insert(ctx, &a))
		must(t, users.Delete(ctx, &a))
		if err := users.Insert(ctx, &User{Name: "b", Email: "same@x.io"}); !orm.IsUniqueViolation(err) {
			t.Fatalf("insert over a deleted row's key: %v", err)
		}
		if kind != dialect.KindMSSQL {
			for _, list := range [][]string{{"name"}, nil} {
				c := User{Name: "back", Email: "same@x.io"}
				must(t, users.Insert(ctx, &c, orm.OnConflictUpdate([]string{"email"}, list...)))
				got, err := users.FindByID(ctx, c.ID)
				must(t, err)
				if c.ID != a.ID || c.DeletedAt != nil || got.Name != "back" {
					t.Fatalf("upsert over a deleted row (update %v): %+v, row %+v", list, c, got)
				}
				must(t, users.Delete(ctx, &c))
			}
		}

		if kind == dialect.KindMySQL {
			return // no partial indexes (the migration says so)
		}
		mig := migrate.Migration{Version: 20990123000001, Name: "sd",
			Up: func(s *schema.Schema) {
				s.CreateTable("sd_accts", func(t *schema.Table) {
					t.ID("id")
					t.String("email")
					t.String("name")
					t.DateTime("deleted_at")
				})
				s.CreateUniqueIndex("sd_accts", "sd_accts_email_live", []string{"email"}, schema.PartialWhere("deleted_at IS NULL"))
			},
			Down: func(s *schema.Schema) { s.DropTable("sd_accts") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		r := orm.For[SdAcct](db)
		x := SdAcct{Email: "p@x.io", Name: "x"}
		must(t, r.Insert(ctx, &x))
		must(t, r.Delete(ctx, &x))
		y := SdAcct{Email: "p@x.io", Name: "y"}
		must(t, r.Insert(ctx, &y))
		if err := r.Restore(ctx, &x); !orm.IsUniqueViolation(err) {
			t.Fatalf("restore while the key is taken: %v", err)
		}
		if kind != dialect.KindMSSQL {
			z := SdAcct{Email: "p@x.io", Name: "z"}
			must(t, r.Insert(ctx, &z, orm.OnConflictUpdate([]string{"email"}, "name")))
			skip := SdAcct{Email: "p@x.io", Name: "skip"}
			must(t, r.Insert(ctx, &skip, orm.OnConflictDoNothing("email")))
			live, err := r.FindAll(ctx)
			must(t, err)
			all, err := r.Count(ctx, q.Unscoped())
			must(t, err)
			if z.ID != y.ID || skip.ID != 0 || len(live) != 1 || live[0].Name != "z" || all != 2 {
				t.Fatalf("upsert under a partial index: z %+v, skip %+v, live %+v, %d rows", z, skip, live, all)
			}
		}
	})
}
