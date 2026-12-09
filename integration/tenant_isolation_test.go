package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/tenant"
)

// userCard is a read model for users without the tenant field.
type userCard struct {
	ID    int64  `db:"id,primary"`
	Email string `db:"email"`
}

func (userCard) TableName() string { return "users" }

// Paths that used to reach other tenants' rows: upserts on a shared unique
// key, structs without the tenant field, joins and sub-queries.
func TestTenantIsolationEdges(t *testing.T) {
	forEachWith(t, func(t *testing.T) []orm.Option { return []orm.Option{tenant.Plugin("tenant_id")} }, func(t *testing.T, db *orm.DB) {
		users, posts := orm.For[User](db), orm.For[Post](db)
		acme := tenant.With(context.Background(), int64(1))
		globex := tenant.With(context.Background(), int64(2))
		ann := User{Name: "ann", Email: "ann@acme.io"}
		gil := User{Name: "gil", Email: "gil@globex.io"}
		must(t, users.Insert(acme, &ann))
		must(t, users.Insert(globex, &gil))
		must(t, posts.Insert(acme, &Post{UserID: ann.ID, Title: "acme post"}))
		must(t, posts.Insert(globex, &Post{UserID: gil.ID, Title: "globex post"}))

		t.Run("upsert", func(t *testing.T) {
			if db.Dialect().Kind() == dialect.KindMSSQL {
				t.Skip("no OnConflict on SQL Server")
			}
			// A conflict with another tenant's row leaves it alone.
			take := User{Name: "takeover", Email: gil.Email}
			must(t, users.Insert(acme, &take, orm.OnConflictUpdate([]string{"email"}, "name")))
			got, err := users.FindByID(globex, gil.ID)
			must(t, err)
			if got.Name != "gil" {
				t.Fatalf("another tenant's row was overwritten: name %q", got.Name)
			}
			if take.ID == gil.ID {
				t.Fatalf("the other tenant's id %d was returned", take.ID)
			}
			// A conflict within the tenant still updates.
			again := User{Name: "ann2", Email: ann.Email}
			must(t, users.Insert(acme, &again, orm.OnConflictUpdate([]string{"email"}, "name")))
			got, err = users.FindByID(acme, ann.ID)
			must(t, err)
			if got.Name != "ann2" {
				t.Fatalf("same-tenant upsert: name %q, want ann2", got.Name)
			}
			// OnConflictUpdate with every column, which includes tenant_id.
			all := User{Name: "all", Email: gil.Email}
			must(t, users.Insert(acme, &all, orm.OnConflictUpdate([]string{"email"})))
			if got, _ := users.FindByID(globex, gil.ID); got.Name != "gil" || got.TenantID != 2 {
				t.Fatalf("update-all upsert changed another tenant's row: %+v", got)
			}
		})

		t.Run("struct without the tenant field", func(t *testing.T) {
			cards := orm.For[userCard](db)
			list, err := cards.FindAll(acme)
			must(t, err)
			if len(list) != 1 || list[0].ID != ann.ID {
				t.Fatalf("read model saw %+v, want only ann", list)
			}
			if _, err := cards.FindByID(acme, gil.ID); !errors.Is(err, orm.ErrNotFound) {
				t.Fatalf("FindByID of another tenant's row: %v", err)
			}
			if _, err := cards.FindAll(context.Background()); !errors.Is(err, tenant.ErrNoTenant) {
				t.Fatalf("without a tenant: %v, want ErrNoTenant", err)
			}
			if err := cards.Insert(acme, &userCard{Email: "card@acme.io"}); !errors.Is(err, tenant.ErrNoTenant) {
				t.Fatalf("insert that can't set the tenant: %v, want ErrNoTenant", err)
			}
		})

		t.Run("joins", func(t *testing.T) {
			type row struct {
				Title string  `db:"title"`
				Email *string `db:"email"`
			}
			var inner []row
			must(t, db.Select(acme, &inner, q.From("posts").Select("posts.title", "users.email").
				Join("users", "users.id = posts.user_id")))
			if len(inner) != 1 || *inner[0].Email != ann.Email {
				t.Fatalf("JOIN saw %+v, want only ann's post", inner)
			}
			// A LEFT JOIN stays a LEFT JOIN: other posts remain, without the user.
			var left []row
			must(t, db.Select(acme, &left, q.From("posts p").Select("p.title", "u.email").
				LeftJoin("users u", "u.id = p.user_id").Sort("p.title")))
			if len(left) != 2 || left[0].Email == nil || left[1].Email != nil {
				t.Fatalf("LEFT JOIN = %+v, want acme's post with its email and globex's without", left)
			}
			var none []row
			err := db.Select(context.Background(), &none, q.From("posts").Select("posts.title").Join("users", "users.id = posts.user_id"))
			if !errors.Is(err, tenant.ErrNoTenant) {
				t.Fatalf("join without a tenant: %v, want ErrNoTenant", err)
			}
		})

		t.Run("sub-queries", func(t *testing.T) {
			list, err := posts.FindAll(acme, q.Col[int64]("user_id").InQuery(users.Query(q.Select("id"))))
			must(t, err)
			if len(list) != 1 || list[0].Title != "acme post" {
				t.Fatalf("InQuery(users.Query) = %+v", list)
			}
			list, err = posts.FindAll(acme, q.Or(q.Eq("title", "none"),
				q.Not(q.Col[int64]("user_id").InQuery(q.From("users").Select("id").Where(q.Eq("email", ann.Email))))))
			must(t, err)
			if len(list) != 1 || list[0].Title != "globex post" {
				// NOT IN (acme users with ann's email) keeps globex's post: the
				// sub-query is filtered to acme, and posts has no tenant column.
				t.Fatalf("nested NOT InQuery = %+v", list)
			}
		})
	})
}
