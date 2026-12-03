package gen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectFunc(t *testing.T) {
	p := newProject(t)
	for _, tc := range []struct {
		in, pkg, fn, err string
	}{
		{in: ""},
		{in: "example.com/app/internal/database.Connect", pkg: "example.com/app/internal/database", fn: "Connect"},
		{in: " server/database.NewDB ", pkg: "server/database", fn: "NewDB"},
		{in: "server/database", err: "must be"},
		{in: "Connect", err: "must be"},
		{in: "example.com/app.v2/db", err: "must be"}, // the dot is in the path, no function
		{in: "server/database.connect", err: "exported"},
		{in: "./database.Connect", err: "full import path"},
	} {
		p.Config.Connect = tc.in
		pkg, fn, ok, err := p.connectFunc()
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q: err %v, want %q", tc.in, err, tc.err)
			}
			continue
		}
		if err != nil || pkg != tc.pkg || fn != tc.fn || ok != (tc.in != "") {
			t.Errorf("%q: got %q %q %v %v", tc.in, pkg, fn, ok, err)
		}
	}
}

func TestRunnerTemplate(t *testing.T) {
	cfg := Config{Dialect: "mysql", Migrations: "database/migrations", Runner: "cmd/migrate", Seeds: "database/seeds"}
	d := drivers["mysql"]

	plain := runnerTmpl("example.com/app", cfg, d, "", "")
	for _, want := range []string{`os.Getenv("DATABASE_URL")`, `orm.Connect(ctx, "mysql", dsn, dialect.MySQL())`,
		"migrate.Run(ctx, db, migrations.Set.List(), &seeds.Set, args)"} {
		if !strings.Contains(plain, want) {
			t.Errorf("plain runner: missing %q in\n%s", want, plain)
		}
	}

	hook := runnerTmpl("example.com/app", cfg, d, "example.com/app/database", "Connect")
	for _, want := range []string{`database "example.com/app/database"`, "db, err := database.Connect(ctx)",
		"migrate.Run(ctx, db, migrations.Set.List(), &seeds.Set, args)"} {
		if !strings.Contains(hook, want) {
			t.Errorf("hook runner: missing %q in\n%s", want, hook)
		}
	}
	for _, bad := range []string{"DATABASE_URL", d.Import, "orm.Connect"} {
		if strings.Contains(hook, bad) {
			t.Errorf("hook runner should not mention %q:\n%s", bad, hook)
		}
	}
	// A package named like the migrations package gets a neutral alias.
	if r := runnerTmpl("example.com/app", cfg, d, "example.com/app/internal/migrations", "Open"); !strings.Contains(r, `dbconn "example.com/app/internal/migrations"`) ||
		!strings.Contains(r, "dbconn.Open(ctx)") {
		t.Errorf("colliding package name should be aliased dbconn:\n%s", r)
	}
}

// TestConnectHookEndToEnd checks that the runner and every command that
// reads the live database open it with kiln.json's connect function, and
// that the function printing to stdout doesn't corrupt kiln's results.
func TestConnectHookEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build")
	}
	t.Setenv("DATABASE_URL", "")
	t.Setenv("APP_DB", "appdb")
	p := linkedProject(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const connect = "example.com/app/internal/database.Connect"
	must(p.Init(Config{Dialect: "postgres", Migrations: "db/migrations", Models: "models",
		Runner: "cmd/migrate", Seeds: "db/seeds", Connect: connect}, false))
	if _, err := os.Stat(p.path(".env")); err == nil {
		t.Error("init with connect should not write a DATABASE_URL .env")
	}
	must(p.Create("User", []string{"email:string"}, CreateOptions{}))

	// The connect function logs to stdout (as real ones do) and fails with
	// a message proving it ran and saw the project's environment.
	must(os.MkdirAll(p.path("internal", "database"), 0o755))
	must(os.WriteFile(p.path("internal", "database", "db.go"), []byte(`package database

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/mhdaslam790/kiln/orm"
)

func Connect(ctx context.Context) (*orm.DB, error) {
	fmt.Println("{connecting, not json")
	return nil, errors.New("hook called for " + os.Getenv("APP_DB"))
}
`), 0o644))

	const want = "hook called for appdb"
	check := func(name string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err %v, want %q", name, err, want)
		}
		if err != nil && strings.Contains(err.Error(), "unexpected output") {
			t.Errorf("%s: connect's stdout corrupted the result: %v", name, err)
		}
	}
	check("lint", p.Lint(LintOptions{}))
	check("diff --db", p.Diff(DiffOptions{DB: true, DryRun: true}))
	check("erd --db", p.ERD(ERDOptions{DB: true}))
	check("pull", p.Pull(PullOptions{}))

	// lint --all and a plain diff don't touch the database.
	must(p.Lint(LintOptions{All: true}))
	must(p.Diff(DiffOptions{DryRun: true}))

	// --dsn would be ignored by the connect function: refuse it.
	for name, err := range map[string]error{
		"lint":      p.Lint(LintOptions{DSN: "postgres://x"}),
		"diff --db": p.Diff(DiffOptions{DB: true, DSN: "postgres://x"}),
		"erd --db":  p.ERD(ERDOptions{DB: true, DSN: "postgres://x"}),
		"pull":      p.Pull(PullOptions{DSN: "postgres://x"}),
		"migrate":   p.Migrate([]string{"status"}, "postgres://x"),
	} {
		if err == nil || !strings.Contains(err.Error(), "--dsn can't be used") {
			t.Errorf("%s --dsn: %v", name, err)
		}
	}

	// The generated runner builds and opens the database with Connect.
	cmd := exec.Command("go", "run", "./cmd/migrate", "status")
	cmd.Dir = p.Root
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), want) {
		t.Errorf("runner: err %v\n%s", err, out)
	}
	runner := read(t, filepath.Join(p.Root, "cmd", "migrate", "main.go"))
	if !strings.Contains(runner, "database.Connect(ctx)") {
		t.Errorf("runner should call database.Connect:\n%s", runner)
	}
}
