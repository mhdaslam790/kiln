package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

type NumRow struct {
	ID   int64
	Big  uint64
	U32  uint32
	I8   int8
	Dec  float64
	DecS string
	DecI int64
	F32  float32
}

func (NumRow) TableName() string { return "nums_t" }

// Numbers read back exactly, and a value a field can't hold is an error,
// not a wrapped or cut value. Before, a MySQL BIGINT UNSIGNED above the
// int64 range could be written from a uint64 but not read back ("value
// out of range"): unsigned fields were read through an int64.
func TestNumberRanges(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		mig := migrate.Migration{Version: 20990115000001, Name: "nums",
			Up: func(s *schema.Schema) {
				s.CreateTable("nums_t", func(t *schema.Table) {
					t.ID("id")
					t.BigInt("big", schema.Unsigned())
					t.BigInt("u32")
					t.SmallInt("i8")
					t.Decimal("dec", schema.Precision(20), schema.Scale(4))
					t.Decimal("dec_s", schema.Precision(20), schema.Scale(4))
					t.Decimal("dec_i", schema.Precision(20), schema.Scale(0))
					t.Float("f32")
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("nums_t") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		nums := orm.For[NumRow](db)

		r := NumRow{Big: 1<<63 - 1, U32: 4_000_000_000, I8: -100, Dec: 12.3456, DecS: "98765.4321", DecI: 1_234_567_890_123, F32: 1.5}
		must(t, nums.Insert(ctx, &r))
		got, err := nums.FindByID(ctx, r.ID)
		must(t, err)
		if got != r {
			t.Fatalf("read back %+v, want %+v", got, r)
		}
		for _, c := range []struct{ col, want string }{{"dec", "12.3456"}, {"dec_s", "98765.4321"}} {
			var s string
			must(t, db.Query(ctx, &s, "SELECT "+db.Dialect().QuoteName(c.col)+" FROM nums_t"))
			if strings.TrimRight(s, "0") != c.want {
				t.Fatalf("%s as a string: %q", c.col, s)
			}
		}
		if s, err := orm.Sum(ctx, nums, q.Col[uint32]("u32")); err != nil || s != 4_000_000_000 {
			t.Fatalf("Sum u32: %d, %v", s, err)
		}

		// Values the field can't hold.
		for _, c := range []struct{ set, want string }{
			{"i8 = 300", "overflows int8"},
			{"u32 = 5000000000", "overflows uint32"},
			{"u32 = -1", "overflows uint32"},
		} {
			_, err := db.Exec(ctx, "UPDATE nums_t SET i8 = 1, u32 = 1")
			must(t, err)
			_, err = db.Exec(ctx, "UPDATE nums_t SET "+c.set)
			must(t, err)
			if _, err := nums.FindByID(ctx, r.ID); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%s: %v, want %q", c.set, err, c.want)
			}
		}

		if db.Dialect().Kind() != dialect.KindMySQL {
			return // only MySQL has unsigned 64-bit integers
		}
		_, err = db.Exec(ctx, "UPDATE nums_t SET i8 = 1, u32 = 1")
		must(t, err)
		for _, v := range []uint64{1 << 63, 1<<64 - 1} {
			_, err = nums.UpdateAny(ctx, q.Eq("id", r.ID), q.Set("big", v))
			must(t, err)
			got, err = nums.FindByID(ctx, r.ID)
			must(t, err)
			var scalar uint64
			must(t, db.Query(ctx, &scalar, "SELECT big FROM nums_t"))
			if got.Big != v || scalar != v {
				t.Fatalf("uint64 %d read back %d / %d", v, got.Big, scalar)
			}
		}
	})
}
