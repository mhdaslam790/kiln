package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
)

// A statement stopped by WithQueryTimeout must stop on the server too. The
// MySQL driver only drops the connection, so without a server-side limit
// the statement ran on and a "timed out" write still committed.
func TestQueryTimeoutStopsTheServer(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option {
		return []orm.Option{orm.WithQueryTimeout(500 * time.Millisecond)}
	}, func(t *testing.T, db *orm.DB) {
		bg := context.Background()
		var sleep, running string
		switch db.Dialect().Kind() {
		case dialect.KindPostgres:
			sleep = "pg_sleep(2) IS NOT NULL"
			running = "SELECT COUNT(*) FROM pg_stat_activity WHERE state = 'active' AND query LIKE '%pg_sleep(2)%' AND query NOT LIKE '%pg_stat_activity%'"
		case dialect.KindMySQL:
			sleep = "SLEEP(2) = 0"
			running = "SELECT COUNT(*) FROM information_schema.processlist WHERE info LIKE '%SLEEP(2)%' AND info NOT LIKE '%processlist%'"
		default:
			t.Skip("needs a sleep function")
		}
		var version string
		must(t, db.Query(bg, &version, "SELECT VERSION()"))
		// MySQL has no time limit for writes (MAX_EXECUTION_TIME is SELECT only).
		writesStop := db.Dialect().Kind() == dialect.KindPostgres || strings.Contains(version, "MariaDB")

		users := orm.For[User](db)
		u := User{Name: "slow", Email: "slow@example.com", Age: 1}
		must(t, users.Insert(bg, &u))
		timedOut := func(name string, err error, took time.Duration) {
			t.Helper()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: err = %v, want one matching context.DeadlineExceeded", name, err)
			}
			if took > 1800*time.Millisecond {
				t.Errorf("%s took %v", name, took)
			}
		}

		start := time.Now()
		_, err := users.Count(bg, q.Expr(sleep))
		timedOut("Count", err, time.Since(start))
		start = time.Now()
		_, err = users.FindAll(bg, q.Expr(sleep))
		timedOut("FindAll", err, time.Since(start))
		if writesStop {
			start = time.Now()
			_, err = users.UpdateAny(bg, q.And(q.Eq("id", u.ID), q.Expr(sleep)), q.Set("age", 99))
			timedOut("UpdateAny", err, time.Since(start))
		}

		time.Sleep(200 * time.Millisecond)
		var n int64
		must(t, db.Query(bg, &n, running))
		if n != 0 {
			t.Errorf("%d timed-out statements still running on the server", n)
		}
		if writesStop {
			time.Sleep(2 * time.Second) // past the sleep: a write left running would have committed
			got, err := users.FindByID(bg, u.ID)
			must(t, err)
			if got.Age != 1 {
				t.Errorf("the timed-out UPDATE was applied: age = %d", got.Age)
			}
		}
	})
}
