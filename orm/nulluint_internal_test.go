package orm

import (
	"testing"
	"time"
)

// nullUint takes every form drivers give an unsigned column, keeps
// negatives apart to report them, and refuses what isn't a whole number.
func TestNullUint(t *testing.T) {
	for _, c := range []struct {
		in       any
		u        uint64
		neg      int64
		mustFail bool
	}{
		{in: nil},
		{in: int64(7), u: 7},
		{in: int64(-3), neg: -3},
		{in: uint64(1<<64 - 1), u: 1<<64 - 1},
		{in: float64(9), u: 9},
		{in: float64(-2), neg: -2},
		{in: 1.5, mustFail: true},
		{in: float64(1 << 64), mustFail: true},
		{in: []byte("18446744073709551615"), u: 1<<64 - 1},
		{in: "-5", neg: -5},
		{in: "12", u: 12},
		{in: "x", mustFail: true},
		{in: "-", mustFail: true},
		{in: time.Time{}, mustFail: true},
	} {
		n := nullUint{u: 99, neg: 99}
		err := n.Scan(c.in)
		if (err != nil) != c.mustFail {
			t.Fatalf("%#v: err %v", c.in, err)
		}
		if !c.mustFail && (n.u != c.u || n.neg != c.neg) {
			t.Fatalf("%#v: got u=%d neg=%d", c.in, n.u, n.neg)
		}
	}
}
