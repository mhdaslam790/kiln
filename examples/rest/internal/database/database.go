// Package database opens the app's database. kiln.json names Connect, so
// kiln's commands (migrate, lint, diff --db, pull) open it the same way.
package database

import (
	"context"
	"os"

	_ "modernc.org/sqlite"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/env"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/tenant"
)

// DefaultURL is used when DATABASE_URL is not set: a SQLite file next to
// where you run the app.
const DefaultURL = "file:todo.db?_pragma=foreign_keys(1)"

// Connect opens the database named by DATABASE_URL (or .env), or DefaultURL.
func Connect(ctx context.Context) (*orm.DB, error) {
	if err := env.Load(); err != nil {
		return nil, err
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = DefaultURL
	}
	return Open(ctx, url)
}

// Open opens a SQLite database with the tenant plugin: every query on a
// table with a tenant_id column is scoped to the tenant in the ctx.
func Open(ctx context.Context, url string) (*orm.DB, error) {
	return orm.Connect(ctx, "sqlite", url, dialect.SQLite(), tenant.Plugin("tenant_id"))
}
