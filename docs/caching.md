[kiln docs](README.md) › Caching

# Caching

kiln has two caches. **Both are off by default**. You turn each one on when you open
the database.

| | Prepared statement cache | Query result cache |
|---|---|---|
| Turn on | `orm.WithStmtCache(64)` | `orm.WithCache(...)` **and** `orm.Cached(ctx, ttl)` per query |
| What it saves | The database parsing and planning the same SQL again | The whole trip to the database |
| Results | Always fresh | Served from the cache until a write or the TTL invalidates them |
| Helps most | MySQL / MariaDB (one round trip instead of three) | Hot, repeated reads: lookups, lists, counts |

### Query result cache

**1. Turn it on** when connecting. The in-memory store is the default:

```go
db, err := orm.Connect(ctx, "pgx", dsn, dialect.Postgres(),
	orm.WithCache(), // in-memory LRU: 10,000 entries / 64 MiB
)
```

Or choose and tune the store:

```go
import "github.com/mhdaslam790/kiln/cache"

orm.WithCache(
	orm.CacheStore(cache.NewMemory(cache.MaxEntries(50_000), cache.MaxBytes(256<<20))),
	orm.CacheTTL(5*time.Minute), // default expiry (1 minute if not set)
)
```

To share the cache between several app instances, use **Redis**:

```sh
go get github.com/mhdaslam790/kiln/cache/rediscache github.com/redis/go-redis/v9
```

```go
import (
	"github.com/redis/go-redis/v9"
	"github.com/mhdaslam790/kiln/cache/rediscache"
)

rdb := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
db, err := orm.Connect(ctx, "pgx", dsn, dialect.Postgres(),
	orm.WithCache(
		orm.CacheStore(rediscache.New(rdb)), // single node, sentinel or cluster client
		orm.CachePrefix("myapp:"),           // namespace keys (default "kiln:")
		orm.CacheOnError(func(ctx context.Context, err error) { log.Println("cache:", err) }),
	))
```

**2. Mark the reads you want cached** with `orm.Cached`. Reads without it always go to
the database:

```go
ctx := orm.Cached(ctx, 10*time.Minute) // 0 = the default TTL

u, err := users.FindByID(ctx, 42)                     // cached
list, err := users.FindAll(ctx, q.Eq("active", true)) // cached separately (other SQL/args)
n, err := users.Count(ctx)
page, err := users.Paginate(ctx, 1, 20)
err = users.Preload(ctx, &u, "Posts")                 // preloads are cached too

u, err = users.FindByID(orm.NoCache(ctx), 42)         // skip the cache for this call
```

The same flag works for `Find`, `FindAll`, `FindByID`, `Count`, `Exists`, `Paginate`,
`Preload`, `Select` and `Query`.

**How invalidation works.** Each cached entry records which tables it read: the main
table, joined tables and sub-query tables. Every table has a version. Any write through
the ORM gives the table a new version, which makes every entry that read it stale. This
covers `Insert`, `InsertAll`, `Update`, `Save`, `Delete`, `Restore`, `UpdateAny`,
`DeleteAny`, `Link`, `Unlink` and cascades. So after
`users.Update(ctx, &u)`, the next cached read of `users` goes to the database. Cached
`posts` queries stay valid.

- **Transactions:** reads inside `db.Transaction` always go to the database. Writes
  invalidate only **after commit**, so other requests never cache rows that might still
  be rolled back. A rollback invalidates nothing. If `COMMIT` fails because the
  connection was lost, kiln can't know whether it committed, so it invalidates anyway.
- **Read replicas** (`WithReplicas`): for 5 seconds after a write, cached reads of that
  table refill from the **primary**. A replica that hasn't received the write yet would
  otherwise put the old rows in the cache, where they'd stay until the TTL ran out, long
  after the replica caught up. Later refills use replicas as usual. If your replicas can lag
  more than that, raise it: `orm.CacheReplicaLag(30*time.Second)`. Write times come from
  the clock of the app instance that wrote, so with Redis keep instance clocks in sync.
- **Writes the ORM can't see:** raw `db.Exec`, other services and manual SQL. Call
  `db.InvalidateTables(ctx, "users")`, or rely on the TTL.
- **Raw SQL reads** are cached only when you name their tables:
  `db.Query(orm.Cached(ctx, 0, "users", "orders"), &rows, "SELECT ...")`. Name extra
  tables in the same way when a `q.Expr` fragment reads another table.
- **Many identical misses at once** share a single database query.
- **Invalidation finishes even if the request ends.** A write that committed always
  invalidates, even when its `ctx` is cancelled or times out right after the write. The
  store's own timeouts stop a stuck call (go-redis: 3s).
- **Store failures never fail a query.** If Redis is down, reads fall back to the
  database and `CacheOnError` is called.
- **Hooks see cache hits:** `orm.Event.Cached` is true, and `WithLogger` logs `cached=true`.

> **Memory or Redis?** The memory store is the fastest (about 4–7 µs per hit), but each
> app instance has its own copy. A write on instance A does not clear instance B's
> entries; they become correct once their TTL expires. Running more than one instance?
> Use Redis, or keep TTLs short.

> **One store, several databases?** A cache key is made from the SQL, its arguments and the
> tables it reads. It doesn't say which database the query ran on. Give each database its own
> `CachePrefix` (`"kiln:shard-1:"`, `"kiln:shard-2:"`), or a database will be served another's
> cached rows. `kilnshard.New` refuses shards that share a store and prefix, but it can't tell
> when two different store values point at the same Redis.

> **After migrations or deploys** that change columns, Redis may still hold results in the
> old shape until they expire. Change `CachePrefix` (for example, include your schema
> version), or flush the prefix.

Values that can't be cached safely are simply not cached. That covers query arguments
that are pointers or structs, and driver values other than integers, floats, booleans,
strings, bytes, times and NULL. The query still runs normally.

### Prepared statement cache

```go
db, err := orm.Connect(ctx, "mysql", dsn, dialect.MySQL(), orm.WithStmtCache(64))
```

This keeps up to 64 prepared statements per connection pool and reuses them. Nothing
else changes, and results are never cached.

- It is used on the pool only. Inside transactions and `WithConn` blocks, statements run
  as usual.
- Raw SQL containing `;` is never prepared.
- After a schema change that alters a statement's result columns (PostgreSQL rejects it:
  `cached plan must not change result type`), kiln drops the statement and runs the SQL
  unprepared, so the call still succeeds. Other errors that may come from a stale statement
  also drop it, and the next call prepares it again.
- Each connection keeps its own copy of a statement, so keep the size modest. MySQL limits
  prepared statements server-wide (`max_prepared_stmt_count`).
- PostgreSQL's `pgx` driver already caches statements itself, so expect little gain there.
