[kiln docs](README.md) › Database notes and troubleshooting

# Database notes and troubleshooting

## Database notes

| | PostgreSQL | MySQL / MariaDB | SQLite | SQL Server |
|---|---|---|---|---|
| Generated keys | `RETURNING` | `LastInsertId` | `RETURNING` | `OUTPUT INSERTED` |
| Upsert (`OnConflict…`) | ✓ | ✓ | ✓ | ✗ (use `MERGE` via raw SQL) |
| Transactional DDL | ✓ | ✗ (implicit commit) | ✓ | ✓ |
| Migration lock | advisory lock | `GET_LOCK` | not needed (single writer) | `sp_getapplock` |
| Unsupported `ALTER TABLE` | — | — | table rebuild (automatic) | — |
| JSON column | `JSONB` | `JSON` | `TEXT` | `NVARCHAR(MAX)` |

Tested live against PostgreSQL 18, MariaDB 13 and SQLite. SQL Server is covered by
SQL-generation tests, and by the integration suite when `MSSQL_DSN` is set.

## Troubleshooting

| Problem | Fix |
|---|---|
| Scan error into `sql.NullTime` on MySQL | Add `parseTime=true` to the DSN |
| MySQL times read back with whole seconds | The column is `DATETIME` without fractions (made by an older kiln): `ChangeColumn` it to `schema.DateTime` (`DATETIME(6)`) |
| Foreign keys not enforced on SQLite | Add `_pragma=foreign_keys(1)` to the DSN |
| `DATABASE_URL is not set` | Add `DATABASE_URL=...` to `.env` in the project root, export it, or pass `--dsn`. Or set `"connect"` in `kiln.json` to use your app's own connection code ([details](getting-started.md#using-your-applications-connection-instead-of-database_url)) |
| `--dsn can't be used with "connect"` | `kiln.json` names a connect function, which decides the database. Point your app config at the other database, or remove `"connect"` |
| `go.mod not found` | Run kiln inside your module, after `go mod init` |
| `go.mod is missing packages kiln needs` | Run the `go get` command it prints (the library and your driver) |
| `applied but missing from code` | A migration file was deleted after being applied. Restore it, or delete its row from `schema_migrations`. |
| `edited after it was applied` / `CHANGED SINCE APPLIED` | An applied migration's Up changed. The database still has the old version: put the change in a new migration (`kiln diff`) and revert the edit. If it's the latest migration and you want the new version, use `kiln migrate redo`. |
| A migration failed half-way on MySQL | MySQL can't roll back DDL. Fix the schema by hand, then re-run. |
| `diff` keeps suggesting a change | Declare the attribute in the `schema` tag (e.g. `limit:120`), or use `schema:"-"` |
