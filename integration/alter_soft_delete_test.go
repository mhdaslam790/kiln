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
