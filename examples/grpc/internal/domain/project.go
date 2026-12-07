package domain

import "time"

// Project groups a tenant's todos. Written by `kiln create`.
type Project struct {
	ID        int64     `db:"id,primary"`
	TenantID  string    `db:"tenant_id" schema:"index"`
	Name      string    `db:"name"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}
