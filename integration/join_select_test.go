package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// A repository read with a join must load the model's own columns: with
// SELECT *, the joined table's "id" overwrote the model's.
func TestJoinLoadsOwnColumns(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		author := User{Name: "author", Email: "author@example.com"}
		must(t, orm.For[User](db).Insert(ctx, &author))
		var post Post
		for post.ID == 0 || post.ID == author.ID { // ids must differ to tell them apart
			post = Post{UserID: author.ID, Title: "joined"}
			must(t, orm.For[Post](db).Insert(ctx, &post))
		}

		posts := orm.For[Post](db)
		join := []q.Querier{q.LeftJoinOn("users", "users.id = posts.user_id"), q.Eq("users.id", author.ID), q.Eq("posts.id", post.ID)}
		all, err := posts.FindAll(ctx, join...)
		must(t, err)
		if len(all) != 1 || all[0].ID != post.ID || all[0].Title != "joined" {
			t.Fatalf("FindAll with a join = %+v, want post %d", all, post.ID)
		}
		one, err := posts.Find(ctx, join...)
		must(t, err)
		if one.ID != post.ID {
			t.Fatalf("Find with a join: id %d, want %d", one.ID, post.ID)
		}
		for p, err := range posts.Iter(ctx, join...) {
			must(t, err)
			if p.ID != post.ID {
				t.Fatalf("Iter with a join: id %d, want %d", p.ID, post.ID)
			}
		}
		// Both tables selected: a repeated column name keeps the first value.
		both, err := posts.Find(ctx, append(join, q.Select("posts.*", "users.*"))...)
		must(t, err)
		if both.ID != post.ID {
			t.Fatalf("Find selecting posts.* and users.*: id %d, want %d", both.ID, post.ID)
		}
		// A joined column read into a readonly field, which inserts and updates skip.
		withAuthor, err := orm.For[postWithAuthor](db).Find(ctx, append(join, q.Select("posts.*", "users.name AS author_name"))...)
		must(t, err)
		if withAuthor.ID != post.ID || withAuthor.AuthorName != "author" {
			t.Fatalf("Find with a joined column = %+v, want post %d by author", withAuthor, post.ID)
		}
		// An explicit selection is kept as given.
		sel, err := posts.Find(ctx, append(join, q.Select("posts.id", "posts.title"))...)
		must(t, err)
		if sel.ID != post.ID {
			t.Fatalf("Find with q.Select: id %d, want %d", sel.ID, post.ID)
		}
	})
}

// postWithAuthor reads posts plus the author's name from a join.
type postWithAuthor struct {
	ID         int64  `db:"id,primary"`
	Title      string `db:"title"`
	AuthorName string `db:"author_name,readonly"`
}

func (postWithAuthor) TableName() string { return "posts" }
