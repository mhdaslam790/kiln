// Command server serves the todo gRPC API:
//
//	go run ./cmd/server        # localhost:50051, data in todo.db
//
// Try it with grpcurl (the server enables reflection):
//
//	grpcurl -plaintext -H 'x-tenant-id: acme' -d '{"name":"Launch"}' \
//	  localhost:50051 todo.v1.TodoService/CreateProject
package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"

	"google.golang.org/grpc/reflection"

	"github.com/mhdaslam790/kiln/migrate"

	"github.com/mhdaslam790/kiln/examples/grpc/database/migrations"
	"github.com/mhdaslam790/kiln/examples/grpc/internal/database"
	"github.com/mhdaslam790/kiln/examples/grpc/internal/server"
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

	addr := ":50051"
	if v := os.Getenv("ADDR"); v != "" {
		addr = v
	}
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	g := server.New(db)
	reflection.Register(g)
	go func() {
		<-ctx.Done()
		g.GracefulStop()
	}()
	log.Printf("listening on %s", addr)
	if err := g.Serve(lis); err != nil {
		log.Fatal(err)
	}
}
