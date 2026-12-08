[kiln docs](README.md) › Stability and versioning

# Stability and versioning

kiln follows [semantic versioning](https://semver.org). Each Go module in the repository has its
own version and its own promise.

## The v1 promise

The core module, `github.com/mhdaslam790/kiln`, is at v1. Within v1:

- **Code that compiles keeps compiling.** No exported name in these packages is removed or
  renamed, and no exported function or method signature changes: `orm`, `q`, `schema`,
  `migrate`, `dialect`, `tenant`, `seed`, `env`, `cache`, `kilntest` and `ormtest`.
- **Migrations you have written keep working.** A migration file generated or written today
  produces the same SQL on every later v1 release. That matters twice over: the migration
  behaves the same on a new database, and its checksum (a hash of that SQL) stays the same, so
  `kiln migrate` never reports an applied migration as edited after an upgrade.
- **Your project setup keeps working.** Existing `kiln.json` settings, the `schema_migrations`
  history table, and the commands and flags in the [CLI reference](cli.md) stay valid. New
  settings and flags are optional.
- **Documented behaviour stays.** If the docs or a doc comment say what something does, it
  keeps doing it.

Changes that can still happen in a minor release (v1.x.0):

- new packages, functions, methods, options, plugin hooks and CLI commands;
- new fields on structs kiln returns (use field names in struct literals, not positions);
- new methods on interfaces that kiln implements and you call, but **not** on interfaces you
  implement yourself (such as `orm.Plugin`): new hooks are always separate, optional interfaces;
- new `kiln lint` checks. A new check can make `kiln lint --strict` fail on a migration that
  passed before, because finding more risks is its job. The rule name in each finding tells you
  what to allow.
- the exact SQL kiln generates for queries, when the result is the same. (Not for migrations:
  see above.)

Exceptions, kept as rare as possible and always called out in the release notes:

- **security fixes**, when the safe fix needs a change;
- **bug fixes**, when code depended on the bug, for example a query that returned rows from
  another tenant.

Anything to be removed is first marked `// Deprecated:` (your editor and `staticcheck` will
show it) and stays until a v2, if there ever is one.

## Modules still at v0

These modules are newer, and their API may still change in a minor release (v0.x.0). The
release notes say what changed and how to update:

| Module | Version |
|---|---|
| `audit` | v0.2 |
| `kilnbreaker` | v0.1 |
| `kilncrypt` | v0.2 |
| `kilnmask` | v0.1 |
| `kilnmysql` | v0.1 |
| `kilnotel` | v0.1 |
| `kilnpg` | v0.2 |
| `kilnprom` | v0.1 |
| `kilnrw` | v0.1 |
| `kilnshard` | v0.1 |
| `kilnvalidate` | v0.1 |

`cache/rediscache` is at v1 and has the same promise as the core module. A module moves to v1
once its API has settled in real use.

Not covered by any promise: anything under `internal/`, the `integration` and `examples`
folders, and code in tests.

## Supported versions

| | Tested in CI | Also tested |
|---|---|---|
| Go | 1.23 (the minimum, from `go.mod`) and the latest stable release | |
| PostgreSQL | 17 | 18 |
| MySQL / MariaDB | MySQL 8.4 | MariaDB 13 |
| SQLite | the version in `modernc.org/sqlite` (3.35 or later is required) | |
| SQL Server | 2022 | |

Older database versions may work but are not tested. If you run one, please report what you
find.

Raising the minimum Go version happens only in a minor release and is announced in the release
notes.

## Reporting a break

If a v1 release breaks your code or your migrations, that is a bug: please
[open an issue](https://github.com/mhdaslam790/kiln/issues) with the version you upgraded
from and to.
