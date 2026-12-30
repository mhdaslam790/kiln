package integration

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

// A time written in any zone, with microseconds, reads back as the same
// value in UTC (==, not only Equal) and finds its row with Eq and Gte.
//
// Before, MySQL kept whole seconds (DATETIME had no fractional digits), so
// a time with .6 s read back cut or rounded and q.Eq / q.Gte with the time
// just written matched nothing; PostgreSQL read times in the session's
// zone while the others gave UTC; and kiln's clock had nanoseconds, which
// no database but SQLite keeps, so a record never equalled its row.
func TestTimesRoundTrip(t *testing.T) {
	ns := time.Date(2026, 3, 4, 10, 20, 30, 600_123_789, time.UTC)
	forEachWith(t, func(*testing.T) []orm.Option {
		return []orm.Option{orm.WithClock(func() time.Time { return ns })}
	}, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		users := orm.For[User](db)

		u := User{Name: "tz", Email: "tz@x.io"}
		must(t, users.Insert(ctx, &u))
		if want := ns.Truncate(time.Microsecond); u.CreatedAt != want {
			t.Fatalf("CreatedAt %v, want the clock cut to microseconds %v", u.CreatedAt, want)
		}
		got, err := users.FindByID(ctx, u.ID)
		must(t, err)
		if got.CreatedAt != u.CreatedAt || got.UpdatedAt != u.UpdatedAt {
			t.Fatalf("read back %v / %v, the record holds %v / %v", got.CreatedAt, got.UpdatedAt, u.CreatedAt, u.UpdatedAt)
		}

		ist := time.FixedZone("IST", 5*3600+1800)
		tt := time.Date(2026, 3, 4, 10, 20, 30, 600_123_000, ist)
		_, err = users.UpdateAny(ctx, q.Eq("id", u.ID), q.Set("created_at", tt))
		must(t, err)
		got, err = users.FindByID(ctx, u.ID)
		must(t, err)
		if got.CreatedAt != tt.UTC() {
			t.Fatalf("read back %v (%v), want %v in UTC", got.CreatedAt, got.CreatedAt.Location(), tt.UTC())
		}
		for _, f := range []q.Filter{q.Eq("created_at", tt), q.Gte("created_at", tt), q.Lte("created_at", tt)} {
			if n, err := users.Count(ctx, q.Eq("id", u.ID), f); err != nil || n != 1 {
				t.Fatalf("%v: %d rows, %v", f, n, err)
			}
		}

		var max time.Time
		must(t, db.Query(ctx, &max, "SELECT MAX(created_at) FROM users"))
		var ptr *time.Time
		must(t, db.Query(ctx, &ptr, "SELECT MAX(created_at) FROM users"))
		if max != tt.UTC() || ptr == nil || *ptr != tt.UTC() {
			t.Fatalf("scalar MAX: %v, %v; want %v", max, ptr, tt.UTC())
		}
	})
}

// MySQL without parseTime=true sends times as text; they read the same.
func TestMySQLTimesWithoutParseTime(t *testing.T) {
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip("set MYSQL_DSN")
	}
	ctx := context.Background()
	db := open(t, targets[2])
	if _, err := migrate.New(db, migrations()).Up(ctx); err != nil {
		t.Fatal(err)
	}
	tt := time.Date(2026, 3, 4, 10, 20, 30, 600_123_000, time.UTC)
	u := User{Name: "text", Email: "text@x.io"}
	must(t, orm.For[User](db).Insert(ctx, &u))
	_, err := orm.For[User](db).UpdateAny(ctx, q.Eq("id", u.ID), q.Set("created_at", tt))
	must(t, err)

	for _, p := range []string{"parseTime=true&", "&parseTime=true", "parseTime=true"} {
		dsn = strings.Replace(dsn, p, "", 1)
	}
	dsn = strings.TrimSuffix(dsn, "?")
	sqldb, err := sql.Open("mysql", dsn)
	must(t, err)
	defer sqldb.Close()
	text := orm.Open(sqldb, dialect.MySQL())
	got, err := orm.For[User](text).FindByID(ctx, u.ID)
	must(t, err)
	if got.CreatedAt != tt {
		t.Fatalf("struct: %v, want %v", got.CreatedAt, tt)
	}
	var max time.Time
	must(t, text.Query(ctx, &max, "SELECT created_at FROM users WHERE id = ?", u.ID))
	if max != tt {
		t.Fatalf("scalar: %v, want %v", max, tt)
	}
}

// A CURRENT_TIMESTAMP default works on every database; MySQL needs it
// with the column's fractional digits (CURRENT_TIMESTAMP(6)).
func TestCurrentTimestampDefault(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		mig := migrate.Migration{Version: 20990114000001, Name: "stamps",
			Up: func(s *schema.Schema) {
				s.CreateTable("stamps_t", func(t *schema.Table) {
					t.ID("id")
					t.Int("n")
					t.DateTime("at", schema.Required(), schema.Default(schema.Raw("CURRENT_TIMESTAMP")))
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("stamps_t") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		_, err = db.Exec(ctx, "INSERT INTO stamps_t (n) VALUES (?)", 1)
		must(t, err)
		var at time.Time
		must(t, db.Query(ctx, &at, "SELECT at FROM stamps_t"))
		if d := time.Since(at); d < -time.Minute || d > time.Minute || at.Location() != time.UTC {
			t.Fatalf("default: %v (%v ago)", at, d)
		}

		// kiln diff sees the server's spelling of the default (MariaDB's
		// current_timestamp(), MySQL's utc_timestamp(6), SQL Server's
		// (sysutcdatetime())) as the model's "now": no change.
		st, err := migrate.Inspect(ctx, db)
		must(t, err)
		res, err := migrate.DiffFor(db.Dialect(), st, Stamp{})
		must(t, err)
		for _, op := range res.Up {
			if s := fmt.Sprintf("%+v", op); strings.Contains(s, "stamps_t") {
				t.Fatalf("diff wants to change stamps_t: %s", s)
			}
		}
	})
}

type Stamp struct {
	ID int64
	N  int       `schema:"null"`
	At time.Time `schema:"default:now"`
}

func (Stamp) TableName() string { return "stamps_t" }
