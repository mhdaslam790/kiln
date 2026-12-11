package integration

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// A cache refill must not read a replica that lacks a recent write: the
// old rows would be stored under the new version and served until the
// entry expires, long after the replica caught up. The "replica" is a
// separate database that only gets a write when the test copies it there,
// so replica lag is exact (as in TestReadYourWrites).
func TestCacheRefillAfterWriteSkipsLaggingReplica(t *testing.T) {
	ctx := context.Background()
	openDB := func(name string) *sql.DB {
		db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), name)+"?_pragma=busy_timeout(5000)")
		must(t, err)
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { db.Close() })
		_, err = migrate.New(orm.Open(db, dialect.SQLite()), migrations()).Up(ctx)
		must(t, err)
		return db
	}
	primary, replica := openDB("primary.db"), openDB("replica.db")
	const lag = 300 * time.Millisecond
	db := orm.Open(primary, dialect.SQLite(), orm.WithReplicas(replica), orm.WithCache(orm.CacheReplicaLag(lag)))
	users := orm.For[User](db)
	onReplica := orm.For[User](orm.Open(replica, dialect.SQLite()))

	u := User{TenantID: 1, Name: "v1", Email: "lag@x.io"}
	must(t, users.Insert(ctx, &u))
	r := u
	must(t, onReplica.Insert(ctx, &r))
	rename := func(repo *orm.Repo[User], name string) {
		t.Helper()
		_, err := repo.UpdateAny(ctx, q.Eq("id", u.ID), q.Set("name", name))
		must(t, err)
	}
	read := func() string {
		t.Helper()
		got, err := users.FindByID(orm.Cached(ctx, time.Hour), u.ID)
		must(t, err)
		return got.Name
	}

	if got := read(); got != "v1" {
		t.Fatalf("first read = %q", got)
	}
	rename(users, "v2") // the replica doesn't have it yet
	if got := read(); got != "v2" {
		t.Fatalf("refill right after a write read the lagging replica: %q, want v2", got)
	}
	rename(onReplica, "v2") // the replica catches up
	if got := read(); got != "v2" {
		t.Fatalf("cached read after the replica caught up = %q, want v2", got)
	}

	// Once the write is older than CacheReplicaLag, refills use replicas
	// again (this one still lags on purpose, to show where the read went).
	rename(users, "v3")
	time.Sleep(lag + 100*time.Millisecond)
	if got := read(); got != "v2" {
		t.Fatalf("refill after the lag window = %q, want v2 from the replica", got)
	}
}
