package migrate

import (
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/schema"
)

// Generated migration code leaves out a foreign key's name when it is the
// derived one, for schema-qualified tables too, and keeps any other.
func TestRenderForeignKeyNames(t *testing.T) {
	ref := func(table, col, name string) schema.ForeignKey {
		return schema.ForeignKey{Name: name, Columns: []string{col}, RefTable: "s.users", RefColumns: []string{"id"}}
	}
	ct := schema.CreateTable{Name: "s.posts", Columns: []schema.Column{{Name: "user_id", Type: schema.BigInt}},
		ForeignKeys: []schema.ForeignKey{ref("s.posts", "user_id", "fk_s_posts_user_id"), ref("s.posts", "user_id", "custom")}}
	got := strings.Join(renderOp(ct), "\n")
	for _, want := range []string{
		`t.ForeignKey("user_id", "s.users", "id")`,
		`t.ForeignKey("user_id", "s.users", "id", schema.FKName("custom"))`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("CreateTable: missing %s in\n%s", want, got)
		}
	}
	fk := ref("s.posts", "author_id", "fk_s_posts_author_id")
	add := schema.AddColumn{Table: "s.posts", Column: schema.Column{Name: "author_id", Type: schema.BigInt, Ref: &fk}}
	got = strings.Join(renderOp(add), "\n")
	if want := `s.AlterTable("s.posts", func(a *schema.AlterTable) { a.References("author_id", "s.users") })`; got != want {
		t.Errorf("AddColumn:\n got: %s\nwant: %s", got, want)
	}
}

// An inspected foreign key without a name gets the derived one.
func TestInspectedForeignKeyName(t *testing.T) {
	st := buildState(
		[]colRow{{Table: "s.posts", Name: "id", Type: "BIGINT", Primary: true}, {Table: "s.posts", Name: "user_id", Type: "BIGINT", Nullable: true}},
		nil,
		[]fkRow{{Table: "s.posts", Column: "user_id", RefTable: "s.users", RefColumn: "id"}, {Table: "missing", Column: "x"}},
	)
	fks := st.Tables["s.posts"].ForeignKeys
	if len(fks) != 1 || fks[0].Name != "fk_s_posts_user_id" {
		t.Fatalf("foreign keys: %+v", fks)
	}
}
