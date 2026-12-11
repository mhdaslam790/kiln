[kiln docs](README.md) › Plugins

# Plugins

A plugin is turned on with one line when you open the database. Your queries don't change:

```go
db := orm.Open(sqlDB, dialect.Postgres(), myplugin.Plugin())
```

`WithHook` and `WithLogger` are built on the same mechanism.

| Plugin | Package | What it gives you |
|---|---|---|
| [Multi-tenancy](#multi-tenancy-tenant) | `tenant` | Every query scoped to the tenant in `ctx`; a query without one is an error, not a leak. Optional PostgreSQL row-level security. |
| [Audit log](#audit-log-audit) | `audit` | Who changed what and when, written in the same transaction as the change, with old → new values. |
| [Encrypted columns](#encrypted-columns-kilncrypt) | `kilncrypt` | AES-256-GCM in your app, so the database and backups hold only ciphertext; still searchable by exact match. |
| [Masking personal data](#masking-personal-data-kilnmask) | `kilnmask` | Tag fields once; mask them in API responses, logs and exports. |
| [Validation](#validation-kilnvalidate) | `kilnvalidate` | `validate:"..."` tags checked before every insert and update. |
| [Tracing](#tracing-and-metrics-kilnotel-kilnprom) | `kilnotel` | One OpenTelemetry span per statement, under the request's span. |
| [Metrics](#tracing-and-metrics-kilnotel-kilnprom) | `kilnprom` | Prometheus latency, error and cache-hit metrics per table, plus pool metrics. |
| [Circuit breaker](#circuit-breaker-kilnbreaker) | `kilnbreaker` | When the database is down, queries fail at once instead of piling up on timeouts. |
| [Read your writes](#read-your-writes-kilnrw) | `kilnrw` | With read replicas, a user's reads go to the primary right after they write. |
| [Sharding](#sharding-kilnshard) | `kilnshard` | Spread customers over several databases; run migrations and jobs on every shard. |
| [PostgreSQL extras](#postgresql-arrays-and-enums-kilnpg) | `kilnpg` | Typed arrays with `ANY`, `@>` and `&&` filters; enum types in migrations. |
| [MySQL extras](#mysql-and-mariadb-enums-kilnmysql) | `kilnmysql` | `ENUM` columns in models and migrations. |

Each plugin except `tenant` is its own module (`go get github.com/mhdaslam790/kiln/<package>`),
so you download only what you use, and a plugin you don't install costs nothing.

### Multi-tenancy (`tenant`)

Many customers (tenants) share the same tables, and each row names its owner in a tenant
column. The `tenant` plugin scopes every query to the tenant in the request's `ctx`:

```go
import "github.com/mhdaslam790/kiln/tenant"

db := orm.Open(sqlDB, dialect.Postgres(), tenant.Plugin("tenant_id"))

// In the middleware that authenticates the request:
ctx = tenant.With(ctx, claims.OrgID) // string, int, UUID type: whatever the column holds

users.FindAll(ctx)                  // SELECT ... WHERE users.tenant_id = $1
users.Insert(ctx, &u)               // sets u.TenantID
users.FindAll(context.Background()) // error: tenant.ErrNoTenant
users.FindAll(tenant.Bypass(ctx))   // admin tools, background jobs: all tenants
id, ok := tenant.From(ctx)          // read it back
```

- Applies to every table with the column, whatever struct you read it with: a read model
  without the tenant field (`struct{ ID; Email }` on `users`) is filtered too, and can't
  insert (it couldn't set the tenant). Other tables are untouched and need no tenant.
- Filters selects, counts, pagination, preloads, updates and deletes (including `UpdateAny`
  and `DeleteAny`), joined tenant tables (in the `ON` clause, so a `LEFT JOIN` stays one) and
  sub-queries (`col.InQuery(users.Query())`).
- Upserts (`OnConflictUpdate`) only update a row of the same tenant: a conflict with another
  tenant's row on a shared unique key (such as `email`) leaves it alone and returns no id.
- Fills the column on insert. A record that names a different tenant, an update that moves a
  record, or `q.Set("tenant_id", ...)` returns `tenant.ErrCrossTenant`.
- **Fails safe:** without a tenant in the `ctx`, queries on tenant tables return
  `tenant.ErrNoTenant` instead of running unfiltered. Under `Bypass`, inserts must set the
  column themselves.
- Cached results are kept apart per tenant, because the filter is part of the cache key.
- Works with `kilntest`: `tenant.With(kilntest.Tx(t, db), id)`.
- **Not filtered:** raw SQL (`db.Query`, `db.Exec`, `q.SQL`, `q.Expr`) and many-to-many join
  tables. Scope those yourself, or add row-level security (below).
- The first query on a table whose struct lacks the tenant field asks the database once
  whether that table has the column; the answer is cached.
- Cost: the same as writing the filter by hand, plus about 0.15 µs per query. Add an index
  that starts with the tenant column on each tenant table; with `"tenant_column": "tenant_id"`
  in `kiln.json`, `kiln lint` reports tables that lack one.

**Second line of defence: PostgreSQL row-level security (optional).** The plugin filters
the queries kiln builds. Raw SQL, or a bug in code that skips the plugin, can still reach
other tenants' rows. With row-level security, PostgreSQL itself refuses them. Add it when
you need it, in two steps:

```bash
kiln tenant rls          # writes a migration for every table with tenant_column
kiln migrate up
```

```go
db := orm.Open(sqlDB, dialect.Postgres(), tenant.Plugin("tenant_id", tenant.WithRLS()))
```

The migration is plain SQL in your project, so you can read and change it:

```go
s.Exec(`ALTER TABLE "tasks" ENABLE ROW LEVEL SECURITY`)
s.Exec(`ALTER TABLE "tasks" FORCE ROW LEVEL SECURITY`)
s.Exec(`CREATE POLICY kiln_tenant_isolation ON "tasks" USING (...) WITH CHECK (...)`)
```

- Each transaction tells PostgreSQL its tenant (`set_config('app.tenant_id', ..., true)`,
  local to the transaction, so a pooled connection never carries it into the next request).
- Tenant work must run inside `db.Transaction`, typically one per request in your
  middleware. A query on a tenant table outside one returns `tenant.ErrNoTransaction`. Writes
  that kiln already wraps in its own transaction work, since that transaction gets the
  tenant too.
- No tenant means no rows: forgetting it fails safe.
- Connect the app as an ordinary role. Superusers and roles with `BYPASSRLS` skip the
  policies.
- **Cross-tenant work** (`tenant.Bypass`: admin tools, jobs) uses a second connection as a
  role with `BYPASSRLS`. The policies have no bypass switch, because any SQL the app runs
  could flip one. `Bypass` on the app's connection returns `tenant.ErrBypassRole`.
  ```go
  db := orm.Open(appSQL, dialect.Postgres(), tenant.Plugin("tenant_id", tenant.WithRLS()))
  admin := orm.Open(adminSQL, dialect.Postgres(), tenant.Plugin("tenant_id")) // BYPASSRLS role
  n, err := orm.For[Task](admin).Count(tenant.Bypass(ctx))
  ```
- **What it protects against:** queries that forget the tenant (raw SQL, a missed code path).
  Not against SQL that sets `app.tenant_id` to another tenant's id itself, such as injected
  SQL that knows or guesses that id: keep using parameters for values.
- New tenant tables later: `kiln tenant rls invoices`. Writing the migration by hand:
  `tenant.RLSPolicy(table, column)` returns the same statements.
- Cost: one `set_config` per transaction, only with `WithRLS`. The plugin's own filter keeps
  queries on the tenant index.

**Adding tenants to an existing app.** If your tables already have an organisation column,
use it: `tenant.Plugin("org_id")`. Otherwise, roll it out in three deploys so the app keeps
working throughout:

1. **Migration:** create `tenants`, insert your existing customer, and add the column with
   that customer as the default. Existing rows and rows from the old code get it:
   ```go
   s.AddColumn("tasks", "tenant_id", schema.BigInt, schema.Required(), schema.Default(1))
   ```
   Add the indexes in a separate migration with `schema.Concurrently()` on PostgreSQL.
2. **Code:** add `TenantID` to the models, `tenant.Plugin(...)` at startup and `tenant.With`
   in your middleware. Run your tests: every path that has no tenant yet (login, admin pages,
   jobs) fails with `ErrNoTenant`, so the failures are your to-do list. Fix each with
   `tenant.With` or `tenant.Bypass`.
3. **Migration:** remove the default so new rows must name their tenant:
   `s.ChangeColumn("tasks", "tenant_id", schema.BigInt, schema.Required())`. Make unique
   constraints per tenant where needed, e.g. `(tenant_id, email)` instead of `(email)`.

### Tracing and metrics (`kilnotel`, `kilnprom`)

Separate modules, so the core keeps zero dependencies:

```bash
go get github.com/mhdaslam790/kiln/kilnotel   # OpenTelemetry tracing
go get github.com/mhdaslam790/kiln/kilnprom   # Prometheus metrics
```

```go
db := orm.Open(sqlDB, dialect.Postgres(),
	kilnotel.Plugin(),                            // one span per statement
	kilnprom.Plugin(prometheus.DefaultRegisterer), // query and pool metrics
)
```

**`kilnotel`**: each statement becomes a span under the request's span from `ctx`, named
`select users`, with `db.system.name`, `db.collection.name`, `db.operation.name` and
`db.query.text`. The query text keeps its placeholders; argument values are not recorded
unless you opt in with `kilnotel.WithArgs()`. Cache hits show up with `kiln.cached=true`.
`WithTracerProvider(tp)` picks a provider other than the global one.

**`kilnprom`**:

| Metric | Labels | Use it for |
|---|---|---|
| `kiln_query_duration_seconds` (histogram) | `db`, `table`, `action`, `outcome` (`ok` / `error` / `cached`) | latency per table, query rate, error rate, cache hit ratio |
| `go_sql_*` (the standard `database/sql` collector) | `db_name` | pool exhaustion: connections in use, idle, wait count and time |

Labels never contain SQL or values, so the number of series stays small. With several
databases, give each a name: `kilnprom.Plugin(reg, kilnprom.WithDBName("analytics"))`.
`kilnprom.Plugin` panics on a registration conflict, like `promauto`; `kilnprom.New` returns
the error instead.

Both are observers: they never change queries. When their hook isn't there, nothing runs.

Your own hooks get the same information: `orm.Event` carries `Table` and `Action`
(`orm.ActionRaw` for raw SQL) next to `SQL`, `Duration`, `Err`, `Cached` and `InTx`.

### Validation (`kilnvalidate`)

A separate module: `go get github.com/mhdaslam790/kiln/kilnvalidate`. It checks
[validator](https://github.com/go-playground/validator) tags before every insert and update,
so invalid records never reach the database:

```go
db := orm.Open(sqlDB, dialect.Postgres(), kilnvalidate.Plugin())

type User struct {
	ID    int64
	Email string `validate:"required,email"`
	Age   int    `validate:"gte=0,lte=130"`
}

err := users.Insert(ctx, &User{Email: "nope", Age: 200})
// kilnvalidate: insert users: email must be a valid email address; age must be at most 130

var verr *kilnvalidate.Error
if errors.As(err, &verr) {
	for _, f := range verr.Fields { // every invalid field at once
		fmt.Println(f.Column, f.Tag, f.Message()) // e.g. for a 422 response
	}
}
```

- `errors.Is(err, kilnvalidate.ErrInvalid)` matches any validation failure.
- Inserts (including each `InsertAll` record) and full updates check the whole record.
  `Update(ctx, &u, "Email")` checks only the fields it writes (including fields of embedded
  structs).
- Validation runs after the other plugins, whatever their order in `orm.Open`, so a
  `validate:"required"` tenant id filled in by `tenant.Plugin` passes.
- Bring your own validator, with custom rules or translations:
  `kilnvalidate.Plugin(kilnvalidate.WithValidator(v))`. `FieldError.Err` is the validator's
  own error, for `Translate`.
- `UpdateAny` sets values, not records, so it isn't checked.

### Audit log (`audit`)

A separate module that records who changed what and when, in the same transaction as the
change. Add it when you need it:

```bash
kiln audit init                              # writes the audit_log table migration
kiln migrate up
go get github.com/mhdaslam790/kiln/audit
```

```go
db := orm.Open(sqlDB, dialect.Postgres(), audit.Plugin(
	audit.Actor(func(ctx context.Context) string { return userIDFrom(ctx) }),
	audit.Redact("password_hash"), // recorded as "[redacted]"
))
```

Every `Insert`, `InsertAll` record, `Update` and `Delete` adds one row:

| table_name | record_id | action | actor | changes |
|---|---|---|---|---|
| users | 42 | insert | u_7 | `{"email": "ann@x.io", "age": 30}` |
| users | 42 | update | u_9 | `{"age": [30, 31]}` |
| users | 42 | delete | u_7 | `{"email": "ann@x.io", "age": 31}` |

- **Atomic:** if the change rolls back, so does its entry. If writing the entry fails, the
  change fails too.
- Updates record only the columns that changed, as `[old, new]`; an update that changes
  nothing records nothing. Before an update the plugin reads the current row once.
- `audit.Skip("sessions")` leaves tables out; `audit.Table("change_log")` writes elsewhere.
- Not recorded: `UpdateAny` / `DeleteAny` (they change rows kiln never sees as records), raw
  SQL and `Restore`.
- **Multi-tenant apps:** `audit.Tenant("tenant_id")` records each entry's tenant (the
  record's own, else the context's), so each tenant can see only its own history. With
  `tenant_column` in `kiln.json`, `kiln audit init` adds the column, and `kiln tenant rls`
  then covers the audit table too.
- The migration is yours: use `JSONB` for `changes` on PostgreSQL, or partition by time.

### Encrypted columns (`kilncrypt`)

A separate module (`go get github.com/mhdaslam790/kiln/kilncrypt`, standard library crypto
only) that encrypts columns in your app, so the database, backups, replicas and the query
cache only ever hold ciphertext:

```go
keys, err := kilncrypt.NewKeys(indexKey, kilncrypt.Key{ID: 1, Secret: key1}) // 32-byte keys
email, err := keys.Index("email", "email_index", strings.ToLower)          // optional: search
db := orm.Open(sqlDB, dialect.Postgres(), kilncrypt.Plugin(keys, email))

type Patient struct {
	ID         int64
	Email      kilncrypt.String // text column, AES-256-GCM
	EmailIndex *string          // blind index column (text, 32 chars; index it)
}

p := Patient{Email: kilncrypt.NewString("ann@clinic.io")}
patients.Insert(ctx, &p)                              // stores "kc2:..." ciphertext
found, err := patients.Find(ctx, email.Eq("Ann@Clinic.io")) // exact match, no decryption
plain, err := found.Email.Open(keys)                  // decrypt only where you need it
```

- **Searching encrypted data:** the blind index stores an HMAC of the normalized value (with
  its own key) next to the ciphertext. `email.Eq(v)` / `email.In(vs...)` compare hashes, so
  lookups use a normal database index. Exact matches only: no `LIKE`, ranges or sorting on
  encrypted columns. Equal values have equal hashes, so don't index low-variety columns
  (booleans, countries).
- **Safe by default:** loaded values stay encrypted until `Open`; they print, log and marshal
  to JSON as `"[encrypted]"`. Without the plugin, writing a `NewString` fails with
  `ErrNotSealed` instead of storing plaintext. `UpdateAny(ctx, where, q.Set("email",
  kilncrypt.NewString(v)))` is sealed for you; for raw SQL use `keys.SealColumn(v, table, column)`.
- **Bound to its column:** each value is authenticated together with its table and column, so a
  value copied into another column or table (by someone with write access to the database)
  fails to decrypt with `ErrDecrypt`. It is not bound to its row: swapping values between two
  rows of the same column is not detected. Values scanned with raw SQL don't know their column:
  `Open` returns `ErrUnbound`; use `s.OpenColumn(keys, "patients", "email")`.
- **Renaming** a table or a column with encrypted values needs a re-encryption: read with
  `OpenColumn` under the old name, write under the new one. `kiln gen` warns about it.
- **Key rotation:** make the new key current and keep the old one for reading, then run
  `kilncrypt.Rotate[Patient](ctx, db, keys)` per model. It re-encrypts in pages, is safe to
  re-run, and afterwards the old key can go. Values re-encrypt on any update too.
- A partial `Update(ctx, &p, "Email")` must also write `"EmailIndex"`; kiln returns an error
  rather than leave a stale index.

### PostgreSQL arrays and enums (`kilnpg`)

A separate, dependency-free module (`go get github.com/mhdaslam790/kiln/kilnpg`). It works
with pgx and lib/pq alike.

```go
type Mood string

type Post struct {
	ID   int64
	Tags kilnpg.Array[string] `schema:"sqltype:TEXT[]"` // nil = NULL, empty = '{}'
	Mood Mood                 `schema:"sqltype:mood"`
}

posts.FindAll(ctx, kilnpg.Has("tags", "go"))                // 'go' = ANY(tags)
posts.FindAll(ctx, kilnpg.Contains("tags", "go", "sql"))    // has both (@>)
posts.FindAll(ctx, kilnpg.Overlaps("tags", "go", "rust"))   // has either (&&)
posts.FindAll(ctx, kilnpg.ContainedBy("tags", "go", "sql")) // nothing else (<@)
```

Enum types in migrations:

```go
Up: func(s *schema.Schema) {
	kilnpg.CreateEnum(s, "mood", []string{"happy", "sad"})
	s.CreateTable("posts", func(t *schema.Table) {
		t.ID("id")
		t.Text("tags", schema.SQLType("TEXT[]"))
		t.String("mood", schema.Required(), kilnpg.EnumType("mood"))
	})
},
Down: func(s *schema.Schema) {
	s.DropTable("posts")
	kilnpg.DropEnum(s, "mood")
},
```

`kiln diff`, `kiln erd` and `kiln lint` read these enum steps, so they don't count as raw SQL.
A type name with spaces or capitals needs its quotes in the model tag, as `kiln pull` writes
it: `schema:"sqltype:\"order status\""` (`EnumType` adds them for you in migrations).
`kilnpg.AddEnumValue(s, "mood", "calm")` adds a value. Use the new value in a later
migration, because PostgreSQL only allows it once the transaction that added it has committed.
`Array` holds `string`, `bool`, integer and float elements (or named types of them). It can't
hold NULL elements and returns an error when it reads one. Index array columns you filter on
with GIN: `CREATE INDEX ON posts USING gin (tags)`.

### MySQL and MariaDB enums (`kilnmysql`)

A separate, dependency-free module (`go get github.com/mhdaslam790/kiln/kilnmysql`). A MySQL
`ENUM` is not a named type as in PostgreSQL: the values belong to the column.

```go
type Mood string

type Post struct {
	ID   int64
	Mood Mood `schema:"sqltype:ENUM('happy','sad')"`
}

Up: func(s *schema.Schema) {
	s.CreateTable("posts", func(t *schema.Table) {
		t.ID("id")
		t.String("mood", schema.Required(), kilnmysql.Enum("happy", "sad"))
	})
},
```

To add or remove a value, change the column with the whole new list:
`s.ChangeColumn("posts", "mood", schema.String, schema.Required(), kilnmysql.Enum("happy", "sad", "calm"))`.
MySQL refuses to remove a value that rows still hold, and in strict mode (the default) refuses
to insert a value that isn't in the list. Values can't contain a backslash, because its meaning
in SQL depends on the server's `NO_BACKSLASH_ESCAPES` mode. `Enum` panics if one does.

### Masking personal data (`kilnmask`)

A separate, dependency-free module (`go get github.com/mhdaslam790/kiln/kilnmask`) for what
leaves your service: API responses, logs, exports. Tag fields once, mask a copy where needed:

```go
type User struct {
	ID    int64
	Name  string  `mask:"first:1"` // "A****"
	Email string  `mask:"email"`   // "a****@acme.io"
	Phone *string `mask:"last:4"`  // "****4567"
	Token string  `mask:"full"`    // "****"
}

json.NewEncoder(w).Encode(kilnmask.Copy(u))  // u itself is untouched
slog.Info("signup", "user", kilnmask.Log(u)) // masked only if the line is logged
```

- Rules: `full`, `email`, `first:N`, `last:N`, plus your own with
  `kilnmask.WithRule("iban", fn)`. An unknown rule hides the whole value (fails closed).
- The hidden part is always `****`, so the value's length doesn't leak.
- Nested structs, pointers, slices, maps and `any` fields are masked too; nothing is copied
  that doesn't need to be. Cyclic data (a child pointing back to its parent) is copied safely.
- A `mask` tag on a field that isn't a string (`int64`, `[]byte`, a struct) clears it to its
  zero value: no rule can partly show it, so it is hidden completely.
- Works on any struct, not only kiln models. Pair it with `kilncrypt` for data that must also
  be encrypted at rest.

### Circuit breaker (`kilnbreaker`)

A separate module (`go get github.com/mhdaslam790/kiln/kilnbreaker`, no dependencies). When
the database is down or hanging, queries fail at once instead of each waiting for its
timeout, so requests don't pile up, the pool isn't exhausted, and the database isn't flooded
when it comes back:

```go
breaker := kilnbreaker.New(
	kilnbreaker.Failures(5, 10*time.Second), // open after 5 failures within 10s
	kilnbreaker.Cooldown(30*time.Second),    // then fail fast for 30s, then try one query
	kilnbreaker.OnChange(func(from, to kilnbreaker.State) { slog.Warn("db breaker", "state", to) }),
)
db := orm.Open(sqlDB, dialect.Postgres(), orm.Use(breaker), orm.WithQueryTimeout(2*time.Second))

if errors.Is(err, kilnbreaker.ErrOpen) {
	http.Error(w, "try again shortly", http.StatusServiceUnavailable)
}
// health check: breaker.State() == kilnbreaker.Closed
```

- Guards every round trip: model queries, raw SQL, writes and transaction starts. Cache hits
  are still served while it is open.
- Counts only infrastructure failures: refused or lost connections, timeouts, "too many
  connections", server starting up or shutting down. `ErrNotFound`, constraint violations,
  SQL errors and queries the caller cancelled never trip it. Customize with `IsFailure`.
- Pair it with `WithQueryTimeout`: a hanging database then trips it too.
- **Set connect timeouts in your DSN.** The breaker only counts queries that return. The SQL
  Server driver ignores the context while opening a connection and has no login timeout by
  default, so against a hung server it waits forever: add
  `dial timeout=5&connection timeout=5` to SQL Server DSNs. (PostgreSQL and MySQL drivers honour
  the context; `connect_timeout` / `timeout` add a bound of their own.)
- Costs about 2ns per query while closed, with no allocations. One breaker per `orm.DB`
  (replicas included).

### Read your writes (`kilnrw`)

With `WithReplicas`, a user who saves and reloads can see old data because the replica is a
few milliseconds behind. `kilnrw` (its own module, no dependencies) sends *that user's* reads
to the primary for a short window after they write; everyone else keeps using replicas:

```go
rw := kilnrw.New(
	kilnrw.Key(func(ctx context.Context) string { return sessionID(ctx) }), // across requests
	kilnrw.Window(2*time.Second), // longer than your normal replica lag
)
db := orm.Open(primary, dialect.Postgres(), orm.WithReplicas(replica), orm.Use(rw))
handler = kilnrw.Middleware(handler) // within a request
```

- **Within a request:** `Middleware` (or `kilnrw.Track(ctx)` in jobs) makes reads after a write
  in the same request go to the primary.
- **Across requests** (save → redirect → reload): `Key` identifies the user or session; writes
  are remembered in memory, expiring after the window, with no background goroutine. With
  several app instances, pass a shared store (`kilnrw.WithStore`, e.g. backed by Redis).
- Every write counts: inserts, updates, deletes, `UpdateAny`, raw `Exec`, transactions.
  `orm.UsePrimary(ctx)` still forces the primary by hand.

### Sharding (`kilnshard`)

When one database can't hold or serve everything, split customers across several. Each shard
is an ordinary `*orm.DB` (with its own plugins, replicas, breaker); `kilnshard` (its own
module, no dependencies) only picks which one:

```go
shards, err := kilnshard.New(map[string]*orm.DB{"shard-1": db1, "shard-2": db2})

ctx = kilnshard.With(ctx, customerID)               // in your middleware
users, err := kilnshard.For[User](ctx, shards)      // the repo on that customer's shard
u, err := users.FindByID(ctx, id)

err = shards.Each(ctx, 4, func(ctx context.Context, name string, db *orm.DB) error {
	return nightlyCleanup(ctx, db) // every shard, 4 at a time; errors name the shard
})
applied, err := shards.Migrate(ctx, 4, migrations) // in your migration runner
```

- **Placement:** by default rendezvous hashing over the shard names: even spread, and adding
  a shard moves only ~1/N of the keys (to the new shard). Or decide yourself with
  `kilnshard.Lookup(func(ctx, key) (shard, error))`, e.g. a directory table or region rules.
  Shard by tenant with `kilnshard.Key(...)` reading `tenant.From(ctx)`.
- **Not possible across shards:** transactions, joins, single-statement queries over all
  shards (use `Each`). Moving keys between shards is up to you: copy, then change `Lookup`.
- An empty key (`kilnshard.With(ctx, "")`, e.g. an anonymous request) is `ErrNoKey`, like a
  missing one, rather than sending all such data to one shard.
- **Result cache:** give each shard its own `orm.CachePrefix` (`"kiln:shard-1:"`) when the
  shards share a store such as one Redis. Cache keys don't say which database a query ran on,
  so shards would be served each other's rows. `New` returns an error when two shards use the
  same store value and prefix.
- Picking a shard costs ~60ns, no allocations.

### Writing a plugin

A plugin has a `Name` and implements any of these hooks. They run in the order the plugins
were given, except that a plugin with a `ChecksOnly()` method (`orm.CheckPlugin`, e.g.
validation) runs its `BeforeWrite` after all the others, so it sees the values they fill in.
Plugins that record times use `db.Now()`, which follows `orm.WithClock`. An error from a
`Before` hook stops the operation before any SQL runs, and the caller gets that error
unchanged.

| Hook | Called | Can |
|---|---|---|
| `BeforeQuery(ctx, *orm.QueryInfo) error` | before every select, count, update and delete on a model table | add filters (`info.Where`), inspect or add the columns an update sets (`info.Set`) |
| `BeforeWrite(ctx, *orm.WriteInfo) error` | for each record inserted or updated, after the model's own `Before` hooks | read and set fields (`w.Get`, `w.Set`) |
| `AfterQuery(ctx, orm.Event)` | after every statement and cache hit | observe (logging, tracing, metrics) |
| `AfterWrite(ctx, *orm.WriteInfo) error` | after each record is inserted, updated or deleted, inside the same transaction | record or react to the change (audit); `w.SetValue` / `w.Value` carry data from `BeforeWrite` |
| `AfterRead(ctx, *orm.ReadInfo) error` | after records of a model are loaded (finds, pages, preloads, cached results; not raw SQL) | adjust loaded fields (`r.Field(i, column)` returns a pointer) |
| `AfterBegin(ctx, *sql.Tx) error` | when a top-level transaction starts | per-transaction session settings (row-level security) |
| `Allow(ctx) error` / `Done(ctx, err)` | around every statement and transaction start | decide whether to reach the database at all (circuit breaker) |
| `Wrote(ctx)` / `ReadPrimary(ctx) bool` | after each successful write / before each replica read | route reads to the primary (read-your-writes) |
| `UpsertGuard(*orm.ModelInfo) []string` | for each upsert (`OnConflictUpdate`) | name columns whose stored value must equal the incoming one for the row to be updated (`q.OnConflict.Guard`) |

For example, a plugin that hides rows of archived projects:

```go
type hideArchived struct{}

func (hideArchived) Name() string { return "hide-archived" }

func (hideArchived) BeforeQuery(ctx context.Context, info *orm.QueryInfo) error {
	if info.Action == orm.ActionSelect && info.Model != nil {
		if _, ok := info.Model.Column("archived"); ok {
			info.Where(q.Eq(info.Table+".archived", false))
		}
	}
	return nil
}

db := orm.Open(sqlDB, dialect.Postgres(), orm.Use(hideArchived{}))
```

A write hook sees each record. This one stamps who made the change, on every model with an
`updated_by` column:

```go
type stampUser struct{}

func (stampUser) Name() string { return "stamp-user" }

func (stampUser) BeforeWrite(ctx context.Context, w *orm.WriteInfo) error {
	if _, ok := w.Model.Column("updated_by"); !ok {
		return nil
	}
	if w.Action == orm.ActionUpdate && w.Fields != nil && !slices.Contains(w.Fields, "updated_by") {
		return nil // a partial update that doesn't write the column
	}
	return w.Set("updated_by", userIDFrom(ctx))
}

db := orm.Open(sqlDB, dialect.Postgres(), orm.Use(stampUser{}), kilnvalidate.Plugin())
// kilnvalidate is a CheckPlugin: it validates after stampUser has filled the column.
```

`info.Action` is `ActionSelect`, `ActionCount`, `ActionUpdate` or `ActionDelete` (soft deletes
included). `info.Model` describes the table's model, or is `nil` for a table no model maps to.
Plugin packages usually return `orm.Use(...)` from a function, so users write
`myplugin.Plugin()`.

Plugins don't change raw SQL (`db.Query`, `db.Exec`, `q.SQL`) or many-to-many join tables;
`AfterQuery` still sees them. With no plugins installed there is no extra cost.
