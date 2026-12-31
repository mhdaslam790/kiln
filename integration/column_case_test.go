package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/orm"
)

type camelUser struct {
	ID       int64
	UserName string `db:"userName"`
}

// A column tagged in mixed case is found however the database spells the
// returned name: PostgreSQL folds an unquoted alias to lower case. Before,
// SELECT name AS userName read nothing on PostgreSQL, and AS username
// nothing anywhere.
func TestColumnNameCase(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		must(t, db.Insert(ctx, &User{Name: "nm", Email: "nm@x.io", Age: 7}))
		for _, sql := range []string{
			"SELECT id, name AS userName FROM users",
			"SELECT id, name AS username FROM users",
			"SELECT id, name AS USERNAME FROM users",
		} {
			var cs []camelUser
			must(t, db.Query(ctx, &cs, sql))
			if len(cs) != 1 || cs[0].UserName != "nm" {
				t.Fatalf("%s: read %+v", sql, cs)
			}
		}
		var us []User
		must(t, db.Query(ctx, &us, "SELECT Name, EMAIL, Age FROM users"))
		if us[0].Name != "nm" || us[0].Email != "nm@x.io" || us[0].Age != 7 {
			t.Fatalf("upper-case names: read %+v", us[0])
		}
	})
}
