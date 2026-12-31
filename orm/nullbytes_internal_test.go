package orm

import (
	"testing"
	"time"
)

// nullBytes keeps NULL (nil) apart from empty, copies what it reads, and
// turns numbers, bools and times into text as database/sql does.
func TestNullBytes(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	buf := []byte("abc")
	for _, c := range []struct {
		in    any
		want  string
		valid bool
	}{
		{nil, "", false},
		{[]byte(nil), "", true}, // SQLite's empty blob
		{buf, "abc", true},
		{"s", "s", true},
		{int64(-7), "-7", true},
		{1.5, "1.5", true},
		{true, "true", true},
		{at, "2026-01-02T03:04:05Z", true},
	} {
		var n nullBytes
		if err := n.Scan(c.in); err != nil {
			t.Fatalf("%#v: %v", c.in, err)
		}
		if n.valid != c.valid || string(n.b) != c.want || (c.valid && n.b == nil) {
			t.Fatalf("%#v: got %#v valid=%v", c.in, n.b, n.valid)
		}
	}
	var n nullBytes
	_ = n.Scan(buf)
	buf[0] = 'X'
	if string(n.b) != "abc" {
		t.Fatal("nullBytes kept the driver's buffer")
	}
	if err := n.Scan(struct{}{}); err == nil || n.valid {
		t.Fatal("struct{}: no error")
	}
}
