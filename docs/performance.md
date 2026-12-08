[kiln docs](README.md) › Performance

# Performance

kiln's own cost, measured against an instant in-memory driver so the database's time doesn't
hide it (`go test -run '^$' -bench . ./orm`), next to hand-written `database/sql` code:

| Operation (Apple M-series) | kiln | Hand-written | kiln's extra cost |
|---|---|---|---|
| `FindByID` | 0.9 µs, 21 allocs | 0.33 µs, 9 allocs | ~0.6 µs |
| `FindAll`, 100 rows | 18 µs, 323 allocs | 15 µs, 315 allocs | ~30 ns per row |
| `Insert` | 1.2 µs, 28 allocs | 0.39 µs, 13 allocs | ~0.8 µs |
| `Update` | 0.85 µs, 15 allocs | 0.19 µs, 5 allocs | ~0.7 µs |

A round trip to a real database takes 200–2,000 µs, so kiln adds well under 1% to a typical
query. On SQLite (`cd integration && go test -run '^$' -bench . -benchmem`), loading 1,000
rows takes the same time as hand-written code and allocates less (15.8k vs 16.8k).

## Against other Go ORMs

Two kinds of measurement, each library at its latest release (kiln v1.13.2, GORM v1.31.2,
ent v0.14.6, bun v1.3.0, rel v0.43.0). All times are per operation, in µs: **lower is better**.

1. **Latency, p50 and p99** (the most controlled test): every library shares one connection
   pool and driver, the libraries take turns in 20 rounds with the order rotated each round, and
   every operation is timed on its own: 20,000 per library per operation (1,000 for 100-row
   inserts).
2. **Throughput**: the [go-orm-benchmarks](https://github.com/efectn/go-orm-benchmarks) suite on
   PostgreSQL, and the same operations in a harness for MySQL and SQLite. Medians of 5 runs.

In short:

- **Reads and updates:** kiln had the lowest p99 of the ORMs for reads on all three databases,
  and for updates on PostgreSQL and MySQL, in both of two full runs (on SQLite its update p99 was
  the lowest in one run and the highest in the other: tail latency there is mostly GC timing).
  It had the lowest p50 for 100-row reads on all three. On single-row reads and writes every ORM is within
  a few µs of hand-written SQL, and kiln was first or second.
- **Batch inserts are kiln's weak spot.** In the tables below (v1.13.2) its 100-row insert was
  third on PostgreSQL and SQLite and last on MySQL (p50), because `InsertAll` always opened a
  transaction: two extra round trips (`BEGIN` and `COMMIT`). From v1.13.3 a batch that fits in
  one statement runs without one. Measured again with that change, kiln's 100-row insert went
  from 37% to 17% slower than hand-written SQL on PostgreSQL (now second of the ORMs, after
  bun), and from 55% to 18% on MySQL. MySQL still has one extra round trip, to read
  `auto_increment_increment` so every record gets the right id.
- **SQLite batches are deliberately split** into statements of about 256 values, so 100 rows
  of 8 columns need several, inside a transaction. Larger statements were slower in every size
  we measured (100 rows: 550 µs at 256 values, 660–770 µs at 512 to 32,766).

### Latency: p50 and p99

| PostgreSQL 18 | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 76 / 222 | 527 / 874 | **79** / **118** | 26 / **35** | **75** / **212** |
| GORM | 79 / 225 | 474 / 901 | 80 / 221 | 29 / 39 | 129 / 295 |
| ent | 78 / 224 | 545 / 937 | 80 / 221 | 30 / 41 | 90 / 256 |
| bun | **73** / **218** | **374** / **818** | 86 / 227 | **25** / 38 | 87 / 232 |
| *hand-written* | 74 / 219 | 386 / 732 | 75 / 212 | 24 / 32 | 74 / 169 |

| MariaDB 13 | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | **80** / 95 | 514 / 804 | **64** / **90** | **30** / **38** | **93** / **266** |
| GORM | 82 / 100 | **352** / 647 | 72 / 96 | 32 / 39 | 140 / 332 |
| ent | 81 / **95** | 406 / 748 | 70 / 99 | 35 / 43 | 111 / 305 |
| bun | 81 / 102 | 366 / **585** | 73 / 96 | 32 / 39 | 107 / 273 |
| *hand-written* | 78 / 93 | 332 / 615 | 71 / 100 | 29 / 37 | 92 / 192 |

| SQLite | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 18.2 / 40.5 | 252 / **514** | 11.9 / **17.7** | **6.5** / **11.9** | **49.8** / **139.7** |
| GORM | 20.0 / **39.2** | 224 / 688 | 13.5 / 45.3 | 7.8 / 15.3 | 96.2 / 237.0 |
| ent | 19.0 / 45.5 | 273 / 644 | 13.3 / 32.8 | 9.7 / 18.5 | 66.0 / 168.1 |
| bun | **17.8** / 41.0 | **211** / 1,772 | **11.5** / 35.6 | 7.4 / 16.4 | 62.8 / 154.5 |
| *hand-written* | 14.5 / 25.1 | 152 / 711 | 10.9 / 16.9 | 5.9 / 8.8 | 47.9 / 107.2 |

Each cell is p50 / p99; the lowest ORM value of each is in **bold**. The p99 is where garbage
collection pauses show, and those grow with allocations: kiln allocates the least of the full
ORMs on reads and updates (see below), which is why its p99 stays close to hand-written code.

### Throughput: PostgreSQL

### PostgreSQL

The go-orm-benchmarks suite, where each library opens its own connection (bun with its own
driver, GORM in simple-protocol mode). That is why its batch insert numbers differ from the
latency test above, where all libraries share one pgx driver:

| | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** v1.13.2 | **73** | **451** | **73** | **25** | **79** |
| ent v0.14.6 | 76 | 832 | 74 | 29 | 95 |
| bun v1.3.0 | 79 | 831 | 80 | 34 | 120 |
| GORM v1.31.2 | 84 | 1,242 | 82 | 39 | 143 |
| rel v0.43.0 | 102 | 1,002 | 106 | 31 | 167 |
| *pgx v5.13.0 (hand-written SQL)* | 72 | 281 | 67 | 23 | 58 |
| *sqlc (generated code, not an ORM)* | 67 | 287 | — | 23 | 61 |

Allocations per operation:

| | Insert | Update | Read one | Read 100 rows |
|---|---|---|---|---|
| **kiln** | 39 | 21 | 55 | 1,051 |
| ent | 97 | 98 | 143 | 2,033 |
| bun | 13 | 5 | 48 | 1,124 |
| GORM | 90 | 85 | 91 | 2,184 |
| rel | 45 | 45 | 47 | 2,552 |

How to read it:

- On PostgreSQL kiln was the fastest full ORM in all five operations, and its spread across runs was as
  small as any (Read one: 25–26 µs over 5 runs).
- On single-row work kiln is within a few µs of hand-written pgx: the network round trip
  dominates, as it should.
- Batched inserts are where hand-written code still wins clearly. In v1.13.2, measured here,
  `InsertAll` always opened a transaction, costing two extra round trips (`BEGIN` and `COMMIT`)
  that the pgx and sqlc versions skip. From v1.13.3 it skips them when the rows fit in one
  statement.
- sqlc's Update is left out: in this suite its insert doesn't read back the new id, so its
  update runs `WHERE id = 0` and changes no row. The same applies to the suite's `raw` entry.

### Throughput: MySQL / MariaDB

The suite only supports PostgreSQL, so MySQL and SQLite use a small harness that runs the
suite's operations with the same driver and pool for every library
([scripts/ormbench](../scripts/ormbench)). MariaDB 13, `go-sql-driver/mysql` with
`interpolateParams=true`:

| | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 88 | **413** | 89 | **30** | **97** |
| GORM | **82** | 526 | 85 | 33 | 144 |
| ent | 85 | 560 | 93 | 36 | 116 |
| bun | 93 | 484 | **81** | 32 | 112 |
| *hand-written `database/sql`* | 83 | 383 | 82 | 30 | 94 |

- Reads: kiln is within 4% of hand-written SQL, and the fastest ORM.
- Single-row writes: every library is within about 10% of the others, and that is less than
  the spread between runs (kiln's update ranged from 71 to 93 µs). The time is spent in
  MariaDB committing the row, not in the library.

### Throughput: SQLite

`modernc.org/sqlite`, a file database in WAL mode with `synchronous=NORMAL`, one connection:

| | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 20.3 | 275 | 12.7 | **6.7** | **54.5** |
| GORM | 26.7 | 251 | 14.8 | 8.3 | 101.7 |
| ent | 21.2 | 320 | 14.5 | 10.3 | 72.9 |
| bun | **20.2** | **230** | **12.5** | 8.1 | 68.3 |
| *hand-written `database/sql`* | 16.3 | 184 | 11.7 | 5.9 | 49.7 |

- With no network, library overhead shows the most here. kiln reads one row 17% faster than the
  next ORM, and 100 rows 20% faster.
- Batch inserts of 100 rows are kiln's weakest result on SQLite. kiln sends about 256 values per
  statement, which was the fastest size for 1,000 rows. At 100 rows that means three
  statements where bun and GORM send one.

### Setup

Apple M-series laptop, local servers (PostgreSQL 18, MariaDB 13), Go 1.26. Results vary by up to
10% between runs, so treat differences smaller than that as a tie. To reproduce them, see
[scripts/ormbench](../scripts/ormbench).

## How it stays fast

Nothing to configure:

- the column plan for each model is built once and cached, and row readers are pooled;
- plain fields (`string`, `int`, `int64`, `float64`, `bool`, `time.Time`) are written straight
  into the struct without temporary values; `NULL` still becomes the zero value;
- SQL is built in a pre-sized buffer, and quoted identifiers are cached;
- `InsertAll` sends rows in batches sized for each database, opens a transaction only when
  it needs more than one statement (or a hook or plugin must roll back with it), and still gives
  every record the id the database stored for it.

**Batched inserts.** `InsertAll` needs no options; it picks the fastest form per database.
Inserting 1,000 rows (local servers, Apple M-series):

| Database | How `InsertAll` sends rows | One by one (in a transaction) | `InsertAll` | Faster |
|---|---|---|---|---|
| PostgreSQL | multi-row `INSERT ... RETURNING` | 35–44 ms | 6–8 ms | 5–6× |
| MySQL / MariaDB | multi-row `INSERT`, ids from `LAST_INSERT_ID()` | 53–82 ms | 5–6 ms | 10–13× |
| SQLite | small multi-row `INSERT ... RETURNING` (~256 values each) | 17 ms | 5.2 ms | 3.3× |
| SQL Server | `MERGE ... OUTPUT`, up to 1,000 rows each | — | — | fewer round trips |

Inserts with `Cascade()` or an `OnConflict…` option (on auto-increment ids), and records whose ids
you set yourself on SQL Server, go row by row so every id stays correct.
Before/after insert hooks still run for every record.

**Plugins and unused features cost nothing.** With no plugins installed the numbers above are
unchanged. With a plugin that implements every hook, `FindByID` takes about 0.1 µs and one
allocation more, and `InsertAll` of 100 rows one allocation more (not one per row).
`orm/alloc_guard_test.go` fixes the allocation count of common operations, and CI fails when a
change raises it.

**Why reflection rather than generated scanning code?** With the optimisations above, the
remaining gap is a few hundred nanoseconds per query, less than any network round trip.
Generated code would make models harder to work with for a gain you would rarely measure.
If you need those last microseconds, the result cache removes the database trip entirely.

**Caching**: `FindByID` on local servers, in µs per call. Run it with
`PG_DSN=... MYSQL_DSN=... REDIS_ADDR=... go test -run '^$' -bench Caching -benchmem`:

| | No cache | `WithStmtCache` | `WithCache()` memory | `WithCache` Redis |
|---|---|---|---|---|
| SQLite | 10 | 10 | 4–6 | 29 |
| PostgreSQL | 31–37 | 31–36 | 4–6 | 30 |
| MariaDB | 58–88 | 31–42 | 4–7 | 34 |

A Redis hit costs a single round trip: the table versions and the entry are fetched together.
Redis gains the most on expensive queries (joins, aggregates, large lists) or when the
database is remote.
