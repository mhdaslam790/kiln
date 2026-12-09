# kiln

[![CI](https://github.com/mhdaslam790/kiln/actions/workflows/ci.yml/badge.svg)](https://github.com/mhdaslam790/kiln/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/mhdaslam790/kiln.svg)](https://pkg.go.dev/github.com/mhdaslam790/kiln)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go Report Card](https://goreportcard.com/badge/github.com/mhdaslam790/kiln)](https://goreportcard.com/report/github.com/mhdaslam790/kiln)
[![codecov](https://codecov.io/gh/mhdaslam790/kiln/graph/badge.svg)](https://codecov.io/gh/mhdaslam790/kiln)

**Change a Go struct, get a safe SQL migration.** kiln writes migrations from your model
changes, checks them for risky operations before they reach production, and gives you a typed
ORM on plain `database/sql`. It works on **PostgreSQL, MySQL/MariaDB, SQLite and SQL Server**.

## See it work

![kiln writes a migration when a field is added, and warns when a field is removed](docs/assets/demo.gif)

Add a field to a model:

```go
type Todo struct {
	ID    int64
	Title string
	Done  bool
	DueAt *time.Time // new
}
```

Let kiln write the migration, check it, and apply it:

```console
$ kiln diff add_todo_due_at
created database/migrations/20261205164623_add_todo_due_at.go

$ kiln lint
checked 1 pending migration(s): 0 error(s), 0 warning(s), 0 info

$ kiln migrate up
migrated up 20261205164623_add_todo_due_at (0s)
```

The migration is a plain Go file you can read, edit and review:

```go
Set.Add(20261205164623, "add_todo_due_at",
	func(s *schema.Schema) { s.AddColumn("todos", "due_at", schema.DateTime) },
	func(s *schema.Schema) { s.DropColumn("todos", "due_at") },
)
```

Querying uses the same structs, through typed generic repositories:

```go
todos := orm.For[Todo](db)

t, err := todos.FindByID(ctx, 1)
page, err := todos.Cursor(ctx, orm.CursorOpts{Limit: 20, Sort: "-created_at"}, q.Eq("done", false))
err = todos.Update(ctx, &t, "Done") // writes only the changed column
```

## Why kiln

- **Migrations are written for you, with nothing else to run.** `kiln diff` compares your
  structs with the migration history and writes the difference as a Go migration. It needs no
  database and no separate tool. (GORM and ent do this through Atlas, which plans against a
  scratch database; bun's AutoMigrator compares with a live database; sqlc leaves migrations
  to you.)
- **Risky migrations are caught before production.** `kiln lint` flags table locks, data
  loss, `NOT NULL` columns without defaults on full tables, and missing tenant indexes.
- **Multi-tenancy that fails safe.** With `tenant.Plugin("tenant_id")`, every query is scoped
  to the tenant in the `ctx`. A query without a tenant is an error, not a leak. On PostgreSQL,
  `kiln tenant rls` adds row-level security as a second line of defence.
- **Typed, not stringly.** `orm.For[User](db)` returns `Repo[User]`. Columns can be checked at
  compile time (`kiln gen`), and the test mocks are typed too.
- **Plain Go.** Your models are plain structs, with no base type and no generated model code.
  The core has no dependencies (not even drivers), `ctx` comes first everywhere, and raw SQL
  is always available.
- **Fast, and measured.** About 0.6 µs of overhead per query over hand-written `database/sql`.
  Against GORM, ent and bun on PostgreSQL, MySQL and SQLite, kiln had the lowest p99 latency
  for reads on all three (and for updates on PostgreSQL), and the fastest 100-row reads. Its
  100-row insert is second of the ORMs on PostgreSQL, and third on MySQL and SQLite. CI fails
  if common operations start allocating more. See
  [Performance](docs/performance.md#against-other-go-orms).

kiln runs in production in its author's own services, and the core module follows semantic
versioning: no breaking changes within v1 (see [Stability](docs/stability.md)). It is still
young, though. If you need the largest ecosystem or the most production mileage today, see the
honest [comparison with GORM, ent, bun, sqlc and Bob](docs/comparison.md).

## Plugins

The things production apps end up building by hand come as plugins. Each is one line in
`orm.Open`, your queries stay the same, and they combine:

```go
db := orm.Open(sqlDB, dialect.Postgres(),
	tenant.Plugin("tenant_id"),                    // every query scoped to the request's tenant
	audit.Plugin(audit.Actor(userIDFrom)),         // who changed what, in the same transaction
	kilncrypt.Plugin(keys, email),                 // encrypted, still searchable columns
	kilnvalidate.Plugin(),                         // validate tags checked before every write
	kilnotel.Plugin(),                             // an OpenTelemetry span per statement
	kilnprom.Plugin(prometheus.DefaultRegisterer), // latency, errors, pool usage
	orm.Use(breaker),                              // fail fast while the database is down
)
```

| Plugin | Package | What it gives you |
|---|---|---|
| [Multi-tenancy](docs/plugins.md#multi-tenancy-tenant) | `tenant` | Every query scoped to the tenant in `ctx`; a query without one is an error, not a leak. Optional PostgreSQL row-level security. |
| [Audit log](docs/plugins.md#audit-log-audit) | `audit` | Who changed what and when, written in the same transaction as the change, with old → new values. |
| [Encrypted columns](docs/plugins.md#encrypted-columns-kilncrypt) | `kilncrypt` | AES-256-GCM in your app, so the database and backups hold only ciphertext; still searchable by exact match. |
| [Masking personal data](docs/plugins.md#masking-personal-data-kilnmask) | `kilnmask` | Tag fields once; mask them in API responses, logs and exports. |
| [Validation](docs/plugins.md#validation-kilnvalidate) | `kilnvalidate` | `validate:"..."` tags checked before every insert and update. |
| [Tracing](docs/plugins.md#tracing-and-metrics-kilnotel-kilnprom) | `kilnotel` | One OpenTelemetry span per statement, under the request's span. |
| [Metrics](docs/plugins.md#tracing-and-metrics-kilnotel-kilnprom) | `kilnprom` | Prometheus latency, error and cache-hit metrics per table, plus pool metrics. |
| [Circuit breaker](docs/plugins.md#circuit-breaker-kilnbreaker) | `kilnbreaker` | When the database is down, queries fail at once instead of piling up on timeouts. |
| [Read your writes](docs/plugins.md#read-your-writes-kilnrw) | `kilnrw` | With read replicas, a user's reads go to the primary right after they write. |
| [Sharding](docs/plugins.md#sharding-kilnshard) | `kilnshard` | Spread customers over several databases; run migrations and jobs on every shard. |
| [PostgreSQL extras](docs/plugins.md#postgresql-arrays-and-enums-kilnpg) | `kilnpg` | Typed arrays with `ANY`, `@>` and `&&` filters; enum types in migrations. |
| [MySQL extras](docs/plugins.md#mysql-and-mariadb-enums-kilnmysql) | `kilnmysql` | `ENUM` columns in models and migrations. |

Apart from `tenant`, which is built in, each plugin is its own Go module: you download only
the ones you use, and a plugin you don't install costs nothing. The [result cache](docs/caching.md) (memory or Redis) is built
in, and [writing your own plugin](docs/plugins.md#writing-a-plugin) takes a few lines.

## Install

```bash
go install github.com/mhdaslam790/kiln@latest   # the kiln command
go get github.com/mhdaslam790/kiln@latest       # the library, inside your module
```

Then add the driver for your database (kiln itself has none):

| Database | Driver | Dialect |
|---|---|---|
| PostgreSQL | `github.com/jackc/pgx/v5/stdlib` | `dialect.Postgres()` |
| MySQL / MariaDB | `github.com/go-sql-driver/mysql` | `dialect.MySQL()` |
| SQLite (3.35+) | `modernc.org/sqlite` | `dialect.SQLite()` |
| SQL Server | `github.com/microsoft/go-mssqldb` | `dialect.MSSQL()` |

## Quick start

```bash
kiln init --dialect postgres                                 # config, migrations, runner
kiln create User name:string email:string:unique             # model + migration
kiln create Post title:string body:text user:references
kiln migrate up                                              # reads DATABASE_URL from .env
```

```go
db, err := orm.Connect(ctx, "pgx", os.Getenv("DATABASE_URL"), dialect.Postgres())
users := orm.For[domain.User](db)
err = users.Insert(ctx, &domain.User{Name: "Ada", Email: "ada@example.com"})
```

The full walkthrough is in [Install and get started](docs/getting-started.md).

## Examples

Two complete services you can run with `go run` (SQLite, no database server needed). Each is
its own Go module that you can copy as a starting point:

- [`examples/rest`](examples/rest): a multi-tenant todo API over HTTP/JSON.
- [`examples/grpc`](examples/grpc): the same service over gRPC.

Both show generated migrations, typed repositories, cursor pagination, tenant isolation and
end-to-end tests.

## Features

| | |
|---|---|
| **Querying** | Filters, sorting, joins, aggregates, sub-queries; compile-time checked columns; raw SQL when you need it |
| **Writing** | Insert, update only what changed, upserts, batched `InsertAll`, cascade insert, optimistic locking, soft delete, timestamps |
| **Relations** | Belongs-to, has-one, has-many, many-to-many, batched preloading |
| **Transactions** | In the `ctx`, nested ones as savepoints, automatic retry of deadlocks (`WithRetry`) |
| **Pagination** | Offset pages with totals, keyset (cursor) pages in both directions, streaming with `Each` |
| **Migrations** | Generated from models (`kiln diff`), linted (`kiln lint`), locked across processes, dry-run SQL, models from an existing database (`kiln pull`), seeds, schema diagrams (`kiln erd`) |
| **Generators** | `kiln create`, `add-column`, `add-index`, `scaffold` (repository + usecase layers) |
| **Testing** | `ormtest` typed mocks; `kilntest` rolled-back transaction per test, with factories |
| **Operations** | Read replicas, query timeouts, result cache (memory or Redis), prepared statement cache, portable constraint errors |
| **[Plugins](#plugins)** | Multi-tenancy, OpenTelemetry, Prometheus, validation, audit log, encrypted columns, data masking, circuit breaker, read-your-writes, sharding, PostgreSQL arrays and enums, MySQL enums |

## Documentation

- [Install and get started](docs/getting-started.md)
- [Using the ORM](docs/orm.md): models, queries, writing data, associations, transactions, pagination
- [Migrations and seeds](docs/migrations.md): `kiln diff`, `kiln lint`, `kiln erd`
- [Plugins](docs/plugins.md) · [Caching](docs/caching.md) · [Testing your code](docs/testing.md)
- [CLI reference](docs/cli.md) · [How it works](docs/how-it-works.md) · [Database notes and troubleshooting](docs/databases.md)
- [Compared with other Go libraries](docs/comparison.md) · [Performance](docs/performance.md) · [Stability and versioning](docs/stability.md)

All docs: [docs/](docs/README.md)

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for how to run the
tests against every database.

## License

[MIT](LICENSE)
