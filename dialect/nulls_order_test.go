package dialect

import (
	"testing"

	"github.com/mhdaslam790/kiln/q"
)

// A NullsLarge sort: native NULLS LAST / FIRST on PostgreSQL and SQLite; a
// CASE on MySQL and SQL Server, selected under an alias with DISTINCT
// (SQL Server requires every ORDER BY term of a DISTINCT select in its
// select list).
func TestNullsLargeSort(t *testing.T) {
	sorts := []q.SortField{{Field: "bio", NullsLarge: true}, {Field: "id"}, {Field: "x", Desc: true, NullsLarge: true}}
	run := func(distinct bool) map[Kind]string {
		got := map[Kind]string{}
		for k, d := range all {
			st, err := d.Select(q.Query{Table: "u", Fields: []string{"u.*"}, IsDistinct: distinct, Sorts: sorts, LimitN: 2})
			if err != nil {
				t.Fatal(err)
			}
			got[k] = st.SQL
		}
		return got
	}
	check(t, "plain", run(false), want{
		KindPostgres: `SELECT "u".* FROM "u" ORDER BY "bio" ASC NULLS LAST, "id" ASC, "x" DESC NULLS FIRST LIMIT 2`,
		KindSQLite:   "SELECT `u`.* FROM `u` ORDER BY `bio` ASC NULLS LAST, `id` ASC, `x` DESC NULLS FIRST LIMIT 2",
		KindMySQL:    "SELECT `u`.* FROM `u` ORDER BY CASE WHEN `bio` IS NULL THEN 1 ELSE 0 END ASC, `bio` ASC, `id` ASC, CASE WHEN `x` IS NULL THEN 1 ELSE 0 END DESC, `x` DESC LIMIT 2",
		KindMSSQL:    "SELECT TOP (2) [u].* FROM [u] ORDER BY CASE WHEN [bio] IS NULL THEN 1 ELSE 0 END ASC, [bio] ASC, [id] ASC, CASE WHEN [x] IS NULL THEN 1 ELSE 0 END DESC, [x] DESC",
	})
	check(t, "distinct", run(true), want{
		KindPostgres: `SELECT DISTINCT "u".* FROM "u" ORDER BY "bio" ASC NULLS LAST, "id" ASC, "x" DESC NULLS FIRST LIMIT 2`,
		KindMySQL:    "SELECT DISTINCT `u`.*, CASE WHEN `bio` IS NULL THEN 1 ELSE 0 END AS `kiln_nulls_0`, CASE WHEN `x` IS NULL THEN 1 ELSE 0 END AS `kiln_nulls_2` FROM `u` ORDER BY `kiln_nulls_0` ASC, `bio` ASC, `id` ASC, `kiln_nulls_2` DESC, `x` DESC LIMIT 2",
		KindMSSQL:    "SELECT DISTINCT TOP (2) [u].*, CASE WHEN [bio] IS NULL THEN 1 ELSE 0 END AS [kiln_nulls_0], CASE WHEN [x] IS NULL THEN 1 ELSE 0 END AS [kiln_nulls_2] FROM [u] ORDER BY [kiln_nulls_0] ASC, [bio] ASC, [id] ASC, [kiln_nulls_2] DESC, [x] DESC",
	})
}
