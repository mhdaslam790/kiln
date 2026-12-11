package orm

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/q"
)

func TestCacheCodecRoundTrip(t *testing.T) {
	ts := time.Date(2026, 11, 23, 10, 30, 0, 123, time.FixedZone("x", 3600))
	in := &cachedResult{
		cols: []string{"id", "name", "score", "ok", "blob", "at", "nothing"},
		rows: [][]any{
			{int64(-42), "ann", 3.5, true, []byte{0, 1, 2}, ts, nil},
			{int64(1 << 62), "", math.Copysign(0, -1), false, []byte{}, time.Time{}, nil},
		},
	}
	b, err := encodeResult(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := decodeResult(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in.cols, out.cols) || len(out.rows) != 2 {
		t.Fatalf("%+v", out)
	}
	for i := range in.rows {
		for j := range in.rows[i] {
			a, b := in.rows[i][j], out.rows[i][j]
			if ta, ok := a.(time.Time); ok {
				if !ta.Equal(b.(time.Time)) {
					t.Fatalf("[%d][%d] %v != %v", i, j, a, b)
				}
				continue
			}
			if fa, ok := a.(float64); ok && math.Signbit(fa) != math.Signbit(b.(float64)) {
				t.Fatalf("[%d][%d] sign of %v lost", i, j, a)
			}
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("[%d][%d] %#v != %#v", i, j, a, b)
			}
		}
	}

	// Truncated or corrupted entries are rejected, never misread.
	for n := 0; n < len(b); n++ {
		if _, err := decodeResult(b[:n]); err == nil {
			t.Fatalf("truncated entry of %d/%d bytes accepted", n, len(b))
		}
	}
	if _, err := decodeResult(append(b, 0)); err == nil {
		t.Fatal("trailing garbage accepted")
	}

	// Unknown driver types make the result uncacheable instead of wrong.
	if _, err := encodeResult(&cachedResult{cols: []string{"x"}, rows: [][]any{{struct{}{}}}}); err == nil {
		t.Fatal("unsupported type encoded")
	}
}

func TestQueryTables(t *testing.T) {
	sub := q.From("orders").Select("user_id").Where(q.Gt("total", 10))
	qq := q.From("users u").Where(q.Or(q.In("id", sub), q.Not(q.Eq("x", q.From("carts").Select("id")))))
	qq.Joins = append(qq.Joins, q.JoinClause{Table: "profiles AS p"})
	got := dedupe(queryTables(qq))
	want := []string{"users", "profiles", "orders", "carts"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := queryTables(q.SQL("SELECT 1")); len(got) != 0 {
		t.Fatalf("raw SQL tables: %v", got)
	}
}

func TestCacheTTLMustExpire(t *testing.T) {
	db, _ := fakeDB(t, 1)
	WithCache(CacheTTL(0))(db)
	if db.cache.ttl != time.Minute {
		t.Fatalf("CacheTTL(0) gave ttl %v: entries would never expire", db.cache.ttl)
	}
	db2, _ := fakeDB(t, 1)
	WithCache(CacheTTL(5 * time.Second))(db2)
	if db2.cache.ttl != 5*time.Second {
		t.Fatalf("ttl %v", db2.cache.ttl)
	}
}

func TestCacheReplicaLag(t *testing.T) {
	c := &resultCache{}
	CacheReplicaLag(0)(c)
	if c.lag != 0 {
		t.Fatalf("CacheReplicaLag(0) set lag %v", c.lag)
	}
	db, _ := fakeDB(t, 1)
	WithCache()(db)
	if db.cache.lag != 5*time.Second {
		t.Fatalf("default lag %v", db.cache.lag)
	}
	WithCache(CacheReplicaLag(time.Second))(db)
	c = db.cache
	if c.lag != time.Second {
		t.Fatalf("lag %v", c.lag)
	}

	old := fmt.Sprintf("seed.%x.1", time.Now().Add(-time.Minute).UnixNano())
	for _, tc := range []struct {
		vers []string
		want bool
	}{
		{[]string{old}, false},
		{[]string{old, newToken()}, true}, // any table written recently
		{[]string{"garbled"}, true},       // unreadable: assume a replica may lag
		{[]string{"seed.zz.1"}, true},
	} {
		if got := c.recent(tc.vers); got != tc.want {
			t.Errorf("recent(%q) = %v, want %v", tc.vers, got, tc.want)
		}
	}
}

// Different queries never share a key, even when string arguments or
// table names contain bytes a separator-based encoding would use.
func TestCacheKeyNoCollisions(t *testing.T) {
	c := &resultCache{prefix: "kiln:"}
	pg := dialect.KindPostgres
	key := func(kind dialect.Kind, sql string, tables []string, args ...any) string {
		t.Helper()
		k, err := c.key(kind, dialect.Stmt{SQL: sql, Args: args}, tables)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	const two = "SELECT * FROM users WHERE a = $1 AND b = $2"
	users := []string{"users"}
	for name, pair := range map[string][2]string{
		"separator in an argument": {key(pg, two, users, "x\x01string\x00y", "z"), key(pg, two, users, "x", "y\x01string\x00z")},
		"separator in a table":     {key(pg, "SELECT 1", []string{"a\x02b"}), key(pg, "SELECT 1", []string{"a", "b"})},
		"argument type":            {key(pg, two, users, int64(1), "z"), key(pg, two, users, "1", "z")},
		"dialect":                  {key(pg, "SELECT 1", users), key(dialect.KindMySQL, "SELECT 1", users)},
		"SQL into arguments":       {key(pg, "SELECT 1", users, "a"), key(pg, "SELECT 1a", users)},
	} {
		if pair[0] == pair[1] {
			t.Errorf("%s: two different queries share key %s", name, pair[0])
		}
	}
	if k1, k2 := key(pg, two, users, "x", "y"), key(pg, two, users, "x", "y"); k1 != k2 {
		t.Error("the same query gave two keys")
	}
}

func TestCacheSpace(t *testing.T) {
	db, _ := fakeDB(t, 1)
	if s, p := db.CacheSpace(); s != nil || p != "" {
		t.Fatalf("without cache: %v, %q", s, p)
	}
	WithCache(CachePrefix("app:"))(db)
	if s, p := db.CacheSpace(); s != db.cache.store || p != "app:" {
		t.Fatalf("with cache: %v, %q", s, p)
	}
}
