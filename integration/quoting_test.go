package integration

import (
	"context"
	"testing"
	"time"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

// A reserved table name, mixed case and quote characters in column names.
type QuoteUser struct {
	ID        int64
	FullName  string     `db:"FullName"`
	Apos      string     "db:\"it's\""
	DQuote    string     "db:\"a\\\"b\""
	Backtick  string     "db:\"c`d\""
	Bracket   string     "db:\"e]f\""
	Version   int        `db:"version,lock"`
	DeletedAt *time.Time `db:"deleted_at"`
}

func (QuoteUser) TableName() string { return "user" }

// Migrations and the ORM write every table and column name quoted, so a
// reserved word ("user"), mixed case and a quote inside a name work. Before,
// a unique constraint, a foreign key, DropColumn and RenameColumn passed
// such names through unquoted.
func TestQuotedNamesInDDLAndCRUD(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		odd := []string{"it's", `a"b`, "c`d", "e]f"}
		mig := migrate.Migration{Version: 20990109000001, Name: "quoted_names",
			Up: func(s *schema.Schema) {
				s.CreateTable("user", func(t *schema.Table) {
					t.ID("id")
					t.String("FullName", schema.Required())
					for _, c := range odd {
						t.String(c, schema.Required())
					}
					t.Int("version", schema.Required(), schema.Default(0))
					t.DateTime("deleted_at")
					t.Unique("it's", `a"b`)
				})
				s.CreateTable("user notes", func(t *schema.Table) {
					t.ID("id")
					t.BigInt("e]f")
					t.ForeignKey("e]f", "user", "id")
				})
				s.AddColumn("user", "x'y", schema.Int)
				s.RenameColumn("user", "x'y", `z"w`)
				s.DropColumn("user", `z"w`)
			},
			Down: func(s *schema.Schema) { s.DropTable("user notes"); s.DropTable("user") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })

		users := orm.For[QuoteUser](db)
		a := QuoteUser{FullName: "Ann", Apos: "1", DQuote: "1", Backtick: "1", Bracket: "1"}
		must(t, users.Insert(ctx, &a))
		must(t, users.InsertAll(ctx, []QuoteUser{{FullName: "Bob", Apos: "2", DQuote: "2", Backtick: "2", Bracket: "2"}}))
		got, err := users.FindByID(ctx, a.ID)
		must(t, err)
		if got.FullName != "Ann" || got.Apos != "1" || got.DQuote != "1" || got.Backtick != "1" || got.Bracket != "1" {
			t.Fatalf("read back %+v", got)
		}
		if err := users.Insert(ctx, &QuoteUser{FullName: "dup", Apos: "1", DQuote: "1", Backtick: "x", Bracket: "x"}); err == nil {
			t.Fatal("unique (it's, a\"b) not enforced")
		}
		for _, c := range append([]string{"FullName"}, odd...) {
			us, err := users.FindAll(ctx, q.Sort("-"+c))
			must(t, err)
			if len(us) != 2 || us[0].FullName != "Bob" {
				t.Fatalf("Sort(-%s): %+v", c, us)
			}
			pg, err := users.Cursor(ctx, orm.CursorOpts{Limit: 1, Sort: c})
			must(t, err)
			if len(pg.Items) != 1 || pg.Items[0].FullName != "Ann" {
				t.Fatalf("Cursor(%s): %+v", c, pg.Items)
			}
		}
		got.FullName = "Ann2"
		must(t, users.Update(ctx, &got))
		n, err := users.UpdateAny(ctx, q.Eq("FullName", "Bob"), q.Set("e]f", "9"), q.Set("it's", "9"))
		must(t, err)
		if n != 1 {
			t.Fatalf("UpdateAny = %d", n)
		}
		must(t, users.Delete(ctx, &got))
		if c, err := users.Count(ctx); err != nil || c != 1 {
			t.Fatalf("Count after soft delete = %d, %v", c, err)
		}
		must(t, users.HardDelete(ctx, &got))
	})
}

// ---- schema-qualified tables ------------------------------------------------

type SchemaAuthor struct {
	ID    int64
	Name  string
	Books []SchemaBook `fk:"author_id"`
}

func (SchemaAuthor) TableName() string { return "kiln_s.authors" }

type SchemaBook struct {
	ID       int64
	AuthorID int64
	Title    string
}

func (SchemaBook) TableName() string { return "kiln_s.books" }

// Tables in another schema ("kiln_s.books"): migrations derive index and
// foreign key names without the dot, put indexes in the table's schema, and
// rename within it; the ORM reads and writes them. Before, the derived
// names held the dot ("fk_kiln_s"."books_author_id") and CREATE TABLE
// failed. SQLite has no schemas without ATTACH, so it is skipped.
func TestSchemaQualifiedTables(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		switch db.Dialect().Kind() {
		case dialect.KindSQLite:
			t.Skip("SQLite schemas need ATTACH")
		case dialect.KindPostgres:
			_, err := db.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS kiln_s")
			must(t, err)
		case dialect.KindMySQL:
			_, err := db.Exec(ctx, "CREATE DATABASE IF NOT EXISTS kiln_s")
			must(t, err)
		case dialect.KindMSSQL:
			_, err := db.Exec(ctx, "IF SCHEMA_ID('kiln_s') IS NULL EXEC('CREATE SCHEMA kiln_s')")
			must(t, err)
		}
		mig := migrate.Migration{Version: 20990109000002, Name: "schema_tables",
			Up: func(s *schema.Schema) {
				s.CreateTable("kiln_s.authors", func(t *schema.Table) {
					t.ID("id")
					t.String("name", schema.Required(), schema.Unique())
				})
				s.CreateTable("kiln_s.books", func(t *schema.Table) {
					t.ID("id")
					t.References("author_id", "kiln_s.authors")
					t.String("title", schema.Required())
					t.Unique("author_id", "title")
				})
				s.CreateIndex("kiln_s.books", "", []string{"title"})
				s.AddColumn("kiln_s.books", "pages", schema.Int)
				s.RenameColumn("kiln_s.books", "pages", "page_count")
				s.DropColumn("kiln_s.books", "page_count")
				s.CreateIndex("kiln_s.books", "idx_tmp", []string{"author_id", "title"})
				s.DropIndex("kiln_s.books", "idx_tmp")
				s.RenameTable("kiln_s.books", "kiln_s.books_tmp")
				s.RenameTable("kiln_s.books_tmp", "kiln_s.books")
			},
			Down: func(s *schema.Schema) { s.DropTable("kiln_s.books"); s.DropTable("kiln_s.authors") },
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })

		authors, books := orm.For[SchemaAuthor](db), orm.For[SchemaBook](db)
		a := SchemaAuthor{Name: "ann"}
		must(t, authors.Insert(ctx, &a))
		must(t, books.InsertAll(ctx, []SchemaBook{{AuthorID: a.ID, Title: "one"}, {AuthorID: a.ID, Title: "two"}}))
		if err := books.Insert(ctx, &SchemaBook{AuthorID: a.ID, Title: "one"}); err == nil {
			t.Fatal("unique (author_id, title) not enforced")
		}
		if err := books.Insert(ctx, &SchemaBook{AuthorID: a.ID + 1000, Title: "x"}); err == nil {
			t.Fatal("foreign key not enforced")
		}
		got, err := authors.FindByID(ctx, a.ID)
		must(t, err)
		must(t, authors.Preload(ctx, &got, "Books"))
		if len(got.Books) != 2 {
			t.Fatalf("Preload: %+v", got.Books)
		}
		bs, err := books.FindAll(ctx, q.Join("kiln_s.authors", "kiln_s.authors.id = kiln_s.books.author_id"),
			q.Eq("kiln_s.authors.name", "ann"), q.Eq("title", "two"))
		must(t, err)
		if len(bs) != 1 {
			t.Fatalf("join: %+v", bs)
		}
		if n, err := books.Count(ctx, q.Eq("author_id", a.ID)); err != nil || n != 2 {
			t.Fatalf("Count = %d, %v", n, err)
		}
		pg, err := books.Cursor(ctx, orm.CursorOpts{Limit: 1, Sort: "title"})
		must(t, err)
		if len(pg.Items) != 1 || pg.Items[0].Title != "one" {
			t.Fatalf("Cursor: %+v", pg.Items)
		}
		seen := 0
		for _, err := range books.Iter(ctx, q.Sort("-title")) {
			must(t, err)
			seen++
		}
		if seen != 2 {
			t.Fatalf("Iter saw %d", seen)
		}
		n, err := books.UpdateAny(ctx, q.Eq("title", "two"), q.Set("title", "deux"))
		must(t, err)
		if n != 1 {
			t.Fatalf("UpdateAny = %d", n)
		}
		b := bs[0]
		must(t, books.Delete(ctx, &b))
		if n, _ := books.Count(ctx); n != 1 {
			t.Fatalf("Count after delete = %d", n)
		}
	})
}
