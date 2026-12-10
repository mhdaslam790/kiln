package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

var docsTable = migrate.Migration{Version: 20990103000001, Name: "create_docs",
	Up: func(s *schema.Schema) {
		s.CreateTable("docs", func(t *schema.Table) {
			t.ID("id")
			t.String("title")
			t.Text("body")
			t.Int("version", schema.Required(), schema.Default(0))
			t.DateTime("deleted_at")
		})
	},
	Down: func(s *schema.Schema) { s.DropTable("docs") },
}

// The error each database gives for a deadlock, which WithRetry retries.
func deadlockErr(k dialect.Kind) error {
	return map[dialect.Kind]error{
		dialect.KindPostgres: errors.New("ERROR: deadlock detected (SQLSTATE 40P01)"),
		dialect.KindMySQL:    errors.New("Error 1213 (40001): Deadlock found when trying to get lock"),
		dialect.KindSQLite:   errors.New("database is locked (5) (SQLITE_BUSY)"),
		dialect.KindMSSQL:    errors.New("Transaction (Process ID 51) was deadlocked on lock resources with another process and has been chosen as the deadlock victim"),
	}[k]
}

// A rollback must also undo what kiln wrote into the structs (the new id,
// timestamps, the lock version): otherwise they no longer match the
// database, and a retried transaction fails with ErrStale.
func TestRollbackRestoresStructs(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option { return []orm.Option{orm.WithRetry(2)} }, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		m := migrate.New(db, append(migrations(), docsTable))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		docs, users := orm.For[Doc](db), orm.For[User](db)

		t.Run("retried transaction", func(t *testing.T) {
			d := Doc{Title: "draft"}
			must(t, docs.Insert(ctx, &d))
			u := User{Name: "retry", Email: "retry@example.com"}
			attempts := 0
			err := db.Transaction(ctx, func(ctx context.Context) error {
				attempts++
				if err := users.Insert(ctx, &u); err != nil {
					return err
				}
				d.Title = "final"
				if err := docs.Update(ctx, &d); err != nil {
					return err
				}
				if attempts == 1 {
					return deadlockErr(db.Dialect().Kind())
				}
				return nil
			})
			if err != nil || attempts != 2 {
				t.Fatalf("Transaction = %v after %d attempts, want success on the 2nd", err, attempts)
			}
			got, err := docs.FindByID(ctx, d.ID)
			must(t, err)
			if got.Title != "final" || got.Version != 2 || d.Version != 2 {
				t.Errorf("doc in database %q v%d, struct v%d; want \"final\" v2 in both", got.Title, got.Version, d.Version)
			}
			if _, err := users.FindByID(ctx, u.ID); err != nil {
				t.Errorf("user %d after the retry: %v", u.ID, err)
			}
		})

		t.Run("rolled back transaction", func(t *testing.T) {
			d := Doc{Title: "keep"}
			must(t, docs.Insert(ctx, &d))
			before := d
			u := User{Name: "gone", Email: "gone@example.com"}
			fail := errors.New("fail")
			err := db.Transaction(ctx, func(ctx context.Context) error {
				must(t, users.Insert(ctx, &u))
				must(t, docs.Update(ctx, &d))
				must(t, docs.Delete(ctx, &d))
				return fail
			})
			if !errors.Is(err, fail) {
				t.Fatal(err)
			}
			if u.ID != 0 || !u.CreatedAt.IsZero() {
				t.Errorf("user kept id %d / created_at %v from the rolled-back insert", u.ID, u.CreatedAt)
			}
			if d.Version != before.Version || d.DeletedAt != nil {
				t.Errorf("doc kept version %d (want %d) / deleted_at %v", d.Version, before.Version, d.DeletedAt)
			}
			// The user's own edits are theirs: only kiln's fields go back.
			if u.Name != "gone" {
				t.Errorf("name changed to %q", u.Name)
			}
		})

		t.Run("rolled back savepoint", func(t *testing.T) {
			outer := User{Name: "outer", Email: "outer@example.com"}
			inner := User{Name: "inner", Email: "inner@example.com"}
			must(t, db.Transaction(ctx, func(ctx context.Context) error {
				must(t, users.Insert(ctx, &outer))
				_ = db.Transaction(ctx, func(ctx context.Context) error {
					must(t, users.Insert(ctx, &inner))
					return errors.New("undo the inner block")
				})
				return nil
			}))
			if outer.ID == 0 {
				t.Error("the committed insert lost its id")
			}
			if inner.ID != 0 {
				t.Errorf("the rolled-back savepoint's insert kept id %d", inner.ID)
			}
		})

		t.Run("Begin and Rollback", func(t *testing.T) {
			u := User{Name: "begin", Email: "begin@example.com"}
			tx, err := db.Begin(ctx, nil)
			must(t, err)
			must(t, users.Insert(tx.Context(), &u))
			must(t, tx.Rollback())
			if u.ID != 0 {
				t.Errorf("id %d kept after Rollback", u.ID)
			}
		})

		t.Run("InsertAll in a rolled back transaction", func(t *testing.T) {
			list := []User{{Name: "a", Email: "a-all@example.com"}, {Name: "b", Email: "b-all@example.com"}}
			_ = db.Transaction(ctx, func(ctx context.Context) error {
				must(t, users.InsertAll(ctx, list))
				return errors.New("fail")
			})
			for _, u := range list {
				if u.ID != 0 {
					t.Errorf("%s kept id %d", u.Name, u.ID)
				}
			}
		})
	})
}
