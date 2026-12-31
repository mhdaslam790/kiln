package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/orm"
)

// base is unexported, as shared bases often are; its fields are promoted.
type base struct {
	ID        int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

type embLower struct {
	base
	Name  string
	Email string
}

func (embLower) TableName() string { return "users" }

type Named struct {
	ID   int64
	Name string
}

// embShadow's own Name hides Named.Name, as in Go.
type embShadow struct {
	Named
	Name      string
	Email     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (embShadow) TableName() string { return "users" }

// embShadowFirst declares the outer field before the embedded struct.
type embShadowFirst struct {
	Name      string
	Email     string
	CreatedAt time.Time
	UpdatedAt time.Time
	Named
}

func (embShadowFirst) TableName() string { return "users" }

type embPtr struct {
	*Named
	Email string
}

func (embPtr) TableName() string { return "users" }

type embSkip struct {
	ID        int64
	Name      string
	Email     string
	CreatedAt time.Time
	UpdatedAt time.Time
	secret    string
	Temp      string `db:"-"`
}

func (embSkip) TableName() string { return "users" }

// Embedded structs: an unexported one is flattened (before, its fields were
// dropped, so an insert missed created_at); an outer field hides an
// embedded one of the same name (before, orm.For panicked: "both map to
// column"); a pointer embed is refused with an error (before, its fields
// were silently ignored); unexported and db:"-" fields are left out.
func TestEmbeddedStructs(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()

		l := embLower{Name: "lo", Email: "lo@x.io"}
		must(t, orm.For[embLower](db).Insert(ctx, &l))
		got, err := orm.For[embLower](db).FindByID(ctx, l.ID)
		must(t, err)
		if l.ID == 0 || got.Name != "lo" || got.CreatedAt != l.CreatedAt || l.CreatedAt.IsZero() {
			t.Fatalf("unexported embed: wrote %+v, read %+v", l, got)
		}

		s := embShadow{Named: Named{Name: "inner"}, Name: "outer", Email: "sh@x.io"}
		must(t, orm.For[embShadow](db).Insert(ctx, &s))
		gs, err := orm.For[embShadow](db).FindByID(ctx, s.ID)
		must(t, err)
		if gs.Name != "outer" || gs.Named.Name != "" || gs.ID != s.ID {
			t.Fatalf("shadowed field: read %+v", gs)
		}
		f := embShadowFirst{Named: Named{Name: "inner"}, Name: "outer2", Email: "sf@x.io"}
		must(t, orm.For[embShadowFirst](db).Insert(ctx, &f))
		gf, err := orm.For[embShadowFirst](db).FindByID(ctx, f.ID)
		must(t, err)
		if gf.Name != "outer2" || gf.Named.Name != "" {
			t.Fatalf("shadowed field, outer first: read %+v", gf)
		}

		err = db.Insert(ctx, &embPtr{Named: &Named{Name: "p"}, Email: "p@x.io"})
		if err == nil || !strings.Contains(err.Error(), "embedded *Named is not supported") {
			t.Fatalf("pointer embed: %v", err)
		}

		k := embSkip{Name: "sk", Email: "sk@x.io", secret: "s", Temp: "t"}
		must(t, orm.For[embSkip](db).Insert(ctx, &k))
		gk, err := orm.For[embSkip](db).FindByID(ctx, k.ID)
		must(t, err)
		if gk.Name != "sk" || gk.secret != "" || gk.Temp != "" {
			t.Fatalf("skipped fields: read %+v", gk)
		}
	})
}
