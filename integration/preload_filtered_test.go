package integration

import (
	"context"
	"fmt"
	"testing"

	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

// PfNode is a tree (Parent, Children) whose nodes also link to each other
// (Related, a self-referencing many-to-many).
type PfNode struct {
	ID       int64
	ParentID *int64
	Name     string
	Parent   *PfNode
	Children []PfNode `fk:"parent_id"`
	Related  []PfNode `m2m:"pf_links,node_id,other_id"`
}

func (PfNode) TableName() string { return "pf_nodes" }

// Filtered preloads give each child to its own owner. A q.Select that
// leaves out the column matching children to owners gets it added: before,
// every child was dropped. A join keeps the children's own ids, q.Sort
// orders each owner's children, and q.Limit limits the whole level.
func TestPreloadFiltered(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users, posts, roles := orm.For[User](db), orm.For[Post](db), orm.For[Role](db)
		admin := Role{Name: "admin"}
		must(t, roles.Insert(ctx, &admin))
		for i := range 3 {
			u := User{Name: fmt.Sprint("u", i), Email: fmt.Sprint("u", i, "@x.io")}
			must(t, users.Insert(ctx, &u))
			must(t, users.Link(ctx, &u, "Roles", &admin))
			for j := range 2 {
				p := Post{UserID: u.ID, Title: fmt.Sprint(u.Name, "p", j), Views: j}
				must(t, posts.Insert(ctx, &p))
				must(t, db.Insert(ctx, &Comment{PostID: p.ID, Body: fmt.Sprint("c", j)}))
			}
		}
		fresh := func() []User {
			t.Helper()
			l, err := users.FindAll(ctx, q.Sort("id"))
			must(t, err)
			return l
		}
		// titles lists each user's posts, checking each belongs to its user.
		titles := func(l []User) string {
			t.Helper()
			s := ""
			for _, u := range l {
				for _, p := range u.Posts {
					if p.UserID != 0 && p.UserID != u.ID {
						t.Fatalf("%s got %s's post %+v", u.Name, fmt.Sprint(p.UserID), p)
					}
					s += p.Title + " "
				}
				s += "| "
			}
			return s
		}
		want := func(what, got, want string) {
			t.Helper()
			if got != want {
				t.Fatalf("%s:\n got %q\nwant %q", what, got, want)
			}
		}

		l := fresh()
		must(t, db.Preload(ctx, l, "Posts", q.Select("id", "title")))
		want("q.Select without the key", titles(l), "u0p0 u0p1 | u1p0 u1p1 | u2p0 u2p1 | ")
		l = fresh()
		must(t, db.Preload(ctx, l, "Roles", q.Select("name")))
		for _, u := range l {
			if len(u.Roles) != 1 || u.Roles[0].Name != "admin" {
				t.Fatalf("m2m with q.Select: %+v", u.Roles)
			}
		}
		ps, err := posts.FindAll(ctx)
		must(t, err)
		must(t, db.Preload(ctx, ps, "User", q.Select("name")))
		for _, p := range ps {
			if p.User == nil || p.User.Name[:2] != p.Title[:2] {
				t.Fatalf("belongs-to with q.Select: %+v", p)
			}
		}

		l = fresh()
		must(t, db.Preload(ctx, l, "Posts", q.Join("comments", "comments.post_id = posts.id"), q.Eq("comments.body", "c1")))
		want("joined filter", titles(l), "u0p1 | u1p1 | u2p1 | ")
		for _, u := range l {
			if got, err := posts.FindByID(ctx, u.Posts[0].ID); err != nil || got.Title != u.Posts[0].Title {
				t.Fatalf("joined filter changed a post's id: %+v (%v)", u.Posts[0], err)
			}
		}
		l = fresh()
		must(t, db.Preload(ctx, l, "Posts", q.Sort("-views")))
		want("q.Sort", titles(l), "u0p1 u0p0 | u1p1 u1p0 | u2p1 u2p0 | ")
		l = fresh()
		must(t, db.Preload(ctx, l, "Posts", q.Sort("id"), q.Limit(3)))
		want("q.Limit is for the level", titles(l), "u0p0 u0p1 | u1p0 | | ")
		l = fresh()
		must(t, db.Preload(ctx, l, "Posts.Comments", q.Eq("body", "c1")))
		for _, u := range l {
			if len(u.Posts) != 2 || len(u.Posts[0].Comments)+len(u.Posts[1].Comments) != 1 {
				t.Fatalf("nested filter applies to the last level: %+v", u.Posts)
			}
		}

		mig := migrate.Migration{Version: 20990126000001, Name: "pf_nodes",
			Up: func(s *schema.Schema) {
				s.CreateTable("pf_nodes", func(t *schema.Table) {
					t.ID("id")
					t.BigInt("parent_id")
					t.String("name")
				})
				s.CreateTable("pf_links", func(t *schema.Table) {
					t.BigInt("node_id")
					t.BigInt("other_id")
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("pf_links"); s.DropTable("pf_nodes") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err = m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		nodes := orm.For[PfNode](db)
		root := PfNode{Name: "root"}
		must(t, nodes.Insert(ctx, &root))
		a, b := PfNode{Name: "a", ParentID: &root.ID}, PfNode{Name: "b", ParentID: &root.ID}
		must(t, nodes.Insert(ctx, &a))
		must(t, nodes.Insert(ctx, &b))
		must(t, nodes.Insert(ctx, &PfNode{Name: "aa", ParentID: &a.ID}))
		must(t, nodes.Link(ctx, &a, "Related", &b))
		must(t, nodes.Link(ctx, &b, "Related", &a)) // a cycle
		all, err := nodes.FindAll(ctx, q.Sort("id"))
		must(t, err)
		must(t, nodes.PreloadAll(ctx, all, "Children.Children", "Parent.Parent", "Related.Related"))
		var got []string
		for _, n := range all {
			s := n.Name + ":"
			for _, c := range n.Children {
				s += " " + c.Name + "("
				for _, cc := range c.Children {
					s += cc.Name
				}
				s += ")"
			}
			if n.Parent != nil {
				s += " ^" + n.Parent.Name
				if n.Parent.Parent != nil {
					s += "^" + n.Parent.Parent.Name
				}
			}
			for _, r := range n.Related {
				s += " ~" + r.Name + "~"
				for _, rr := range r.Related {
					s += rr.Name
				}
			}
			got = append(got, s)
		}
		want("tree and cycle", fmt.Sprint(got), "[root: a(aa) b() a: aa() ^root ~b~a b: ^root ~a~b aa: ^a^root]")
	})
}
