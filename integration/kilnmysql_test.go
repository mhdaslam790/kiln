package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/kilnmysql"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

type MyPost struct {
	ID    int64
	Title string
	Mood  Mood `schema:"sqltype:ENUM('happy','sad','it''s ok')"`
}

func (MyPost) TableName() string { return "my_posts" }

func TestKilnMySQLEnum(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		if db.Dialect().Kind() != "mysql" {
			t.Skip("MySQL/MariaDB only")
		}
		ctx := context.Background()
		create := migrate.Migration{Version: 20990112000001, Name: "kilnmysql",
			Up: func(s *schema.Schema) {
				s.CreateTable("my_posts", func(t *schema.Table) {
					t.ID("id")
					t.String("title", schema.Required())
					t.String("mood", schema.Required(), kilnmysql.Enum("happy", "sad", "it's ok"))
				})
			},
			Down: func(s *schema.Schema) { s.DropTable("my_posts") },
		}
		addCalm := migrate.Migration{Version: 20990112000002, Name: "kilnmysql_calm",
			Up: func(s *schema.Schema) {
				s.ChangeColumn("my_posts", "mood", schema.String, schema.Required(),
					kilnmysql.Enum("happy", "sad", "it's ok", "calm"))
			},
			Down: func(s *schema.Schema) {
				s.ChangeColumn("my_posts", "mood", schema.String, schema.Required(),
					kilnmysql.Enum("happy", "sad", "it's ok"))
			},
		}
		m := migrate.New(db, append(migrations(), create, addCalm))
		_, err := m.UpTo(ctx, create.Version)
		must(t, err)
		applied := 1
		t.Cleanup(func() {
			// A value still in use can't be removed from the list, so empty
			// the table before rolling back the added value.
			_, _ = db.Exec(ctx, "DELETE FROM my_posts")
			if _, err := m.Down(ctx, applied); err != nil {
				t.Errorf("rollback: %v", err)
			}
		})

		posts := orm.For[MyPost](db)
		for _, p := range []MyPost{{Title: "a", Mood: "happy"}, {Title: "b", Mood: "it's ok"}} {
			must(t, posts.Insert(ctx, &p))
		}
		got, err := posts.FindAll(ctx)
		must(t, err)
		if len(got) != 2 || got[1].Mood != "it's ok" {
			t.Fatalf("read back %+v", got)
		}
		// A value outside the list is refused (kiln's MySQL test DSN runs in
		// strict mode, MySQL's default since 5.7).
		calm := MyPost{Title: "c", Mood: "calm"}
		if err := posts.Insert(ctx, &calm); err == nil {
			t.Fatal("inserting a value outside the ENUM succeeded")
		}

		// kiln diff sees the model and the migrations as the same schema,
		// and the live database too.
		res, err := migrate.DiffMigrations(append(migrations(), create), MyPost{})
		must(t, err)
		if !res.Empty() {
			t.Errorf("history diff:\n%s\nnotes: %v", strings.Join(migrate.RenderGo(res.Up), "\n"), res.Notes)
		}
		live, err := migrate.Inspect(ctx, db)
		must(t, err)
		res, err = migrate.DiffFor(db.Dialect(), &schema.State{Tables: map[string]*schema.TableState{"my_posts": live.Tables["my_posts"]}}, MyPost{})
		must(t, err)
		if !res.Empty() {
			t.Errorf("live diff:\n%s\nnotes: %v", strings.Join(migrate.RenderGo(res.Up), "\n"), res.Notes)
		}

		// Adding a value rewrites the column; the rows stay.
		_, err = m.Up(ctx)
		must(t, err)
		applied = 2
		calm = MyPost{Title: "c", Mood: "calm"}
		must(t, posts.Insert(ctx, &calm))
		n, err := posts.Count(ctx)
		must(t, err)
		if n != 3 {
			t.Errorf("rows after adding a value = %d, want 3", n)
		}
		// Removing a value that rows still hold is refused.
		if _, err := m.Down(ctx, 1); err == nil {
			applied = 1
			t.Error("removing a value in use succeeded")
		}
	})
}
