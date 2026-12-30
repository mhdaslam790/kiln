package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

type nsStr string
type nsBytes []byte

// nsStrict is a Scanner that refuses NULL: kiln leaves that to it.
type nsStrict struct{ s string }

var errNullRefused = errors.New("NULL refused")

func (n *nsStrict) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		return errNullRefused
	case string:
		n.s = x
	case []byte:
		n.s = string(x)
	}
	return nil
}

type NullRow struct {
	ID    int64
	S     string
	I     int
	U     uint
	F     float64
	B     bool
	T     time.Time
	Raw   []byte
	Named nsBytes
	MS    nsStr
	J     map[string]any `db:"j,json"`
	RM    json.RawMessage
	NS    sql.NullString
	P     *string
}

func (NullRow) TableName() string { return "nulls_t" }

// NULL into a non-pointer gives the zero value everywhere: in a struct
// field (as before) and now also in a scalar (db.Query into a string, an
// int, a []string...), where database/sql refused it ("converting NULL to
// string is unsupported"); a time.Time scalar already gave zero. The same
// on every database. A pointer tells NULL apart.
func TestNullIntoNonPointer(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		mig := migrate.Migration{Version: 20990113000001, Name: "nulls",
			Up: func(s *schema.Schema) {
				s.CreateTable("nulls_t", func(t *schema.Table) {
					t.ID("id")
					t.String("s")
					t.Int("i")
					t.Int("u")
					t.Float("f")
					t.Bool("b")
					t.DateTime("t")
					t.Bytes("raw")
					t.Bytes("named")
					t.String("ms")
					t.Text("j")
					t.Text("rm")
					t.String("ns")
					t.String("p")
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("nulls_t") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		_, err = db.Exec(ctx, "INSERT INTO nulls_t (s) VALUES (NULL)")
		must(t, err)

		r, err := orm.For[NullRow](db).Find(ctx)
		must(t, err)
		if r.S != "" || r.I != 0 || r.U != 0 || r.F != 0 || r.B || !r.T.IsZero() || r.Raw != nil ||
			r.Named != nil || r.MS != "" || r.J != nil || r.RM != nil || r.NS.Valid || r.P != nil {
			t.Fatalf("struct: %+v", r)
		}

		scalar := func(col string, dst any) {
			t.Helper()
			if err := db.Query(ctx, dst, "SELECT "+col+" FROM nulls_t"); err != nil {
				t.Fatalf("%s into %T: %v", col, dst, err)
			}
		}
		s, i, u, f, b, ms, nb := "x", 1, uint(1), 1.5, true, nsStr("x"), nsBytes("x")
		tm := time.Now()
		scalar("s", &s)
		scalar("i", &i)
		scalar("u", &u)
		scalar("f", &f)
		scalar("b", &b)
		scalar("ms", &ms)
		scalar("named", &nb)
		scalar("t", &tm)
		if s != "" || i != 0 || u != 0 || f != 0 || b || ms != "" || nb != nil || !tm.IsZero() {
			t.Fatalf("scalars: %q %d %d %v %v %q %v %v", s, i, u, f, b, ms, nb, tm)
		}
		ss := []string{"old"}
		scalar("s", &ss)
		if len(ss) != 1 || ss[0] != "" {
			t.Fatalf("[]string: %q", ss)
		}
		var ps []*string
		scalar("s", &ps)
		if len(ps) != 1 || ps[0] != nil {
			t.Fatalf("[]*string: %v", ps)
		}
		var max int64 = 9
		scalar("MAX(id) * 0 + MAX(i)", &max)
		if max != 0 {
			t.Fatalf("MAX of NULLs: %d", max)
		}

		// Errors that aren't a NULL stay errors.
		var n int
		if err := db.Query(ctx, &n, "SELECT 'abc' FROM nulls_t"); err == nil {
			t.Fatal("'abc' into an int: no error")
		}
		var raw json.RawMessage
		if err := db.Query(ctx, &raw, "SELECT 'ab' FROM nulls_t"); err != nil || string(raw) != "ab" {
			t.Fatalf("json.RawMessage scalar: %q, %v", raw, err)
		}
		if err := db.Query(ctx, &raw, "SELECT s, i FROM nulls_t"); err == nil {
			t.Fatal("two columns into a json.RawMessage: no error")
		}
		var ns []int
		if err := db.Query(ctx, &ns, "SELECT 'abc' FROM nulls_t"); err == nil {
			t.Fatal("'abc' into a []int: no error")
		}
		var pn *int
		if err := db.Query(ctx, &pn, "SELECT 'abc' FROM nulls_t"); err == nil {
			t.Fatal("'abc' into a *int: no error")
		}
		var strict nsStrict
		if err := db.Query(ctx, &strict, "SELECT s FROM nulls_t"); !errors.Is(err, errNullRefused) {
			t.Fatalf("Scanner refusing NULL: %v", err)
		}
	})
}
