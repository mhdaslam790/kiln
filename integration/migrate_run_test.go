package integration

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
	"github.com/mhdaslam790/kiln/seed"
)

// captureStdout runs fn and returns what it printed to os.Stdout.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	ferr := fn()
	os.Stdout = old
	w.Close()
	return <-done, ferr
}

func TestMigrateRun(t *testing.T) {
	sqldb, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqldb.Close()
	db := orm.Open(sqldb, dialect.SQLite())
	ctx := context.Background()

	var set migrate.Set
	set.Add(1, "create_a", func(s *schema.Schema) {
		s.CreateTable("a", func(t *schema.Table) { t.ID("id") })
	}, func(s *schema.Schema) { s.DropTable("a") })
	set.Add(2, "create_b", func(s *schema.Schema) {
		s.CreateTable("b", func(t *schema.Table) { t.ID("id") })
	}, func(s *schema.Schema) { s.DropTable("b") })
	var seeds seed.Set
	seeded := false
	seeds.Add("x", func(context.Context, *orm.DB) error { seeded = true; return nil })

	runCmd := func(args ...string) (string, error) {
		return captureStdout(t, func() error { return migrate.Run(ctx, db, set.List(), &seeds, args) })
	}

	out, err := runCmd("sql")
	if err != nil || !strings.Contains(out, "-- 1_create_a") || !strings.Contains(out, "-- 2_create_b") {
		t.Fatalf("sql: %v\n%s", err, out)
	}
	if out, err = runCmd(); err != nil { // default: up
		t.Fatalf("up: %v\n%s", err, out)
	}
	if out, err = runCmd("up"); err != nil || !strings.Contains(out, "nothing to migrate") {
		t.Fatalf("second up: %v\n%s", err, out)
	}
	if out, err = runCmd("status"); err != nil || strings.Count(out, "applied ") != 2 {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if _, err = runCmd("down", "zero"); err == nil || !strings.Contains(err.Error(), "invalid count") {
		t.Fatalf("bad count: %v", err)
	}
	if out, err = runCmd("down", "2"); err != nil {
		t.Fatalf("down 2: %v\n%s", err, out)
	}
	if out, err = runCmd("status"); err != nil || strings.Count(out, "pending") != 2 {
		t.Fatalf("status after down: %v\n%s", err, out)
	}
	if out, err = runCmd("down"); err != nil || !strings.Contains(out, "nothing to roll back") {
		t.Fatalf("down on empty: %v\n%s", err, out)
	}
	if _, err = runCmd("seed"); err != nil || !seeded {
		t.Fatalf("seed: %v (ran %v)", err, seeded)
	}
	if _, err = runCmd("bogus"); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("unknown: %v", err)
	}
	if err := migrate.Run(ctx, db, set.List(), nil, []string{"seed"}); err == nil {
		t.Fatal("seed with nil seeds: want error")
	}
}
