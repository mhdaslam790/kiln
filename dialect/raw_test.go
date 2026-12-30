package dialect

import (
	"strings"
	"testing"
)

// A '?' inside a string, a quoted name or a comment is text, by each
// database's rules; every other '?' takes the next argument.
func TestRawPlaceholders(t *testing.T) {
	type kinds map[Kind]string // the result; "" means as for SQLite with ? kept
	cases := []struct {
		in   string
		args int
		want kinds
	}{
		{"a = ? -- why?\nAND b = ?", 2, kinds{KindPostgres: "a = $1 -- why?\nAND b = $2", KindMSSQL: "a = @p1 -- why?\nAND b = @p2"}},
		{"a = ? -- why?", 1, kinds{KindPostgres: "a = $1 -- why?"}},
		{"a = ? /* ? */ AND b = ?", 2, kinds{KindPostgres: "a = $1 /* ? */ AND b = $2"}},
		{"a = ? /* ? ", 1, kinds{KindPostgres: "a = $1 /* ? "}},
		{"'it''s ?' = ?", 1, kinds{KindPostgres: "'it''s ?' = $1"}},
		{`"a?" = ? AND ` + "`b?`" + ` = ?`, 2, kinds{KindPostgres: `"a?" = $1 AND ` + "`b?`" + ` = $2`}},
		{"'open ?", 0, kinds{KindPostgres: "'open ?"}},
		{"j ?? 'k' AND a = ?", 1, kinds{KindPostgres: "j ? 'k' AND a = $1", KindMySQL: "j ? 'k' AND a = ?"}},
		// MySQL: a backslash escapes in strings; "--" needs a space; # comments.
		{`'O\'Brien ?' = ?`, 1, kinds{KindMySQL: `'O\'Brien ?' = ?`}},
		{"a = 5--?", 1, kinds{KindMySQL: "a = 5--?"}},
		{"a = ? -- ?\nAND b = ? # ?", 2, kinds{KindMySQL: "a = ? -- ?\nAND b = ? # ?"}},
		{"a = ? --\tx?", 1, kinds{KindMySQL: "a = ? --\tx?"}},
		// PostgreSQL: E'' strings escape; $$ and $tag$ bodies; $ inside a name.
		{`E'it\'s ?' = ?`, 1, kinds{KindPostgres: `E'it\'s ?' = $1`}},
		{`e'\\' = ?`, 1, kinds{KindPostgres: `e'\\' = $1`}},
		{`ae'x' = ? AND b = '\' AND c = ?`, 2, kinds{KindPostgres: `ae'x' = $1 AND b = '\' AND c = $2`}},
		{"$$ a ? $$ = ?", 1, kinds{KindPostgres: "$$ a ? $$ = $1"}},
		{"$fn$ a ? $$ ? $fn$ = ?", 1, kinds{KindPostgres: "$fn$ a ? $$ ? $fn$ = $1"}},
		{"$_x9$ ? $_x9$ = ?", 1, kinds{KindPostgres: "$_x9$ ? $_x9$ = $1"}},
		{"$fn$ open ?", 0, kinds{KindPostgres: "$fn$ open ?"}},
		{"a$b = ? AND $ x = ?", 2, kinds{KindPostgres: "a$b = $1 AND $ x = $2"}},
		{"a$1 = ?", 1, kinds{KindPostgres: "a$1 = $1"}},
		// SQL Server: [names], with ]] inside.
		{"[a?]]b] = ? AND [c?", 1, kinds{KindMSSQL: "[a?]]b] = @p1 AND [c?"}},
		// Elsewhere, [ and $ are ordinary.
		{"a[?] = 1", 1, kinds{KindPostgres: "a[$1] = 1", KindMySQL: "a[?] = 1"}},
		{"$$ ? $$", 1, kinds{KindMySQL: "$$ ? $$", KindMSSQL: "$$ @p1 $$"}},
	}
	for _, c := range cases {
		args := make([]any, c.args)
		for k, want := range c.want {
			st, err := all[k].Raw(c.in, args)
			if err != nil || st.SQL != want {
				t.Errorf("%s %q:\n got: %q %v\nwant: %q", k, c.in, st.SQL, err, want)
			}
		}
	}
}

// On PostgreSQL a native $1 is refused: kiln numbers the arguments over
// the whole statement, so it would name the wrong one. In a string, a
// comment or a $$ body it is text; Rebind leaves it alone.
func TestRawRefusesDollarPlaceholders(t *testing.T) {
	pg := all[KindPostgres]
	for _, s := range []string{"a = $1", "a = $1 AND b = ?", "($2)"} {
		if _, err := pg.Raw(s, []any{1}); err == nil || !strings.Contains(err.Error(), "write ? placeholders") {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"'$1' = ?", "-- $1\na = ?", "$$ $1 $$ = ?"} {
		if _, err := pg.Raw(s, []any{1}); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	if got := pg.Rebind("a = $1 AND b = ?"); got != "a = $1 AND b = $1" {
		t.Errorf("Rebind: %q", got)
	}
	if _, err := all[KindMySQL].Raw("a = $1", nil); err != nil {
		t.Errorf("mysql $1: %v", err)
	}
}
