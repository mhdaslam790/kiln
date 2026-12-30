package integration

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

// failAfter refuses the statement that follows the first one starting with
// prefix: it sees each statement after it ran (ObservePlugin) and turns
// the next round trip away (GuardPlugin). Migrations run one statement at a
// time, so "the next one" is exact.
type failAfter struct {
	prefix string
	armed  atomic.Bool
	fired  atomic.Bool
}

var errInjected = errors.New("injected failure")

func (*failAfter) Name() string { return "failAfter" }
func (f *failAfter) AfterQuery(_ context.Context, e orm.Event) {
	if !f.fired.Load() && strings.HasPrefix(e.SQL, f.prefix) {
		f.armed.Store(true)
	}
}
func (f *failAfter) Allow(context.Context) error {
	if f.armed.Load() && !f.fired.Load() {
		f.fired.Store(true)
		return errInjected
	}
	return nil
}
func (*failAfter) Done(context.Context, error) {}

// A SQLite table rebuild (adding a foreign key) reports an error from
// reading an index's columns, or from the integrity check that follows,
// instead of going on. The table is quoted in every PRAGMA ("fault table").
func TestSQLiteRebuildReportsPragmaErrors(t *testing.T) {
	for _, c := range []struct{ name, prefix string }{
		{"index_info", "PRAGMA index_list(`fault table`)"},
		{"foreign_key_check", "PRAGMA foreign_key_list(`fault table`)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &failAfter{prefix: c.prefix}
			forEachWith(t, func(t *testing.T) []orm.Option {
				return []orm.Option{orm.Use(f)}
			}, func(t *testing.T, db *orm.DB) {
				if db.Dialect().Kind() != dialect.KindSQLite {
					t.Skip("SQLite only")
				}
				ctx := context.Background()
				var set migrate.Set
				set.Add(20990110000001, "fault_table", func(s *schema.Schema) {
					s.CreateTable("fault table", func(t *schema.Table) {
						t.ID("id")
						t.BigInt("user id")
						t.String("code")
					})
					s.CreateIndex("fault table", "idx fault code", []string{"code"})
				}, nil)
				set.Add(20990110000002, "fault_fk", func(s *schema.Schema) {
					s.AddForeignKey("fault table", "user id", "users", "id")
				}, nil)
				ms := append(migrations(), set.List()...)
				_, err := migrate.New(db, ms[:len(ms)-1]).Up(ctx)
				must(t, err)
				f.armed.Store(false)
				_, err = migrate.New(db, ms).Up(ctx)
				if !errors.Is(err, errInjected) || !f.fired.Load() {
					t.Fatalf("Up: %v (fired %v)", err, f.fired.Load())
				}
			})
		})
	}
}
