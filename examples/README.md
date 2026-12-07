# kiln examples

Two small, complete services built with kiln: the same multi-tenant todo app, served over
REST and over gRPC. Each folder is its own Go module that you can copy as a starting point.
Both use SQLite, so they run with `go run` and need no database server.

| Example | Transport | Run it |
|---|---|---|
| [`rest/`](rest) | HTTP/JSON, standard library router | `cd rest && go run ./cmd/api` |
| [`grpc/`](grpc) | gRPC + protobuf | `cd grpc && go run ./cmd/server` |

Both show:

- a project made with `kiln init` and `kiln create`, with migrations written for you;
- typed repositories (`orm.For[domain.Todo](db)`), filters and updates of only the changed fields;
- keyset (cursor) pagination;
- multi-tenancy with `tenant.Plugin`: every query is scoped to the caller's tenant, and a
  request without one is refused;
- `kiln.json` pointing at the app's own `Connect` function, so `kiln migrate`, `kiln lint`
  and `kiln diff --db` open the database the same way the app does;
- end-to-end tests that start the real server (`go test ./...`).
