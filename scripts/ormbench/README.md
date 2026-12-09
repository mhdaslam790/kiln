# Comparing kiln with other Go ORMs

The files here run kiln next to GORM, ent, bun and other libraries in the independent
[go-orm-benchmarks](https://github.com/efectn/go-orm-benchmarks) suite. They have
`//go:build ignore` because they build inside that suite, not inside kiln. The results are in
[docs/performance.md](../../docs/performance.md#against-other-go-orms).

| File | Copy it to | What it does |
|---|---|---|
| `kiln.go` | `bench/kiln.go` | kiln in the suite's own PostgreSQL benchmark |
| `latency.go` | `cmd/latency/main.go` | p50 and p99 per operation on PostgreSQL, MySQL/MariaDB or SQLite: every operation timed on its own, libraries taking turns in rotated order, one shared pool. The most controlled of the three. |
| `multidb.go` | `cmd/multidb/main.go` | The same five operations on MySQL/MariaDB or SQLite, for kiln, GORM, ent, bun and hand-written `database/sql`. The suite itself supports only PostgreSQL. |

When you copy them, remove the `//go:build ignore` line.

```sh
git clone https://github.com/efectn/go-orm-benchmarks && cd go-orm-benchmarks
# copy the files as above, then
go get github.com/mhdaslam790/kiln@latest gorm.io/gorm@latest gorm.io/driver/postgres@latest \
  gorm.io/driver/mysql@latest gorm.io/driver/sqlite@latest gorm.io/plugin/dbresolver@latest \
  gorm.io/gen@latest entgo.io/ent@latest github.com/uptrace/bun@latest \
  github.com/uptrace/bun/dialect/mysqldialect@latest github.com/uptrace/bun/dialect/sqlitedialect@latest \
  modernc.org/sqlite@latest golang.org/x/tools@latest
go mod tidy
```

Check that the binaries really contain those versions: the suite pins older ones, and a later
`go mod tidy` or `go get` can bring them back.

```sh
go build -o suite . && go version -m suite | grep -E 'kiln |gorm.io/gorm |entgo.io/ent |uptrace/bun |pgx/v5 '
```

Then add `"kiln": bench.CreateKiln()` to the map in `main.go` and `"kiln"` to
`defaultBenchmarkNames`, and run:

```sh
# PostgreSQL (the suite)
go run . -source "host=localhost user=postgres dbname=orm_bench sslmode=disable" \
  -orm=kiln -orm=gorm -orm=ent -orm=bun -orm=rel -orm=pgx -orm=sqlc

# MySQL / MariaDB
go run ./cmd/multidb -db mysql -dsn "root@tcp(localhost:3306)/orm_bench?parseTime=true&interpolateParams=true"

# Latency (p50/p99); -db postgres, mysql or sqlite, with the DSNs shown here
go run ./cmd/latency -db postgres -dsn "postgres://postgres@localhost:5432/orm_bench?sslmode=disable"

# SQLite
go run ./cmd/multidb -db sqlite \
  -dsn "file:bench.db?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)"
```

Each benchmark drops and recreates the `models` table, so use an empty database. Run each
benchmark several times and compare medians, because single runs vary by up to 10%, and run
everything you want to compare in one session on an idle machine: absolute times, batch
inserts most of all, can differ by 2× between days.

How `multidb` keeps the comparison fair:

- Every library gets the same `*sql.DB` driver and pool settings: 20 connections on MySQL, 1 on
  SQLite. GORM uses the suite's settings (`SkipDefaultTransaction`, no prepared statements).
- Every update changes a real value. MySQL skips writes that change nothing, which would make
  a library look faster than it is.
- The hand-written baseline reads back the inserted id, so its update and read benchmarks touch
  a real row. The suite's own `raw` and `sqlc` entries don't do this on PostgreSQL.
- On MySQL, use `interpolateParams=true`. Without it, the driver turns every query with
  parameters into three round trips (prepare, execute, close). Libraries that fill in values
  themselves, like bun, then look faster than hand-written SQL.
