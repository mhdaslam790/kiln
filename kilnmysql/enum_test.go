package kilnmysql

import (
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/schema"
)

func TestEnumType(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"happy", "sad"}, "ENUM('happy','sad')"},
		{[]string{"it's ok"}, "ENUM('it''s ok')"},
		{[]string{"a,b", ""}, "ENUM('a,b','')"},
	} {
		if got := enumType(c.in); got != c.want {
			t.Errorf("enumType(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestEnumDDL(t *testing.T) {
	s := &schema.Schema{}
	s.CreateTable("people", func(t *schema.Table) {
		t.ID("id")
		t.String("mood", schema.Required(), Enum("happy", "sad"))
	})
	stmts, err := dialect.MySQL().DDL(s.Ops[0])
	if err != nil {
		t.Fatal(err)
	}
	want := "`mood` ENUM('happy','sad') NOT NULL"
	if len(stmts) == 0 || !strings.Contains(stmts[0].SQL, want) {
		t.Fatalf("DDL = %v, want it to contain %s", stmts, want)
	}
}

func TestEnumPanics(t *testing.T) {
	for _, vals := range [][]string{nil, {`back\slash`}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Enum(%q) did not panic", vals)
				}
			}()
			Enum(vals...)
		}()
	}
}
