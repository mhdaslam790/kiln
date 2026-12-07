package domain

import "time"

// Project groups a tenant's todos. Written by `kiln create`; the json tags
// were added by hand (kiln ignores them).
type Project struct {
	ID        int64     `db:"id,primary" json:"id"`
	TenantID  string    `db:"tenant_id" schema:"index" json:"-"`
	Name      string    `db:"name" json:"name"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}
