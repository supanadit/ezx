// Package route registers user-defined HTTP routes on the application's shared
// router. Handlers are opaque script values; invoking them is delegated to the
// active scripting engine through a caller port.
package route

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"
)

// ErrNoServer is returned when a route is registered but no HTTP server is
// configured.
var ErrNoServer = errors.New("ezx.api requires EZX_HEALTH_ADDR to be set")

// ErrNoCallbacks is returned when the active scripting engine cannot call back
// into script functions.
var ErrNoCallbacks = errors.New("ezx.api requires a scripting engine with callback support")

// Caller invokes a script-provided handler value.
type Caller interface {
	Call(fn any, args ...any) (any, error)
}

// Service binds script handlers to routes on the shared router.
type Service struct {
	e    *echo.Echo
	call Caller
}

// NewService returns a Service bound to router e and caller call. A nil router
// means no HTTP server is configured; a nil caller means the engine cannot call
// back into scripts.
func NewService(e *echo.Echo, call Caller) *Service {
	return &Service{e: e, call: call}
}

// Get registers a handler for an HTTP GET path.
func (s *Service) Get(path string, handler any) error { return s.register(http.MethodGet, path, handler) }

// Post registers a handler for an HTTP POST path.
func (s *Service) Post(path string, handler any) error { return s.register(http.MethodPost, path, handler) }

// Put registers a handler for an HTTP PUT path.
func (s *Service) Put(path string, handler any) error { return s.register(http.MethodPut, path, handler) }

// Delete registers a handler for an HTTP DELETE path.
func (s *Service) Delete(path string, handler any) error {
	return s.register(http.MethodDelete, path, handler)
}

// register binds the script handler as an echo handler on the shared router.
func (s *Service) register(method, path string, handler any) error {
	if s.e == nil {
		return ErrNoServer
	}
	if s.call == nil {
		return ErrNoCallbacks
	}
	for _, r := range s.e.Routes() {
		if r.Method == method && r.Path == path {
			return fmt.Errorf("route already registered: %s %s", method, path)
		}
	}
	s.e.Add(method, path, func(c echo.Context) error {
		res, err := s.call.Call(handler)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		if res != nil {
			return c.JSON(http.StatusOK, res)
		}
		return c.NoContent(http.StatusOK)
	})
	return nil
}
