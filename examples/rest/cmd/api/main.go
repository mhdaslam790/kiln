// Command api serves the todo REST API:
//
//	go run ./cmd/api        # http://localhost:8080, data in todo.db
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/mhdaslam790/kiln/migrate"

	"github.com/mhdaslam790/kiln/examples/rest/database/migrations"
	"github.com/mhdaslam790/kiln/examples/rest/internal/api"
	"github.com/mhdaslam790/kiln/examples/rest/internal/database"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	db, err := database.Connect(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// Apply pending migrations on start, which is handy for a demo. In
	// production, run them as a release step instead: go run ./cmd/migrate up
	applied, err := migrate.New(db, migrations.Set.List()).Up(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, m := range applied {
		log.Printf("migrated %d_%s", m.Version, m.Name)
	}

	addr := ":8080"
	if v := os.Getenv("ADDR"); v != "" {
		addr = v
	}
	srv := &http.Server{Addr: addr, Handler: api.New(db), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Printf("listening on %s", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
