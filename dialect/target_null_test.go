package dialect

import (
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/q"
)

// TargetNull narrows the conflict target on PostgreSQL and SQLite; MySQL
// takes no target.
func TestConflictTargetNull(t *testing.T) {
	for k, d := range all {
		if k == KindMSSQL {
			continue
		}
		for _, oc := range []*q.OnConflict{
			{Columns: []string{"email"}, Update: []string{"name"}, TargetNull: "deleted_at"},
			{Columns: []string{"email"}, DoNothing: true, TargetNull: "deleted_at"},
		} {
			st, err := d.Insert(Insert{Table: "t", Columns: []string{"email", "name"}, Rows: [][]any{{"e", "n"}}, OnConflict: oc})
			if err != nil {
				t.Fatal(err)
			}
			has := strings.Contains(st.SQL, "WHERE "+d.QuoteName("deleted_at")+" IS NULL")
			if has != (k != KindMySQL) {
				t.Errorf("%s: %s", k, st.SQL)
			}
		}
	}
}
