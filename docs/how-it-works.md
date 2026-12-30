[kiln docs](README.md) › How it works

# How it works

```
             ┌──────────────────────────── your module ───────────────────────────┐
             │                                                                    │
 kiln        │  domain/*.go              database/migrations/   database/seeds/   │
 CLI writes  │  (structs + tags)        (schema DSL in Go)          (Go funcs)    │
 and edits   │      │    │                     │                           │      │
 these files │      │    └────── kiln diff ───┤ replays migrations in      │      │
             │      │          (or --db:      │ memory, compares with      │      │
             │      │           inspects DB)  │ the models, writes a new   │      │
             │      ▼                         ▼ migration file             │      │
             │  orm.For[T]               migrate.Migrator  ◄───────────────┘      │
             │  (cached reflection)      (version table + lock)                   │
             │      │                         │                                   │
             │      ▼                         ▼                                   │
             │  q.Query (AST)            schema.Op (AST)                          │
             └──────┼─────────────────────────┼───────────────────────────────────┘
                    ▼                         ▼
          dialect: PostgreSQL │ MySQL │ SQLite │ SQL Server  →  SQL text + args
                    ▼
          database/sql + the driver you chose
```

**Packages**

| Package | Role |
|---|---|
| `q` | Immutable query AST: filters, sorting, joins, grouping, locking, mutations. It contains no SQL strings. |
| `schema` | Migration DSL. Each call records an `Op` (CreateTable, AddColumn, ...). `schema.State` replays Ops in memory. |
| `dialect` | Compiles `q.Query` and `schema.Op` into SQL for one database: quoting, placeholders (`$1`, `?`, `@p1`), `RETURNING`/`OUTPUT`, `LIMIT`/`TOP`/`OFFSET FETCH`, upserts and DDL. It also classifies constraint errors. |
| `orm` | Runs queries. `DB` wraps `*sql.DB`, and `Repo[T]` is the typed API. It handles reflection metadata, scanning, hooks, timestamps, soft delete, preload, cascade, change tracking and replicas. |
| `migrate` | Versioned runner (`schema_migrations` table + lock), diff engine, database inspection and Go code rendering. |
| `seed` | Ordered, named seeders, each run in a transaction. |
| `cache` | Storage for the query result cache: the `Store` interface and the in-memory LRU. Redis lives in the separate module `cache/rediscache`. |
| `kilnotel`, `kilnprom` | OpenTelemetry tracing and Prometheus metrics plugins, each its own module so the core needs neither. |
| `kilnvalidate` | Validation plugin (`validate` tags), its own module. |
| `audit` | Audit log plugin, its own module; `kiln audit init` writes its table migration. |
| `kilncrypt` | Column encryption with blind-index search and key rotation, its own module. |
| `kilnmask` | Masks personal data in API responses and logs (`mask` tags), its own module. |
| `kilnpg` | PostgreSQL arrays (`Array[T]` with `Has`, `Contains`, `Overlaps` filters) and enum types in migrations, its own module. |
| `kilnmysql` | MySQL/MariaDB `ENUM` columns in migrations, its own module. |
| `kilnbreaker` | Circuit breaker: fail fast while the database is down, its own module. |
| `kilnrw` | Read-your-writes with read replicas, its own module. |
| `kilnshard` | Split data across databases by key (tenant, customer), its own module. |
| `ormtest` | In-memory mocks of `orm.Repository[T]`. |
| `kilntest` | Real-database test helpers: a rolled-back transaction per test, factories, `Migrate`. No global state. |
| `tenant` | Multi-tenancy plugin: scopes queries and writes to the tenant in the `ctx`. |

**Key mechanisms**

- **Model metadata.** On first use, each struct type is reflected once and cached. This finds
  the table name, columns, primary key(s), timestamp fields, soft-delete field, JSON fields
  and associations. Everything after that works from the cache.
- **Transactions travel in `context.Context`.** `db.Transaction(ctx, fn)` puts the `*sql.Tx`
  into the ctx it passes to `fn`. Every repo call made with that ctx joins the transaction, so
  your service functions don't need a `tx` parameter. A nested `Transaction` becomes a
  `SAVEPOINT`.
- **Writes.** Insert sets timestamps, runs `BeforeInsert`, compiles the INSERT for the
  dialect, and reads the generated key back (`RETURNING` on PostgreSQL/SQLite, `OUTPUT INSERTED`
  on SQL Server, `LastInsertId` on MySQL). It then runs `AfterInsert`. If an After-hook fails,
  the write is rolled back.
- **Preload** loads associations with one `IN (...)` query per level, never one query per row
  (split into several when the keys are over the database's parameter limit).
- **Migrations.** The runner takes a database-wide lock, so two app instances starting at once
  don't both migrate (PostgreSQL advisory lock, MySQL `GET_LOCK`, SQL Server
  `sp_getapplock`, and on SQLite a row in `kiln_migrate_lock`, taken over after 10 minutes
  if its process died). It then applies each pending migration and its `schema_migrations` row in
  one transaction. On SQLite, operations that `ALTER TABLE` cannot do are performed by the
  official rebuild procedure (copy into a new table, swap, re-index, check foreign keys).
- **Diffing.** `kiln diff` builds the *current* schema by replaying your migrations into a
  `schema.State` in memory, with no database needed. It builds the *wanted* schema from your
  model structs and `schema` tags, then compares them. With `--db`, the current schema
  is read from the live database instead (`information_schema`, `pg_catalog`, `PRAGMA`, `sys.*`).
  The result is rendered as DSL Go code into a new migration file. The CLI runs this inside
  your module through a temporary `go run` program, because it has to import your models.
