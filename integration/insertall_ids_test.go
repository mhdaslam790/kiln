package integration

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
)

// InsertAll gives each record the id of its own row, with writers running
// at once and batches that need several statements. This leans on what the
// databases do rather than on what they promise: ids are handed out in row
// order (RETURNING order itself is not promised, so kiln sorts the ids),
// and on MySQL the ids of one multi-row INSERT are consecutive, also with
// innodb_autoinc_lock_mode=2 (MySQL 8's default; CI runs it).
func TestInsertAllIDsMatchRows(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		var mu sync.Mutex
		var all []User
		var wg sync.WaitGroup
		errs := make(chan error, 12)
		for g := 0; g < 12; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for it := 0; it < 10; it++ {
					n := 40
					if it == 0 {
						n = 300 // several statements on SQLite (999 parameters)
					}
					us := make([]User, n)
					for i := range us {
						name := fmt.Sprintf("g%d-%d-%d", g, it, i)
						us[i] = User{Name: name, Email: name + "@x.io", Age: i}
					}
					if err := db.InsertAll(ctx, us); err != nil {
						errs <- err
						return
					}
					mu.Lock()
					all = append(all, us...)
					mu.Unlock()
				}
			}(g)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
		rows, err := orm.For[User](db).FindAll(ctx)
		must(t, err)
		byID := make(map[int64]string, len(rows))
		for _, u := range rows {
			byID[u.ID] = u.Name
		}
		if len(rows) != len(all) {
			t.Fatalf("%d records, %d rows", len(all), len(rows))
		}
		for _, u := range all {
			if byID[u.ID] != u.Name {
				t.Fatalf("record %q got id %d, which holds %q", u.Name, u.ID, byID[u.ID])
			}
		}
	})
}

// With a conflict clause the rows go one at a time: a row skipped by DO
// NOTHING keeps a zero id, the rows around it get their own, and a row
// updated on conflict gets the existing row's id. (SQL Server has no
// conflict clause.)
func TestInsertAllConflictIDs(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		if db.Dialect().Kind() == dialect.KindMSSQL {
			t.Skip("no OnConflict on SQL Server")
		}
		ctx := context.Background()
		old := User{Name: "old", Email: "dup@x.io"}
		must(t, db.Insert(ctx, &old))
		us := []User{{Name: "a", Email: "a@x.io"}, {Name: "dup", Email: "dup@x.io"}, {Name: "b", Email: "b@x.io"}}
		must(t, db.InsertAll(ctx, us, orm.OnConflictDoNothing("email")))
		up := []User{{Name: "c", Email: "c@x.io"}, {Name: "dup2", Email: "dup@x.io"}}
		must(t, db.InsertAll(ctx, up, orm.OnConflictUpdate([]string{"email"}, "name")))
		if us[1].ID != 0 || us[0].ID == 0 || us[2].ID == 0 || up[0].ID == 0 || up[1].ID != old.ID {
			t.Fatalf("ids: %d %d %d, %d %d (existing %d)", us[0].ID, us[1].ID, us[2].ID, up[0].ID, up[1].ID, old.ID)
		}
		for _, u := range []User{us[0], us[2], up[0], up[1]} {
			got, err := orm.For[User](db).FindByID(ctx, u.ID)
			must(t, err)
			if got.Name != u.Name {
				t.Fatalf("id %d holds %q, record says %q", u.ID, got.Name, u.Name)
			}
		}
	})
}
