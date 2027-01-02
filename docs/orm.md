[kiln docs](README.md) › Using the ORM

# Using the ORM

## Models

A model is a plain struct. Conventions cover most cases, and tags handle the rest.

```go
type User struct {
	ID        int64                          // "ID" is the primary key, auto-increment
	Name      string                         // column "name"
	Email     string         `db:"email"`
	Bio       *string                        // pointer = nullable
	Prefs     map[string]any `db:"prefs,json"` // stored as JSON
	CreatedAt time.Time                      // set on insert
	UpdatedAt time.Time                      // set on insert and update
	DeletedAt *time.Time                     // enables soft delete

	Posts   []Post   // has many   (posts.user_id → users.id)
	Profile *Profile // has one    (profiles.user_id → users.id)
}

type Post struct {
	ID     int64
	UserID int64
	User   *User // belongs to  (posts.user_id → users.id)
	Title  string
}
```

| Rule | |
|---|---|
| Table name | snake_case plural of the type (`BlogPost` → `blog_posts`), or a `TableName() string` method; it may name a schema (`"billing.invoices"`) |
| Column name | snake_case of the field (`AvatarURL` → `avatar_url`), or `db:"name"` |
| Primary key | the `ID` field, or fields tagged `primary`. Several `primary` fields make a composite key. |
| `db` tag options | `primary`, `auto` / `noauto` (auto-increment key; `auto` on another field is an error), `json`, `readonly`, `omitempty`; `db:"-"` skips the field |
| Associations | detected from struct/slice fields; override the keys with `ref:"owner_col" fk:"target_col"` |
| Embedding | embedded structs are flattened, so a shared `Base{ID, CreatedAt, UpdatedAt}` works, also unexported (`base`). A field of the outer struct hides an embedded one with the same column, as in Go; two at the same depth are an error. Embed by value: `*Base` is refused with an error |

**Read-only columns**: tag a column the database fills (a default, a trigger, a generated
column) `readonly`. kiln never writes it, not even from an upsert's update list, and reads it
back after `Insert`, `InsertAll` and `Update`, so the struct shows the database's value.
That's one extra query per write, only for models with `readonly` fields. An `Update` or
update list that names only `readonly` fields is an error.

**Zero values and database defaults**: an insert writes every field, zero values
included. A `0`, `false` or `""` you set is stored as such, even over a column default.
Tag a field `omitempty` to have its zero value mean "use the column's default". `Insert`
and `InsertAll` then leave the column out, and read the value the database filled in back
into the struct, so a later `Update` doesn't write the zero back. That costs one extra
query per statement, only when a column was left out. `InsertAll` sends records that
leave out different columns one at a time. `Update` writes `omitempty` fields like any
other: zero there means zero.

**Bytes and JSON**: a `[]byte` (or `json.RawMessage`) field reads NULL as `nil` and an
empty value as an empty, non-nil slice, on every database. Binary data belongs in `[]byte` and text in `string`:
PostgreSQL sends a Go `string` as text, which can't hold a NUL byte, and SQL Server's
driver sends a `[]byte` as binary, which a text column (`NVARCHAR`) stores as UTF-16, so
`"héllo"` comes back garbled. A `json.RawMessage` is JSON text, and kiln sends it as text
on SQL Server. A `json` field
writes a nil map, slice or pointer as NULL (a zero struct as its JSON). It reads NULL, an
empty string, `null` and white space as the zero value. Invalid JSON, or JSON of another
shape (an array for a map), is an error that names the column.

**Numbers** are read into any integer or float field. A value the field can't hold is an
error, never a cut or wrapped value: 300 into an `int8`, or a negative into a `uint32`
(`orm: column i8: value 300 overflows int8`). A `uint64` above the `int64` range needs an
unsigned column, which only MySQL has (`schema.Unsigned()`). PostgreSQL, SQLite and SQL
Server refuse to store it. A `Decimal` reads into `float64` (approximate) or `string`
(exact, the digits the database returns). Use `string`, or a decimal type with its own
`Scan`, for money. SQLite has no exact decimal type: it stores `1.5` in a `DECIMAL(20,0)`
as 1.5, and reading that into an `int64` fails, where PostgreSQL and MySQL round it on
write.

**Times** are written and read in UTC on every database, with microseconds: a `time.Time`
read back equals (`==`) the one written, whatever zone it was in, and `q.Eq("created_at",
t)` finds it. kiln's own `created_at`/`updated_at` (and `db.Now()`) are cut to whole
microseconds for the same reason. Raw SQL such as `NOW()` in a `q.Expr` runs in the
server's zone. Compare with `UTC_TIMESTAMP()` (MySQL) or `SYSUTCDATETIME()` (SQL Server),
or pass `db.Now()` as an argument.

**NULL** read into a field that isn't a pointer gives its zero value: `""`, `0`, `false`, a
zero `time.Time`, a nil slice or map. It's the same on every database, and for scalars too
(`db.Query(ctx, &n, "SELECT MAX(id) FROM t")` on an empty table gives 0). Use a pointer or
an `sql.Null*` type to tell NULL from the zero value. A type with its own `Scan` method
decides for itself.

The `schema:"..."` tag only matters to `kiln diff`/`pull` (see
[Auto-generated migrations](migrations.md#auto-generated-migrations)). The ORM ignores it at runtime.

## Querying

```go
db := orm.Open(sqlDB, dialect.Postgres())
users := orm.For[User](db)

u, err := users.FindByID(ctx, 1)                      // orm.ErrNotFound if missing
u, err  = users.Find(ctx, q.Eq("email", "a@b.c"))     // first match
list, err := users.FindAll(ctx,
	q.Eq("active", true),
	q.Or(q.Gt("age", 18), q.Null("age")),
	q.Like("email", "%@corp.com"),
	q.Sort("-created_at", "id"), q.Limit(20), q.Offset(40))
n, err  := users.Count(ctx, q.In("role", "admin", "owner"))
ok, err := users.Exists(ctx, q.Eq("email", e))

if errors.Is(err, orm.ErrNotFound) { ... }
```

**Totals**, typed by the column (from [`kiln gen`](#typed-columns-compile-time-checked), or
`q.Col[int64]("amount")`):

```go
c := domain.OrderCols
total, err := orm.Sum(ctx, orders, c.Amount, c.Status.Eq("paid")) // int64, like the column
avg, err := orm.Avg(ctx, orders, c.Amount)                        // float64 (integers not rounded)
first, err := orm.Min(ctx, orders, c.CreatedAt)                   // time.Time; orm.ErrNotFound if none
largest, err := orm.Max(ctx, orders, c.Amount)
byStatus, err := orm.CountBy(ctx, orders, c.Status)              // map[Status]int64
revenue, err := orm.SumBy(ctx, orders, c.Country, c.Amount)       // map[string]int64
```

They apply the same filters, scopes, soft delete and plugins as `FindAll` (with the tenant
plugin, a tenant only adds up its own rows). `Sum` of nothing is 0. `CountBy`/`SumBy` leave out
rows where the grouping column is NULL. For anything else, `db.Select` takes any query.

**Filters**: `Eq Ne Lt Lte Gt Gte Like NotLike Null NotNull In NotIn InOf Between`,
combined with `And Or Not`, plus `Expr("lower(email) = ?", e)` for raw SQL fragments.
**Modifiers**: `Sort("-col")` (`-` means descending), `Limit`, `Offset`, `Page(page, size)`,
`Select(cols...)`, `Distinct()`, `Group`, `Having`, `Join`, `LeftJoinOn`, `ForUpdate()`
(row lock), `Unscoped()` (include soft-deleted rows).

**NULL**: `q.Eq("bio", v)` with a value that is sent as NULL (`nil`, a nil pointer, an invalid
`sql.Null*` such as `sql.NullString{}`, or a `driver.Valuer` that gives nil) means
`bio IS NULL`; `q.Ne` means `IS NOT NULL`. So `q.Col[*string]("bio").Eq(nil)` and
`q.Eq("bio", u.Bio)` with a nil `u.Bio` find the NULL rows. `Lt`, `Gt`, `Between`, `Like`
and `q.Expr` compare with NULL as SQL does, which matches no row; use `q.Null`/`q.NotNull`.

**`In` and `NotIn`**: `q.In("id", ids)` with a slice is the same as `q.In("id", ids...)`
(a `[]byte`, or a slice type that implements `driver.Valuer`, counts as one value). An
empty list matches nothing for `In` and everything for `NotIn`. A `nil` in the list means
NULL, as with `Eq` and `Ne`: `q.In("bio", "x", nil)` matches `"x"` or NULL, and
`q.NotIn("bio", "x", nil)` matches anything but `"x"` and NULL. Without a `nil`, `NotIn`
follows SQL: rows where the column is NULL don't match (`q.NotIn("bio", "x")` skips them),
the same as `Ne`. To include them, use `q.Or(q.NotIn("bio", "x"), q.Null("bio"))`.

Each value of an `In` list is one parameter, and a statement can carry only so many:
2,100 on SQL Server, 65,535 on PostgreSQL and MySQL, 32,766 on SQLite (999 in builds
before 3.32). A longer list fails with the database's error. Split it yourself, or select
the keys with a sub-query (`q.In("user_id", q.From(...))`). The lists kiln builds itself
(`InsertAll`, `Preload`, `Link`, `Unlink`) are split for you.

**With a join**, a plain name that is one of the model's own columns means the main table's
column, in filters, `Select`, `Sort`, `Group` and `Having`. So
`users.FindAll(ctx, q.Join("posts", "posts.user_id = users.id"), q.Eq("id", 7))` filters on
`users.id`, even though `posts` has an `id` too. To use the joined table's column, qualify it
(`posts.id`). Names that only the joined table has (`title`) and expressions are left as written.

A join repeats the main record once per matching row. Add `q.Distinct()` to get each record
once: `users.FindAll(ctx, q.Join("posts", ...), q.Distinct())` returns each user who has
posts once, and `Count`, `Paginate`, `Iter`, `Each` and `Cursor` count and walk the same
records. With `Distinct`, every `Sort` field must be selected; that's a PostgreSQL and SQL
Server rule. Selecting the whole model always satisfies it, but `Select("name")` with
`Sort("email")` doesn't.

`Sort` fields and `Set` targets are always column names (`name`, `users.name`, even
`display name`), and so is `q.F` (`q.Eq("a", q.F("b"))`): kiln quotes them, so a `?sort=`
parameter can't inject SQL, and an unknown
name is an error. Check user input against your own list of sortable columns anyway, so users
can't sort by columns you don't want exposed. Filter field names may be expressions
(`q.Gt("COUNT(*)", 5)`), so never build those from user input. For the same reason, a column
whose name has a space, a quote, a bracket or a parenthesis (`display name`, `it's`) can't be
named in a filter, `Select`, `Group` or an index's columns; use `q.Expr` with the name quoted.
Everywhere else kiln quotes such names: the model's reads and writes, `Sort`, `Set` and
migrations, as well as reserved words (`user`, `order`) and mixed case (`UserID`). `Update` of a row that no longer exists writes nothing and returns nil. Add a
`db:"version,lock"` field to get `ErrStale` instead.

Write `?` placeholders in `Expr` and raw SQL. They are converted to `$1`/`@p1` per dialect
(`??` gives a literal `?`, e.g. PostgreSQL's `jsonb ?? 'key'`). A `?` inside a string, a
quoted name or a comment is left alone, by each database's rules: `'...'`, `"..."`,
`` `...` ``, `-- ...`, `/* ... */`; also `$$...$$` and `E'...'` on PostgreSQL, `[...]` on SQL
Server, and `#` comments and backslash escapes on MySQL. Don't write PostgreSQL's own `$1`:
kiln numbers the arguments over the whole statement, so it is an error.

Next to other filters, an `Expr` is wrapped in its own parentheses, so an `OR` inside it stays
inside: `users.FindAll(ctx, q.Expr("role = ? OR role = ?", "a", "b"))` still has the
soft-delete and tenant filters applied to both sides.

**Inside JSON columns** (fields tagged `db:"prefs,json"`), on all four databases:

```go
users.FindAll(ctx, q.JSON("prefs", "theme").Eq("dark"))
users.FindAll(ctx, q.JSON("prefs", "limits", "max").Gt(10))           // numbers compare as numbers
users.FindAll(ctx, q.JSON("prefs", "beta").Eq(true))                  // JSON true/false
users.FindAll(ctx, q.JSON("doc", "items", "0", "sku").Eq("A-1"))      // digits = array index
users.FindAll(ctx, q.JSON("prefs", "note").IsNull())                  // missing or null
users.FindAll(ctx, q.JSONContains("prefs", map[string]any{"beta": true})) // PostgreSQL, MySQL
```

The Go type of the value picks the comparison: text, number or boolean. Keys are sent as
query parameters, so any key is safe, even one from user input: a key holding quotes, dots or
`*` reads exactly that key. A key of only digits is an array index on MySQL, SQLite and SQL
Server, so there it can't read an object key such as `"0"` (PostgreSQL reads either). `JSONContains` (`@>` on
PostgreSQL, `JSON_CONTAINS` on MySQL) returns an error on SQLite and SQL Server instead of
running slowly. On PostgreSQL, index what you filter on, e.g. a GIN index for `JSONContains`.

**Arbitrary queries** go into any struct or scalar:

```go
var stats []struct {
	UserID int64 `db:"user_id"`
	N      int   `db:"n"`
}
err = db.Select(ctx, &stats, q.From("posts").
	Select("user_id", "COUNT(*) AS n").
	Where(q.In("user_id", q.From("users").Select("id").Where(q.Eq("active", true)))). // sub-query
	Group("user_id").
	Having(q.Gt("COUNT(*)", 5)))

var names []string
err = db.Query(ctx, &names, "SELECT name FROM users WHERE age > ?", 30)   // raw SQL
_, err = db.Exec(ctx, "UPDATE counters SET n = n + 1 WHERE id = ?", 1)
```

Into a struct, each result column fills the field with that column name, or else the
field of that name (`Name`). Letter case doesn't matter, as in SQL, so a field tagged
`db:"userName"` is found when PostgreSQL returns an unquoted alias as `username`.
Columns that match no field are skipped, so `SELECT *`, joins and extra expressions
work, and a column added to the table before the code that reads it breaks nothing.

### Typed columns (compile-time checked)

Column names as strings (`q.Eq("emial", x)`) compile even when misspelled. Run
`kiln gen` once to get typed columns instead. The compiler then checks both the
**column name** and the **value type**:

```bash
kiln gen        # writes internal/domain/kiln_cols.go
```

```go
c := domain.UserCols

adults, err := users.FindAll(ctx, c.Age.Gte(18), c.Status.Eq("active"), c.CreatedAt.Desc())
u, err := users.Find(ctx, c.Email.Eq("ann@x.io"))
n, err := users.UpdateAny(ctx, c.Email.In("a@x.io", "b@x.io"), c.Status.Set("active"), c.Age.Inc(1))
err = db.Select(ctx, &names, users.Query(q.Select(q.Names(c.Name)...), c.Name.Asc()))

users.Find(ctx, c.Emial.Eq("x"))   // compile error: type domain.userCols has no field or method Emial
users.Find(ctx, c.Age.Eq("ten"))   // compile error: cannot use "ten" as int value
```

The generated file looks like this. Your own types (`Status`) and imported types
(`time.Time`, `uuid.UUID`) are kept:

```go
// Code generated by kiln gen. DO NOT EDIT.
var UserCols = userCols{ID: "id", Email: "email", Age: "age", Bio: "bio", Status: "status", ...}

type userCols struct {
	ID     q.Col[int64]
	Email  q.Col[string]
	Age    q.Col[int]
	Bio    q.Col[string] // nullable: a *string field; use Bio.IsNull() / NotNull()
	Status q.Col[Status]
	...
}
```

Every `q.Col[T]` has `Eq Ne Lt Lte Gt Gte Between In NotIn InQuery Like NotLike IsNull NotNull`,
`EqCol` (compare two columns), `Asc`/`Desc`, `Set`/`SetNull`/`Inc` for `UpdateAny`, and `Of("u")`
to qualify it for joins (`u.email`).

Keeping the file current:

- `kiln create`, `add-column`, `drop-column` and `rename-column` refresh it automatically once it
  exists.
- After editing structs by hand, run `kiln gen` again, or add `//go:generate kiln gen` to a
  models file.
- In CI, `kiln gen --check` fails when the file is stale.

String columns keep working everywhere, so you can switch gradually. `orm.Describe(User{})` returns
the same table and column information at runtime, which is useful for admin screens or exports.

## Writing data

```go
err = users.Insert(ctx, &u)                // fills u.ID, CreatedAt, UpdatedAt
err = users.InsertAll(ctx, batch)          // batched multi-row INSERTs; IDs filled in place
err = users.Update(ctx, &u)                // all columns
err = users.Update(ctx, &u, "Name")        // only these fields (+ updated_at)
err = users.Save(ctx, &u)                  // insert if new, update otherwise
err = users.Delete(ctx, &u)                // soft delete if the model has DeletedAt
err = users.Restore(ctx, &u)               // undo a soft delete
err = users.HardDelete(ctx, &u)            // real DELETE

// Set-based writes
n, err := users.UpdateAny(ctx, q.Lt("last_seen", cutoff), q.Set("active", false), q.Inc("logins", 1))
n, err  = users.DeleteAny(ctx, q.Eq("spam", true))         // soft on a soft-delete model
n, err  = db.DeleteAny(ctx, users.Query(q.Eq("spam", true))) // real DELETE
// A nil filter is an error, so a forgotten filter can't write the whole table.
// Pass q.Expr("1=1") to mean every row; on a Scope'd repository, nil means the scope.

// Upserts (PostgreSQL, MySQL, SQLite)
users.Insert(ctx, &u, orm.OnConflictUpdate([]string{"email"}, "name")) // update name on conflict
users.Insert(ctx, &u, orm.OnConflictDoNothing("email"))

// Portable constraint errors
if orm.IsUniqueViolation(err) { ... }
if orm.IsForeignKeyViolation(err) { ... }
```

After an upsert the record holds the id of the row it inserted or updated, also when the
update changed no value. A row skipped by `OnConflictDoNothing` keeps a zero id.

The update list names columns. An update that changes a row also moves its `updated_at`,
even when the list doesn't name it (as with `Update(ctx, &u, "Name")`), and never writes
`created_at`. Afterwards kiln reads the row back into the record, so the record shows the
row as it is, with its original `created_at` and the old values of columns the update left
alone. That's one extra query per upsert.

The columns you name are the conflict target. MySQL's `ON DUPLICATE KEY UPDATE` takes no
target and fires on a duplicate of any unique key, so kiln only updates a row whose
named columns match the record. A duplicate on another unique key changes nothing: on
MySQL the record is skipped (zero id, no error), while PostgreSQL and SQLite return the
unique violation. `OnConflictDoNothing` on MySQL skips a duplicate on any unique key. On PostgreSQL and SQLite
the target must be a primary key or unique index, or the insert fails. MySQL doesn't check
it, so the record is simply inserted. An `InsertAll` whose records repeat a key applies
them in order on every database: with an update the last record wins, with
`OnConflictDoNothing` the first. SQL Server has no upsert in kiln: use a `MERGE` with
`db.Exec`.

### Soft delete

A model with a `DeletedAt *time.Time` field is soft-deleted: `Delete` sets `deleted_at`,
and every repository read (`Find`, `FindAll`, `Count`, `Exists`, `Paginate`, `Iter`,
`Cursor`, aggregates, preloads, `users.Query()` in sub-queries) skips those rows unless
you pass `q.Unscoped()`. Deleting a record that is already deleted changes nothing: it
keeps the first deletion time and runs no hooks. The same goes for `HardDelete` of a row
that is already gone and `Restore` of a live record: no error, no hooks, no audit entry.
`HardDelete` after a soft delete removes the row.

`q.Unscoped()` lifts only the soft-delete filter. A tenant's filter and a `Scope(...)` stay,
and it applies only to the query it's given to: an unscoped sub-query leaves the outer
query scoped, and the other way round. It never turns a delete into a real one.
`DeleteAny` on a soft-delete model marks rows deleted even on an unscoped repository. To
remove rows for good, use `HardDelete`, or `db.DeleteAny(ctx, users.Query(...))` in bulk.

A soft-deleted row still holds its unique keys. Under a plain unique index (`email`), a new
user with a deleted user's email is a unique violation (`orm.IsUniqueViolation`), and an
upsert on that key brings the deleted row back. To let live rows reuse a key, index only
live rows: `s.CreateUniqueIndex("users", "users_email_live", []string{"email"},
schema.PartialWhere("deleted_at IS NULL"))` on PostgreSQL, SQLite and SQL Server. MySQL has
no partial indexes. Upserts match that index, and restoring a row whose key is now taken
is a unique violation.

Two places don't know your model, so they don't add the filter:

- `db.Count(ctx, "users", ...)` takes a table name. Use `orm.For[User](db).Count` instead.
- A join to a soft-deleted table (`q.Join("users", ...)` from posts) includes rows that join
  to deleted users. Add `q.Null("users.deleted_at")` when you want only live ones.

### Update only what changed

```go
cs := orm.Track(&u)              // take a snapshot
u.Name = "New name"
cs.Changed()                     // []string{"Name"}
users.UpdateChanged(ctx, &u, cs) // UPDATE users SET name = $1, updated_at = $2 WHERE id = $3
```

Without changes, `UpdateChanged` sends no query and runs no hooks. Fields a `BeforeUpdate`
hook sets (a slug from the title) are written too, because the changes are taken after the
hooks run. If the hooks undo every change, nothing is written. After a successful update,
the snapshot is reset.

### Optimistic locking

Two people open the same record, both edit it, and the second save silently overwrites the
first. Tag an integer field with `lock` and kiln refuses that second save:

```go
type Doc struct {
	ID      int64
	Body    string
	Version int `db:"version,lock"`
}

err := docs.Update(ctx, &doc) // UPDATE docs SET ..., version = version + 1 WHERE id = ? AND version = ?
if errors.Is(err, orm.ErrStale) {
	// someone saved first: reload and reapply, or tell the user
}
```

- `Insert` starts the version at 1; each successful `Update`, `Delete` (soft or hard) and
  `Restore` bumps it in the database and in your struct, so the next save works without a
  reload. Deleting or restoring a record that is already in that state, at its version, is
  not a conflict: nothing changes. A copy read before the row changed gets `ErrStale`.
- Partial updates (`Update(ctx, &doc, "Body")`) are checked too. The version itself is never
  written from the struct: it only ever increases by one.
- On `ErrStale` nothing was written, and the fields kiln manages (`updated_at`, the version)
  keep their values, so you can reload or retry. Changes your `BeforeUpdate` hook made stay.
- Bulk calls (`UpdateAny`, `DeleteAny`, `InsertAll` conflict updates) are explicit queries and
  are not version-checked.
- No database locks are held. Models without a `lock` field are not affected.

Adding it to an existing table: `s.AddColumn("docs", "version", schema.Int, schema.Required(), schema.Default(0))`.

### Composite primary keys

```go
type PostTag struct {
	PostID int64  `db:"post_id,primary"`
	Tag    string `db:"tag,primary"`
	Weight int
}
tags := orm.For[PostTag](db)
pt, err := tags.FindByPK(ctx, postID, "go") // keys in field order
```

`Update`, `Delete`, `Save`, upserts and the read-back of defaults and `readonly` columns
match every key column. A record whose key parts are all zero is refused, as with a zero
single key, but one part alone may be `0` or `""`. `FindByID` and `Cursor` need a single
key. So does many-to-many, which says so unless you name the owner column with `ref`.
Preloads to and from a model with a composite key work as usual.

### Cascade insert

```go
u := User{
	Name:    "Ada",
	Profile: &Profile{Bio: "..."},                        // has one
	Posts:   []Post{{Title: "first"}, {Title: "second"}}, // has many
}
err := users.Insert(ctx, &u, orm.Cascade()) // one transaction; foreign keys set for you
```

Belongs-to parents are inserted first, then the record, then its children. Records that
already have a primary key are linked, not re-inserted.

## Associations

Associations are loaded on demand:

```go
users.Preload(ctx, &u, "Posts", "Profile")
users.PreloadAll(ctx, list, "Posts.Comments")                       // nested: one query per level
db.Preload(ctx, &u, "Posts", q.Eq("published", true), q.Sort("-id")) // filtered
```

Filters, joins, `q.Select` and `q.Sort` apply to the last level of the path. A `q.Select`
always reads the column that matches children to their parents, even if you leave it out.
`q.Sort` orders each parent's children. `q.Limit` and `q.Offset` count across the whole
level, not per parent: `q.Limit(3)` loads three posts in all. To get "the latest N per user",
query each user or use a window function in `db.Select`.

Paths passed to one `Preload` or `PreloadAll` call that share a prefix load it once:
`users.PreloadAll(ctx, list, "Posts.Comments", "Posts.User")` reads the posts once and
loads both comments and users onto them. Each `db.Preload` call loads its one path afresh,
so a second call on the same records replaces what the first loaded under that path.

Each level is one `IN (...)` query on the parents' keys. When there are more keys than one
statement can carry (about 2,000 on SQL Server, 65,000 on PostgreSQL and MySQL, 900 on
SQLite), the level is split into several queries, and each record's children keep the
order of `q.Sort`. `q.Limit` and `q.Offset` would then apply to each query rather than to
the whole level, so a preload that needs several queries refuses them with an error.

### Many-to-many

Declare the join table with an `m2m` tag:

```go
type User struct {
	ID    int64
	Roles []Role `m2m:"user_roles"` // join columns user_id, role_id
}

type Article struct {
	ID      int64
	Related []Article `m2m:"related_articles,article_id,related_id"` // explicit columns (required for self-references)
}
```

```go
users.Preload(ctx, &u, "Roles")                         // join table, then roles: two queries
db.Preload(ctx, &list, "Roles", q.Sort("name"))         // filters/sorting apply to the roles

users.Link(ctx, &u, "Roles", &admin, &editor)           // add join rows; existing links are kept
users.Link(ctx, &u, "Roles", roleID)                    // bare keys work too
users.Unlink(ctx, &u, "Roles", &admin)                  // remove one link
users.Unlink(ctx, &u, "Roles")                          // remove all of u's links

users.Insert(ctx, &User{Roles: []Role{{Name: "new"}, existing}}, orm.Cascade()) // inserts new roles, links all
```

Many links are split the same way: `Link` and `Unlink` with thousands of targets run
several statements in one transaction. A many-to-many preload splits by owner, so each
owner's targets come from one query. A single owner linked to more targets than one query
can carry is still loaded, but `q.Sort` can't order them across queries, so that case
returns an error.

The join table is a normal table that you create in a migration:

```go
s.CreateTable("user_roles", func(t *schema.Table) {
	t.References("user_id", "users", schema.Required(), schema.OnDelete("CASCADE"))
	t.References("role_id", "roles", schema.Required(), schema.OnDelete("CASCADE"))
	t.PrimaryKey("user_id", "role_id")
})
```

## Transactions

```go
err := db.Transaction(ctx, func(ctx context.Context) error {
	if err := users.Insert(ctx, &u); err != nil {
		return err // any error rolls back (a panic or t.Fatal does too)
	}
	// Nested: a SAVEPOINT; only this block rolls back if it fails.
	_ = db.Transaction(ctx, func(ctx context.Context) error { ... })
	return posts.Insert(ctx, &p)
})

db.TransactionOpts(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable}, fn)
u, err := users.Find(ctx, q.Eq("id", 1), q.ForUpdate()) // SELECT ... FOR UPDATE, inside a tx
```

Always use the `ctx` passed into `fn`. That ctx carries the transaction.

Return the errors you get inside `fn`. On PostgreSQL a failed statement aborts the whole
transaction, so committing after it fails anyway. MySQL/MariaDB and SQLite undo only the
failed statement: if you ignore its error and return `nil`, the other writes are committed.

When a callback doesn't fit, for example a transaction that a test helper rolls back later,
use `Begin`. You call `Commit` or `Rollback` yourself:

```go
tx, err := db.Begin(ctx, nil)
err = users.Insert(tx.Context(), &u) // tx.Context() carries the transaction
err = tx.Commit()                    // or tx.Rollback()
```

`Begin` inside a transaction returns `orm.ErrNestedBegin`; use `Transaction` there to get a
savepoint.

**Structs after a rollback.** Writes fill in fields of your structs: the new primary key,
`created_at` / `updated_at` / `deleted_at` and the lock version. When a transaction or savepoint
rolls back, kiln restores those fields to their values before the write, so the struct matches
the database again: no id that no row has, and no version the row never reached. Your other
fields keep whatever you set. If a `COMMIT` fails without saying the transaction rolled back
(the connection was lost), whether it committed is unknown, so the values are kept.

**Retrying deadlocks and serialization failures.** Under load, databases abort some
transactions on purpose (deadlocks, `SERIALIZABLE` conflicts, MySQL lock wait timeouts, a
busy SQLite file) and expect you to run them again. `WithRetry` does that:

```go
db := orm.Open(sqlDB, dialect.Postgres(), orm.WithRetry(3))

err := db.Transaction(ctx, func(ctx context.Context) error { ... }) // up to 3 more attempts
```

- The **whole** function runs again in a new transaction, never one statement inside it, so
  keep side effects (sending email, calling other services) outside the function.
- Structs declared outside the function are safe to reuse: the failed attempt's ids,
  timestamps and versions are rolled back with it (see above).
- Waits 10ms, 20ms, 40ms ... with jitter, at most 1s; stops early when `ctx` is done.
- Only those errors are retried. Your own errors, constraint errors and `ErrStale` come back
  at once. Nested transactions, `db.Begin` and single statements are not retried.
- `dialect.ErrRetryable` is the error kind it checks, if you want to retry elsewhere:
  `db.Dialect().Classify(err) == dialect.ErrRetryable`.

## Pagination

### Offset pages (with totals)

```go
page, err := users.Paginate(ctx, 2, 25, q.Sort("name"))
// page.Items, page.Total, page.Page, page.PerPage, page.TotalPages
```

Use this when you need page numbers. Every call runs a `COUNT(*)`, and deep pages get slower. A page
below 1 means 1 and a size below 1 means 20, but kiln sets no upper limit: when `page` and
`perPage` come from a request, cap `perPage` (and `CursorOpts.Limit`) yourself, or one request
can ask for every row.

### Cursor pages (keyset)

```go
opts := orm.CursorOpts{Limit: 20, Sort: "-created_at"}
page, err := users.Cursor(ctx, opts, q.Eq("active", true))
// page.Items, page.HasNext, page.HasPrev, page.Next, page.Prev (opaque strings)

opts.After = page.Next                  // following page
next, err := users.Cursor(ctx, opts, q.Eq("active", true))

opts.After, opts.Before = "", next.Prev // and back again
prev, err := users.Cursor(ctx, opts, q.Eq("active", true))
```

Each page continues from the last row it saw
(`WHERE created_at < ? OR (created_at = ? AND id < ?)`) instead of using `OFFSET`. Page
10,000 is as fast as page 1, and rows aren't skipped or repeated when data changes between
requests. Ties on the sort column are broken by the primary key. Sorting by a nullable column
(a pointer or `sql.Null*` field) works too: rows with NULL come after every value when
ascending and first when descending, the same on every database. Pass cursors to clients as
is. A modified cursor returns `orm.ErrBadCursor`. Index the sort column for best performance.

### Every row, with flat memory

```go
for u, err := range users.Iter(ctx, q.Eq("active", true), q.Sort("created_at")) {
	if err != nil {
		return err
	}
	send(u)
}

err := users.Each(ctx, 1000, func(u User) error { ...; return nil }, q.Eq("active", true))
```

`Iter` (for `range`) and `Each` (a callback, with your batch size) read a table of any size in
keyset pages, so memory stays flat. No connection is held while your code runs, so the loop
body can query and write, even on SQLite. Breaking out of the loop stops reading.

- They follow a `q.Sort` on one field (then the primary key; NULLs last ascending, first
  descending), or the primary key without one. `q.Limit` caps the total.
- More sort fields or `q.Offset` are an error rather than a wrong result; use `Cursor` or
  `Paginate` for those.

## Hooks, scopes, logging, replicas

**Hooks**: implement any of these on the model's pointer type:

```go
func (u *User) BeforeInsert(ctx context.Context) error { u.Email = strings.ToLower(u.Email); return nil }
// BeforeInsert AfterInsert BeforeUpdate AfterUpdate BeforeDelete AfterDelete AfterFind
```

Returning an error aborts the operation. A failing `After*` hook rolls the write back.

**Scopes**: a repo with permanent filters, which is useful for multi-tenancy:

```go
orders := orm.For[Order](db).Scope(q.Eq("tenant_id", tenantID))
list, _ := orders.FindAll(ctx)                                         // always WHERE tenant_id = ...
orders.UpdateAny(ctx, q.Eq("status", "new"), q.Set("status", "seen")) // scoped too
```

**Options for `orm.Open` / `orm.Connect`:**

```go
db := orm.Open(primary, dialect.Postgres(),
	orm.WithLogger(slog.Default(), 200*time.Millisecond), // log queries; warn when slower than 200ms
	orm.WithHook(func(ctx context.Context, e orm.Event) { // metrics/tracing: e.SQL, e.Args, e.Duration, e.Err
		queryDuration.Observe(e.Duration.Seconds())
	}),
	orm.WithReplicas(replica1, replica2), // reads round-robin over replicas
	orm.WithQueryTimeout(5*time.Second),  // no statement runs longer than this
)

u, err := users.Find(orm.UsePrimary(ctx), q.Eq("id", id)) // read your own write from the primary

db.WithConn(ctx, func(ctx context.Context) error { // pin one connection (SET, temp tables, ...)
	...
})
```

With replicas, reads go to replicas and writes go to the primary. Anything inside a
transaction uses the primary.

What you change on a `WithConn` connection (settings, `SET ROLE`, temporary tables, locks)
must not reach the next request that gets it from the pool:

- **PostgreSQL, MySQL/MariaDB:** kiln closes the connection when the block ends, instead of
  returning it to the pool. The next caller opens a fresh one, so keep `WithConn` off hot paths.
- **SQL Server:** the driver resets the session before the connection is reused.
- **SQLite:** the connection is kept, because closing it would lose an in-memory database
  and PRAGMAs set at startup. Undo what you change before the block returns.

**Query timeout.** One stuck query (a lock wait, a missing index) holds a connection until it
finishes; enough of them exhaust the pool and the whole app stops. `WithQueryTimeout(d)` gives
each statement at most `d`, including reading its rows:

- an earlier deadline on `ctx` wins, so a request with 1s left is never given 5s;
- it is per statement: a transaction may run longer, as long as each statement is quick
  (`InsertAll` applies it per batch);
- a timed-out call returns an error matching `context.DeadlineExceeded`, and the connection
  goes back to the pool;
- raw SQL through `db.Query` / `db.Exec` is covered too. Without the option nothing changes
  and nothing is allocated.

**MySQL / MariaDB.** When a `ctx` ends, the MySQL driver drops the connection but doesn't stop
the statement on the server. The statement runs on, so a write you were told timed out can
still commit. To stop it, kiln also gives the server the limit, and waits a little longer
than `d` (up to 1s more) so the server answers first:

- **MariaDB** stops any statement (`SET STATEMENT max_statement_time`), so a timed-out write
  is rolled back.
- **MySQL** stops only `SELECT`s (`MAX_EXECUTION_TIME`); it has no limit for writes. A
  timed-out `INSERT`/`UPDATE`/`DELETE` may still commit, so check before retrying it, or
  make it safe to repeat. One MySQL quirk: a query that does nothing but call `SLEEP()`
  (`SELECT SLEEP(5)`) isn't failed by the limit. `SLEEP` just returns 1 at `d`.
- **Your own `ctx`** ending earlier than `d` (a request deadline, a cancel) isn't seen by the
  server on either: the statement runs on until the server limit `d`.

PostgreSQL and SQL Server cancel the statement on the server whenever `ctx` ends.
