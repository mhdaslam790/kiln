package integration

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/audit"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

// HdDoc is a soft-delete model with an optimistic-lock version; Deletes
// counts its AfterDelete hooks.
type HdDoc struct {
	ID        int64
	Title     string
	Version   int `db:"version,lock"`
	DeletedAt *time.Time
	Deletes   *int `db:"-"`
}

func (HdDoc) TableName() string { return "hd_docs" }

func (d *HdDoc) AfterDelete(context.Context) error {
	if d.Deletes != nil {
		*d.Deletes++
	}
	return nil
}

var hdDocs = migrate.Migration{Version: 20990124000001, Name: "hd_docs",
	Up: func(s *schema.Schema) {
		s.CreateTable("hd_docs", func(t *schema.Table) {
			t.ID("id")
			t.String("title")
			t.Int("version", schema.Default(0))
			t.DateTime("deleted_at")
		})
	},
	Down: func(s *schema.Schema) { s.DropTable("hd_docs") },
}

// Deleting and restoring a record that is already in that state changes
// nothing: no error, no hooks, no audit entry. Before, a second HardDelete
// ran AfterDelete and wrote a second audit "delete", and a second soft
// delete of a lock model was ErrStale. On a lock model, a copy read before
// the row changed still gets ErrStale, and Restore now checks and bumps the
// version (before, it ignored it, so a copy read before the restore could
// still write).
func TestDeleteRestoreSettled(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option { return []orm.Option{audit.Plugin()} }, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		m := migrate.New(db, append(migrations(), auditTable, hdDocs))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 2) })
		actions := func() []string {
			t.Helper()
			var rows []auditRow
			must(t, db.Query(ctx, &rows, "SELECT id, table_name, record_id, action, actor, changes FROM audit_log ORDER BY id"))
			var s []string
			for _, r := range rows {
				s = append(s, r.Table+":"+r.Action)
			}
			return s
		}
		wantAudit := func(want ...string) {
			t.Helper()
			if got := actions(); !slices.Equal(got, want) {
				t.Fatalf("audit %v, want %v", got, want)
			}
		}
		stale := func(what string, err error) {
			t.Helper()
			if !errors.Is(err, orm.ErrStale) {
				t.Fatalf("%s: %v, want ErrStale", what, err)
			}
		}

		users := orm.For[User](db)
		u := User{Name: "a", Email: "a@x.io"}
		must(t, users.Insert(ctx, &u))
		must(t, users.Delete(ctx, &u))
		must(t, users.HardDelete(ctx, &u)) // hard after soft removes the row
		if n, _ := db.Count(ctx, "users"); n != 0 {
			t.Fatalf("HardDelete after a soft delete left %d rows", n)
		}
		must(t, users.HardDelete(ctx, &u))
		must(t, users.Restore(ctx, &u))
		wantAudit("users:insert", "users:delete", "users:delete")

		var hooks int
		docs := orm.For[HdDoc](db)
		d := HdDoc{Title: "d", Deletes: &hooks}
		must(t, docs.Insert(ctx, &d))
		read := d // a copy read before anything below
		must(t, docs.Delete(ctx, &d))
		must(t, docs.Delete(ctx, &d)) // already deleted, at this version
		if hooks != 1 || d.Version != 2 {
			t.Fatalf("second soft delete: %d hooks, version %d", hooks, d.Version)
		}
		stale("soft delete of a copy read before the delete", docs.Delete(ctx, &read))
		stale("restore of a copy read before the delete", docs.Restore(ctx, &read))

		must(t, docs.Restore(ctx, &d))
		must(t, docs.Restore(ctx, &d)) // already live, at this version
		got, err := docs.FindByID(ctx, d.ID)
		must(t, err)
		if d.Version != 3 || got.Version != 3 || got.DeletedAt != nil {
			t.Fatalf("restore: record version %d, row %+v", d.Version, got)
		}
		read.Title = "lost update"
		stale("update of a copy read before the restore", docs.Update(ctx, &read))
		stale("hard delete of a copy read before the restore", docs.HardDelete(ctx, &read))

		must(t, docs.HardDelete(ctx, &d))
		if n, _ := docs.Count(ctx, q.Unscoped()); n != 0 || hooks != 2 {
			t.Fatalf("hard delete: %d rows, %d hooks", n, hooks)
		}
		stale("hard delete of a row already gone (lock model)", docs.HardDelete(ctx, &d))
		if hooks != 2 {
			t.Fatalf("hooks ran for a delete that changed nothing: %d", hooks)
		}
		wantAudit("users:insert", "users:delete", "users:delete",
			"hd_docs:insert", "hd_docs:delete", "hd_docs:delete")
	})
}
