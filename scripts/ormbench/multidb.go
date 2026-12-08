//go:build ignore

// Command multidb runs the go-orm-benchmarks operations on MySQL/MariaDB or
// SQLite. Every library gets a *sql.DB from the same driver, with the same
// pool settings, and the table is recreated before each library.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"testing"

	entdialect "entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/efectn/go-orm-benchmarks/bench"
	entdb "github.com/efectn/go-orm-benchmarks/bench/ent"
	"github.com/efectn/go-orm-benchmarks/bench/ent/model"
	_ "github.com/go-sql-driver/mysql"
	kilndialect "github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/mysqldialect"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	gormmysql "gorm.io/driver/mysql"
	gormsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	_ "modernc.org/sqlite"
)

var (
	ctx    = context.Background()
	kind   = flag.String("db", "mysql", "mysql or sqlite")
	dsn    = flag.String("dsn", "", "data source name")
	conns  = 1
	driver string
)

// A library under test: open builds it on db, ops run the five operations.
type lib struct {
	name string
	open func(db *sql.DB) (ops, error)
}

type ops struct {
	insert      func(m *bench.Model) error
	insertMulti func(ms []bench.Model) error
	update      func(m *bench.Model) error
	read        func(id int) error
	readSlice   func() error
}

func main() {
	flag.Parse()
	switch *kind {
	case "mysql":
		driver, conns = "mysql", 20
	case "sqlite":
		driver, conns = "sqlite", 1
	default:
		fmt.Fprintln(os.Stderr, "-db must be mysql or sqlite")
		os.Exit(2)
	}
	libs := []lib{
		{"kiln", openKiln}, {"gorm", openGorm}, {"ent", openEnt}, {"bun", openBun}, {"raw", openRaw},
	}
	rand.Shuffle(len(libs), func(i, j int) { libs[i], libs[j] = libs[j], libs[i] })

	results := map[string][]string{}
	order := []string{"Insert", "InsertMulti", "Update", "Read", "ReadSlice"}
	for _, l := range libs {
		for op, line := range run(l) {
			results[op] = append(results[op], line)
		}
	}
	for _, op := range order {
		fmt.Println(op)
		for _, line := range results[op] {
			fmt.Println(line)
		}
		fmt.Println()
	}
}

func run(l lib) map[string]string {
	out := map[string]string{}
	db, err := sql.Open(driver, *dsn)
	if err != nil {
		panic(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(conns)
	db.SetMaxIdleConns(conns)
	if err := createTable(db); err != nil {
		panic(err)
	}
	o, err := l.open(db)
	if err != nil {
		panic(fmt.Sprintf("%s: %v", l.name, err))
	}

	bench1 := func(op string, fn func(b *testing.B) error) {
		var failed error
		r := testing.Benchmark(func(b *testing.B) {
			if err := fn(b); err != nil {
				failed = err
				b.SkipNow()
			}
		})
		if failed != nil {
			out[op] = fmt.Sprintf("%s:\tERROR %v", l.name, failed)
			return
		}
		out[op] = fmt.Sprintf("%s:\t%d\t%d ns/op\t%d B/op\t%d allocs/op", l.name, r.N, r.NsPerOp(), r.AllocedBytesPerOp(), r.AllocsPerOp())
	}

	bench1("Insert", func(b *testing.B) error {
		m := bench.NewModel()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			m.Id = 0
			if err := o.insert(m); err != nil {
				return err
			}
		}
		return nil
	})
	bench1("InsertMulti", func(b *testing.B) error {
		ms := make([]bench.Model, 100)
		for i := range ms {
			ms[i] = bench.NewModelAlt()
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			for j := range ms {
				ms[j].Id = 0
			}
			if err := o.insertMulti(ms); err != nil {
				return err
			}
		}
		return nil
	})
	bench1("Update", func(b *testing.B) error {
		m := bench.NewModel()
		if err := o.insert(m); err != nil {
			return err
		}
		if m.Id == 0 {
			return errors.New("insert did not set the id")
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			m.Counter++ // a real change every time (MySQL skips no-op writes)
			if err := o.update(m); err != nil {
				return err
			}
		}
		return nil
	})
	bench1("Read", func(b *testing.B) error {
		m := bench.NewModel()
		m.Id = 0
		if err := o.insert(m); err != nil {
			return err
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := o.read(m.Id); err != nil {
				return err
			}
		}
		return nil
	})
	bench1("ReadSlice", func(b *testing.B) error {
		m := bench.NewModel()
		for i := 0; i < 100; i++ {
			m.Id = 0
			if err := o.insert(m); err != nil {
				return err
			}
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := o.readSlice(); err != nil {
				return err
			}
		}
		return nil
	})
	return out
}

func createTable(db *sql.DB) error {
	var stmts []string
	if *kind == "mysql" {
		stmts = []string{
			"DROP TABLE IF EXISTS models",
			"CREATE TABLE models (id INT AUTO_INCREMENT PRIMARY KEY, name TEXT NOT NULL, title TEXT NOT NULL, fax TEXT NOT NULL, web TEXT NOT NULL, age INT NOT NULL, `right` BOOLEAN NOT NULL, counter BIGINT NOT NULL)",
		}
	} else {
		stmts = []string{
			"DROP TABLE IF EXISTS models",
			`CREATE TABLE models (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, title TEXT NOT NULL, fax TEXT NOT NULL, web TEXT NOT NULL, age INTEGER NOT NULL, "right" BOOLEAN NOT NULL, counter BIGINT NOT NULL)`,
		}
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func openKiln(db *sql.DB) (ops, error) {
	d := kilndialect.MySQL()
	if *kind == "sqlite" {
		d = kilndialect.SQLite()
	}
	r := orm.For[bench.Model](orm.Open(db, d))
	return ops{
		insert:      func(m *bench.Model) error { return r.Insert(ctx, m) },
		insertMulti: func(ms []bench.Model) error { return r.InsertAll(ctx, ms) },
		update:      func(m *bench.Model) error { return r.Update(ctx, m) },
		read:        func(id int) error { _, err := r.FindByID(ctx, id); return err },
		readSlice:   func() error { _, err := r.FindAll(ctx, q.Gt("id", 0), q.Limit(100)); return err },
	}, nil
}

func openGorm(db *sql.DB) (ops, error) {
	var dl gorm.Dialector
	if *kind == "mysql" {
		dl = gormmysql.New(gormmysql.Config{Conn: db})
	} else {
		dl = gormsqlite.Dialector{DriverName: "sqlite", Conn: db}
	}
	g, err := gorm.Open(dl, &gorm.Config{SkipDefaultTransaction: true, Logger: logger.Discard})
	if err != nil {
		return ops{}, err
	}
	return ops{
		insert:      func(m *bench.Model) error { return g.Create(m).Error },
		insertMulti: func(ms []bench.Model) error { return g.Create(&ms).Error },
		update:      func(m *bench.Model) error { return g.Model(m).Updates(m).Error },
		read:        func(id int) error { var m bench.Model; return g.Take(&m, id).Error },
		readSlice: func() error {
			var ms []bench.Model
			return g.Where("id > ?", 0).Limit(100).Find(&ms).Error
		},
	}, nil
}

func openEnt(db *sql.DB) (ops, error) {
	d := entdialect.MySQL
	if *kind == "sqlite" {
		d = entdialect.SQLite
	}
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
	}, nil
}

func openBun(db *sql.DB) (ops, error) {
	var b *bun.DB
	if *kind == "mysql" {
		b = bun.NewDB(db, mysqldialect.New())
	} else {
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
	}, nil
}

// openRaw is hand-written database/sql: the baseline.
func openRaw(db *sql.DB) (ops, error) {
	right := "`right`"
	if *kind == "sqlite" {
		right = `"right"`
	}
	cols := "name, title, fax, web, age, " + right + ", counter"
	insertSQL := "INSERT INTO models (" + cols + ") VALUES (?, ?, ?, ?, ?, ?, ?)"
	multi := "INSERT INTO models (" + cols + ") VALUES "
	for i := 0; i < 100; i++ {
		if i > 0 {
			multi += ", "
		}
		multi += "(?, ?, ?, ?, ?, ?, ?)"
	}
	updateSQL := "UPDATE models SET name = ?, title = ?, fax = ?, web = ?, age = ?, " + right + " = ?, counter = ? WHERE id = ?"
	selectSQL := "SELECT id, " + cols + " FROM models WHERE id = ?"
	sliceSQL := "SELECT id, " + cols + " FROM models WHERE id > ? LIMIT 100"
	scan := func(s interface{ Scan(...any) error }, m *bench.Model) error {
		return s.Scan(&m.Id, &m.Name, &m.Title, &m.Fax, &m.Web, &m.Age, &m.Right, &m.Counter)
	}
	return ops{
		insert: func(m *bench.Model) error {
			res, err := db.ExecContext(ctx, insertSQL, m.Name, m.Title, m.Fax, m.Web, m.Age, m.Right, m.Counter)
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
			_, err := db.ExecContext(ctx, multi, args...)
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
	}, nil
}
