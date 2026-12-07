// Package server implements todo.v1.TodoService with kiln.
//
// Every call names its tenant in the "x-tenant-id" metadata key. An
// interceptor puts it in the ctx, and the kiln tenant plugin then scopes
// every query to that tenant: one tenant can never read or change another
// tenant's rows, and no method has to remember to filter.
package server

import (
	"context"
	"errors"
	"log"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/tenant"

	todov1 "github.com/mhdaslam790/kiln/examples/grpc/gen/todo/v1"
	"github.com/mhdaslam790/kiln/examples/grpc/internal/domain"
)

// TenantKey is the metadata key that names the caller's tenant.
const TenantKey = "x-tenant-id"

// Server implements todo.v1.TodoService.
type Server struct {
	todov1.UnimplementedTodoServiceServer
	projects *orm.Repo[domain.Project]
	todos    *orm.Repo[domain.Todo]
}

// New returns a gRPC server with the service registered. db must be opened
// with tenant.Plugin.
func New(db *orm.DB) *grpc.Server {
	g := grpc.NewServer(grpc.UnaryInterceptor(withTenant))
	todov1.RegisterTodoServiceServer(g, &Server{
		projects: orm.For[domain.Project](db),
		todos:    orm.For[domain.Todo](db),
	})
	return g
}

// withTenant puts the call's tenant in its ctx.
func withTenant(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	ids := md.Get(TenantKey)
	if len(ids) == 0 || ids[0] == "" {
		return nil, status.Errorf(codes.Unauthenticated, "missing %s metadata", TenantKey)
	}
	return next(tenant.With(ctx, ids[0]), req)
}

func (s *Server) CreateProject(ctx context.Context, req *todov1.CreateProjectRequest) (*todov1.Project, error) {
	if req.GetName() == "" {
		return nil, status.Error(codes.InvalidArgument, "name is required")
	}
	p := domain.Project{Name: req.GetName()}
	// The tenant plugin fills p.TenantID; Insert fills ID and the timestamps.
	if err := s.projects.Insert(ctx, &p); err != nil {
		return nil, toStatus(err)
	}
	return projectPB(p), nil
}

func (s *Server) ListProjects(ctx context.Context, _ *todov1.ListProjectsRequest) (*todov1.ListProjectsResponse, error) {
	list, err := s.projects.FindAll(ctx, q.Sort("name"))
	if err != nil {
		return nil, toStatus(err)
	}
	out := &todov1.ListProjectsResponse{}
	for _, p := range list {
		out.Projects = append(out.Projects, projectPB(p))
	}
	return out, nil
}

func (s *Server) CreateTodo(ctx context.Context, req *todov1.CreateTodoRequest) (*todov1.Todo, error) {
	if req.GetTitle() == "" {
		return nil, status.Error(codes.InvalidArgument, "title is required")
	}
	// Another tenant's project is simply not found.
	if _, err := s.projects.FindByID(ctx, req.GetProjectId()); err != nil {
		return nil, toStatus(err)
	}
	t := domain.Todo{ProjectID: req.GetProjectId(), Title: req.GetTitle()}
	if err := s.todos.Insert(ctx, &t); err != nil {
		return nil, toStatus(err)
	}
	return todoPB(t), nil
}

func (s *Server) ListTodos(ctx context.Context, req *todov1.ListTodosRequest) (*todov1.ListTodosResponse, error) {
	var filters []q.Querier
	if req.Done != nil {
		filters = append(filters, q.Eq("done", req.GetDone()))
	}
	if req.GetProjectId() != 0 {
		filters = append(filters, q.Eq("project_id", req.GetProjectId()))
	}
	limit := int(req.GetPageSize())
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	// Keyset pagination: the page token is kiln's opaque cursor.
	page, err := s.todos.Cursor(ctx, orm.CursorOpts{After: req.GetPageToken(), Limit: limit, Sort: "-created_at"}, filters...)
	if err != nil {
		return nil, toStatus(err)
	}
	out := &todov1.ListTodosResponse{}
	for _, t := range page.Items {
		out.Todos = append(out.Todos, todoPB(t))
	}
	if page.HasNext {
		out.NextPageToken = page.Next
	}
	return out, nil
}

func (s *Server) UpdateTodo(ctx context.Context, req *todov1.UpdateTodoRequest) (*todov1.Todo, error) {
	t, err := s.todos.FindByID(ctx, req.GetId())
	if err != nil {
		return nil, toStatus(err)
	}
	// Update writes only the named fields (plus updated_at).
	var fields []string
	if req.Title != nil {
		t.Title, fields = req.GetTitle(), append(fields, "Title")
	}
	if req.Done != nil {
		t.Done, fields = req.GetDone(), append(fields, "Done")
	}
	if len(fields) == 0 {
		return nil, status.Error(codes.InvalidArgument, "nothing to update: set title or done")
	}
	if err := s.todos.Update(ctx, &t, fields...); err != nil {
		return nil, toStatus(err)
	}
	return todoPB(t), nil
}

// toStatus turns kiln's errors into gRPC status codes.
func toStatus(err error) error {
	switch {
	case errors.Is(err, orm.ErrNotFound):
		return status.Error(codes.NotFound, "not found")
	case errors.Is(err, orm.ErrBadCursor):
		return status.Error(codes.InvalidArgument, "invalid page token")
	case errors.Is(err, tenant.ErrNoTenant):
		return status.Error(codes.Unauthenticated, "no tenant")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		log.Printf("server: %v", err)
		return status.Error(codes.Internal, "internal error")
	}
}

func projectPB(p domain.Project) *todov1.Project {
	return &todov1.Project{Id: p.ID, Name: p.Name, CreateTime: ts(p.CreatedAt), UpdateTime: ts(p.UpdatedAt)}
}

func todoPB(t domain.Todo) *todov1.Todo {
	return &todov1.Todo{
		Id: t.ID, ProjectId: t.ProjectID, Title: t.Title, Done: t.Done,
		CreateTime: ts(t.CreatedAt), UpdateTime: ts(t.UpdatedAt),
	}
}

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }
