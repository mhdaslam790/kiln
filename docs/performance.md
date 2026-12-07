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

How it stays fast, with nothing to configure:

- the column plan for each model is built once and cached, and row readers are pooled;
- plain fields (`string`, `int`, `int64`, `float64`, `bool`, `time.Time`) are written straight
  into the struct without temporary values; `NULL` still becomes the zero value;
- SQL is built in a pre-sized buffer, and quoted identifiers are cached;
- `InsertAll` sends rows in batches inside one transaction, sized for each database, and still
  gives every record the id the database stored for it.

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
