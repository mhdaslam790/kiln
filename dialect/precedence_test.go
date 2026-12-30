package dialect

import (
	"testing"

	"github.com/mhdaslam790/kiln/q"
)

// A raw Expr inside And or Or gets its own parentheses, so an OR in it
// can't swallow the filters beside it. Alone, it is written as is.
func TestExprKeepsItsOr(t *testing.T) {
	cases := []struct {
		qq  q.Query
		sql string
	}{
		{q.From("t").Where(q.Expr("a = 1 OR b = 2"), q.Eq("c", 3)),
			"SELECT * FROM `t` WHERE ((a = 1 OR b = 2) AND `c` = ?)"},
		{q.From("t").Where(q.Or(q.Expr("a = 1"), q.Expr("b = 2 AND c = 3"))),
			"SELECT * FROM `t` WHERE ((a = 1) OR (b = 2 AND c = 3))"},
		{q.From("t").Group("g").Having(q.Expr("COUNT(*) > 1 OR SUM(x) > 2"), q.Gt("g", 0)),
			"SELECT * FROM `t` GROUP BY `g` HAVING ((COUNT(*) > 1 OR SUM(x) > 2) AND `g` > ?)"},
		{q.From("t").Where(q.Expr("a = 1 OR b = 2")),
			"SELECT * FROM `t` WHERE a = 1 OR b = 2"},
		{q.From("t").Where(q.Not(q.Expr("a = 1 OR b = 2"))),
			"SELECT * FROM `t` WHERE NOT (a = 1 OR b = 2)"},
		// kiln's own filters were already grouped.
		{q.From("t").Where(q.Or(q.And(q.Eq("a", 1), q.Eq("b", 2)), q.Eq("c", 3))),
			"SELECT * FROM `t` WHERE ((`a` = ? AND `b` = ?) OR `c` = ?)"},
		{q.From("t").Where(q.Or(q.Eq("a", 1), q.Eq("b", 2)), q.Eq("c", 3)),
			"SELECT * FROM `t` WHERE ((`a` = ? OR `b` = ?) AND `c` = ?)"},
		{q.From("t").Where(q.Eq("a", 1)).OrWhere(q.Eq("b", 2), q.Eq("c", 3)),
			"SELECT * FROM `t` WHERE (`a` = ? OR (`b` = ? AND `c` = ?))"},
	}
	for _, c := range cases {
		got, _ := selectAll(t, c.qq)
		if got[KindSQLite] != c.sql {
			t.Errorf("\n got: %s\nwant: %s", got[KindSQLite], c.sql)
		}
	}
}
