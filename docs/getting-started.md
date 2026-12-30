[kiln docs](README.md) › Install and get started

# Install and get started

## Install

Install the CLI and add the library to your module:

```bash
go install github.com/mhdaslam790/kiln@latest   # the `kiln` command
go get github.com/mhdaslam790/kiln@latest       # the library, inside your module
```

The library has **no driver dependencies**, so install the driver for your database yourself:

| Database | Driver (`go get`) | `sql.Open` name | Example DSN |
|---|---|---|---|
| PostgreSQL | `github.com/jackc/pgx/v5/stdlib` | `pgx` | `postgres://user:pass@localhost:5432/app?sslmode=disable` |
| MySQL / MariaDB | `github.com/go-sql-driver/mysql` | `mysql` | `user:pass@tcp(localhost:3306)/app?parseTime=true` |
| SQLite (3.35+) | `modernc.org/sqlite` | `sqlite` | `file:app.db?_pragma=foreign_keys(1)` |
| SQL Server | `github.com/microsoft/go-mssqldb` | `sqlserver` | `sqlserver://sa:pass@localhost:1433?database=app` |

> On MySQL, add `parseTime=true`. kiln reads times into `time.Time` without it, but
> `sql.NullTime` and other drivers' types need it.
> SQLite needs `foreign_keys(1)` for foreign keys to be enforced.

## Getting started

This walkthrough uses PostgreSQL. To use another database, pass a different `--dialect` and
use that database's DSN from the table above.

### 1. Initialise the project

Run this inside a Go module (a directory with a `go.mod`):

```bash
kiln init --dialect postgres
go get github.com/mhdaslam790/kiln github.com/jackc/pgx/v5/stdlib
```

This creates:

```
kiln.json                          # configuration (see below)
database/migrations/migrations.go  # `var Set migrate.Set`: every migration registers here
database/seeds/seeds.go            # `var Set seed.Set`: every seeder registers here
cmd/migrate/main.go                # a small program that runs migrations and seeds; edit it freely
.env                               # your DATABASE_URL (not written with --connect); git-ignored
```

Models go in `internal/domain` (created by your first `kiln create`). See
[Project layout](#project-layout-clean-architecture) for how the folders fit together.

`kiln.json`:

```json
{
  "dialect": "postgres",
  "migrations": "database/migrations",
  "models": "internal/domain",
  "runner": "cmd/migrate",
  "seeds": "database/seeds",
  "repositories": "internal/repository",
  "usecases": "internal/usecase",
  "tenant_column": "tenant_id",
  "connect": "example.com/app/internal/database.Connect"
}
```

`tenant_column` is optional: set it when you use the [tenant plugin](plugins.md#multi-tenancy-tenant)
and `kiln lint` also checks that tenant tables are indexed.

`connect` is optional: it names your app's function that opens the database, which
kiln then uses instead of `DATABASE_URL` (see
[Using your application's connection](#using-your-applications-connection-instead-of-database_url)).

Prefer models at the top level without layers? `kiln init --layout flat` uses `models/`
instead of `internal/domain`. Every path is a setting, so you can also pick your own.

### 2. Generate models and migrations

```bash
kiln create User name:string email:string:unique bio:text:null --soft-delete
kiln create Post title:string:limit=200 body:text user:references published:bool:index
```

Each `create` writes a model and a migration:

```go
// internal/domain/post.go
type Post struct {
	ID        int64     `db:"id,primary"`
	Title     string    `db:"title" schema:"limit:200"`
	Body      string    `db:"body" schema:"type:text"`
	UserID    int64     `db:"user_id" schema:"references:users"`
	Published bool      `db:"published" schema:"index"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// database/migrations/20261123120000_create_posts.go
func init() {
	Set.Add(20261123120000, "create_posts",
		func(s *schema.Schema) {
			s.CreateTable("posts", func(t *schema.Table) {
				t.ID("id")
				t.String("title", schema.Required(), schema.Limit(200))
				t.Text("body", schema.Required())
				t.References("user_id", "users", schema.Required())
				t.Bool("published", schema.Required())
				t.Index([]string{"published"})
				t.Timestamps()
			})
		},
		func(s *schema.Schema) { s.DropTable("posts") },
	)
}
```

Migrations are plain Go files, so you can edit them, review them, and keep them in version control.

### 3. Run the migrations

Put your database URL in `.env` once (`kiln init` created it with an example):

```bash
# .env
DATABASE_URL=postgres://user:pass@localhost:5432/app?sslmode=disable
```

Every kiln command reads it, so there is nothing to export in each terminal:

```bash
kiln migrate sql      # preview the SQL (dry run)
kiln migrate up       # apply
kiln migrate status   # see what is applied
```

`kiln migrate` runs `go run ./cmd/migrate`. In production, build that program into a
binary and run it directly, with no CLI needed:

```bash
go build -o bin/migrate ./cmd/migrate
DATABASE_URL=... ./bin/migrate up
```

A real environment variable always wins over `.env`, so production servers that set
`DATABASE_URL` are never affected by a `.env` file.

#### Using your application's connection instead of `DATABASE_URL`

If your app already opens the database in code (pool sizes, timeouts, TLS, credentials
from its own config), point kiln at that function instead of keeping a second
connection string. Set `"connect"` in `kiln.json` to `"import/path.Func"`, where `Func`
has the signature `func(context.Context) (*orm.DB, error)`:

```json
{
  "dialect": "mysql",
  "connect": "example.com/app/internal/database.Connect"
}
```

```go
// internal/database/database.go
func Connect(ctx context.Context) (*orm.DB, error) {
	cfg := config.Load()
	return NewDB(ctx, cfg.DB) // your pooled, configured *orm.DB
}
```

`kiln init --connect example.com/app/internal/database.Connect` sets it up for a new
project. For an existing one, add the setting and run `kiln init --force` to regenerate
`cmd/migrate/main.go`, or change it by hand so it calls your function:

```go
db, err := database.Connect(ctx)
if err != nil {
	return err
}
defer db.Close()
return migrate.Run(ctx, db, migrations.Set.List(), &seeds.Set, os.Args[1:])
```

With `"connect"` set:

- The runner and every command that reads the live database (`kiln migrate`,
  `kiln seed`, `kiln lint`, `kiln diff --db`, `kiln erd --db`, `kiln pull`) open it
  with your function, and `DATABASE_URL` isn't needed. `.env` is still loaded, so your
  config can read it.
- `--dsn` is refused, because your function decides which database to open.
- Your function may log to stdout; kiln reads its results through a separate file.
- Migrations can run long DDL, such as an `ALTER TABLE` or `CREATE INDEX` on a big table.
  If your function sets `orm.WithQueryTimeout`, give migrations a variant without it
  (or call `orm.WithQueryTimeout(0)` last), or the statement is cancelled partway.

`migrate.Run` is the command switch behind the runner (`up`, `down [n]`, `redo`,
`status`, `sql`, `seed [name...]`). You can call it from your own binary, for example
a `server migrate` subcommand.

### 4. Use the ORM in your application

```go
package main

import (
	"context"
	"log"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/env"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"

	"example.com/app/internal/domain"
)

func main() {
	env.Load() // reads .env if present; real environment variables win
	ctx := context.Background()
	db, err := orm.Connect(ctx, "pgx", os.Getenv("DATABASE_URL"), dialect.Postgres())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	users := orm.For[domain.User](db)
	u := domain.User{Name: "Ada", Email: "ada@example.com"}
	if err := users.Insert(ctx, &u); err != nil { // fills u.ID, CreatedAt, UpdatedAt
		log.Fatal(err)
	}

	posts := orm.For[domain.Post](db)
	latest, err := posts.FindAll(ctx, q.Eq("user_id", u.ID), q.Sort("-created_at"), q.Limit(10))
	log.Println(latest, err)
}
```

If you already have a `*sql.DB`, use `orm.Open(sqlDB, dialect.Postgres())`.

### 5. Change the schema later

You have two ways to do it, and they can be mixed:

```bash
# A. Ask for a specific change
kiln add-column User avatar_url:string:null
kiln add-index Post title

# B. Edit the model structs yourself, then generate the migration from the difference
kiln diff add_slugs
kiln migrate up
```

### Project layout (clean architecture)

```
cmd/
  migrate/main.go          # migration + seed runner
  api/main.go              # your app: wires the layers together
database/                  # infrastructure only: schema history and starting data
  migrations/
  seeds/
internal/
  domain/                  # entities (your models), repository interfaces, domain errors
    user.go
    user_repository.go     # ← kiln scaffold User
    errors.go
    kiln_cols.go           # ← kiln gen
  repository/              # kiln implementations of the domain interfaces
    user_repository.go     # ← kiln scaffold User
  usecase/                 # business rules; depends only on domain
    user_usecase.go        # ← kiln scaffold User
kiln.json
```

Dependencies point inwards: `usecase` → `domain` ← `repository`. Usecases never import kiln,
so they can be unit tested with a fake repository.

**Layers are opt-in.** `kiln create` writes only the entity and its migration. Run
`kiln scaffold User` for models with business logic; it writes the three files once, as a
starting point you then edit:

```go
// internal/domain/user_repository.go: trim it to what the usecase needs
type UserRepository interface {
	FindByID(ctx context.Context, id int64) (User, error)
	FindByEmail(ctx context.Context, email string) (User, error) // added by you
	Create(ctx context.Context, rec *User) error
}

// internal/repository/user_repository.go
func (r *userRepository) FindByEmail(ctx context.Context, email string) (domain.User, error) {
	u, err := r.repo.Find(ctx, domain.UserCols.Email.Eq(email))
	return u, mapErr(err) // orm.ErrNotFound becomes domain.ErrNotFound
}

// cmd/api/main.go
users := usecase.NewUserUsecase(repository.NewUserRepository(db))
```

Simple models (lookup tables, join tables) don't need layers: use `orm.For[domain.Tag](db)`
directly. `scaffold` never overwrites your edits unless you pass `--force`.

**Where business logic goes:** in `domain` and `usecase`, not in `database/`. Migrations are
frozen history, so logic copied into them never gets updated. A seed that needs rules (hashing
a password, validating input) should call the usecase:

```go
// database/seeds/20261123_admin_user.go
uc := usecase.NewUserUsecase(repository.NewUserRepository(db))
return uc.Create(ctx, &domain.User{Name: "Admin", Email: "admin@example.com"})
```
