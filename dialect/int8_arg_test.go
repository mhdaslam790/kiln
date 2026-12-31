package dialect

import (
	"testing"

	"github.com/mhdaslam790/kiln/q"
)

// SQL Server's driver sends an int8 as TINYINT, unsigned there: kiln widens
// it so -100 isn't stored as 156. Other databases get the value as given.
func TestInt8ArgOnSQLServer(t *testing.T) {
	for k, d := range all {
		st, err := d.Select(q.From("t").Where(q.Eq("a", int8(-100))))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := d.Raw("UPDATE t SET a = ?", []any{int8(-1)})
		if err != nil {
			t.Fatal(err)
		}
		want, wantRaw := any(int8(-100)), any(int8(-1))
		if k == KindMSSQL {
			want, wantRaw = int64(-100), int64(-1)
		}
		if st.Args[0] != want || raw.Args[0] != wantRaw {
			t.Errorf("%s: args %#v, %#v", k, st.Args[0], raw.Args[0])
		}
	}
}
