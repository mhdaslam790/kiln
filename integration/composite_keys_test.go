package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

type CkRow struct {
	A      int64  `db:"a,primary"`
	B      string `db:"b,primary"`
	V      string
	Status string `db:"status,omitempty"`
	Code   string `db:"code,readonly"`
}

func (CkRow) TableName() string { return "ck_t" }

type CkPost struct {
	ID   int64
	Tags []PostTag `fk:"post_id"`
}

func (CkPost) TableName() string { return "posts" }

type CkTag struct {
	PostID int64  `db:"post_id,primary"`
	Tag    string `db:"tag,primary"`
	Post   *Post
}

func (CkTag) TableName() string { return "post_tags" }

type CkM2M struct {
	A     int64  `db:"a,primary"`
	B     string `db:"b,primary"`
	Roles []Role `m2m:"user_roles"`
}

func (CkM2M) TableName() string { return "ck_t" }

// ckNoKey has no primary key: nothing to read its default back by.
type ckNoKey struct {
	A      int64  `db:"a"`
	B      string `db:"b"`
	Status string `db:"status,omitempty"`
}

func (ckNoKey) TableName() string { return "ck_t" }

// Composite primary keys: defaults, readonly columns and upserted rows are
// read back (matching every key column), and a record whose key is all
// zero is refused like a zero single key. Before, nothing was read back, so
// Insert then Update wrote the zeros over the defaults, and Update or
// Delete of a record never saved ran without a word. Preloads in both
// directions work; m2m needs a single key and says so.
func TestCompositeKeys(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		mig := migrate.Migration{Version: 20990122000001, Name: "ck",
			Up: func(s *schema.Schema) {
				s.CreateTable("ck_t", func(t *schema.Table) {
					t.BigInt("a")
					t.String("b")
					t.String("v")
					t.String("status", schema.Default("active"))
					t.String("code", schema.Default("gen"))
					t.PrimaryKey("a", "b")
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("ck_t") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		r := orm.For[CkRow](db)
		sameAsRow := func(what string, x CkRow) {
			t.Helper()
			got, err := r.FindByPK(ctx, x.A, x.B)
			must(t, err)
			if x != got || x.Status != "active" || x.Code != "gen" {
				t.Fatalf("%s: struct %+v, row %+v", what, x, got)
			}
		}

		x := CkRow{A: 1, B: "x", V: "v"}
		must(t, r.Insert(ctx, &x))
		sameAsRow("Insert", x)
		x.V = "v2"
		must(t, r.Update(ctx, &x))
		sameAsRow("Insert then Update", x)
		xs := []CkRow{{A: 1, B: "y"}, {A: 2, B: "x"}, {A: 2, B: "y"}}
		must(t, r.InsertAll(ctx, xs))
		for _, x := range xs {
			sameAsRow("InsertAll", x)
		}
		if db.Dialect().Kind() != dialect.KindMSSQL {
			u := CkRow{A: 1, B: "x", V: "up"}
			must(t, r.Insert(ctx, &u, orm.OnConflictUpdate([]string{"a", "b"}, "v")))
			sameAsRow("upsert", u)
		}

		for what, err := range map[string]error{"Update": r.Update(ctx, &CkRow{}), "Delete": r.Delete(ctx, &CkRow{})} {
			if err == nil || !strings.Contains(err.Error(), "zero primary key") {
				t.Fatalf("%s of a zero composite key: %v", what, err)
			}
		}
		nk := ckNoKey{A: 9, B: "nk"}
		must(t, db.Insert(ctx, &nk))
		if nk.Status != "" {
			t.Fatalf("model without a key: %+v", nk)
		}
		half := CkRow{A: 0, B: "x"} // one part zero is a valid key
		must(t, r.Insert(ctx, &half))
		must(t, r.Delete(ctx, &half))

		u := User{Name: "ck", Email: "ck@x.io"}
		must(t, db.Insert(ctx, &u))
		p := Post{UserID: u.ID, Title: "p"}
		must(t, db.Insert(ctx, &p))
		must(t, db.Insert(ctx, &PostTag{PostID: p.ID, Tag: "go"}))
		cp, err := orm.For[CkPost](db).FindByID(ctx, p.ID)
		must(t, err)
		must(t, orm.For[CkPost](db).Preload(ctx, &cp, "Tags"))
		tags, err := orm.For[CkTag](db).FindAll(ctx)
		must(t, err)
		must(t, orm.For[CkTag](db).PreloadAll(ctx, tags, "Post"))
		if len(cp.Tags) != 1 || len(tags) != 1 || tags[0].Post == nil || tags[0].Post.ID != p.ID {
			t.Fatalf("preloads: %+v, %+v", cp, tags)
		}

		role := Role{Name: "r"}
		must(t, db.Insert(ctx, &role))
		if err := db.Link(ctx, &CkM2M{A: 1, B: "x"}, "Roles", &role); err == nil || !strings.Contains(err.Error(), "no single primary key") {
			t.Fatalf("m2m with a composite owner: %v", err)
		}
	})
}
