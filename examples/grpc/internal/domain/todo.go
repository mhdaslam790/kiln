package domain

import "time"

// Todo is one task in a project. Written by `kiln create`.
type Todo struct {
	ID        int64     `db:"id,primary"`
	TenantID  string    `db:"tenant_id" schema:"index"`
	ProjectID int64     `db:"project_id" schema:"references:projects"`
	Title     string    `db:"title"`
	Done      bool      `db:"done"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}
