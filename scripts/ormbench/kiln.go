//go:build ignore

package bench

import (
	"testing"

	"github.com/efectn/go-orm-benchmarks/helper"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

type Kiln struct {
	helper.ORMInterface
	db     *orm.DB
	models *orm.Repo[Model]
}

func CreateKiln() helper.ORMInterface {
	return &Kiln{}
}

func (kiln *Kiln) Name() string {
	return "kiln"
}

func (kiln *Kiln) Init() error {
	var err error
	kiln.db, err = orm.Connect(ctx, "pgx", helper.OrmSource, dialect.Postgres())
	if err != nil {
		return err
	}
	kiln.models = orm.For[Model](kiln.db)

	return nil
}

func (kiln *Kiln) Close() error {
	return kiln.db.Close()
}

func (kiln *Kiln) Insert(b *testing.B) {
	m := NewModel()

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		m.Id = 0
		err := kiln.models.Insert(ctx, m)
		if err != nil {
			helper.SetError(b, kiln.Name(), "Insert", err.Error())
		}
	}
}

func (kiln *Kiln) InsertMulti(b *testing.B) {
	ms := make([]Model, 0, 100)
	for i := 0; i < 100; i++ {
		ms = append(ms, NewModelAlt())
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		for j := range ms {
			ms[j].Id = 0
		}
		err := kiln.models.InsertAll(ctx, ms)
		if err != nil {
			helper.SetError(b, kiln.Name(), "InsertMulti", err.Error())
		}
	}
}

func (kiln *Kiln) Update(b *testing.B) {
	m := NewModel()
	m.Id = 0
	err := kiln.models.Insert(ctx, m)
	if err != nil {
		helper.SetError(b, kiln.Name(), "Update", err.Error())
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		err := kiln.models.Update(ctx, m)
		if err != nil {
			helper.SetError(b, kiln.Name(), "Update", err.Error())
		}
	}
}

func (kiln *Kiln) Read(b *testing.B) {
	m := NewModel()
	m.Id = 0
	err := kiln.models.Insert(ctx, m)
	if err != nil {
		helper.SetError(b, kiln.Name(), "Read", err.Error())
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, err := kiln.models.FindByID(ctx, m.Id)
		if err != nil {
			helper.SetError(b, kiln.Name(), "Read", err.Error())
		}
	}
}

func (kiln *Kiln) ReadSlice(b *testing.B) {
	m := NewModel()
	for i := 0; i < 100; i++ {
		m.Id = 0
		err := kiln.models.Insert(ctx, m)
		if err != nil {
			helper.SetError(b, kiln.Name(), "ReadSlice", err.Error())
		}
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, err := kiln.models.FindAll(ctx, q.Gt("id", 0), q.Limit(100))
		if err != nil {
			helper.SetError(b, kiln.Name(), "ReadSlice", err.Error())
		}
	}
}
