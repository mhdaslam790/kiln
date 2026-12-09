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

Two kinds of measurement, all in one session, with kiln v1.13.3 and each other library at its
latest release (GORM v1.31.2, ent v0.14.6, bun v1.3.0, rel v0.43.0, pgx v5.13.0). All times are
per operation, in µs: **lower is better**.

1. **Latency, p50 and p99** (the most controlled test): every library shares one connection
   pool and driver, the libraries take turns in 20 rounds with the order rotated each round, and
   every operation is timed on its own: 20,000 per library per operation (1,000 for 100-row
   inserts). Background load on the machine hits every library equally.
2. **Throughput**: the [go-orm-benchmarks](https://github.com/efectn/go-orm-benchmarks) suite on
   PostgreSQL, and the same operations in a harness for MySQL and SQLite. Medians of 5 runs.
   Each library runs on its own for a few seconds, so a busy moment on the machine can favour
   one library over another; compare libraries within a table, not with other measurements.

In short:

- **Reading many rows is where kiln stands out.** Its 100-row reads had the lowest p50 and p99
  of the ORMs on all three databases, within 5% of hand-written SQL (PostgreSQL: 74 µs, the
  other ORMs 84–127). In the throughput tests it was the fastest ORM at reads on all three.
- **Single-row reads and writes:** every ORM is within a few µs of hand-written SQL, because the
  round trip to the database dominates. kiln's single-row reads were the fastest or tied for it,
  but the margins are small.
- **Updates:** on PostgreSQL kiln's update p99 was the lowest by far (149 µs, the other ORMs
  205–216). It was even below hand-written SQL (188): p99 at this level is mostly garbage
  collection timing, and kiln allocates little on updates. On MySQL every ORM's update p99 is
  within 5 µs; on SQLite the order changes between runs.
- **Batch inserts are kiln's weakest operation.** Its 100-row insert is second of the ORMs on
  PostgreSQL (after bun, ahead of GORM and ent) and third on MySQL and SQLite. It trails
  hand-written SQL by about 100 µs on PostgreSQL and 190 µs on MySQL, mostly kiln's own work per
  batch (collecting 700 values and reading back the ids) plus, on MySQL, one extra query.
- **v1.13.3 made batches faster.** Up to v1.13.2 `InsertAll` always opened a transaction, two
  extra round trips (`BEGIN` and `COMMIT`); from v1.13.3 a batch that fits in one statement runs
  without one. Timed batch by batch against the old pattern, the new one is about 20% faster on
  PostgreSQL and 16% on MariaDB.
- **On MySQL** kiln reads `auto_increment_increment` before a batch (about 50 µs), so every
  record gets the right id even on Galera or multi-primary setups; GORM assumes ids go up by 1.
- **On SQLite** kiln splits a batch into statements of about 256 values, inside a transaction,
  so 100 rows of 8 columns take several statements where GORM and bun send one. In this run
  GORM's single statement was faster (225 vs 251 µs), so the split size is being re-measured.

### Latency: p50 and p99

| PostgreSQL 18 | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 76 / **220** | 685 / 2,389 | **76** / **149** | 26 / **35** | **74** / **220** |
| GORM | 78 / 225 | 762 / 2,367 | 79 / 205 | 28 / 39 | 127 / 292 |
| ent | 77 / 224 | 981 / 3,044 | 79 / 212 | 29 / 56 | 88 / 245 |
| bun | **74** / 223 | **571** / **1,681** | 84 / 216 | **25** / 36 | 84 / 242 |
| *hand-written* | 74 / 219 | 583 / 2,114 | 75 / 188 | 24 / 32 | 72 / 171 |

| MariaDB 13 | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 87 / **217** | 1,005 / 1,677 | 85 / 106 | **30** / **39** | **96** / **253** |
| GORM | **85** / 222 | 944 / 1,623 | 86 / 107 | 32 / 41 | 139 / 292 |
| ent | 86 / 222 | 1,125 / 2,388 | 87 / 109 | 35 / 44 | 110 / 265 |
| bun | 87 / 227 | **873** / **1,509** | **83** / **104** | 32 / 41 | 106 / 266 |
| *hand-written* | 85 / 215 | 812 / 1,390 | 82 / 101 | 30 / 37 | 94 / 184 |

| SQLite | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 18.0 / 57.1 | 251 / 977 | 11.4 / **16.5** | **6.5** / **10.6** | **49.9** / **143.7** |
| GORM | 19.9 / **45.5** | 225 / **582** | 13.1 / 25.3 | 7.8 / 15.2 | 95.4 / 265.3 |
| ent | 19.0 / 108.6 | 276 / 666 | 12.8 / 23.3 | 9.8 / 16.8 | 66.2 / 210.0 |
| bun | **17.7** / 119.8 | **212** / 1,420 | **11.1** / 23.0 | 7.4 / 16.5 | 62.2 / 180.9 |
| *hand-written* | 14.2 / 105.3 | 152 / 525 | 10.5 / 13.6 | 5.9 / 8.7 | 47.8 / 128.9 |

Each cell is p50 / p99; the lowest ORM value of each is in **bold**. The p99 is where garbage
collection pauses show, and those grow with allocations: kiln allocates the least of the full
ORMs on reads and updates (see below), which is why its p99 stays close to hand-written code.

### Throughput: PostgreSQL

The go-orm-benchmarks suite, where each library opens its own connection (bun with its own
driver, GORM in simple-protocol mode), so its numbers differ from the latency test above, where
all libraries share one pgx driver:

| | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 86 | **751** | 82 | **25** | **78** |
| ent | **82** | 1,055 | **79** | 29 | 94 |
| bun | 85 | 1,018 | 84 | 35 | 118 |
| GORM | 87 | 1,520 | 86 | 38 | 142 |
| rel | 107 | 1,231 | 107 | 31 | 167 |
| *pgx (hand-written SQL)* | 82 | 300 | 83 | 23 | 56 |
| *sqlc (generated code, not an ORM)* | 83 | 322 | — | 23 | 61 |

Allocations per operation:

| | Insert | Update | Read one | Read 100 rows |
|---|---|---|---|---|
| **kiln** | 39 | 21 | 55 | 1,051 |
| ent | 97 | 98 | 143 | 2,033 |
| bun | 13 | 5 | 48 | 1,124 |
| GORM | 90 | 85 | 91 | 2,184 |
| rel | 45 | 45 | 47 | 2,552 |

How to read it:

- kiln was the fastest ORM at 100-row inserts and at reads, with the smallest spread across
  runs (Read one: 25 µs in all 5). On single-row writes every ORM except rel is within about
  5 µs of the others and of hand-written pgx: the network round trip dominates, as it should.
- Batched inserts are where hand-written code still wins clearly. The suite's pgx entry uses
  PostgreSQL's `COPY` protocol, which isn't available through `database/sql` and doesn't return
  the new ids; the ORMs all fill in each record's id.
- sqlc's Update is left out: in this suite its insert doesn't read back the new id, so its
  update runs `WHERE id = 0` and changes no row. The same applies to the suite's `raw` entry.

### Throughput: MySQL / MariaDB

The suite only supports PostgreSQL, so MySQL and SQLite use a small harness that runs the
suite's operations with the same driver and pool for every library
([scripts/ormbench](../scripts/ormbench)). MariaDB 13, `go-sql-driver/mysql` with
`interpolateParams=true`:

| | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | 86 | 491 | 84 | **30** | **100** |
| GORM | 88 | 535 | 84 | 33 | 147 |
| ent | 87 | 630 | 91 | 36 | 116 |
| bun | **85** | **466** | **81** | 32 | 111 |
| *hand-written `database/sql`* | 86 | 427 | 81 | 29 | 95 |

- Reads: kiln is within 5% of hand-written SQL, and the fastest ORM.
- Single-row writes: every library is within a few µs of the others. The time is spent in
  MariaDB committing the row, not in the library.

### Throughput: SQLite

`modernc.org/sqlite`, a file database in WAL mode with `synchronous=NORMAL`, one connection:

| | Insert | Insert 100 rows | Update | Read one | Read 100 rows |
|---|---|---|---|---|---|
| **kiln** | **20.0** | 273 | 12.6 | **6.7** | **54.3** |
| GORM | 26.1 | 247 | 14.5 | 8.3 | 101.3 |
| ent | 21.0 | 316 | 14.4 | 10.3 | 72.4 |
| bun | **20.0** | **229** | **12.4** | 8.0 | 66.8 |
| *hand-written `database/sql`* | 16.1 | 170 | 11.5 | 5.9 | 49.8 |

- With no network, library overhead shows the most here. kiln reads one row 16% faster than the
  next ORM, and 100 rows 19% faster.
- 100-row inserts are kiln's weakest result on SQLite: it sends several statements where bun
  and GORM send one (see above).

### Setup

Apple M-series laptop, local servers (PostgreSQL 18, MariaDB 13), Go 1.26. Results vary by up to
10% between runs, and absolute times vary more between days (batch inserts most, since they
wait on the disk), so treat differences smaller than that as a tie and compare libraries only
within one table. To reproduce them, see [scripts/ormbench](../scripts/ormbench).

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
