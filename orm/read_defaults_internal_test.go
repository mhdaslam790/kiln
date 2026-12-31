package orm

import (
	"context"
	"errors"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
)

// rawFails is a dialect whose raw statements cannot be built.
type rawFails struct{ dialect.Dialect }

var errRaw = errors.New("raw refused")

func (rawFails) Raw(string, []any) (dialect.Stmt, error) { return dialect.Stmt{}, errRaw }

type defUser struct {
	ID   int64  `db:"id,primary"`
	Name string `db:"name,omitempty"`
}

func (defUser) TableName() string { return "bench_users" }

// The query that reads defaults back reports a statement it cannot build
// (kiln's own SQL can't fail to build: this guards the error path).
func TestReadDefaultsReportsBuildError(t *testing.T) {
	db, _ := fakeDB(t, 1)
	db.dialect = rawFails{db.dialect}
	u := defUser{}
	if err := db.Insert(context.Background(), &u); !errors.Is(err, errRaw) {
		t.Fatalf("Insert: %v, want %v", err, errRaw)
	}
}
