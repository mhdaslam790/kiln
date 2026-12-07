package domain

import "time"

// Todo is one task in a project. Written by `kiln create`; the json tags
// were added by hand (kiln ignores them).
type Todo struct {
	ID        int64     `db:"id,primary" json:"id"`
	TenantID  string    `db:"tenant_id" schema:"index" json:"-"`
	ProjectID int64     `db:"project_id" schema:"references:projects" json:"project_id"`
	Title     string    `db:"title" json:"title"`
	Done      bool      `db:"done" json:"done"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}
