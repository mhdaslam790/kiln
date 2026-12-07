# kiln REST example

A multi-tenant todo API over HTTP/JSON, built with kiln on SQLite.

```bash
go run ./cmd/api          # http://localhost:8080, data in todo.db
go test ./...             # end-to-end tests against a temporary database
```

Every request names its tenant in the `X-Tenant-ID` header:

```bash
curl -X POST localhost:8080/projects -H 'X-Tenant-ID: acme' -d '{"name":"Launch"}'
curl -X POST localhost:8080/projects/1/todos -H 'X-Tenant-ID: acme' -d '{"title":"write docs"}'
curl 'localhost:8080/todos?done=false' -H 'X-Tenant-ID: acme'
curl -X PATCH localhost:8080/todos/1 -H 'X-Tenant-ID: acme' -d '{"done":true}'

curl localhost:8080/todos -H 'X-Tenant-ID: globex'   # {"items":[]}: another tenant sees nothing
```

| Endpoint | |
|---|---|
| `POST /projects` | `{"name"}` |
| `GET /projects` | the tenant's projects |
| `POST /projects/{id}/todos` | `{"title"}`; 404 for another tenant's project |
| `GET /todos` | one page, newest first. `?limit=`, `?done=`, `?project_id=`; pass `next` back as `?after=` |
| `PATCH /todos/{id}` | `{"title"}` and/or `{"done"}`; only those columns are written |

## How it was made

```bash
kiln init --dialect sqlite
kiln create Project tenant_id:string:index name:string
kiln create Todo tenant_id:string:index project:references title:string done:bool
```

Then, by hand: JSON tags on the models, [`internal/database`](internal/database/database.go)
(opens SQLite with `tenant.Plugin("tenant_id")`), the handlers in
[`internal/api`](internal/api/api.go), and `"connect"` and `"tenant_column"` in `kiln.json`.

| Path | |
|---|---|
| `cmd/api` | the server; applies pending migrations on start |
| `cmd/migrate` | the migration runner (`kiln migrate ...` runs it) |
| `database/migrations` | migrations written by `kiln create` |
| `internal/domain` | the models: plain structs |
| `internal/database` | opens the database; `kiln.json` names its `Connect` |
| `internal/api` | HTTP handlers and their tests |

## Change the schema

Add a field to a model, for example `DueAt *time.Time` on `Todo`, then:

```bash
kiln diff add_todo_due_at   # writes the migration from the difference
kiln lint                   # checks it for risky changes
kiln migrate up
```

`DATABASE_URL` (or `.env`) chooses the database; it defaults to `todo.db`.
