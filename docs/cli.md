[kiln docs](README.md) › CLI reference

# CLI reference

Run commands from anywhere inside your module. Paths come from `kiln.json`.

| Command | What it does |
|---|---|
| `kiln init [-d dialect] [--layout clean\|flat] [--migrations dir] [--models dir] [--runner dir] [--seeds dir] [--repositories dir] [--usecases dir] [--force]` | Create the config, the migrations and seeds packages, and the runner. With `--force`, it re-runs and regenerates the runner, keeping config values for flags you omit. |
| `kiln create <Model> field:type... [--soft-delete] [--no-timestamps] [--table name]` | New model + create-table migration |
| `kiln add-column <Model> field:type...` | Add fields to the model + migration |
| `kiln drop-column <Model> column...` | Remove fields + migration. The Down restores the columns. Dropping `deleted_at` needs `--deleted-rows purge` or `keep`. |
| `kiln rename-column <Model> old new` | Rename a field/column + migration |
| `kiln add-index <Model\|table> column... [-u]` | Index (or unique index) migration |
| `kiln drop-index <Model\|table> column... [-u]` | Drop-index migration |
| `kiln scaffold <Model> [--force]` | Repository interface, kiln implementation and usecase for a model, written once ([details](getting-started.md#project-layout-clean-architecture)) |
| `kiln new <name>` | Empty migration for hand-written changes or data migrations |
| `kiln diff [name] [--dry-run] [--db] [--dsn url]` | Migration from model changes ([details](migrations.md#auto-generated-migrations)) |
| `kiln pull [table...] [--force] [--dsn url]` | Generate models from an existing database |
| `kiln erd [table...] [--out file] [--db] [--dsn url]` | Diagram of the tables and relations (Mermaid) ([details](migrations.md#schema-diagram)) |
| `kiln lint [--all] [--strict] [--dsn url] [--tenant-column col]` | Check migrations for changes that are risky in production ([details](migrations.md#migration-safety-checks)) |
| `kiln audit init [--table name]` | Write the migration for the audit log table ([details](plugins.md#audit-log-audit)) |
| `kiln tenant rls [table...] [--column col]` | Write a migration that adds PostgreSQL row-level security to tenant tables ([details](plugins.md#multi-tenancy-tenant)) |
| `kiln gen [--check]` | Typed columns for every model (`internal/domain/kiln_cols.go`) ([details](orm.md#typed-columns-compile-time-checked)) |
| `kiln migrate [up \| down [n] \| redo \| status \| sql] [--dsn url]` | Run migrations |
| `kiln new-seed <name>` | New seeder file |
| `kiln seed [name...] [--dsn url]` | Run all seeders, or only the named ones |

When `kiln.json` sets `"connect"`, commands that use the database open it with that
function, and `--dsn` is refused
([details](getting-started.md#using-your-applications-connection-instead-of-database_url)). Otherwise the
database URL comes from `--dsn` when you pass it, then from the `DATABASE_URL`
environment variable, then from `DATABASE_URL` in the project's `.env` file.

### Field syntax

`name:type[:modifier...]`, e.g. `email:string:unique:limit=120`, `score:int:default=5`,
`author:references:to=users`.

| Types | |
|---|---|
| `string` (VARCHAR 255) `text` `int` `bigint` `float` `decimal` `bool` `datetime` `date` `time` `bytes` `json` `uuid` | Column types |
| `references` | `author:references` becomes `author_id BIGINT` + a foreign key to `authors(id)` + an index |

| Modifiers | |
|---|---|
| `null` | Allow NULL. The Go field becomes a pointer. Columns are `NOT NULL` by default. |
| `unique`, `index` | Unique constraint / plain index |
| `required` | Keep NOT NULL even without a default (see `add-column` below) |
| `limit=N`, `precision=P`, `scale=S` | Size of string / decimal |
| `default=V` | Column default |
| `to=table` | Referenced table for `references` |

`add-column` makes migrations safe on tables that already contain rows. `NOT NULL` columns
get a zero-value default (`''`, `0`, `false`). New `references` columns are nullable, because
`0` would break the foreign key.
