package orm

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/q"
)

func TestOwnColumns(t *testing.T) {
	for in, want := range map[string]string{
		"posts":         "posts.*",
		"app.posts":     "app.posts.*",
		"posts p":       "p.*",
		"posts AS p":    "p.*",
		" posts  p ":    "p.*",
		"calling_lists": "calling_lists.*",
	} {
		if got := ownColumns(in); got != want {
			t.Errorf("ownColumns(%q) = %q, want %q", in, got, want)
		}
	}
}

// A repository read with a join still loads every record (the SQL itself is
// checked against real databases in the integration tests).
func TestFindAllWithJoin(t *testing.T) {
	db, _ := fakeDB(t, 3)
	list, err := For[benchUser](db).FindAll(context.Background(),
		q.LeftJoinOn("teams", "teams.id = bench_users.team_id"))
	must(t, err)
	if len(list) != 3 || list[0].ID != 1 || list[0].Name != "Ada Lovelace" {
		t.Fatalf("FindAll with a join = %+v", list)
	}
}

// UPDATE and DELETE carry no JOIN, LIMIT or GROUP BY, so a query with them
// is refused rather than run on more rows than it selects.
func TestBulkWritesRefuseWhatTheyCannotCarry(t *testing.T) {
	ctx := context.Background()
	db, _ := fakeDB(t, 1)
	users := For[benchUser](db)
	base := q.From("bench_users").Where(q.Eq("active", true))
	for name, qq := range map[string]q.Query{
		"join":     base.LeftJoin("teams", "teams.id = bench_users.team_id"),
		"limit":    base.Limit(10),
		"offset":   base.Offset(10),
		"group by": base.Group("age"),
		"having":   base.Having(q.Gt("age", 1)),
		"raw SQL":  q.SQL("SELECT 1"),
	} {
		if _, err := db.UpdateAny(ctx, qq, q.Set("active", false)); err == nil {
			t.Errorf("UpdateAny with %s: no error", name)
		}
		if _, err := db.DeleteAny(ctx, qq); err == nil {
			t.Errorf("DeleteAny with %s: no error", name)
		}
	}
	joined := users.Scope(q.Join("teams", "teams.id = bench_users.team_id"))
	if _, err := joined.UpdateAny(ctx, q.Eq("active", true), q.Set("active", false)); err == nil {
		t.Error("Repo.UpdateAny with a joined scope: no error")
	}
	if _, err := joined.DeleteAny(ctx, q.Eq("active", true)); err == nil {
		t.Error("Repo.DeleteAny with a joined scope: no error")
	}
	// Sorting and plain filters still work.
	if _, err := db.UpdateAny(ctx, base.Sort("id"), q.Set("active", false)); err != nil {
		t.Errorf("UpdateAny with a sort: %v", err)
	}
	if _, err := users.DeleteAny(ctx, q.Eq("active", true)); err != nil {
		t.Errorf("DeleteAny with a filter: %v", err)
	}
}

// An aggregate returns one value (or one per key of its own grouping), so a
// grouping from the caller is refused rather than half-applied.
func TestAggregatesRefuseGrouping(t *testing.T) {
	ctx := context.Background()
	db, _ := fakeDB(t, 1)
	users := For[benchUser](db)
	age, name := q.Col[int]("age"), q.Col[string]("name")
	if _, err := Sum(ctx, users, age, q.Group("name")); err == nil {
		t.Error("Sum with q.Group: no error")
	}
	if _, err := Max(ctx, users, age, q.Having(q.Gt("age", 1))); err == nil {
		t.Error("Max with q.Having: no error")
	}
	if _, err := CountBy(ctx, users, name, q.Group("age")); err == nil {
		t.Error("CountBy with q.Group: no error")
	}
	if _, err := SumBy(ctx, users, name, age, q.Group("age")); err == nil {
		t.Error("SumBy with q.Group: no error")
	}
}
