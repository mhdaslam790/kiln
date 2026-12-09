package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

// softComment is Comment after its table gains deleted_at.
type softComment struct {
	ID        int64      `db:"id,primary"`
	Body      *string    `db:"body"`
	DeletedAt *time.Time `db:"deleted_at"`
}

func (softComment) TableName() string { return "comments" }

// AlterTable.SoftDelete turns on soft deletes for a table that already has
// rows: they stay visible, and deletes from then on are soft.
func TestAlterTableSoftDelete(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		body := "before"
		author := User{Name: "soft", Email: "soft@example.com"}
		must(t, orm.For[User](db).Insert(ctx, &author))
		post := Post{UserID: author.ID, Title: "soft"}
		must(t, orm.For[Post](db).Insert(ctx, &post))
		old := Comment{PostID: post.ID, Body: body}
		must(t, orm.For[Comment](db).Insert(ctx, &old))

		add := migrate.Migration{Version: 20990103000001, Name: "comments_soft_delete",
			Up: func(s *schema.Schema) {
				s.AlterTable("comments", func(a *schema.AlterTable) {
					a.SoftDelete()
					a.Unique("post_id", "id")
				})
			},
			Down: func(s *schema.Schema) {
				s.DropIndex("comments", schema.IndexName("comments", []string{"post_id", "id"}, true))
				s.DropColumn("comments", "deleted_at")
			},
		}
		m := migrate.New(db, append(migrations(), add))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })

		comments := orm.For[softComment](db)
		got, err := comments.FindByID(ctx, old.ID)
		must(t, err) // the existing row has deleted_at NULL: still visible
		must(t, comments.Delete(ctx, &got))
		if _, err := comments.FindByID(ctx, old.ID); !errors.Is(err, orm.ErrNotFound) {
			t.Fatalf("after Delete: %v, want ErrNotFound", err)
		}
		if _, err := comments.FindByID(ctx, old.ID, q.Unscoped()); err != nil {
			t.Fatalf("the row was hard-deleted: %v", err)
		}
	})
}

// DropSoftDelete turns soft deletes off again, with an explicit choice for
// the rows that are already soft-deleted.
func TestAlterTableDropSoftDelete(t *testing.T) {
	for _, tc := range []struct {
		rows      schema.DeletedRows
		wantCount int64 // comments left after dropping deleted_at
	}{
		{schema.PurgeDeleted, 1}, // the deleted comment is gone
		{schema.KeepDeleted, 2},  // it is an ordinary row again
	} {
		forEach(t, func(t *testing.T, db *orm.DB) {
			ctx := context.Background()
			author := User{Name: "drop-soft", Email: "drop-soft@example.com"}
			must(t, orm.For[User](db).Insert(ctx, &author))
			post := Post{UserID: author.ID, Title: "drop-soft"}
			must(t, orm.For[Post](db).Insert(ctx, &post))

			add := migrate.Migration{Version: 20990104000001, Name: "comments_soft_delete",
				Up: func(s *schema.Schema) {
					s.AlterTable("comments", func(a *schema.AlterTable) { a.SoftDelete() })
				},
				Down: func(s *schema.Schema) { s.DropColumn("comments", "deleted_at") },
			}
			drop := migrate.Migration{Version: 20990104000002, Name: "comments_drop_soft_delete",
				Up: func(s *schema.Schema) {
					s.AlterTable("comments", func(a *schema.AlterTable) { a.DropSoftDelete(tc.rows) })
				},
				Down: func(s *schema.Schema) {
					s.AlterTable("comments", func(a *schema.AlterTable) { a.SoftDelete() })
				},
			}
			m := migrate.New(db, append(migrations(), add, drop))
			_, err := m.UpTo(ctx, add.Version)
			must(t, err)
			applied := 1
			t.Cleanup(func() { _, _ = m.Down(ctx, applied) })

			soft := orm.For[softComment](db)
			kept, gone := softComment{}, softComment{}
			for _, c := range []*softComment{&kept, &gone} {
				body := "x"
				c.Body = &body
				must(t, soft.Insert(ctx, c))
			}
			// The comment table has post_id; set it so the rows belong to this test.
			_, err = db.Exec(ctx, "UPDATE comments SET post_id = ? WHERE id IN (?, ?)", post.ID, kept.ID, gone.ID)
			must(t, err)
			must(t, soft.Delete(ctx, &gone))

			_, err = m.Up(ctx)
			must(t, err)
			applied = 2
			n, err := orm.For[Comment](db).Count(ctx, q.Eq("post_id", post.ID))
			must(t, err)
			if n != tc.wantCount {
				t.Fatalf("rows = %v: %d comments left, want %d", tc.rows, n, tc.wantCount)
			}
		})
	}
}
