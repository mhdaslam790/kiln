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
