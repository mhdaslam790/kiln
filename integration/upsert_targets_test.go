package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

type UpPair struct {
	ID     int64
	A      string `db:"a"`
	B      string `db:"b"`
	V      string `db:"v"`
	Status string `db:"status,omitempty"`
	Loose  string `db:"loose"`
}

func (UpPair) TableName() string { return "up_pair" }

// Upsert conflict targets: two columns, the primary key, and one without a
// unique constraint (an error on PostgreSQL and SQLite; MySQL takes no
// target, so the record is simply inserted). A batch that repeats a key
// applies its records in order on every database, the last one winning;
// before, PostgreSQL refused it ("cannot affect row a second time").
func TestUpsertTargets(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		if db.Dialect().Kind() == dialect.KindMSSQL {
			t.Skip("no OnConflict on SQL Server")
		}
		ctx := context.Background()
		mig := migrate.Migration{Version: 20990120000001, Name: "up",
			Up: func(s *schema.Schema) {
				s.CreateTable("up_pair", func(t *schema.Table) {
					t.ID("id")
					t.String("a")
					t.String("b")
					t.String("v")
					t.String("status", schema.Default("active"))
					t.String("loose")
					t.Index([]string{"a", "b"}, schema.UniqueIndex())
				})
				s.CreateTable("kv_t", func(t *schema.Table) {
					t.String("k", schema.Primary())
					t.String("v")
					t.DateTime("created_at")
					t.DateTime("updated_at")
				})
			},
			Down: func(s *schema.Schema) {
				s.DropTable("kv_t")
				s.DropTable("up_pair")
			},
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		pairs := orm.For[UpPair](db)

		x := UpPair{A: "1", B: "2", V: "old", Status: "vip"}
		must(t, pairs.Insert(ctx, &x))
		y := UpPair{A: "1", B: "2", V: "new"}
		must(t, pairs.Insert(ctx, &y, orm.OnConflictUpdate([]string{"a", "b"}, "v")))
		if y.ID != x.ID || y.V != "new" || y.Status != "vip" {
			t.Fatalf("two-column target: %+v, want the row %d with v new, status vip", y, x.ID)
		}
		p := UpPair{ID: x.ID, A: "1", B: "2", V: "by-id"}
		must(t, pairs.Insert(ctx, &p, orm.OnConflictUpdate([]string{"id"}, "v")))
		if got, _ := pairs.FindByID(ctx, x.ID); got.V != "by-id" || p.Status != "vip" {
			t.Fatalf("primary key target: row %+v, struct %+v", got, p)
		}

		w := UpPair{A: "9", B: "9", V: "w"}
		err = pairs.Insert(ctx, &w, orm.OnConflictUpdate([]string{"loose"}, "v"))
		if db.Dialect().Kind() == dialect.KindMySQL {
			if err != nil || w.ID == 0 {
				t.Fatalf("target without a unique constraint on MySQL: %v, id %d", err, w.ID)
			}
		} else if err == nil {
			t.Fatal("target without a unique constraint: no error")
		}

		kvs := orm.For[KV](db)
		must(t, kvs.InsertAll(ctx, []KV{{K: "a", V: "1"}, {K: "b", V: "2"}, {K: "a", V: "3"}}, orm.OnConflictUpdate([]string{"k"}, "v")))
		must(t, kvs.InsertAll(ctx, []KV{{K: "c", V: "1"}, {K: "c", V: "2"}}, orm.OnConflictDoNothing("k")))
		for k, want := range map[string]string{"a": "3", "b": "2", "c": "1"} {
			got, err := kvs.FindByID(ctx, k)
			must(t, err)
			if got.V != want {
				t.Fatalf("batch repeating key %s: v %q, want %q", k, got.V, want)
			}
		}
	})
}
