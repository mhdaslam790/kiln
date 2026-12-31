package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

type jInner struct {
	A int    `json:"a"`
	B string `json:"b"`
}

type JRow struct {
	ID  int64
	M   map[string]any `db:"m,json"`
	S   jInner         `db:"s,json"`
	P   *jInner        `db:"p,json"`
	L   []int          `db:"l,json"`
	T   map[string]any `db:"t,json"` // in a text column, to hold anything
	Bin []byte
	Txt []byte
	Raw json.RawMessage `db:"raw"`
}

func (JRow) TableName() string { return "json_t" }

func jsonTable(t *testing.T, db *orm.DB) *orm.Repo[JRow] {
	t.Helper()
	ctx := context.Background()
	mig := migrate.Migration{Version: 20990116000001, Name: "json",
		Up: func(s *schema.Schema) {
			s.CreateTable("json_t", func(t *schema.Table) {
				t.ID("id")
				t.JSON("m")
				t.JSON("s")
				t.JSON("p")
				t.JSON("l")
				t.Text("t")
				t.Bytes("bin")
				t.Text("txt")
				t.Text("raw")
			})
		},
		Down: func(s *schema.Schema) { s.DropTable("json_t") },
	}
	m := migrate.New(db, append(migrations(), mig))
	_, err := m.Up(ctx)
	must(t, err)
	t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
	return orm.For[JRow](db)
}

// Bytes and JSON read back as written, the same on every database: NULL is
// nil, empty is empty. Before, SQLite read an empty []byte back as nil
// (database/sql copies the driver's empty blob into a nil slice), unlike
// the others, and a JSON value of only spaces was an error while "" read
// as empty.
func TestBytesAndJSONRoundTrip(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		js := jsonTable(t, db)

		zero := JRow{}
		must(t, js.Insert(ctx, &zero))
		z, err := js.FindByID(ctx, zero.ID)
		must(t, err)
		if z.M != nil || z.P != nil || z.L != nil || z.T != nil || z.Bin != nil || z.Txt != nil || z.Raw != nil || z.S != (jInner{}) {
			t.Fatalf("zero record read back %+v", z)
		}

		empty := JRow{M: map[string]any{}, L: []int{}, Bin: []byte{}, Txt: []byte{}, Raw: json.RawMessage{}}
		must(t, js.Insert(ctx, &empty))
		e, err := js.FindByID(ctx, empty.ID)
		must(t, err)
		if e.M == nil || e.L == nil || e.Bin == nil || e.Txt == nil || e.Raw == nil ||
			len(e.M) != 0 || len(e.L) != 0 || len(e.Bin) != 0 || len(e.Txt) != 0 || len(e.Raw) != 0 {
			t.Fatalf("empty values read back %+v (nil: bin %v txt %v raw %v)", e, e.Bin == nil, e.Txt == nil, e.Raw == nil)
		}
		var eb []byte
		must(t, db.Query(ctx, &eb, "SELECT bin FROM json_t WHERE id = ?", empty.ID))
		var nb []byte = []byte("x")
		must(t, db.Query(ctx, &nb, "SELECT bin FROM json_t WHERE id = ?", zero.ID))
		if eb == nil || len(eb) != 0 || nb != nil {
			t.Fatalf("scalar bytes: empty %#v, NULL %#v", eb, nb)
		}

		full := JRow{M: map[string]any{"k": 1.5}, S: jInner{1, "x"}, P: &jInner{2, "y"}, L: []int{1, 2},
			T: map[string]any{"q": "w"}, Bin: []byte{0, 1, 255}, Txt: []byte("héllo"), Raw: json.RawMessage(`{"r":1}`)}
		must(t, js.Insert(ctx, &full))
		f, err := js.FindByID(ctx, full.ID)
		must(t, err)
		// SQL Server stores a []byte in a text column as UTF-16 (the driver
		// sends bytes as VARBINARY): text goes in a string there.
		txtOK := string(f.Txt) == "héllo" || db.Dialect().Kind() == dialect.KindMSSQL
		if f.M["k"] != 1.5 || f.S != full.S || *f.P != *full.P || len(f.L) != 2 || f.T["q"] != "w" ||
			!bytes.Equal(f.Bin, full.Bin) || !txtOK || string(f.Raw) != `{"r":1}` {
			t.Fatalf("full record read back %+v", f)
		}
		var s string
		must(t, db.Query(ctx, &s, "SELECT bin FROM json_t WHERE id = ?", full.ID))
		if s != "\x00\x01\xff" {
			t.Fatalf("bytes into a string: %q", s)
		}

		// What a text column may hold: nothing, null and spaces are an empty
		// value; anything else must be JSON of the field's shape.
		for _, c := range []struct {
			val, err string
			empty    bool
		}{
			{val: "", empty: true}, {val: "null", empty: true}, {val: "  ", empty: true}, {val: " null\n", empty: true},
			{val: "{}"}, {val: "{x", err: "invalid character"}, {val: "[1]", err: "cannot unmarshal array"},
		} {
			_, err := db.Exec(ctx, "UPDATE json_t SET t = ? WHERE id = ?", c.val, full.ID)
			must(t, err)
			g, err := js.FindByID(ctx, full.ID)
			switch {
			case c.err != "":
				if err == nil || !strings.Contains(err.Error(), "column t: ") || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("t = %q: %v, want %q", c.val, err, c.err)
				}
			case err != nil:
				t.Fatalf("t = %q: %v", c.val, err)
			case (g.T == nil) != c.empty:
				t.Fatalf("t = %q: %#v", c.val, g.T)
			}
		}
	})
}
