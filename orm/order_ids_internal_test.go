package orm

import (
	"fmt"
	"testing"
)

// RETURNING may give ids in any order: integer ids are put back in row
// (ascending) order; other ids are left alone.
func TestOrderIDs(t *testing.T) {
	for _, c := range []struct{ in, want []any }{
		{[]any{int64(3), int64(1), int64(2)}, []any{int64(1), int64(2), int64(3)}},
		{[]any{int64(1), int64(5), int64(9)}, []any{int64(1), int64(5), int64(9)}}, // gaps kept
		{[]any{"b", "a"}, []any{"b", "a"}},
		{[]any{int64(2), "x", int64(1)}, []any{int64(2), "x", int64(1)}},
		{[]any{}, []any{}},
	} {
		got := append([]any(nil), c.in...)
		orderIDs(got)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("orderIDs(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}
