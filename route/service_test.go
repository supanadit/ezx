package route

import (
	"errors"
	"net/http"
	"testing"

	"github.com/supanadit/ezx/pkg/scriptengine"
)

// fakeInvoker is a technology-free scriptengine.Invoker: the "script function" is
// a Go func() (any, error).
type fakeInvoker struct{}

func (fakeInvoker) Call(fn any, _ ...any) (any, error) {
	f, ok := fn.(func() (any, error))
	if !ok {
		return nil, errors.New("not a callable handler")
	}
	return f()
}

type fakeRouter struct {
	handlers map[string]func() (any, error)
}

func newFakeRouter() *fakeRouter {
	return &fakeRouter{handlers: map[string]func() (any, error){}}
}

func (r *fakeRouter) HasRoute(method, path string) bool {
	_, ok := r.handlers[method+" "+path]
	return ok
}

func (r *fakeRouter) Add(method, path string, handler func() (any, error)) {
	r.handlers[method+" "+path] = handler
}

func TestServiceRoutes(t *testing.T) {
	r := newFakeRouter()
	m := NewService(r, fakeInvoker{})

	postFn := func() (any, error) { return map[string]any{"ok": true, "type": "full"}, nil }
	getFn := func() (any, error) { return "hello", nil }

	if err := m.Post("/backup/full", postFn); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if err := m.Get("/backup/status", getFn); err != nil {
		t.Fatalf("Get: %v", err)
	}

	res, err := r.handlers[http.MethodPost+" /backup/full"]()
	if err != nil {
		t.Fatalf("POST handler error: %v", err)
	}
	body, ok := res.(map[string]any)
	if !ok || body["ok"] != true || body["type"] != "full" {
		t.Fatalf("POST result = %v, want {ok:true,type:full}", res)
	}

	res, err = r.handlers[http.MethodGet+" /backup/status"]()
	if err != nil {
		t.Fatalf("GET handler error: %v", err)
	}
	if res != "hello" {
		t.Fatalf("GET result = %q, want hello", res)
	}
}

func TestServiceNoServer(t *testing.T) {
	m := NewService(nil, fakeInvoker{})
	if err := m.Get("/x", func() (any, error) { return nil, nil }); err != ErrNoServer {
		t.Fatalf("Get with nil router err = %v, want ErrNoServer", err)
	}
}

func TestServiceNoCallbacks(t *testing.T) {
	m := NewService(newFakeRouter(), nil)
	if err := m.Get("/x", func() (any, error) { return nil, nil }); err != ErrNoCallbacks {
		t.Fatalf("Get with nil invoker err = %v, want ErrNoCallbacks", err)
	}
}

func TestServiceDuplicateRoute(t *testing.T) {
	m := NewService(newFakeRouter(), fakeInvoker{})
	fn := func() (any, error) { return nil, nil }
	if err := m.Get("/dup", fn); err != nil {
		t.Fatalf("first Get: %v", err)
	}
	if err := m.Get("/dup", fn); err == nil {
		t.Fatal("duplicate route should error")
	}
}

// compile-time check that scriptengine.Invoker is satisfied by the fake.
var _ scriptengine.Invoker = fakeInvoker{}
