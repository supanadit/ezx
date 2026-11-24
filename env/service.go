// Package env exposes environment-variable lookups to callers that need a
// script-facing view of the process environment.
package env

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	envlib "github.com/supanadit/ezx/pkg/env"
)

// Service performs environment-variable lookups against the current process
// environment.
type Service struct{}

// NewService returns an environment Service.
func NewService() *Service { return &Service{} }

// Get returns the value of an environment variable, or def if unset/empty.
func (s *Service) Get(name string, def ...string) string {
	fallback := ""
	if len(def) > 0 {
		fallback = def[0]
	}
	return envlib.Get(os.Environ(), name, fallback)
}

// Has reports whether an environment variable is set and non-empty.
func (s *Service) Has(name string) bool {
	return envlib.IsSet(os.Environ(), name)
}

// IsTruthy reports whether an environment variable is truthy. When unset or
// empty and a default is given, the default decides. Without a default,
// unset/empty is falsy.
func (s *Service) IsTruthy(name string, def ...string) bool {
	if v, ok := envlib.Lookup(os.Environ(), name); ok && v != "" {
		return envlib.IsTruthyValue(v)
	}
	if len(def) > 0 {
		return envlib.IsTruthyValue(def[0])
	}
	return false
}

// NormalizeBool normalizes a raw value to "true", "false", or "".
func (s *Service) NormalizeBool(value string) string {
	return envlib.NormalizeBool(value)
}

// All returns a snapshot of the current environment as a map.
func (s *Service) All() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// Int reads an environment variable and parses it as an integer, returning def
// when unset/empty. A non-integer value is an error.
func (s *Service) Int(name string, def ...int) (int, error) {
	v, ok := envlib.Lookup(os.Environ(), name)
	if !ok || v == "" {
		if len(def) > 0 {
			return def[0], nil
		}
		return 0, fmt.Errorf("env %q is not set", name)
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("env %q=%q is not an integer", name, v)
	}
	return n, nil
}

// Bool reads an environment variable with truthy semantics as a Go bool.
func (s *Service) Bool(name string, def ...bool) bool {
	if v, ok := envlib.Lookup(os.Environ(), name); ok && v != "" {
		return envlib.IsTruthyValue(v)
	}
	if len(def) > 0 {
		return def[0]
	}
	return false
}

// List reads an environment variable, splits it on sep, trims each element and
// drops empties.
func (s *Service) List(name, sep string, def ...[]string) []string {
	v, ok := envlib.Lookup(os.Environ(), name)
	if !ok || v == "" {
		if len(def) > 0 {
			return def[0]
		}
		return []string{}
	}
	var out []string
	for _, part := range strings.Split(v, sep) {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
