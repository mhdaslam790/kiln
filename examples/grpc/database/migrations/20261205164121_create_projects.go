package migrations

import "github.com/mhdaslam790/kiln/schema"

func init() {
	Set.Add(20261205164121, "create_projects",
		func(s *schema.Schema) {
			s.CreateTable("projects", func(t *schema.Table) {
				t.ID("id")
				t.String("tenant_id", schema.Required())
				t.Index([]string{"tenant_id"})
				t.String("name", schema.Required())
				t.Timestamps()
			})
		},
		func(s *schema.Schema) {
			s.DropTable("projects")
		},
	)
}
