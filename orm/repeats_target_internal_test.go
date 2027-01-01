package orm

import (
	"reflect"
	"testing"

	"github.com/mhdaslam790/kiln/internal/meta"
)

type rtRow struct {
	K string `db:"k,primary"`
	A int
	B string
}

func TestRepeatsTarget(t *testing.T) {
	m := meta.MustOf(reflect.TypeOf(rtRow{}))
	rows := func(rs ...rtRow) []reflect.Value {
		out := make([]reflect.Value, len(rs))
		for i := range rs {
			out[i] = reflect.ValueOf(&rs[i]).Elem()
		}
		return out
	}
	for _, c := range []struct {
		name string
		rows []reflect.Value
		cols []string
		want bool
	}{
		{"distinct", rows(rtRow{K: "a"}, rtRow{K: "b"}), []string{"k"}, false},
		{"repeated", rows(rtRow{K: "a"}, rtRow{K: "b"}, rtRow{K: "a"}), []string{"k"}, true},
		{"pair distinct", rows(rtRow{A: 1, B: "x"}, rtRow{A: 1, B: "y"}), []string{"a", "b"}, false},
		{"pair repeated", rows(rtRow{A: 1, B: "x"}, rtRow{A: 1, B: "x"}), []string{"a", "b"}, true},
		{"no field", rows(rtRow{K: "a"}, rtRow{K: "a"}), []string{"nope"}, false},
	} {
		if got := repeatsTarget(m, c.rows, c.cols); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
