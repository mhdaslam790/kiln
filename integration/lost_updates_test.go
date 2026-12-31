package integration

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

// LuDoc derives its slug from the title and keeps hits at 0 or more, in a
// BeforeUpdate hook.
type LuDoc struct {
	ID        int64
	Title     string
	Slug      string
	Body      string
	Hits      int
	Version   int `db:"version,lock"`
	UpdatedAt time.Time
}

func (LuDoc) TableName() string { return "lu_docs" }

func (d *LuDoc) BeforeUpdate(context.Context) error {
	d.Slug = strings.ToLower(strings.ReplaceAll(d.Title, " ", "-"))
	d.Hits = max(d.Hits, 0)
	return nil
}

// LuPlain is the same table without a lock or hooks.
type LuPlain struct {
	ID    int64
	Title string
	Body  string
}

func (LuPlain) TableName() string { return "lu_docs" }

func luDocs(t *testing.T, db *orm.DB) *orm.Repo[LuDoc] {
	t.Helper()
	ctx := context.Background()
	mig := migrate.Migration{Version: 20990118000001, Name: "lu",
		Up: func(s *schema.Schema) {
			s.CreateTable("lu_docs", func(t *schema.Table) {
				t.ID("id")
				t.String("title")
				t.String("slug")
				t.Text("body")
				t.Int("hits", schema.Default(0))
				t.Int("version", schema.Default(0))
				t.DateTime("updated_at")
			})
		},
		Down: func(s *schema.Schema) { s.DropTable("lu_docs") },
	}
	m := migrate.New(db, append(migrations(), mig))
	_, err := m.Up(ctx)
	must(t, err)
	t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
	return orm.For[LuDoc](db)
}

// UpdateChanged writes what a BeforeUpdate hook changes too. Before, the
// changed fields were taken before the hooks ran: the hook's slug stayed in
// the struct only, and the snapshot taken after the update hid it from the
// next UpdateChanged as well. When the hooks undo every change, nothing is
// written.
func TestUpdateChangedWithHooks(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		docs := luDocs(t, db)
		d := LuDoc{Title: "A B"}
		must(t, docs.Insert(ctx, &d))

		cs := orm.Track(&d)
		d.Title = "Hello World"
		must(t, docs.UpdateChanged(ctx, &d, cs))
		got, err := docs.FindByID(ctx, d.ID)
		must(t, err)
		if got.Slug != "hello-world" || got.Title != "Hello World" || cs.HasChanges() {
			t.Fatalf("hook's field: struct %+v, row %+v, still changed %v", d, got, cs.Changed())
		}

		d.Hits = -5 // the hook puts it back to 0: no change left
		must(t, docs.UpdateChanged(ctx, &d, cs))
		again, err := docs.FindByID(ctx, d.ID)
		must(t, err)
		if again.Version != got.Version || d.Version != got.Version || d.Hits != 0 {
			t.Fatalf("change undone by the hook: written anyway (version %d -> %d, struct %+v)", got.Version, again.Version, d)
		}
	})
}

// Update leaves the struct as it was when the row was not written. Before,
// a stale save (ErrStale) still moved the struct's updated_at to now, while
// the docs promise the struct is unchanged.
func TestStaleUpdateKeepsStruct(t *testing.T) {
	var tick atomic.Int64
	clock := func() time.Time {
		return time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC).Add(time.Duration(tick.Add(1)) * time.Second)
	}
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{orm.WithClock(clock)}
	}, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		docs := luDocs(t, db)
		d := LuDoc{Title: "plan"}
		must(t, docs.Insert(ctx, &d))
		alice, err := docs.FindByID(ctx, d.ID)
		must(t, err)
		bob, err := docs.FindByID(ctx, d.ID)
		must(t, err)
		alice.Body = "alice"
		must(t, docs.Update(ctx, &alice))

		bob.Body = "bob"
		before := bob
		if err := docs.Update(ctx, &bob); !errors.Is(err, orm.ErrStale) {
			t.Fatalf("stale update: %v", err)
		}
		if !bob.UpdatedAt.Equal(before.UpdatedAt) || bob.Version != before.Version {
			t.Fatalf("after ErrStale: updated_at %v -> %v, version %d -> %d", before.UpdatedAt, bob.UpdatedAt, before.Version, bob.Version)
		}
		if err := docs.Update(ctx, &bob, "Body"); !errors.Is(err, orm.ErrStale) || !bob.UpdatedAt.Equal(before.UpdatedAt) {
			t.Fatalf("stale partial update: %v, updated_at %v -> %v", err, before.UpdatedAt, bob.UpdatedAt)
		}
		cs := orm.Track(&bob)
		bob.Body = "bob again"
		if err := docs.UpdateChanged(ctx, &bob, cs); !errors.Is(err, orm.ErrStale) || !bob.UpdatedAt.Equal(before.UpdatedAt) {
			t.Fatalf("stale UpdateChanged: %v, updated_at %v -> %v", err, before.UpdatedAt, bob.UpdatedAt)
		}
		if ch := cs.Changed(); len(ch) != 1 || ch[0] != "Body" {
			t.Fatalf("after a failed UpdateChanged the changes are kept: %v", ch)
		}
	})
}

// Concurrent writers lose nothing: with a lock, every save that succeeds
// counts and the rest get ErrStale; without one, UpdateChanged writes only
// its own fields, so two writers of different fields both keep theirs.
func TestConcurrentUpdatesLoseNothing(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		docs := luDocs(t, db)
		d := LuDoc{Title: "count"}
		must(t, docs.Insert(ctx, &d))

		var wins atomic.Int64
		var wg sync.WaitGroup
		errs := make(chan error, 10)
		for g := 0; g < 10; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 10; i++ {
					x, err := docs.FindByID(ctx, d.ID)
					if err != nil {
						errs <- err
						return
					}
					x.Hits++
					switch err := docs.Update(ctx, &x); {
					case err == nil:
						wins.Add(1)
					case !errors.Is(err, orm.ErrStale):
						errs <- err
						return
					}
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
		got, err := docs.FindByID(ctx, d.ID)
		must(t, err)
		if int64(got.Hits) != wins.Load() || int64(got.Version) != int64(d.Version)+wins.Load() || wins.Load() == 0 {
			t.Fatalf("%d saves won, row has hits %d version %d (from %d)", wins.Load(), got.Hits, got.Version, d.Version)
		}

		plain := orm.For[LuPlain](db)
		x, err := plain.FindByID(ctx, d.ID)
		must(t, err)
		y := x
		cx, cy := orm.Track(&x), orm.Track(&y)
		x.Title, y.Body = "by x", "by y"
		must(t, plain.UpdateChanged(ctx, &x, cx))
		must(t, plain.UpdateChanged(ctx, &y, cy))
		z, err := plain.FindByID(ctx, d.ID)
		must(t, err)
		if z.Title != "by x" || z.Body != "by y" {
			t.Fatalf("UpdateChanged of different fields: %+v", z)
		}
	})
}
