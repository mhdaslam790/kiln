package orm

import (
	"context"
	"database/sql/driver"
	"fmt"
	"reflect"
	"strings"

	"github.com/mhdaslam790/kiln/internal/meta"
	"github.com/mhdaslam790/kiln/q"
)

// Preload loads an association for one record (*Struct) or many records
// ([]T, []*T, *[]T, *[]*T) using a single IN query per level.
//
// Paths may be nested with dots: "Posts.Comments". Extra queriers (filters,
// sorting) apply to the last level only. Soft-deleted children are skipped.
//
// Each call loads its path afresh: a second Preload of "Posts.User" after
// one of "Posts.Comments" replaces the posts, comments and all. Pass every
// path to one Repo.Preload or Repo.PreloadAll call instead, which loads a
// shared prefix once.
func (db *DB) Preload(ctx context.Context, recs any, path string, qs ...q.Querier) error {
	return db.preloadPaths(ctx, recs, []string{path}, qs)
}

// preloadPaths loads paths on recs. Paths sharing a prefix share its
// query: "Posts.Comments" and "Posts.User" read the posts once, and both
// branches are loaded onto them. Loading each path on its own would
// replace the posts the first one filled in.
func (db *DB) preloadPaths(ctx context.Context, recs any, paths []string, qs []q.Querier) error {
	var owners []reflect.Value
	var m *meta.Model
	rv := reflect.ValueOf(recs)
	if rv.Kind() == reflect.Pointer && rv.Elem().Kind() == reflect.Struct {
		v, mm, err := structPtr(recs)
		if err != nil {
			return err
		}
		owners, m = []reflect.Value{v}, mm
	} else {
		vs, mm, err := structSlice(recs)
		if err != nil {
			return err
		}
		owners, m = vs, mm
	}
	if len(owners) == 0 {
		return nil
	}
	for _, n := range pathTree(paths) {
		if err := db.preload(ctx, owners, m, n, qs); err != nil {
			return err
		}
	}
	return nil
}

// preloadNode is one association of a preload, with the associations to
// load on its records in turn.
type preloadNode struct {
	name string
	next []*preloadNode
}

// pathTree merges dotted paths into a tree, keeping their order:
// "Posts.Comments", "Profile", "Posts.User" -> Posts{Comments, User},
// Profile. A path that is a prefix of another ("Posts") adds nothing.
func pathTree(paths []string) []*preloadNode {
	var roots []*preloadNode
	for _, p := range paths {
		level := &roots
		for _, name := range strings.Split(p, ".") {
			var n *preloadNode
			for _, c := range *level {
				if c.name == name {
					n = c
					break
				}
			}
			if n == nil {
				n = &preloadNode{name: name}
				*level = append(*level, n)
			}
			level = &n.next
		}
	}
	return roots
}

func (db *DB) preload(ctx context.Context, owners []reflect.Value, m *meta.Model, node *preloadNode, qs []q.Querier) error {
	a, err := m.Assoc(node.name)
	if err != nil {
		return err
	}
	tm, err := meta.Of(a.Elem)
	if err != nil {
		return err
	}
	ownerField := m.Field(a.OwnerCol)
	targetField := tm.Field(a.TargetCol)

	// Collect distinct keys.
	ownerKeys := make([]any, len(owners))
	var keys []any
	seen := map[any]bool{}
	for i, o := range owners {
		k, ok := normKey(o.FieldByIndex(ownerField.Index))
		if !ok {
			continue
		}
		ownerKeys[i] = k
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}

	byKey := map[any][]reflect.Value{}
	if len(keys) > 0 {
		var levelQs []q.Querier
		if len(node.next) == 0 {
			levelQs = qs
		}
		groups, err := db.preloadGroups(ctx, a, tm, keys, levelQs)
		if err != nil {
			return err
		}
		// One query per group; the groups' children are gathered in one
		// slice so the next level is loaded once for all of them.
		children := reflect.MakeSlice(reflect.SliceOf(tm.Type), 0, 0)
		ends := make([]int, len(groups))
		for i, g := range groups {
			if len(g.targets) > 0 {
				qq := scoped(tm, append([]q.Querier{q.In(tm.Table+"."+a.TargetCol, g.targets...)}, levelQs...))
				qq.Fields = withColumn(qq.Fields, tm.Table, a.TargetCol)
				part, err := db.selectModels(ctx, tm, qq)
				if err != nil {
					return err
				}
				children = reflect.AppendSlice(children, part)
			}
			ends[i] = children.Len()
		}
		if len(node.next) > 0 && children.Len() > 0 {
			cs := make([]reflect.Value, children.Len())
			for i := range cs {
				cs[i] = children.Index(i)
			}
			for _, n := range node.next {
				if err := db.preload(ctx, cs, tm, n, qs); err != nil {
					return err
				}
			}
		}
		from := 0
		for gi, g := range groups {
			// A target linked to owners of several groups is read once per
			// group: each copy goes to that group's owners only.
			var mine map[any]bool
			if len(groups) > 1 && g.links != nil {
				mine = make(map[any]bool, len(g.owners))
				for _, k := range g.owners {
					mine[k] = true
				}
			}
			for i := from; i < ends[gi]; i++ {
				c := children.Index(i)
				k, ok := normKey(c.FieldByIndex(targetField.Index))
				if !ok {
					continue
				}
				if g.links == nil {
					byKey[k] = append(byKey[k], c)
					continue
				}
				for _, ok := range g.links[k] {
					if mine == nil || mine[ok] {
						byKey[ok] = append(byKey[ok], c)
					}
				}
			}
			from = ends[gi]
		}
	}

	for i, o := range owners {
		field := o.FieldByIndex(a.Index)
		var matches []reflect.Value
		if ownerKeys[i] != nil {
			matches = byKey[ownerKeys[i]]
		}
		if a.Slice {
			s := reflect.MakeSlice(field.Type(), len(matches), len(matches))
			for j, c := range matches {
				if a.Ptr {
					p := reflect.New(a.Elem)
					p.Elem().Set(c)
					s.Index(j).Set(p)
				} else {
					s.Index(j).Set(c)
				}
			}
			field.Set(s)
			continue
		}
		if len(matches) == 0 {
			field.SetZero()
			continue
		}
		if a.Ptr {
			p := reflect.New(a.Elem)
			p.Elem().Set(matches[0])
			field.Set(p)
		} else {
			field.Set(matches[0])
		}
	}
	return nil
}

// withColumn adds table.col to a select list that doesn't read it. A
// preload's q.Select must still read the column that matches children to
// their owners; without it every child was dropped. An empty list (every
// column) and "*" already read it.
func withColumn(fields []string, table, col string) []string {
	if len(fields) == 0 {
		return fields
	}
	for _, f := range fields {
		switch f {
		case "*", table + ".*", col, table + "." + col:
			return fields
		}
	}
	return append(append([]string(nil), fields...), table+"."+col)
}

// preloadGroup is one query of a preload: the target keys it reads and,
// for many-to-many, the owners they are for and the join rows.
type preloadGroup struct {
	owners, targets []any
	links           map[any][]any // many-to-many: target key -> owner keys
}

// preloadGroups splits the keys of one preload level into queries that
// each stay under the database's parameter limit (SQL Server 2,100,
// PostgreSQL and MySQL 65,535). Usually that is a single query.
//
// For many-to-many the groups are made of whole owners, so each owner's
// targets come from one query and keep the order of q.Sort.
func (db *DB) preloadGroups(ctx context.Context, a *meta.Assoc, tm *meta.Model, keys []any, qs []q.Querier) ([]preloadGroup, error) {
	if a.Kind != meta.ManyToMany {
		size, err := db.preloadBatch(tm, qs, len(keys))
		if err != nil {
			return nil, err
		}
		var groups []preloadGroup
		for _, part := range batches(keys, size) {
			groups = append(groups, preloadGroup{owners: part, targets: part})
		}
		return groups, nil
	}
	links := map[any][]any{}
	var targets []any
	for _, part := range batches(keys, db.keysPerStatement(0)) {
		l, t, err := db.m2mLinks(ctx, a, part)
		if err != nil {
			return nil, err
		}
		for _, tk := range t { // a target of owners in two batches comes back twice
			if _, seen := links[tk]; !seen {
				targets = append(targets, tk)
			}
			links[tk] = append(links[tk], l[tk]...)
		}
	}
	size, err := db.preloadBatch(tm, qs, len(targets))
	if err != nil {
		return nil, err
	}
	if len(targets) <= size {
		return []preloadGroup{{owners: keys, targets: targets, links: links}}, nil
	}
	byOwner := map[any][]any{}
	for _, tk := range targets {
		for _, ok := range links[tk] {
			byOwner[ok] = append(byOwner[ok], tk)
		}
	}
	sorted := len(q.Apply(q.From(tm.Table), qs...).Sorts) > 0
	var groups []preloadGroup
	var g preloadGroup
	in := map[any]bool{}
	flush := func() {
		if len(g.owners) > 0 {
			g.links = links
			groups = append(groups, g)
		}
		g, in = preloadGroup{}, map[any]bool{}
	}
	for _, ok := range keys {
		ts := byOwner[ok]
		if len(ts) > size {
			if sorted {
				return nil, fmt.Errorf("orm: Preload %s: %d linked records for one owner is over the %d one query can read, so q.Sort can't order them", a.Name, len(ts), size)
			}
			flush()
			for _, part := range batches(ts, size) {
				groups = append(groups, preloadGroup{owners: []any{ok}, targets: part, links: links})
			}
			continue
		}
		added := 0
		for _, tk := range ts {
			if !in[tk] {
				added++
			}
		}
		if len(g.targets)+added > size {
			flush()
		}
		g.owners = append(g.owners, ok)
		for _, tk := range ts {
			if !in[tk] {
				in[tk] = true
				g.targets = append(g.targets, tk)
			}
		}
	}
	flush()
	return groups, nil
}

// preloadBatch returns how many keys one preload query may carry beside
// the parameters of the caller's filters. When n keys need more than one
// query, q.Limit and q.Offset would apply to each query, so they are
// refused.
func (db *DB) preloadBatch(tm *meta.Model, qs []q.Querier, n int) (int, error) {
	size := db.keysPerStatement(0)
	if n <= size {
		return size, nil
	}
	qq := scoped(tm, qs)
	st, err := db.dialect.Select(qq)
	if err != nil {
		return 0, err
	}
	size = db.keysPerStatement(len(st.Args))
	if n > size && (qq.LimitN > 0 || qq.OffsetN > 0) {
		return 0, fmt.Errorf("orm: Preload with q.Limit or q.Offset needs one query, but %d keys need several (at most %d each)", n, size)
	}
	return size, nil
}

// keysPerStatement returns how many keys an IN list may hold in a
// statement that carries other parameters too. paramReserve is kept free
// for filters that plugins (tenant scopes) add later.
func (db *DB) keysPerStatement(other int) int {
	params, _ := db.bulkLimits()
	return max(1, params-other-paramReserve)
}

// paramReserve is the room left in every split statement for parameters
// kiln doesn't see when it splits: a scope plugin's filters.
const paramReserve = 64

// batches splits keys into runs of at most size.
func batches(keys []any, size int) [][]any {
	if len(keys) <= size {
		return [][]any{keys}
	}
	out := make([][]any, 0, (len(keys)+size-1)/size)
	for len(keys) > size {
		out = append(out, keys[:size:size])
		keys = keys[size:]
	}
	return append(out, keys)
}

// normKey turns a key column value into a comparable map key so that, for
// example, an int owner key matches an int64 target key.
func normKey(v reflect.Value) (any, bool) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil, false
		}
		v = v.Elem()
	}
	if vr, ok := v.Interface().(driver.Valuer); ok {
		x, err := vr.Value()
		if err != nil || x == nil {
			return nil, false
		}
		v = reflect.ValueOf(x)
	}
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(v.Uint()), true
	case reflect.String:
		return v.String(), true
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return string(v.Bytes()), true
		}
	}
	if v.Comparable() {
		return v.Interface(), true
	}
	return fmt.Sprint(v.Interface()), true
}
