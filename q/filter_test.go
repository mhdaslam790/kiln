package q

import (
	"database/sql/driver"
	"reflect"
	"testing"
)

type valuerSlice []int

func (v valuerSlice) Value() (driver.Value, error) { return "{1,2}", nil }

// A single slice passed to In or NotIn is spread into its values; other
// values, []byte and slice types that are driver.Valuers among them, are not.
func TestInSpreadsASlice(t *testing.T) {
	blob := []byte("ab")
	arr := valuerSlice{1, 2}
	cases := []struct {
		name string
		got  Filter
		want []any
	}{
		{"[]int64", In("id", []int64{1, 2}), []any{int64(1), int64(2)}},
		{"[]string NotIn", NotIn("s", []string{"a"}), []any{"a"}},
		{"[]any", In("id", []any{1, nil}), []any{1, nil}},
		{"empty", In("id", []int{}), []any{}},
		{"nil slice", In("id", []int(nil)), []any{}},
		{"spread already", In("id", 1, 2), []any{1, 2}},
		{"one value", In("id", 1), []any{1}},
		{"two slices", In("id", []int{1}, []int{2}), []any{[]int{1}, []int{2}}},
		{"[]byte", In("b", blob), []any{blob}},
		{"Valuer", In("tags", arr), []any{arr}},
		{"none", In("id"), nil},
	}
	for _, c := range cases {
		got := c.got.(Cond).Values
		if len(got) != len(c.want) || (len(got) > 0 && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("%s: %#v, want %#v", c.name, got, c.want)
		}
	}
	// InOf and Col never spread: their values are already one per element.
	if got := InOf("b", [][]byte{blob}).(Cond).Values; len(got) != 1 {
		t.Errorf("InOf: %#v", got)
	}
	if got := Col[[]int]("x").NotIn([]int{1, 2}).(Cond).Values; len(got) != 1 {
		t.Errorf("Col.NotIn: %#v", got)
	}
}
