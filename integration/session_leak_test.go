package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
)

// Session state made inside WithConn (a setting, a temporary table) must
// not reach the next user of the pool. The pool is cut to one connection,
// so a connection put back would be the very next one used.
func TestWithConnDoesNotLeakSession(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		k := db.Dialect().Kind()
		if k == dialect.KindSQLite {
			t.Skip("SQLite keeps the connection: closing it would lose an in-memory database")
		}
		ctx := context.Background()
		db.SQL().SetMaxOpenConns(1)
		t.Cleanup(func() { db.SQL().SetMaxOpenConns(0) })

		var setup []string
		temp := "kiln_session_probe"
		var setting, want string // a session setting and its value inside the block
		switch k {
		case dialect.KindPostgres:
			setup = []string{"CREATE TEMP TABLE " + temp + " (id int)", "SET application_name = 'kiln-leak'"}
			setting, want = "SELECT current_setting('application_name')", "kiln-leak"
		case dialect.KindMySQL:
			setup = []string{"CREATE TEMPORARY TABLE " + temp + " (id int)", "SET @kiln_probe = 'kiln-leak'"}
			setting, want = "SELECT COALESCE(@kiln_probe, '')", "kiln-leak"
		case dialect.KindMSSQL:
			temp = "#" + temp
			setup = []string{"CREATE TABLE " + temp + " (id int)"}
		}
		tempExists := func(ctx context.Context) bool {
			var n int64
			return db.Query(ctx, &n, "SELECT COUNT(*) FROM "+temp) == nil
		}
		read := func(ctx context.Context) string {
			var v string
			must(t, db.Query(ctx, &v, setting))
			return v
		}

		must(t, db.WithConn(ctx, func(ctx context.Context) error {
			for _, s := range setup {
				if _, err := db.Exec(ctx, s); err != nil {
					return err
				}
			}
			if !tempExists(ctx) || (setting != "" && read(ctx) != want) {
				t.Error("the session state was not set inside WithConn")
			}
			return nil
		}))
		if tempExists(ctx) {
			t.Error("a temporary table made inside WithConn is visible after it")
		}
		if setting != "" && read(ctx) == want {
			t.Error("a session setting made inside WithConn is visible after it")
		}

		// A panic inside the block discards the connection too.
		func() {
			defer func() { _ = recover() }()
			_ = db.WithConn(ctx, func(ctx context.Context) error {
				if _, err := db.Exec(ctx, setup[0]); err != nil {
					t.Error(err)
				}
				panic("boom")
			})
		}()
		if tempExists(ctx) {
			t.Error("after a panic, the temporary table made inside WithConn is visible")
		}
	})
}
