[kiln docs](README.md) › Testing your code

# Testing your code

### Unit tests with mocks

Have your services depend on the interfaces instead of concrete types:

```go
type Signup struct {
	Users orm.Repository[User] // *orm.Repo[User] satisfies it
	Tx    orm.Transactor       // *orm.DB satisfies it
}
```

Then use `ormtest` in tests, with no database:

```go
func TestSignup(t *testing.T) {
	users := ormtest.New[User](t)
	users.ExpectExists(q.Eq("email", "a@b.c")).Return(false)
	users.ExpectInsert().
		Match(func(u *User) bool { return u.Email == "a@b.c" }).
		Run(func(u *User) { u.ID = 42 }) // simulate the database

	u, err := Signup{Users: users, Tx: ormtest.Tx{}}.Register(ctx, "a@b.c")
	// ...
} // unmet expectations fail the test automatically
```

There is an `Expect…` method for every repository method. Expectations can be refined with
`Return(v)`, `Error(err)`, `NotFound()`, `Run(fn)`, `RunAll(fn)`, `Match(fn)`, `Times(n)`,
`Maybe()` and `Always()`. Pass `ormtest.Any` to accept any query. When a call matches no
expectation, the failure message shows the SQL the call would have run.

### Integration tests with `kilntest`

`kilntest` runs each test in a transaction that is rolled back when the test ends. Tests
never see each other's rows and need no cleanup. Factories create records with defaults:

```go
import "github.com/mhdaslam790/kiln/kilntest"

var (
	db    *orm.DB
	users *kilntest.Factory[domain.User]
)

func TestMain(m *testing.M) {
	db = openTestDB() // your *orm.DB for tests
	users = kilntest.NewFactory(db, func(n int) domain.User {
		return domain.User{Name: "User", Email: fmt.Sprintf("u%d@test.dev", n)}
	})
	os.Exit(m.Run())
}

func TestPromote(t *testing.T) {
	kilntest.Migrate(t, db, migrations.Set.List()) // applies pending ones; cheap when none
	ctx := kilntest.Tx(t, db)                      // rolled back when the test ends

	u := users.Create(t, ctx)                                               // defaults, ID filled in
	admin := users.Create(t, ctx, func(u *domain.User) { u.Role = "admin" }) // override fields
	list := users.CreateMany(t, ctx, 10)                                      // one batched insert
	draft := users.Build()                                                    // not inserted

	err := svc.Promote(ctx, u.ID) // pass ctx to the code under test
	...
}
```

- `n` counts up from 1 in each factory, so unique columns stay unique. Share one factory
  across tests (as above) so parallel tests never insert the same values.
- Insert hooks run as usual. A failed `Create` fails the test.
- Code under test that calls `db.Transaction` keeps working: inside a test it becomes a
  savepoint, so an error still rolls back only that block.

Things to know:

- **Use the test's `ctx` everywhere.** A call made with a new `context.Background()` runs
  outside the transaction. It can't see the test's rows and its writes are not rolled back.
  With SQLite and `SetMaxOpenConns(1)` such a call waits forever for the only connection.
- **Parallel tests** work on PostgreSQL, MySQL and SQL Server. SQLite allows one writer at a
  time, so keep SQLite tests sequential.
- **MySQL:** schema changes (`CREATE`, `ALTER`, ...) commit the transaction implicitly, so run
  migrations with `kilntest.Migrate`, not inside a test transaction.

A SQLite database in a temp dir is fast and needs no setup:

```go
sqldb, _ := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db")+"?_pragma=foreign_keys(1)")
db := orm.Open(sqldb, dialect.SQLite())
```
