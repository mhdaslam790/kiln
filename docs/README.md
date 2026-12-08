# kiln docs

New to kiln? Start with [Install and get started](getting-started.md), or read the code of
the [REST and gRPC examples](../examples).

| | |
|---|---|
| [Install and get started](getting-started.md) | Install, a project from zero to a running query, project layout, using your app's connection code |
| [How it works](how-it-works.md) | The packages, how a query runs, how migrations are applied |
| [CLI reference](cli.md) | Every `kiln` command, and the field syntax of the generators |
| [Using the ORM](orm.md) | Models, querying, typed columns, writing data, associations, transactions, pagination, hooks, replicas |
| [Migrations and seeds](migrations.md) | Writing migrations, generating them from your models (`kiln diff`), `kiln lint` safety checks, schema diagrams, seeds |
| [Plugins](plugins.md) | Multi-tenancy, tracing and metrics, validation, audit log, encrypted columns, PostgreSQL/MySQL extras, masking, circuit breaker, read-your-writes, sharding, writing your own |
| [Caching](caching.md) | Query result cache (memory or Redis) and the prepared statement cache |
| [Testing your code](testing.md) | Typed mocks (`ormtest`) and rolled-back transactions with factories (`kilntest`) |
| [Database notes and troubleshooting](databases.md) | Differences between PostgreSQL, MySQL/MariaDB, SQLite and SQL Server; common errors |
| [Compared with other Go libraries](comparison.md) | GORM, ent, bun, rel, sqlc and Bob side by side, and when to choose something else |
| [Performance](performance.md) | Overhead per query, an independent benchmark against other ORMs, batched inserts, caching numbers, and how to reproduce them |
| [Stability and versioning](stability.md) | What the v1 compatibility promise covers, the sub-modules still at v0, supported Go and database versions |

Working on kiln itself? See [CONTRIBUTING.md](../CONTRIBUTING.md).
