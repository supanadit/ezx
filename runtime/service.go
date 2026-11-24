// Package runtime is the scripting-runtime use case: run a user-supplied script
// against the host modules registered for the scripting engine. Swapping the
// scripting language is a one-line change in the composition root.
package runtime

import (
	"context"

	"github.com/supanadit/ezx/pkg/scriptengine"
)

// Service runs user scripts on the configured engine.
type Service struct {
	engine scriptengine.Engine
}

// NewService returns a Service backed by the given Engine.
func NewService(engine scriptengine.Engine) *Service {
	return &Service{engine: engine}
}

// RunFile loads and executes the script at path.
func (s *Service) RunFile(ctx context.Context, path string) error {
	return s.engine.RunFile(ctx, path)
}

// RunString loads and executes script source from a string.
func (s *Service) RunString(ctx context.Context, source string) error {
	return s.engine.RunString(ctx, source)
}
