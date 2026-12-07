# Contributing to kiln

Thanks for helping. Bug reports, documentation fixes and pull requests are all welcome.

- **Found a bug?** Open an issue with the database, the kiln version and the smallest code
  that shows it.
- **Want to add something bigger?** Open an issue first, so we can agree on the design before
  you write the code.
- **Every change** needs tests, passes `make test` and `make lint`, and updates the docs in
  [`docs/`](docs) when behaviour changes. CI also runs it against PostgreSQL, MySQL,
  SQL Server and Redis.

## Developing kiln

```
cmd/        CLI (cobra)             internal/gen   generators, diff/pull runners
q/          query AST               internal/meta  struct reflection + naming
schema/     migration DSL + State   dialect/       SQL compilers per database
orm/        runtime                 migrate/       runner, diff, inspect, render
seed/       seeders                 ormtest/       mocks
kilntest/   test tx + factories     tenant/        multi-tenancy plugin
cache/      result cache stores     cache/rediscache  Redis store (separate Go module)
integration/  end-to-end tests (separate Go module)
examples/     REST and gRPC example apps (each a separate Go module, tested in CI)
docs/         the documentation
```

```bash
make test        # vet + unit tests (race detector) + SQLite end-to-end (no services needed)
make lint        # gofmt + staticcheck, as in CI

# Against real servers, using local installs or `make db-up` (Docker):
make test-all \
  PG_DSN="postgres://$USER@localhost:5432/kiln_test?sslmode=disable" \
  MYSQL_DSN="root@tcp(localhost:3306)/kiln_test?parseTime=true" \
  MSSQL_DSN= REDIS_ADDR=localhost:6379

# The whole suite again with the prepared statement cache on:
cd integration && KILN_TEST_STMT_CACHE=1 go test -count=1 -p 1 ./...
```

Use an empty database for the integration tests, because they create and drop their own
tables. A database whose `*_DSN` is empty is skipped, and so are the Redis
cache tests when `REDIS_ADDR` is empty.
