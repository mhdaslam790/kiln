package migrations

import "github.com/mhdaslam790/kiln/schema"

func init() {
	Set.Add(20261205164122, "create_todos",
		func(s *schema.Schema) {
			s.CreateTable("todos", func(t *schema.Table) {
				t.ID("id")
				t.String("tenant_id", schema.Required())
				t.Index([]string{"tenant_id"})
				t.References("project_id", "projects", schema.Required())
				t.String("title", schema.Required())
				t.Bool("done", schema.Required())
				t.Timestamps()
			})
		},
		func(s *schema.Schema) {
			s.DropTable("todos")
		},
	)
}
