package schema_test

import (
	"testing"

	"github.com/mhdaslam790/kiln/schema"
)

// Derived names can't hold a dot (they'd read as schema.name): the
// table's schema joins with an underscore. Plain tables are unchanged.
func TestDerivedNames(t *testing.T) {
	cases := []struct{ got, want string }{
		{schema.IndexName("users", []string{"email"}, false), "idx_users_email"},
		{schema.IndexName("s.users", []string{"a", "b"}, true), "uniq_s_users_a_b"},
		{schema.ForeignKeyName("posts", "user_id"), "fk_posts_user_id"},
		{schema.ForeignKeyName("s.posts", "user_id"), "fk_s_posts_user_id"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	var s schema.Schema
	s.CreateTable("s.posts", func(tb *schema.Table) {
		tb.References("user_id", "s.users")
		tb.ForeignKey("author_id", "s.users", "id")
		tb.Index([]string{"user_id"})
	})
	ct := s.Ops[0].(schema.CreateTable)
	if ct.ForeignKeys[0].Name != "fk_s_posts_user_id" || ct.ForeignKeys[1].Name != "fk_s_posts_author_id" {
		t.Errorf("foreign keys: %+v", ct.ForeignKeys)
	}
}
