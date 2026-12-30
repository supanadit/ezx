package rest

import (
	"net/http"
	"sync"

	"github.com/labstack/echo/v4"
)

// EchoRouter adapts *echo.Echo to the framework-free route.Router port. It
// keeps an index of registered method+path pairs so duplicate detection is O(1)
// instead of scanning echo's route table per registration.
type EchoRouter struct {
	e     *echo.Echo
	mu    sync.Mutex
	known map[string]struct{}
}

// NewEchoRouter returns an EchoRouter backed by e, seeded with any routes
// already registered on it.
func NewEchoRouter(e *echo.Echo) *EchoRouter {
	if e == nil {
		return nil
	}
	known := make(map[string]struct{})
	for _, rt := range e.Routes() {
		known[routeKey(rt.Method, rt.Path)] = struct{}{}
	}
	return &EchoRouter{e: e, known: known}
}

func routeKey(method, path string) string { return method + " " + path }

// HasRoute reports whether method+path is already registered on the Echo router.
func (r *EchoRouter) HasRoute(method, path string) bool {
	r.mu.Lock()
	_, ok := r.known[routeKey(method, path)]
	r.mu.Unlock()
	return ok
}

// Add registers handler on the Echo router, JSON-encoding non-nil results and
// returning HTTP 500 with {"error": ...} on failure.
func (r *EchoRouter) Add(method, path string, handler func() (any, error)) {
	r.mu.Lock()
	r.known[routeKey(method, path)] = struct{}{}
	r.mu.Unlock()
	r.e.Add(method, path, func(c echo.Context) error {
		res, err := handler()
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		if res != nil {
			return c.JSON(http.StatusOK, res)
		}
		return c.NoContent(http.StatusOK)
	})
}
