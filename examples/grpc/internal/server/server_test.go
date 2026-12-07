package server_test

import (
	"context"
	"net"
	"path/filepath"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	"github.com/mhdaslam790/kiln/migrate"

	"github.com/mhdaslam790/kiln/examples/grpc/database/migrations"
	todov1 "github.com/mhdaslam790/kiln/examples/grpc/gen/todo/v1"
	"github.com/mhdaslam790/kiln/examples/grpc/internal/database"
	"github.com/mhdaslam790/kiln/examples/grpc/internal/server"
)

// newClient starts the server on an in-memory listener and returns a client.
func newClient(t *testing.T) todov1.TodoServiceClient {
	t.Helper()
	ctx := context.Background()
	url := "file:" + filepath.Join(t.TempDir(), "test.db") + "?_pragma=foreign_keys(1)"
	db, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.New(db, migrations.Set.List()).Up(ctx); err != nil {
		t.Fatal(err)
	}

	lis := bufconn.Listen(1 << 20)
	g := server.New(db)
	go func() { _ = g.Serve(lis) }()
	t.Cleanup(g.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return todov1.NewTodoServiceClient(conn)
}

func as(tenant string) context.Context {
	return metadata.AppendToOutgoingContext(context.Background(), server.TenantKey, tenant)
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestTodos(t *testing.T) {
	c := newClient(t)
	acme := as("acme")

	p, err := c.CreateProject(acme, &todov1.CreateProjectRequest{Name: "Launch"})
	check(t, err)
	for _, title := range []string{"write docs", "fix bug", "ship it"} {
		_, err := c.CreateTodo(acme, &todov1.CreateTodoRequest{ProjectId: p.GetId(), Title: title})
		check(t, err)
	}

	// Cursor pages: 2 + 1, newest first.
	first, err := c.ListTodos(acme, &todov1.ListTodosRequest{PageSize: 2})
	check(t, err)
	if len(first.GetTodos()) != 2 || first.GetTodos()[0].GetTitle() != "ship it" || first.GetNextPageToken() == "" {
		t.Fatalf("first page: %v", first)
	}
	second, err := c.ListTodos(acme, &todov1.ListTodosRequest{PageSize: 2, PageToken: first.GetNextPageToken()})
	check(t, err)
	if len(second.GetTodos()) != 1 || second.GetTodos()[0].GetTitle() != "write docs" || second.GetNextPageToken() != "" {
		t.Fatalf("second page: %v", second)
	}

	// Update only what changed, then filter on it.
	done, err := c.UpdateTodo(acme, &todov1.UpdateTodoRequest{Id: second.GetTodos()[0].GetId(), Done: proto.Bool(true)})
	check(t, err)
	if !done.GetDone() || done.GetTitle() != "write docs" {
		t.Fatalf("update: %v", done)
	}
	open, err := c.ListTodos(acme, &todov1.ListTodosRequest{Done: proto.Bool(false)})
	check(t, err)
	if len(open.GetTodos()) != 2 {
		t.Fatalf("open todos: %v", open)
	}
}

// One tenant can't see or touch another tenant's data, and a call without
// a tenant is refused.
func TestTenantIsolation(t *testing.T) {
	c := newClient(t)
	acme, globex := as("acme"), as("globex")

	p, err := c.CreateProject(acme, &todov1.CreateProjectRequest{Name: "Secret"})
	check(t, err)
	td, err := c.CreateTodo(acme, &todov1.CreateTodoRequest{ProjectId: p.GetId(), Title: "private"})
	check(t, err)

	list, err := c.ListProjects(globex, &todov1.ListProjectsRequest{})
	check(t, err)
	if len(list.GetProjects()) != 0 {
		t.Fatalf("globex sees acme's projects: %v", list)
	}
	todos, err := c.ListTodos(globex, &todov1.ListTodosRequest{})
	check(t, err)
	if len(todos.GetTodos()) != 0 {
		t.Fatalf("globex sees acme's todos: %v", todos)
	}
	code := func(err error) codes.Code { return status.Code(err) }
	if _, err := c.UpdateTodo(globex, &todov1.UpdateTodoRequest{Id: td.GetId(), Done: proto.Bool(true)}); code(err) != codes.NotFound {
		t.Fatalf("globex updating acme's todo: %v, want NotFound", err)
	}
	if _, err := c.CreateTodo(globex, &todov1.CreateTodoRequest{ProjectId: p.GetId(), Title: "sneaky"}); code(err) != codes.NotFound {
		t.Fatalf("globex adding to acme's project: %v, want NotFound", err)
	}
	if _, err := c.ListProjects(context.Background(), &todov1.ListProjectsRequest{}); code(err) != codes.Unauthenticated {
		t.Fatalf("no tenant: %v, want Unauthenticated", err)
	}
}
