package config

import (
	"fmt"
	"strings"

	"github.com/goccy/go-yaml"
)

// MarshalYAML serializes an object tree to a human-readable YAML string. indent
// <= 0 uses two spaces.
func MarshalYAML(obj map[string]any, indent int) (string, error) {
	if indent <= 0 {
		indent = 2
	}
	b, err := yaml.MarshalWithOptions(obj, yaml.Indent(indent), yaml.IndentSequence(true))
	if err != nil {
		return "", fmt.Errorf("yaml build: %w", err)
	}
	return strings.TrimRight(string(b), "\n"), nil
}
