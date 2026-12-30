package dialect

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/q"
)

type nullArr []int

func (a nullArr) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	return "{1}", nil
}

type badValuer struct{}

func (badValuer) Value() (driver.Value, error) { return nil, errors.New("bad") }

type plainStruct struct{ A int }

type mapValuer map[string]int

func (mapValuer) Value() (driver.Value, error) { return nil, nil }

func TestIsNull(t *testing.T) {
	var np *string
	var nt *time.Time
	s := "x"
	cases := []struct {
		name string
		v    any
		want bool
	}{
		{"nil", nil, true},
		{"nil *string", np, true},
		{"nil *time.Time", nt, true},
		{"*string", &s, false},
		{"NullString{}", sql.NullString{}, true},
		{"NullString valid", sql.NullString{String: "x", Valid: true}, false},
		{"Null[int]{}", sql.Null[int]{}, true},
		{"NullTime{}", sql.NullTime{}, true},
		{"nil array", nullArr(nil), true},
		{"array", nullArr{1}, false},
		{"nil map Valuer", mapValuer(nil), true},
		{"map Valuer", mapValuer{"a": 1}, false},
		{"Valuer error", badValuer{}, false},
		{"plain struct", plainStruct{}, false},
		{"nil []int", []int(nil), false},
		{"string", "", false},
		{"int", 0, false},
		{"uint8", uint8(0), false},
		{"nil []byte", []byte(nil), false},
		{"time", time.Time{}, false},
		{"F", q.F("a"), false},
	}
	for _, c := range cases {
		if got := isNull(c.v); got != c.want {
			t.Errorf("%s: isNull = %v, want %v", c.name, got, c.want)
		}
	}
}

// A value that is sent as NULL means IS NULL / IS NOT NULL in Eq, Ne, In
// and NotIn, not only an untyped nil: with =, NULL matches no row.
func TestTypedNullComparisons(t *testing.T) {
	var np *string
	cases := []struct {
		f   q.Filter
		sql string
	}{
		{q.Eq("a", np), "SELECT * FROM `t` WHERE `a` IS NULL"},
		{q.Ne("a", sql.NullInt64{}), "SELECT * FROM `t` WHERE `a` IS NOT NULL"},
		{q.Col[*string]("a").Eq(nil), "SELECT * FROM `t` WHERE `a` IS NULL"},
		{q.Col[*string]("a").Ne(nil), "SELECT * FROM `t` WHERE `a` IS NOT NULL"},
		{q.In("a", "x", np), "SELECT * FROM `t` WHERE (`a` IN (?) OR `a` IS NULL)"},
		{q.NotIn("a", []*string{np}), "SELECT * FROM `t` WHERE `a` IS NOT NULL"},
		{q.JSON("j", "k").Eq(np), "SELECT * FROM `t` WHERE json_extract(`j`, ?) IS NULL"},
		// Other comparisons with NULL are left to SQL: they match nothing.
		{q.Lt("a", np), "SELECT * FROM `t` WHERE `a` < ?"},
	}
	for _, c := range cases {
		got, _ := selectAll(t, q.From("t").Where(c.f))
		if got[KindSQLite] != c.sql {
			t.Errorf("%#v\n got: %s\nwant: %s", c.f, got[KindSQLite], c.sql)
		}
	}
}
