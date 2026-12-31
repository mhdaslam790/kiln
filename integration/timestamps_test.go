package integration

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

// KV has a key it sets itself, so InsertAll upserts it in one statement.
type KV struct {
	K         string `db:"k,primary"`
	V         string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (KV) TableName() string { return "kv_t" }

// An upsert that updates a row moves updated_at, also with a list of
// columns (as Update(ctx, &u, "Name") does), and leaves the struct as the
// row is: its created_at and the columns the update leaves alone are the
// old row's. Before, an explicit list left updated_at as it was, and the
// struct kept the new created_at and values the row never took.
func TestUpsertTimestamps(t *testing.T) {
	var tick atomic.Int64
	clock := func() time.Time {
		return time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(tick.Add(1)) * time.Minute)
	}
	forEachWith(t, func(t *testing.T) []orm.Option { return []orm.Option{orm.WithClock(clock)} }, func(t *testing.T, db *orm.DB) {
		if db.Dialect().Kind() == dialect.KindMSSQL {
			t.Skip("no OnConflict on SQL Server")
		}
		ctx := context.Background()
		users := orm.For[User](db)
		first := User{Name: "a", Email: "a@x.io", Age: 30}
		must(t, users.Insert(ctx, &first))
		last := first.UpdatedAt
		sameAsRow := func(what string, u User) {
			t.Helper()
			got, err := users.FindByID(ctx, u.ID)
			must(t, err)
			if u.ID != first.ID || !got.CreatedAt.Equal(first.CreatedAt) || !got.UpdatedAt.After(last) {
				t.Fatalf("%s: row created %v updated %v (insert: %v, last update %v)", what, got.CreatedAt, got.UpdatedAt, first.CreatedAt, last)
			}
			if !u.CreatedAt.Equal(got.CreatedAt) || !u.UpdatedAt.Equal(got.UpdatedAt) || u.Name != got.Name || u.Age != got.Age {
				t.Fatalf("%s: struct %+v, row %+v", what, u, got)
			}
			last = got.UpdatedAt
		}

		all := User{Name: "all", Email: "a@x.io", Age: 31}
		must(t, users.Insert(ctx, &all, orm.OnConflictUpdate([]string{"email"})))
		sameAsRow("update every column", all)

		named := User{Name: "named", Email: "a@x.io", Age: 99} // age is not updated
		must(t, users.Insert(ctx, &named, orm.OnConflictUpdate([]string{"email"}, "name")))
		sameAsRow("update a list", named)
		if named.Age != 31 {
			t.Fatalf("a column the update leaves alone: struct age %d, want the row's 31", named.Age)
		}

		again := User{Name: "again", Email: "a@x.io"} // updated_at not added twice
		must(t, users.Insert(ctx, &again, orm.OnConflictUpdate([]string{"email"}, "name", "updated_at")))
		sameAsRow("list naming updated_at", again)

		many := []User{{Name: "bulk", Email: "a@x.io"}, {Name: "new", Email: "new@x.io"}}
		must(t, users.InsertAll(ctx, many, orm.OnConflictUpdate([]string{"email"}, "name")))
		sameAsRow("InsertAll", many[0])
		if many[1].ID == 0 || many[1].ID == first.ID || !many[1].CreatedAt.Equal(many[1].UpdatedAt) {
			t.Fatalf("InsertAll, new row: %+v", many[1])
		}

		mig := migrate.Migration{Version: 20990119000001, Name: "kv",
			Up: func(s *schema.Schema) {
				s.CreateTable("kv_t", func(t *schema.Table) {
					t.String("k", schema.Primary())
					t.String("v")
					t.DateTime("created_at")
					t.DateTime("updated_at")
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("kv_t") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		kvs := orm.For[KV](db)
		old := KV{K: "a", V: "old"}
		must(t, kvs.Insert(ctx, &old))
		batch := []KV{{K: "a", V: "upd"}, {K: "b", V: "new"}}
		must(t, kvs.InsertAll(ctx, batch, orm.OnConflictUpdate([]string{"k"}, "v")))
		got, err := kvs.FindByID(ctx, "a")
		must(t, err)
		if !batch[0].CreatedAt.Equal(old.CreatedAt) || got.V != "upd" || !batch[0].UpdatedAt.Equal(got.UpdatedAt) || !got.UpdatedAt.After(old.UpdatedAt) {
			t.Fatalf("bulk upsert: struct %+v, row %+v, inserted %+v", batch[0], got, old)
		}
	})
}
