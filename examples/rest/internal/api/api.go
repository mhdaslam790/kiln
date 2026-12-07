// Package api serves projects and todos over HTTP/JSON.
//
// Every request names its tenant in the X-Tenant-ID header. The kiln tenant
// plugin then scopes every query to that tenant: one tenant can never read
// or change another tenant's rows, and no handler has to remember to filter.
package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/tenant"

	"github.com/mhdaslam790/kiln/examples/rest/internal/domain"
)

// Server holds the typed repositories the handlers use.
type Server struct {
	projects *orm.Repo[domain.Project]
	todos    *orm.Repo[domain.Todo]
}

// New returns the HTTP handler. db must be opened with tenant.Plugin.
func New(db *orm.DB) http.Handler {
	s := &Server{projects: orm.For[domain.Project](db), todos: orm.For[domain.Todo](db)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects", s.createProject)
	mux.HandleFunc("GET /projects", s.listProjects)
	mux.HandleFunc("POST /projects/{id}/todos", s.createTodo)
	mux.HandleFunc("GET /todos", s.listTodos)
	mux.HandleFunc("PATCH /todos/{id}", s.updateTodo)
	return withTenant(mux)
}

// withTenant puts the request's tenant in its context.
func withTenant(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Tenant-ID")
		if id == "" {
			writeError(w, http.StatusUnauthorized, "missing X-Tenant-ID header")
			return
		}
		next.ServeHTTP(w, r.WithContext(tenant.With(r.Context(), id)))
	})
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	p := domain.Project{Name: in.Name}
	// The tenant plugin fills p.TenantID; Insert fills ID and the timestamps.
	if err := s.projects.Insert(r.Context(), &p); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	list, err := s.projects.FindAll(r.Context(), q.Sort("name"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) createTodo(w http.ResponseWriter, r *http.Request) {
	projectID, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Title string `json:"title"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	// Another tenant's project is simply not found.
	if _, err := s.projects.FindByID(r.Context(), projectID); err != nil {
		fail(w, err)
		return
	}
	t := domain.Todo{ProjectID: projectID, Title: in.Title}
	if err := s.todos.Insert(r.Context(), &t); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

// listTodos returns one page of todos, newest first. Pass the response's
// "next" back as ?after= for the following page. Optional: ?done=true|false,
// ?project_id=N, ?limit=N.
func (s *Server) listTodos(w http.ResponseWriter, r *http.Request) {
	var filters []q.Querier
	if v := r.URL.Query().Get("done"); v != "" {
		done, err := strconv.ParseBool(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "done must be true or false")
			return
		}
		filters = append(filters, q.Eq("done", done))
	}
	if v := r.URL.Query().Get("project_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "project_id must be a number")
			return
		}
		filters = append(filters, q.Eq("project_id", id))
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	page, err := s.todos.Cursor(r.Context(), orm.CursorOpts{
		After: r.URL.Query().Get("after"),
		Limit: limit,
		Sort:  "-created_at",
	}, filters...)
	if err != nil {
		fail(w, err)
		return
	}
	items := page.Items
	if items == nil {
		items = []domain.Todo{}
	}
	out := struct {
		Items []domain.Todo `json:"items"`
		Next  string        `json:"next,omitempty"`
	}{Items: items}
	if page.HasNext {
		out.Next = page.Next
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) updateTodo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Title *string `json:"title"`
		Done  *bool   `json:"done"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	t, err := s.todos.FindByID(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	// Update writes only the named fields (plus updated_at).
	var fields []string
	if in.Title != nil {
		t.Title, fields = *in.Title, append(fields, "Title")
	}
	if in.Done != nil {
		t.Done, fields = *in.Done, append(fields, "Done")
	}
	if len(fields) == 0 {
		writeError(w, http.StatusBadRequest, "nothing to update: send title or done")
		return
	}
	if err := s.todos.Update(r.Context(), &t, fields...); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// fail turns kiln's errors into HTTP statuses.
func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, orm.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, orm.ErrBadCursor):
		writeError(w, http.StatusBadRequest, "invalid cursor")
	case errors.Is(err, tenant.ErrNoTenant):
		writeError(w, http.StatusUnauthorized, "no tenant")
	default:
		log.Printf("api: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "id must be a number")
		return 0, false
	}
	return id, true
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
