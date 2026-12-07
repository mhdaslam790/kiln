# kiln gRPC example

A multi-tenant todo service over gRPC, built with kiln on SQLite.

```bash
go run ./cmd/server       # localhost:50051, data in todo.db
go test ./...             # end-to-end tests over an in-memory connection
```

Every call names its tenant in the `x-tenant-id` metadata key. The server enables
reflection, so [grpcurl](https://github.com/fullstorydev/grpcurl) works without the
`.proto` file:

```bash
grpcurl -plaintext -H 'x-tenant-id: acme' -d '{"name":"Launch"}' \
  localhost:50051 todo.v1.TodoService/CreateProject
grpcurl -plaintext -H 'x-tenant-id: acme' -d '{"project_id":1,"title":"write docs"}' \
  localhost:50051 todo.v1.TodoService/CreateTodo
grpcurl -plaintext -H 'x-tenant-id: acme' -d '{"page_size":10}' \
  localhost:50051 todo.v1.TodoService/ListTodos
grpcurl -plaintext -H 'x-tenant-id: acme' -d '{"id":1,"done":true}' \
  localhost:50051 todo.v1.TodoService/UpdateTodo
```

The API is defined in [`proto/todo/v1/todo.proto`](proto/todo/v1/todo.proto).
kiln's errors map to status codes: `orm.ErrNotFound` → `NotFound`, `orm.ErrBadCursor` →
`InvalidArgument`, no tenant → `Unauthenticated`.

## How it was made

```bash
kiln init --dialect sqlite
kiln create Project tenant_id:string:index name:string
kiln create Todo tenant_id:string:index project:references title:string done:bool
```

Then, by hand: the `.proto` file, [`internal/database`](internal/database/database.go)
(opens SQLite with `tenant.Plugin("tenant_id")`), the service and its tenant interceptor in
[`internal/server`](internal/server/server.go), and `"connect"` and `"tenant_column"` in
`kiln.json`.

| Path | |
|---|---|
| `cmd/server` | the server; applies pending migrations on start |
| `cmd/migrate` | the migration runner (`kiln migrate ...` runs it) |
| `proto/` | the API definition; `go generate ./proto` regenerates `gen/` |
| `gen/` | generated protobuf and gRPC code (committed) |
| `database/migrations` | migrations written by `kiln create` |
| `internal/domain` | the models: plain structs |
| `internal/database` | opens the database; `kiln.json` names its `Connect` |
| `internal/server` | the service, the tenant interceptor, and their tests |

Regenerating `gen/` needs `protoc`, `protoc-gen-go` and `protoc-gen-go-grpc` on your `PATH`.

## Change the schema

Add a field to a model, for example `DueAt *time.Time` on `Todo`, then:

```bash
kiln diff add_todo_due_at   # writes the migration from the difference
kiln lint                   # checks it for risky changes
kiln migrate up
```

`DATABASE_URL` (or `.env`) chooses the database; it defaults to `todo.db`.
