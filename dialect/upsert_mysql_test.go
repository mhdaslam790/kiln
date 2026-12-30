package dialect

import (
	"testing"

	"github.com/mhdaslam790/kiln/q"
)

// MySQL takes no conflict target, so the conflict columns guard the update:
// a duplicate on another unique key leaves that row alone. The id of the
// row is read back through LAST_INSERT_ID(id), also when nothing changed.
func TestMySQLUpsertGuardsAndID(t *testing.T) {
	for _, c := range []struct {
		name string
		oc   q.OnConflict
		ret  string
		want string
	}{
		{"id", q.OnConflict{Columns: []string{"k"}, Update: []string{"v"}}, "id",
			"INSERT INTO `t` (`k`, `v`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `v` = IF(`k` <=> VALUES(`k`), VALUES(`v`), `v`), `id` = IF(`k` <=> VALUES(`k`), LAST_INSERT_ID(`id`), `id`)"},
		{"no target", q.OnConflict{Update: []string{"v"}}, "id",
			"INSERT INTO `t` (`k`, `v`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `v` = VALUES(`v`), `id` = LAST_INSERT_ID(`id`)"},
		{"repeated", q.OnConflict{Columns: []string{"k", "k"}, Update: []string{"v"}, Guard: []string{"k"}}, "",
			"INSERT INTO `t` (`k`, `v`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `v` = IF(`k` <=> VALUES(`k`), VALUES(`v`), `v`)"},
	} {
		oc := c.oc
		st, err := MySQL().Insert(Insert{Table: "t", Columns: []string{"k", "v"}, Rows: [][]any{{1, 2}}, OnConflict: &oc, Returning: c.ret})
		if err != nil {
			t.Fatal(err)
		}
		if st.SQL != c.want {
			t.Errorf("%s:\n got: %s\nwant: %s", c.name, st.SQL, c.want)
		}
	}
}
