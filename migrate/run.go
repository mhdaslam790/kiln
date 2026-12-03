package migrate

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/mhdaslam790/kiln/orm"
)

// Seeder runs data seeders by name, or all of them when no names are given.
// *seed.Set implements it.
type Seeder interface {
	Run(ctx context.Context, db *orm.DB, names ...string) error
}

// Run executes one migrate command against db, printing to stdout. It is
// the body of the runner that `kiln init` generates (cmd/migrate), so a
// runner only has to open the database:
//
//	db, err := database.Connect(ctx)
//	if err != nil { ... }
//	defer db.Close()
//	return migrate.Run(ctx, db, migrations.Set.List(), &seeds.Set, os.Args[1:])
//
// args[0] is the command (default up):
//
//	up         apply all pending migrations
//	down [n]   roll back the last n migrations (default 1); also "rollback"
//	redo       roll back and re-apply the latest migration
//	status     list migrations and whether they are applied
//	sql        print the SQL of pending migrations without running it
//	seed [name...]  run all seeders, or the named ones (seeds may be nil)
//
// opts configure the Migrator; by default it logs each migration to stdout.
func Run(ctx context.Context, db *orm.DB, migrations []Migration, seeds Seeder, args []string, opts ...Option) error {
	return run(ctx, os.Stdout, db, migrations, seeds, args, opts)
}

func run(ctx context.Context, w io.Writer, db *orm.DB, migrations []Migration, seeds Seeder, args []string, opts []Option) error {
	opts = append([]Option{WithLog(func(f string, a ...any) { fmt.Fprintf(w, f+"\n", a...) })}, opts...)
	m := New(db, migrations, opts...)

	cmd := "up"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "up":
		applied, err := m.Up(ctx)
		if err == nil && len(applied) == 0 {
			fmt.Fprintln(w, "nothing to migrate")
		}
		return err
	case "down", "rollback":
		n := 1
		if len(args) > 1 {
			var err error
			if n, err = strconv.Atoi(args[1]); err != nil || n < 1 {
				return fmt.Errorf("invalid count %q", args[1])
			}
		}
		rolled, err := m.Down(ctx, n)
		if err == nil && len(rolled) == 0 {
			fmt.Fprintln(w, "nothing to roll back")
		}
		return err
	case "redo":
		return m.Redo(ctx)
	case "status":
		st, err := m.Status(ctx)
		if err != nil {
			return err
		}
		for _, s := range st {
			state := "pending"
			switch {
			case s.Missing:
				state = "MISSING FROM CODE"
			case s.Applied:
				state = "applied " + s.AppliedAt.Format("2006-01-02 15:04:05")
				if s.Changed {
					state += "  CHANGED SINCE APPLIED"
				}
			}
			fmt.Fprintf(w, "%d  %-40s %s\n", s.Version, s.Name, state)
		}
		return nil
	case "seed":
		if seeds == nil {
			return fmt.Errorf("no seeders configured")
		}
		return seeds.Run(ctx, db, args[1:]...)
	case "sql":
		pending, err := m.Pending(ctx)
		if err != nil {
			return err
		}
		for _, mg := range pending {
			stmts, err := m.SQL(mg, true)
			if err != nil {
				return err
			}
			fmt.Fprintf(w, "-- %d_%s\n", mg.Version, mg.Name)
			for _, s := range stmts {
				fmt.Fprintln(w, s+";")
			}
		}
		return nil
	}
	return fmt.Errorf("unknown command %q (use up, down [n], redo, status, sql, seed)", cmd)
}
