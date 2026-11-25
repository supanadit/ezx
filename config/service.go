// Package config builds declarative configuration text (key-value, INI, table)
// and YAML for scripts and other callers.
package config

import pkgconfig "github.com/supanadit/ezx/pkg/config"

// Service owns the config-building use case.
type Service struct{}

// NewService returns a Service.
func NewService() *Service { return &Service{} }

// Build serializes a declarative config spec to a string. The format is
// auto-detected: Rows -> table, Sections -> ini, Properties -> key-value.
func (s *Service) Build(spec map[string]any) (string, error) {
	return pkgconfig.Build(spec)
}

// Builder returns a mutable, fluent config builder with the given options.
func (s *Service) Builder(o pkgconfig.Options) *pkgconfig.Builder {
	return pkgconfig.NewBuilder().WithOptions(o)
}

// Yaml serializes an object tree to YAML; indent <= 0 means two spaces.
func (s *Service) Yaml(obj map[string]any, indent int) (string, error) {
	return pkgconfig.MarshalYAML(obj, indent)
}
