package rest

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// EchoRouter adapts *echo.Echo to the framework-free route.Router port.
type EchoRouter struct {
	e *echo.Echo
}

// NewEchoRouter returns an EchoRouter backed by e.
func NewEchoRouter(e *echo.Echo) *EchoRouter {
	if e == nil {
		return nil
	}
	return &EchoRouter{e: e}
}

// HasRoute reports whether method+path is already registered on the Echo router.
func (r *EchoRouter) HasRoute(method, path string) bool {
	for _, rt := range r.e.Routes() {
		if rt.Method == method && rt.Path == path {
			return true
		}
	}
	return false
}

// Add registers handler on the Echo router, JSON-encoding non-nil results and
// returning HTTP 500 with {"error": ...} on failure.
func (r *EchoRouter) Add(method, path string, handler func() (any, error)) {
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
