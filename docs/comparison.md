[kiln docs](README.md) › Compared with other Go libraries

# Compared with other Go libraries

An honest overview. Every tool here is good, and they make different trade-offs.

| | GORM | ent | bun | rel | **kiln** |
|---|---|---|---|---|---|
| Models | plain structs | generated from a schema DSL | plain structs | plain structs | plain structs |
| Compile-time checked columns | with the separate `gorm/gen` | ✓ generated predicates | ✗ strings | ✗ strings | ✓ `kiln gen` |
| Migration files generated from model changes | ✗ (AutoMigrate, no files) | ✓ through Atlas (needs a dev database) | ✗ hand-written | ✗ hand-written | ✓ without a database, or against the live one |
| Generators that edit your structs (`add-column`, ...) | ✗ | ✗ | ✗ | ✗ | ✓ |
| Built-in query cache with automatic invalidation | ✗ (plugins) | ✗ (separate package) | ✗ | ✗ | ✓ memory or Redis |
| Migration safety checks (lint) | ✗ | ✓ through Atlas | ✗ | ✗ | ✓ `kiln lint` |
| Typed mocks for unit tests | ✗ (sqlmock) | ✗ (real SQLite) | ✗ | `reltest` (untyped) | ✓ `ormtest` |
| Rolled-back transaction per test + factories | ✗ | ✗ (`enttest` opens and migrates) | fixtures (`dbfixture`) | ✗ | ✓ `kilntest` |
| Batched multi-row inserts | ✓ `CreateInBatches` | ✓ `CreateBulk` | ✓ | ✓ `InsertAll` | ✓ `InsertAll`, ids correct on all four databases |
| Extension points | callbacks, plugins | hooks, interceptors | hooks | ✗ | one-line plugins, free when unused |
| Allocation limits enforced in CI | ✗ | ✗ | ✗ | ✗ | ✓ |
| Multi-tenancy that fails safe | ✗ (scopes by hand) | by hand (privacy rules, interceptors) | ✗ | ✗ | ✓ `tenant.Plugin` |
| SQL Server | ✓ | ✗ | ✓ | ✓ | ✓ (newest, least battle-tested) |
| Maturity and ecosystem | very large | large | medium | small | **new** |

**Choose something else when:**

- you want the biggest ecosystem, plugins and Stack Overflow answers: **GORM**;
- your schema is a large graph and you are happy with generated model code: **ent**;
- you prefer writing SQL and want minimal abstraction: **bun**, or **sqlc** for SQL-first code generation;
- you need the most mileage in production today: anything above. kiln is new.

**Choose kiln when** you want one tool for the whole loop: plain structs, compile-checked
queries, migrations written for you from model changes, generators, seeds, caching, mocks and
real-database tests, with a dependency-free core.

**Why Go developers tend to like it:**

- **No magic you can't see.** Everything runs through `database/sql`; every statement can be
  logged; anything automatic (soft delete, plugins) is opt-in and shows up in that SQL.
- **Types instead of strings and `interface{}`.** `Repo[T]` returns `T`; columns can be checked
  at compile time; mocks are typed too.
- **Your structs stay yours.** No embedded base model, no generated model code you can't edit.
- **Performance is measured, not promised.** The overhead per query is published below, and
  CI fails when a change makes common operations allocate more.
- **Small surface, idiomatic errors.** `ctx` first, sentinel errors, savepoints for nested
  transactions, raw SQL whenever you need it.
- **Migrations are the strongest part.** Generated from your structs, linted for risky
  changes, locked across processes, and the same on all four databases.

### In detail: go-rel/rel

kiln's repository API was inspired by rel:

| | rel | kiln |
|---|---|---|
| Typed generic repository (`Repo[T]`) | ✗ (`interface{}`) | ✓ |
| Lifecycle hooks | ✗ | ✓ (After-hook failures roll back) |
| Repository scopes (multi-tenancy) | ✗ | ✓ |
| Offset pagination with totals, batch iteration | ✗ | ✓ `Paginate`, `Each` |
| Cursor (keyset) pagination, both directions | ✗ | ✓ |
| Upsert | partial | ✓ PostgreSQL / MySQL / SQLite |
| Savepoints for nested transactions | ✗ | ✓ |
| Composite primary keys | ✗ | ✓ |
| Many-to-many (preload, link/unlink, cascade) | ✗ | ✓ |
| Change tracking, cascade insert | ✓ | ✓ |
| Mocks for unit tests | `reltest` (untyped) | ✓ `ormtest` (generic) |
| Compile-time checked columns | ✗ | ✓ `kiln gen` |
| Read replicas | ✓ | ✓ (+ `UsePrimary`, `WithConn`) |
| Migration lock across processes | ✗ | ✓ |
| Dry-run SQL, status, redo | partial | ✓ |
| Model + migration generator that edits models | ✗ | ✓ |
| Auto-generated migrations from model changes | ✗ | ✓ (from history or live DB) |
| Models from an existing database | ✗ | ✓ `kiln pull` |
| SQLite table rebuilds for unsupported ALTERs | ✗ | ✓ |
| Seeders | ✗ | ✓ |
| Portable constraint errors | ✓ | ✓ |
| Driver-free core | adapter per DB | ✓ one dialect package |
| Query result cache with automatic invalidation | ✗ | ✓ memory or Redis, opt-in per query |
| Prepared statement cache | ✗ | ✓ opt-in |
