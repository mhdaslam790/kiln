package integration

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
)

// One model read concurrently with several column sets: each query gets
// the plan of its own columns, and fields it does not select stay zero.
// Alternating column sets also cost no more than repeating one (before,
// the cache kept one shape per model, so each switch rebuilt it).
func TestScanPlansConcurrentShapes(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		for i := 0; i < 20; i++ {
			bio := fmt.Sprint("bio", i)
			must(t, db.Insert(ctx, &User{Name: fmt.Sprint("n", i), Email: fmt.Sprint("e", i, "@x.io"), Age: i, Bio: &bio, Prefs: map[string]any{"i": float64(i)}}))
		}
		name := func(i int) string { return fmt.Sprint("n", i) }
		shapes := []struct {
			sql string
			ok  func(i int, u User) bool
		}{
			{"SELECT * FROM users ORDER BY age", func(i int, u User) bool {
				return u.Name == name(i) && u.Email == fmt.Sprint("e", i, "@x.io") && *u.Bio == fmt.Sprint("bio", i) && u.Prefs["i"] == float64(i)
			}},
			{"SELECT age, name FROM users ORDER BY age", func(i int, u User) bool {
				return u.Name == name(i) && u.ID == 0 && u.Email == "" && u.Bio == nil && u.Prefs == nil
			}},
			{"SELECT email, age FROM users ORDER BY age", func(i int, u User) bool {
				return u.Email == fmt.Sprint("e", i, "@x.io") && u.Name == ""
			}},
			{"SELECT age, bio, prefs, name FROM users ORDER BY age", func(i int, u User) bool {
				return u.Name == name(i) && *u.Bio == fmt.Sprint("bio", i) && u.Prefs["i"] == float64(i) && u.Email == "" && u.ID == 0
			}},
			{"SELECT name, age, name AS email FROM users ORDER BY age", func(i int, u User) bool {
				return u.Name == name(i) && u.Email == name(i)
			}},
			{"SELECT age, 1 AS extra, bio FROM users ORDER BY age", func(i int, u User) bool {
				return u.Bio != nil && u.Name == ""
			}},
		}
		var wg sync.WaitGroup
		errs := make(chan error, 16)
		for g := 0; g < 16; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for it := 0; it < 40; it++ {
					sh := shapes[(g+it)%len(shapes)]
					var us []User
					if err := db.Query(ctx, &us, sh.sql); err != nil {
						errs <- err
						return
					}
					for i, u := range us {
						if u.Age != i || !sh.ok(i, u) {
							errs <- fmt.Errorf("%s: row %d read %+v", sh.sql, i, u)
							return
						}
					}
				}
			}(g)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}

		query := func(q string) { var us []User; must(t, db.Query(ctx, &us, q)) }
		same := testing.AllocsPerRun(20, func() { query(shapes[1].sql); query(shapes[1].sql) })
		alt := testing.AllocsPerRun(20, func() { query(shapes[1].sql); query(shapes[2].sql) })
		if alt > same+4 {
			t.Fatalf("alternating column sets: %.0f allocations, one set %.0f", alt, same)
		}
	})
}
