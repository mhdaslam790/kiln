//go:build ignore

// Command latency times every single operation of kiln, GORM, ent, bun and
// hand-written database/sql, and reports p50 and p99 per library.
//
// The libraries share one *sql.DB (same driver, same pool) and run in
// alternating rounds with the order rotated each round, so they all see the
// same server conditions.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	entdialect "entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/efectn/go-orm-benchmarks/bench"
	entdb "github.com/efectn/go-orm-benchmarks/bench/ent"
	"github.com/efectn/go-orm-benchmarks/bench/ent/model"
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	kilndialect "github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/mysqldialect"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	gormmysql "gorm.io/driver/mysql"
	gormpg "gorm.io/driver/postgres"
	gormsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	_ "modernc.org/sqlite"
)

var (
	ctx    = context.Background()
	kind   = flag.String("db", "postgres", "postgres, mysql or sqlite")
	dsn    = flag.String("dsn", "", "data source name")
	rounds = flag.Int("rounds", 20, "rounds")
	perRnd = flag.Int("n", 1000, "single-row operations per library per round")
)

type ops struct {
	insert      func(m *bench.Model) error
	insertMulti func(ms []bench.Model) error
	update      func(m *bench.Model) error
	read        func(id int) error
	readSlice   func() error
}

var names = []string{"kiln", "gorm", "ent", "bun", "raw"}

func main() {
	flag.Parse()
	driver, conns := map[string]string{"postgres": "pgx", "mysql": "mysql", "sqlite": "sqlite"}[*kind], 20
	if *kind == "sqlite" {
		conns = 1
	}
	if driver == "" {
		fmt.Fprintln(os.Stderr, "-db must be postgres, mysql or sqlite")
		os.Exit(2)
	}
	db, err := sql.Open(driver, *dsn)
	check(err)
	db.SetMaxOpenConns(conns)
	db.SetMaxIdleConns(conns)
	check(createTable(db))

	libs := map[string]ops{
		"kiln": openKiln(db), "gorm": openGorm(db), "ent": openEnt(db), "bun": openBun(db), "raw": openRaw(db),
	}

	// Each library updates and reads its own row, so there is no lock contention.
	rows := map[string]*bench.Model{}
	for _, n := range names {
		m := bench.NewModel()
		check(libs["raw"].insert(m))
		rows[n] = m
	}
	for i := 0; i < 100; i++ { // rows for ReadSlice
		check(libs["raw"].insert(bench.NewModel()))
	}

	type op struct {
		name string
		n    int // operations per library per round
		fn   func(o ops, lib string) error
	}
	batch := make(map[string][]bench.Model)
	for _, n := range names {
		ms := make([]bench.Model, 100)
		for i := range ms {
			ms[i] = bench.NewModelAlt()
		}
		batch[n] = ms
	}
	opList := []op{
		{"Insert", *perRnd, func(o ops, lib string) error { m := bench.NewModel(); return o.insert(m) }},
		{"Insert 100 rows", *perRnd / 20, func(o ops, lib string) error {
			ms := batch[lib]
			for i := range ms {
				ms[i].Id = 0
			}
			return o.insertMulti(ms)
		}},
		{"Update", *perRnd, func(o ops, lib string) error { m := rows[lib]; m.Counter++; return o.update(m) }},
		{"Read one", *perRnd, func(o ops, lib string) error { return o.read(rows[lib].Id) }},
		{"Read 100 rows", *perRnd, func(o ops, lib string) error { return o.readSlice() }},
	}

	fmt.Printf("%s: %d rounds, libraries alternating, order rotated each round\n\n", *kind, *rounds)
	for _, o := range opList {
		samples := map[string][]time.Duration{}
		// warm up: connection pool, statement caches, kiln's model cache
		for _, n := range names {
			for i := 0; i < 50; i++ {
				check(o.fn(libs[n], n))
			}
		}
		runtime.GC()
		for r := 0; r < *rounds; r++ {
			order := append(append([]string{}, names[r%len(names):]...), names[:r%len(names)]...)
			for _, n := range order {
				s := samples[n]
				for i := 0; i < o.n; i++ {
					t := time.Now()
					err := o.fn(libs[n], n)
					s = append(s, time.Since(t))
					check(err)
				}
				samples[n] = s
			}
		}
		fmt.Printf("%s (%d samples per library)\n", o.name, len(samples["kiln"]))
		for _, n := range names {
			s := samples[n]
			sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
			p := func(q float64) float64 { return float64(s[int(q*float64(len(s)-1))].Nanoseconds()) / 1000 }
			fmt.Printf("  %-5s p50 %8.1f µs   p99 %8.1f µs\n", n, p(0.50), p(0.99))
		}
		fmt.Println()
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func createTable(db *sql.DB) error {
	right, idcol := `"right"`, "id SERIAL PRIMARY KEY"
	switch *kind {
	case "mysql":
		right, idcol = "`right`", "id INT AUTO_INCREMENT PRIMARY KEY"
	case "sqlite":
		idcol = "id INTEGER PRIMARY KEY AUTOINCREMENT"
	}
	for _, s := range []string{
		"DROP TABLE IF EXISTS models",
		"CREATE TABLE models (" + idcol + ", name TEXT NOT NULL, title TEXT NOT NULL, fax TEXT NOT NULL, web TEXT NOT NULL, age INT NOT NULL, " + right + " BOOLEAN NOT NULL, counter BIGINT NOT NULL)",
	} {
		if _, err := db.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func openKiln(db *sql.DB) ops {
	d := map[string]kilndialect.Dialect{"postgres": kilndialect.Postgres(), "mysql": kilndialect.MySQL(), "sqlite": kilndialect.SQLite()}[*kind]
	r := orm.For[bench.Model](orm.Open(db, d))
	return ops{
		insert:      func(m *bench.Model) error { return r.Insert(ctx, m) },
		insertMulti: func(ms []bench.Model) error { return r.InsertAll(ctx, ms) },
		update:      func(m *bench.Model) error { return r.Update(ctx, m) },
		read:        func(id int) error { _, err := r.FindByID(ctx, id); return err },
		readSlice:   func() error { _, err := r.FindAll(ctx, q.Gt("id", 0), q.Limit(100)); return err },
	}
}

func openGorm(db *sql.DB) ops {
	var dl gorm.Dialector
	switch *kind {
	case "postgres":
		dl = gormpg.New(gormpg.Config{Conn: db})
	case "mysql":
		dl = gormmysql.New(gormmysql.Config{Conn: db, SkipInitializeWithVersion: true})
	default:
		dl = gormsqlite.Dialector{DriverName: "sqlite", Conn: db}
	}
	g, err := gorm.Open(dl, &gorm.Config{SkipDefaultTransaction: true, Logger: logger.Discard})
	check(err)
	return ops{
		insert:      func(m *bench.Model) error { return g.Create(m).Error },
		insertMulti: func(ms []bench.Model) error { return g.Create(&ms).Error },
		update:      func(m *bench.Model) error { return g.Model(m).Updates(m).Error },
		read:        func(id int) error { var m bench.Model; return g.Take(&m, id).Error },
		readSlice: func() error {
			var ms []bench.Model
			return g.Where("id > ?", 0).Limit(100).Find(&ms).Error
		},
	}
}

func openEnt(db *sql.DB) ops {
	d := map[string]string{"postgres": entdialect.Postgres, "mysql": entdialect.MySQL, "sqlite": entdialect.SQLite}[*kind]
	c := entdb.NewClient(entdb.Driver(entsql.OpenDB(d, db)))
	create := func(m *bench.Model) *entdb.ModelCreate {
		return c.Model.Create().SetName(m.Name).SetTitle(m.Title).SetFax(m.Fax).
			SetWeb(m.Web).SetAge(m.Age).SetRight(m.Right).SetCounter(m.Counter)
	}
	return ops{
		insert: func(m *bench.Model) error {
			e, err := create(m).Save(ctx)
			if err == nil {
				m.Id = e.ID
			}
			return err
		},
		insertMulti: func(ms []bench.Model) error {
			bulk := make([]*entdb.ModelCreate, len(ms))
			for i := range ms {
				bulk[i] = create(&ms[i])
			}
			_, err := c.Model.CreateBulk(bulk...).Save(ctx)
			return err
		},
		update: func(m *bench.Model) error {
			_, err := c.Model.Update().Where(model.IDEQ(m.Id)).SetName(m.Name).SetTitle(m.Title).
				SetFax(m.Fax).SetWeb(m.Web).SetAge(m.Age).SetRight(m.Right).SetCounter(m.Counter).Save(ctx)
			return err
		},
		read: func(id int) error { _, err := c.Model.Query().Where(model.IDEQ(id)).First(ctx); return err },
		readSlice: func() error {
			_, err := c.Model.Query().Where(model.IDGT(0)).Unique(false).Limit(100).All(ctx)
			return err
		},
	}
}

func openBun(db *sql.DB) ops {
	var b *bun.DB
	switch *kind {
	case "postgres":
		b = bun.NewDB(db, pgdialect.New())
	case "mysql":
		b = bun.NewDB(db, mysqldialect.New())
	default:
		b = bun.NewDB(db, sqlitedialect.New())
	}
	return ops{
		insert:      func(m *bench.Model) error { _, err := b.NewInsert().Model(m).Exec(ctx); return err },
		insertMulti: func(ms []bench.Model) error { _, err := b.NewInsert().Model(&ms).Exec(ctx); return err },
		update:      func(m *bench.Model) error { _, err := b.NewUpdate().Model(m).WherePK().Exec(ctx); return err },
		read: func(id int) error {
			m := bench.Model{Id: id}
			return b.NewSelect().Model(&m).WherePK().Scan(ctx)
		},
		readSlice: func() error {
			var ms []bench.Model
			return b.NewSelect().Model(&ms).Where("id > ?", 0).Limit(100).Scan(ctx)
		},
	}
}

// openRaw is hand-written database/sql: the baseline.
func openRaw(db *sql.DB) ops {
	pg := *kind == "postgres"
	right := `"right"`
	if *kind == "mysql" {
		right = "`right`"
	}
	n := 0
	ph := func() string { // next placeholder
		n++
		if pg {
			return fmt.Sprintf("$%d", n)
		}
		return "?"
	}
	phs := func(k int) string {
		p := make([]string, k)
		for i := range p {
			p[i] = ph()
		}
		return strings.Join(p, ", ")
	}
	cols := "name, title, fax, web, age, " + right + ", counter"
	n = 0
	insertSQL := "INSERT INTO models (" + cols + ") VALUES (" + phs(7) + ")"
	if pg {
		insertSQL += " RETURNING id"
	}
	n = 0
	vals := make([]string, 100)
	for i := range vals {
		vals[i] = "(" + phs(7) + ")"
	}
	multiSQL := "INSERT INTO models (" + cols + ") VALUES " + strings.Join(vals, ", ")
	n = 0
	sets := []string{}
	for _, c := range strings.Split(cols, ", ") {
		sets = append(sets, c+" = "+ph())
	}
	updateSQL := "UPDATE models SET " + strings.Join(sets, ", ") + " WHERE id = " + ph()
	n = 0
	selectSQL := "SELECT id, " + cols + " FROM models WHERE id = " + ph()
	n = 0
	sliceSQL := "SELECT id, " + cols + " FROM models WHERE id > " + ph() + " LIMIT 100"
	scan := func(s interface{ Scan(...any) error }, m *bench.Model) error {
		return s.Scan(&m.Id, &m.Name, &m.Title, &m.Fax, &m.Web, &m.Age, &m.Right, &m.Counter)
	}
	return ops{
		insert: func(m *bench.Model) error {
			args := []any{m.Name, m.Title, m.Fax, m.Web, m.Age, m.Right, m.Counter}
			if pg {
				return db.QueryRowContext(ctx, insertSQL, args...).Scan(&m.Id)
			}
			res, err := db.ExecContext(ctx, insertSQL, args...)
			if err != nil {
				return err
			}
			id, err := res.LastInsertId()
			m.Id = int(id)
			return err
		},
		insertMulti: func(ms []bench.Model) error {
			args := make([]any, 0, len(ms)*7)
			for _, m := range ms {
				args = append(args, m.Name, m.Title, m.Fax, m.Web, m.Age, m.Right, m.Counter)
			}
			_, err := db.ExecContext(ctx, multiSQL, args...)
			return err
		},
		update: func(m *bench.Model) error {
			_, err := db.ExecContext(ctx, updateSQL, m.Name, m.Title, m.Fax, m.Web, m.Age, m.Right, m.Counter, m.Id)
			return err
		},
		read: func(id int) error {
			var m bench.Model
			return scan(db.QueryRowContext(ctx, selectSQL, id), &m)
		},
		readSlice: func() error {
			rows, err := db.QueryContext(ctx, sliceSQL, 0)
			if err != nil {
				return err
			}
			defer rows.Close()
			ms := make([]bench.Model, 0, 100)
			for rows.Next() {
				var m bench.Model
				if err := scan(rows, &m); err != nil {
					return err
				}
				ms = append(ms, m)
			}
			return rows.Err()
		},
	}
}
