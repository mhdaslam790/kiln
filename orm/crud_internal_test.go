package orm

import (
	"reflect"
	"testing"

	"github.com/mhdaslam790/kiln/internal/meta"
	"github.com/mhdaslam790/kiln/q"
)

// qualifyOwn prefixes only the model's own column names, only with joins,
// and copies whatever it changes: a scope reused across calls stays as
// written.
func TestQualifyOwn(t *testing.T) {
	m := meta.MustOf(reflect.TypeOf(benchUser{}))
	where := q.And(q.Eq("id", 1), q.Or(q.Eq("posts.id", 2), q.Not(q.Eq("title", "x"))), q.Expr("name = ?", "raw"))
	scope := []q.Querier{where, q.Select("id", "name", "COUNT(*) AS n"), q.Group("name"), q.Having(q.Gt("age", 1)), q.Sort("-id", "title")}
	before := q.Apply(q.From("x"), scope...)

	got := scoped(m, append([]q.Querier{q.Join("posts", "posts.user_id = benchusers.id")}, scope...))
	own := m.Table + "."
	want := q.And(q.Eq(own+"id", 1), q.Or(q.Eq("posts.id", 2), q.Not(q.Eq("title", "x"))), q.Expr("name = ?", "raw"))
	if !reflect.DeepEqual(got.WhereCond, want) {
		t.Errorf("where = %#v\nwant %#v", got.WhereCond, want)
	}
	if !reflect.DeepEqual(got.Fields, []string{own + "id", own + "name", "COUNT(*) AS n"}) {
		t.Errorf("fields = %v", got.Fields)
	}
	if !reflect.DeepEqual(got.GroupBy, []string{own + "name"}) {
		t.Errorf("group = %v", got.GroupBy)
	}
	if !reflect.DeepEqual(got.HavingCond, q.Gt(own+"age", 1)) {
		t.Errorf("having = %#v", got.HavingCond)
	}
	if !reflect.DeepEqual(got.Sorts, []q.SortField{{Field: own + "id", Desc: true}, {Field: "title"}}) {
		t.Errorf("sorts = %v", got.Sorts)
	}
	if after := q.Apply(q.From("x"), scope...); !reflect.DeepEqual(after, before) {
		t.Errorf("the scope was changed in place:\n%#v\nwas %#v", after, before)
	}

	// An aliased main table qualifies with the alias.
	aliased := scoped(m, []q.Querier{q.QuerierFunc(func(x *q.Query) { x.Table = m.Table + " u" }), q.Join("posts", "posts.user_id = u.id"), q.Eq("id", 1)})
	if !reflect.DeepEqual(aliased.WhereCond, q.Eq("u.id", 1)) {
		t.Errorf("aliased: %#v", aliased.WhereCond)
	}
	// Without a join nothing changes.
	if plain := scoped(m, scope); !reflect.DeepEqual(plain.WhereCond, where) || plain.Fields[0] != "id" {
		t.Errorf("no join: %#v %v", plain.WhereCond, plain.Fields)
	}
}
