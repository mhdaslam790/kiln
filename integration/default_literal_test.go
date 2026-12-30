package integration

import (
	"context"
	"testing"

	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

// A string default is stored exactly as written, backslashes and quotes
// too. Before, MySQL read the backslashes as escapes: C:\temp\ ended the
// string early (the migration failed) and a\nb became a newline.
func TestStringDefaultsKeepBackslashes(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		const path, esc, quote = `C:\temp\`, `a\nb\'c`, `it's`
		mig := migrate.Migration{Version: 20990111000001, Name: "string_defaults",
			Up: func(s *schema.Schema) {
				s.CreateTable("defaults_t", func(t *schema.Table) {
					t.ID("id")
					t.Int("n")
					t.String("p", schema.Default(path))
					t.String("e", schema.Default(esc))
					t.String("q", schema.Default(quote))
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("defaults_t") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })
		_, err = db.Exec(ctx, "INSERT INTO defaults_t (n) VALUES (?)", 1)
		must(t, err)
		var got []struct{ P, E, Q string }
		must(t, db.Query(ctx, &got, "SELECT p, e, q FROM defaults_t"))
		if len(got) != 1 || got[0].P != path || got[0].E != esc || got[0].Q != quote {
			t.Fatalf("defaults: %+v", got)
		}
	})
}
