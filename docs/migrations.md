[kiln docs](README.md) › Migrations and seeds

# Migrations and seeds

## Migrations

A migration is an `Up` and a `Down` function that record operations with the DSL:

```go
func init() {
	Set.Add(20261123120000, "create_orders",
		func(s *schema.Schema) {
			s.CreateTable("orders", func(t *schema.Table) {
				t.ID("id")
				t.References("user_id", "users", schema.Required(), schema.OnDelete("CASCADE"))
				t.String("status", schema.Required(), schema.Limit(20), schema.Default("new"))
				t.Decimal("total", schema.Precision(10), schema.Scale(2))
				t.JSON("meta")
				t.Timestamps()
				t.SoftDelete()
				t.Unique("user_id", "status")
			})
			s.CreateIndex("orders", "", []string{"created_at"}, schema.PartialWhere("deleted_at IS NULL"))

			// Data migration in Go, in the same transaction
			s.Do(func(ctx context.Context, tx schema.Executor) error {
				_, err := tx.ExecContext(ctx, "UPDATE users SET plan = 'free' WHERE plan IS NULL")
				return err
			})
		},
		func(s *schema.Schema) { s.DropTable("orders") },
	)
}
```

| Operations | |
|---|---|
| Tables | `CreateTable`, `CreateTableIfNotExists`, `AlterTable`, `RenameTable`, `DropTable`, `DropTableIfExists` |
| Columns | `AddColumn`, `ChangeColumn`, `RenameColumn`, `DropColumn` |
| Indexes / keys | `CreateIndex`, `CreateUniqueIndex`, `DropIndex`, `DropIndexIfExists`, `AddForeignKey`, `DropForeignKey` |
| Escape hatches | `Exec(sql, args...)`, `Do(func)` |

Table and column names are always quoted, so reserved words, mixed case and odd characters
work as written. A table may name its schema (`"billing.invoices"`; on MySQL, a database).
Derived index and foreign key names then join the schema with `_`
(`idx_billing_invoices_due_at`, `fk_billing_invoices_customer_id`), indexes go in the
table's schema, and `RenameTable("billing.invoices", "billing.bills")` renames within it.
The schema must exist; create it with `Exec` in an earlier migration.

`AlterTable` takes the same column helpers as `CreateTable`, plus `SoftDelete()` and
`Unique(...)`. To turn on soft deletes for a table that already has rows:

```go
Set.Add(20261209120000, "orders_soft_delete",
	func(s *schema.Schema) {
		s.AlterTable("orders", func(a *schema.AlterTable) { a.SoftDelete() }) // nullable deleted_at
	},
	func(s *schema.Schema) { s.DropColumn("orders", "deleted_at") },
)
```

Existing rows get `NULL`, so they stay visible. Then add `DeletedAt *time.Time` to the model.

To turn soft deletes off again, `DropSoftDelete` drops `deleted_at` and makes you say what
happens to the rows already soft-deleted, so they never come back by surprise:

```go
s.AlterTable("orders", func(a *schema.AlterTable) {
	a.DropSoftDelete(schema.PurgeDeleted) // DELETE ... WHERE deleted_at IS NOT NULL, then drop the column
	// or schema.KeepDeleted: they become ordinary rows again, visible to every query
})
```

Remove the `DeletedAt` field from the model in the same release, and drop indexes on
`deleted_at` first (SQLite refuses to drop an indexed column). `kiln drop-column Order
deleted_at --deleted-rows purge` (or `keep`) edits the model and writes this migration.
`Timestamps()` isn't offered on `AlterTable`: adding required columns to a table with rows
needs a default, so add them with `a.DateTime("created_at", schema.Required(), schema.Default(...))`.

`ChangeColumn` describes the whole new column, the same on every database: options you leave
out are removed. `ChangeColumn("t", "c", schema.Int, schema.Required())` drops an existing
default; pass `schema.Default(...)` to keep one.

Column types: `ID String Text SmallInt Int BigInt Float Decimal Bool DateTime Date Time
Bytes JSON UUID`. `DateTime` is `TIMESTAMPTZ` on PostgreSQL, `DATETIME(6)` on MySQL, `DATETIME2` on SQL
Server and `DATETIME` (text) on SQLite. All of them keep at least microseconds; on MySQL
`Time` is `TIME(6)` too. A `CURRENT_TIMESTAMP` default (`schema:"default:now"`) means the
current time in UTC, the zone kiln writes and reads times in. On MySQL it's
`(UTC_TIMESTAMP(6))` (MySQL 8.0.13+ or MariaDB 10.2+), and on SQL Server
`SYSUTCDATETIME()`. A plain `CURRENT_TIMESTAMP` would store the server's local time
in a column with no zone, which reads back hours off. `kiln diff` treats every server's
spelling of "now" as the same default.

MySQL tables made by older kiln versions have `DATETIME` columns with whole seconds. To keep
fractions, change them:
`a.ChangeColumn("created_at", schema.DateTime, schema.Required())` writes `DATETIME(6)`. Column options: `Required Unique Limit Precision Scale Default Primary
Unsigned`, plus `SQLType("CITEXT")` for a database-specific type. Index options:
`UniqueIndex`, `PartialWhere`, `IndexIfNotExists`. Foreign key options: `OnDelete`,
`OnUpdate`, `FKName`.

**Runner behaviour**

- Versions are timestamps, and migrations apply in version order.
- Each migration runs in its own transaction, together with its `schema_migrations` row.
  MySQL commits DDL implicitly, so a failed MySQL migration can be half-applied.
- A database lock stops two processes from migrating at once.
- `migrate status` marks migrations recorded in the database but missing from code.
  `down` refuses to roll those back.
- Each applied migration's row records its source file and a checksum (SHA-256 of the SQL
  its Up produces). If an applied migration is edited later, `migrate status` marks it
  `CHANGED SINCE APPLIED` and `up` logs a warning. Edits inside `s.Do` functions aren't detected.
  Older `schema_migrations` tables get the two columns on the next `up` or `down`.
- From code: `migrate.New(db, migrations.Set.List()).Up(ctx)`, e.g. on app start-up.
  Options: `WithTable`, `WithLog`, `WithoutLock`.

## Auto-generated migrations

You can edit model structs directly and let kiln write the migration:

```bash
kiln diff                  # writes database/migrations/<ts>_auto.go
kiln diff add_slugs        # ...named add_slugs
kiln diff --dry-run        # print only
kiln diff --db             # compare with the live database instead of the migrations
kiln pull                  # the reverse: models from an existing database
```

On PostgreSQL, `kiln pull` turns array columns into `kilnpg.Array[T]` fields and each enum
type into a Go string type with one constant per value (`OrderStatusPaid OrderStatus =
"paid"`), in `enum_<name>.go`. Arrays of types with no Go equivalent, such as `box[]`, stay
plain strings.

### Schema diagram

```bash
kiln erd                       # print a Mermaid diagram of the schema the migrations build
kiln erd --out docs/schema.md  # write it into Markdown; GitHub and GitLab draw it
kiln erd users posts           # only these tables
kiln erd --db                  # from the live database instead
```

```mermaid
erDiagram
    users {
        bigint id PK
        string email UK
        text bio "null"
    }
    posts {
        bigint id PK
        bigint user_id FK
        bigint editor_id FK "null"
        string_200 title
    }
    users ||--o{ posts : "user_id"
    users |o--o{ posts : "editor_id"
```

Each table lists its columns with `PK`/`FK`/`UK`, `"null"` for nullable ones and the values of
PostgreSQL enum columns (`"new | paid | shipped"`). Each foreign
key is a relationship labelled with its column: one-to-many, one-to-one when the key is
unique, and optional when it is nullable. A many-to-many join table shows as a table with two
keys. No database is needed: like `kiln diff`, it replays your migrations. Steps written as raw
SQL or Go code can't be read that way, and `kiln erd` says so; use `--db` for those.

### What the models control

For each table that has a model, the model decides:

- which **columns** exist (new fields are added, removed fields are dropped)
- each column's **type**, from the Go type, which a `schema` tag can override
- **nullability**: pointer, `sql.Null*`, slices and maps are nullable; anything else is `NOT NULL`

Everything else is described with a `schema` tag. It is compared only when you declare it, so
details you wrote by hand in migrations are never "corrected" away.

```go
type Post struct {
	ID     int64   `db:"id,primary"`
	Slug   string  `db:"slug" schema:"limit:80,unique"`
	Body   string  `db:"body" schema:"type:text"`
	Price  float64 `db:"price" schema:"type:decimal,precision:10,scale:2"`
	UserID int64   `db:"user_id" schema:"references:users,ondelete:CASCADE"`
	Status string  `db:"status" schema:"index,default:draft"`
	Code   string  `db:"code" schema:"uniqueindex:uniq_posts_code_tenant"`
	Tenant int64   `db:"tenant" schema:"uniqueindex:uniq_posts_code_tenant"` // composite
	Title  *string `db:"title"`                                              // nullable
	Cache  string  `db:"cache" schema:"-"`                                   // not managed by diff
}
```

| Tag key | Meaning |
|---|---|
| `type:<t>` | `text`, `decimal`, `date`, `time`, `uuid`, `json`, `smallint`, … |
| `sqltype:<SQL>` | Exact database type |
| `null` / `notnull` | Override nullability from the Go type |
| `limit:N`, `precision:P`, `scale:S` | Sizes |
| `default:V` | Column default |
| `unique` | Unique index on this column |
| `index` / `index:name` | Plain index; columns sharing a name form a composite index |
| `uniqueindex` / `uniqueindex:name` | Same, unique |
| `references:table[.col]` | Foreign key (also implied by a `belongs_to` association) |
| `ondelete:ACTION` | `CASCADE`, `SET NULL`, `RESTRICT`, … |
| `-` | Ignore this field for schema purposes |

### Safety rules

- Tables without a model are **never dropped**, and indexes the models don't mention are
  left alone.
- A new `NOT NULL` column gets a zero default, so existing rows are fine. The diff prints a
  note when it does this.
- If a column disappears while a similar one appears, the diff prints a **rename hint**.
  Replace the drop/add pair with `s.RenameColumn(...)` to keep the data.
- Every generated `Down` restores the previous schema, including dropped columns.
- The CLI generators write matching tags, so `kiln diff` right after `create`/`add-column`
  reports "schema is up to date". Running `diff` after `pull` also reports no changes.
- `pull` reads columns, types, nullability, lengths, keys, indexes and foreign keys, but not
  column defaults (their SQL differs per database). Add `schema:"default:..."` by hand where
  you want the model to own one.

**Always read a generated migration before applying it.** It is an ordinary Go file, so you
can edit it. `kiln diff` also runs the [safety checks](#migration-safety-checks) on the
migration it writes and prints anything risky.

## Migration safety checks

A migration that works on your laptop can still break production: the table has millions of
rows, the old version of the app is still serving traffic during the deploy, or a lock blocks
every write for minutes. `kiln lint` reads your migrations and points these out **before**
they run, with a safer way to do each one.

```bash
kiln lint                      # migrations not yet applied (with "connect" in kiln.json or
                               # DATABASE_URL set), otherwise the newest migration
kiln lint --all --strict       # every migration; fail on warnings too (good for CI)
```

```text
20260301120000_drop_legacy
  WARN  drop-column  users.legacy_score
        drops the column and its data; the app version still running during the deploy breaks if it uses it
        fix: first deploy code that no longer reads or writes it, then drop it in a later release
        (reviewed? add s.AllowUnsafe("why", "drop-column") to the migration)

checked 1 pending migration(s): 0 error(s), 1 warning(s), 0 info
```

Each migration is checked against the schema built by the migrations before it, so changes to
a table created in the **same** migration are never reported (it is still empty).

| Check | Level | What it catches |
|---|---|---|
| `not-null-without-default` | error | Adding a `NOT NULL` column with no default to an existing table: fails as soon as it has rows |
| `concurrent-index-mixed` | error | A `Concurrently()` index together with other changes (PostgreSQL): those changes are no longer atomic |
| `allow-unsafe-no-reason` | error | `s.AllowUnsafe` without a reason |
| `drop-table`, `drop-column` | warning | Data loss, and the running app version breaks if it still uses them |
| `delete-rows` | warning | `DropSoftDelete(schema.PurgeDeleted)` permanently deletes the soft-deleted rows |
| `rename-table`, `rename-column` | warning | The running app version breaks. Safer: add, backfill, switch, drop |
| `change-column-type` | warning | Rewrites the table under a lock; may lose data if the type narrows |
| `set-not-null` | warning | Fails if any row is still `NULL`. The fix shows the backfill |
| `unique-on-existing` | warning | A unique index fails over duplicates. The fix shows the query that finds them |
| `index-locks-writes` | warning | PostgreSQL: `CREATE INDEX` blocks writes while it builds. Use `schema.Concurrently()` |
| `foreign-key-on-existing` | info | Every existing row is checked while locks are held |
| `raw-sql` | info | `s.Exec` / `s.Do` steps cannot be checked |
| `irreversible` | info | No `Down` function |
| `tenant-column-without-index` | warning | With `tenant_column` in `kiln.json` (or `--tenant-column`): a table with the tenant column but no index starting with it, so every tenant query scans all tenants' rows. Checks the schema after all migrations |

Errors make `kiln lint` exit non-zero; with `--strict`, warnings do too.

**Reviewed it and it's fine?** Say so in the migration. The reason is required, so the
decision is recorded in the code for whoever reads it next:

```go
set.Add(20260301120000, "drop_legacy", func(s *schema.Schema) {
	s.AllowUnsafe("legacy_score unused since v2.3", "drop-column")
	s.DropColumn("users", "legacy_score")
}, func(s *schema.Schema) {
	s.AddColumn("users", "legacy_score", schema.Int)
})
```

Without check names, `AllowUnsafe` silences every check in that migration.

**Indexes without downtime (PostgreSQL).** `schema.Concurrently()` builds the index without
blocking writes. kiln runs that migration outside a transaction automatically, because
PostgreSQL refuses `CREATE INDEX CONCURRENTLY` inside one. Keep the index alone in its
migration; other databases ignore the option.

```go
s.CreateIndex("orders", "", []string{"customer_id"}, schema.Concurrently())
```

In Go code, the same checks are available as `migrate.Lint(kind, migrations, filter)` and
`migrator.LintPending(ctx)`.

**In CI:**

```yaml
- run: go run github.com/mhdaslam790/kiln@latest lint --all --strict
```

## Seeds

```bash
kiln new-seed admin_user     # database/seeds/<ts>_admin_user.go
kiln seed                    # run all, in file order
kiln seed admin_user         # run only this one
```

```go
func init() {
	Set.Add("admin_user", func(ctx context.Context, db *orm.DB) error {
		return orm.For[domain.User](db).Insert(ctx,
			&domain.User{Name: "Admin", Email: "admin@example.com"},
			orm.OnConflictDoNothing("email")) // seeders should be safe to re-run
	})
}
```

Each seeder runs in its own transaction. From code: `seeds.Set.Run(ctx, db, names...)`.
