package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mhdaslam790/kiln/migrate"

	"github.com/mhdaslam790/kiln/examples/rest/database/migrations"
	"github.com/mhdaslam790/kiln/examples/rest/internal/api"
	"github.com/mhdaslam790/kiln/examples/rest/internal/database"
)

func newServer(t *testing.T) *httptest.Server {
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
	srv := httptest.NewServer(api.New(db))
	t.Cleanup(srv.Close)
	return srv
}

// call sends a request as tenant and decodes the JSON response into out.
func call(t *testing.T, srv *httptest.Server, tenant, method, path string, body, out any) int {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, srv.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if tenant != "" {
		req.Header.Set("X-Tenant-ID", tenant)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatalf("%s %s: decoding: %v", method, path, err)
		}
	}
	return res.StatusCode
}

type project struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type todo struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

type page struct {
	Items []todo `json:"items"`
	Next  string `json:"next"`
}

func TestTodos(t *testing.T) {
	srv := newServer(t)

	var p project
	if code := call(t, srv, "acme", "POST", "/projects", map[string]string{"name": "Launch"}, &p); code != 201 || p.ID == 0 {
		t.Fatalf("create project: %d %+v", code, p)
	}
	for _, title := range []string{"write docs", "fix bug", "ship it"} {
		var td todo
		if code := call(t, srv, "acme", "POST", pathf("/projects/%d/todos", p.ID), map[string]string{"title": title}, &td); code != 201 {
			t.Fatalf("create todo: %d", code)
		}
	}

	// Cursor pages: 2 + 1, newest first.
	var first, second page
	call(t, srv, "acme", "GET", "/todos?limit=2", nil, &first)
	if len(first.Items) != 2 || first.Items[0].Title != "ship it" || first.Next == "" {
		t.Fatalf("first page: %+v", first)
	}
	call(t, srv, "acme", "GET", "/todos?limit=2&after="+first.Next, nil, &second)
	if len(second.Items) != 1 || second.Items[0].Title != "write docs" || second.Next != "" {
		t.Fatalf("second page: %+v", second)
	}

	// Update only what changed, then filter on it.
	var done todo
	if code := call(t, srv, "acme", "PATCH", pathf("/todos/%d", second.Items[0].ID), map[string]bool{"done": true}, &done); code != 200 || !done.Done {
		t.Fatalf("update: %d %+v", code, done)
	}
	var open page
	call(t, srv, "acme", "GET", "/todos?done=false", nil, &open)
	if len(open.Items) != 2 {
		t.Fatalf("open todos: %+v", open)
	}
}

// One tenant can't see or touch another tenant's data, and a request
// without a tenant is refused.
func TestTenantIsolation(t *testing.T) {
	srv := newServer(t)

	var p project
	call(t, srv, "acme", "POST", "/projects", map[string]string{"name": "Secret"}, &p)
	var td todo
	call(t, srv, "acme", "POST", pathf("/projects/%d/todos", p.ID), map[string]string{"title": "private"}, &td)

	var others []project
	call(t, srv, "globex", "GET", "/projects", nil, &others)
	if len(others) != 0 {
		t.Fatalf("globex sees acme's projects: %+v", others)
	}
	var list page
	call(t, srv, "globex", "GET", "/todos", nil, &list)
	if len(list.Items) != 0 {
		t.Fatalf("globex sees acme's todos: %+v", list)
	}
	if code := call(t, srv, "globex", "PATCH", pathf("/todos/%d", td.ID), map[string]bool{"done": true}, nil); code != 404 {
		t.Fatalf("globex updating acme's todo: %d, want 404", code)
	}
	if code := call(t, srv, "globex", "POST", pathf("/projects/%d/todos", p.ID), map[string]string{"title": "sneaky"}, nil); code != 404 {
		t.Fatalf("globex adding to acme's project: %d, want 404", code)
	}
	if code := call(t, srv, "", "GET", "/projects", nil, nil); code != 401 {
		t.Fatalf("no tenant: %d, want 401", code)
	}
}

func pathf(format string, id int64) string {
	return fmt.Sprintf(format, id)
}
