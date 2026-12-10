package integration

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/orm"
)

// A transaction whose callback panics or calls runtime.Goexit (t.Fatal in
// a test) must roll back. Before, Goexit left it open: its connection never
// went back to the pool and it kept its locks (SQLite, with one
// connection, then hung for good).
func TestTransactionAbortsRollBack(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		users := orm.For[User](db)
		bg := context.Background()
		cases := []struct {
			name  string
			abort func(ctx context.Context, insert func(context.Context)) error
		}{
			{"Goexit", func(ctx context.Context, insert func(context.Context)) error {
				return db.Transaction(ctx, func(ctx context.Context) error {
					insert(ctx)
					runtime.Goexit()
					return nil
				})
			}},
			{"Goexit in a savepoint", func(ctx context.Context, insert func(context.Context)) error {
				return db.Transaction(ctx, func(ctx context.Context) error {
					insert(ctx)
					return db.Transaction(ctx, func(context.Context) error { runtime.Goexit(); return nil })
				})
			}},
			{"panic", func(ctx context.Context, insert func(context.Context)) error {
				defer func() { _ = recover() }()
				return db.Transaction(ctx, func(ctx context.Context) error {
					insert(ctx)
					panic("boom")
				})
			}},
			{"panic in a savepoint", func(ctx context.Context, insert func(context.Context)) error {
				defer func() { _ = recover() }()
				return db.Transaction(ctx, func(ctx context.Context) error {
					insert(ctx)
					return db.Transaction(ctx, func(context.Context) error { panic("boom") })
				})
			}},
		}
		for _, tc := range cases {
			email := "abort-" + tc.name + "@example.com"
			done := make(chan struct{})
			go func() { // Goexit ends this goroutine, not the test
				defer close(done)
				_ = tc.abort(bg, func(ctx context.Context) {
					if err := users.Insert(ctx, &User{Name: "abort", Email: email}); err != nil {
						t.Errorf("%s: insert: %v", tc.name, err)
					}
				})
			}()
			<-done
			// An open transaction would still hold the lock on this unique
			// email (or SQLite's only connection): this insert would block.
			ctx, cancel := context.WithTimeout(bg, 5*time.Second)
			err := users.Insert(ctx, &User{Name: "after", Email: email})
			cancel()
			if err != nil {
				t.Fatalf("%s: the transaction was left open: %v", tc.name, err)
			}
		}
	})
}
