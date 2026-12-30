// Package route registers user-defined HTTP routes on an injected router port.
// Handlers are opaque script values; invoking them is delegated to the active
// scripting engine through a caller port.
package route

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrNoServer is returned when a route is registered but no HTTP router is
// configured.
var ErrNoServer = errors.New("route: no HTTP router configured")

// ErrNoCallbacks is returned when the active scripting engine cannot call back
// into script functions.
var ErrNoCallbacks = errors.New("route: callback invoker is required")

// Caller invokes a script-provided handler value.
type Caller interface {
	Call(fn any, args ...any) (any, error)
}

// Router binds HTTP method/path pairs to callback functions.
type Router interface {
	HasRoute(method, path string) bool
	Add(method, path string, handler func() (any, error))
}

// Service binds script handlers to routes on the shared router.
type Service struct {
	router Router
	call   Caller
}

// NewService returns a Service bound to router r and caller call. A nil router
// means no HTTP server is configured; a nil caller means the engine cannot call
// back into scripts.
func NewService(r Router, call Caller) *Service {
	return &Service{router: r, call: call}
}

// Get registers a handler for an HTTP GET path.
func (s *Service) Get(path string, handler any) error {
	return s.register(http.MethodGet, path, handler)
}

// Post registers a handler for an HTTP POST path.
func (s *Service) Post(path string, handler any) error {
	return s.register(http.MethodPost, path, handler)
}

// Put registers a handler for an HTTP PUT path.
func (s *Service) Put(path string, handler any) error {
	return s.register(http.MethodPut, path, handler)
}

// Delete registers a handler for an HTTP DELETE path.
func (s *Service) Delete(path string, handler any) error {
	return s.register(http.MethodDelete, path, handler)
}

// register binds the script handler on the router.
func (s *Service) register(method, path string, handler any) error {
	if s.router == nil {
		return ErrNoServer
	}
	if s.call == nil {
		return ErrNoCallbacks
	}
	if s.router.HasRoute(method, path) {
		return fmt.Errorf("route already registered: %s %s", method, path)
	}
	s.router.Add(method, path, func() (any, error) {
		return s.call.Call(handler)
	})
	return nil
}
