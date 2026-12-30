package posix

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/env"
)

// envSource represents a resolved value source for an operation execution.
type envSource struct {
	// value is the interpolated content (env var value or literal).
	value string
	// captures holds regex capture groups from FromEnvPattern (index 1..n).
	captures []string
	// name is the (transformed) capture group 1, used for ${name}.
	name string
}

var (
	// envVarPattern matches ${VAR} references for environment lookup.
	envVarPattern = regexp.MustCompile(`\$\{([^}]+)\}`)
	// interpolationPattern matches ${value}, ${name}, and ${N} capture references.
	interpolationPattern = regexp.MustCompile(`\$\{(value|name|[0-9]+)\}`)
)

// expandEnvVars substitutes ${VAR} and ${VAR:-default} references with environment
// values from the process environment. ${VAR} expands to the value or "" if unset;
// ${VAR:-default} expands to default when the variable is unset or empty, mirroring
// POSIX shell semantics. When src is non-nil, the special references ${value}, ${name},
// and ${N} resolve against the source instead (also supporting the :-default form).
func expandEnvVars(s string, src *envSource) string {
	return expandEnvVarsFrom(s, src, os.LookupEnv)
}

// expandEnvVarsFrom is expandEnvVars with an injectable lookup function, so the same
// interpolation can resolve against an environ slice instead of the process env.
func expandEnvVarsFrom(s string, src *envSource, lookup func(string) (string, bool)) string {
	return envVarPattern.ReplaceAllStringFunc(s, func(m string) string {
		name := strings.TrimSuffix(strings.TrimPrefix(m, "${"), "}")
		def, hasDef := "", false
		if before, after, ok := strings.Cut(name, ":-"); ok {
			name, def, hasDef = before, after, true
		}
		if src != nil {
			switch name {
			case "value":
				if hasDef && src.value == "" {
					return def
				}
				return src.value
			case "name":
				if hasDef && src.name == "" {
					return def
				}
				return src.name
			}
			if idx, err := strconv.Atoi(name); err == nil && idx >= 1 && idx <= len(src.captures) {
				if hasDef && src.captures[idx-1] == "" {
					return def
				}
				return src.captures[idx-1]
			}
		}
		if v, ok := lookup(name); ok && v != "" {
			return v
		}
		if hasDef {
			return def
		}
		return ""
	})
}

// interpolate expands ${value}, ${name}, ${N} using the source, then ${VAR} from env.
// Used for regex patterns (Pattern, BlockEnd, Marker) where no value formatting applies.
func interpolate(s string, src envSource) string {
	return interpolateFormatted(s, src, domain.ValueFormatRaw, nil)
}

// interpolateFormatted expands placeholders, applying ValueTransformFunc to the value
// and ValueFormat to the ${value} substitution. Used for content templates.
func interpolateFormatted(s string, src envSource, format domain.ValueFormat, transform func(string) string) string {
	s = interpolationPattern.ReplaceAllStringFunc(s, func(m string) string {
		switch m {
		case "${value}":
			v := src.value
			if transform != nil {
				v = transform(v)
			}
			return formatValue(v, format)
		case "${name}":
			return src.name
		}
		idx, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(m, "${"), "}"))
		if err != nil || idx < 1 || idx > len(src.captures) {
			return m
		}
		return src.captures[idx-1]
	})
	return expandEnvVars(s, &src)
}

// resolveContent returns the effective output content for a content-producing operation:
// the LineFunc output when set, otherwise the Value template interpolated with the
// operation's ValueTransformFunc and ValueFormat applied to the value portion.
func resolveContent(op domain.FileOperation, src envSource) string {
	if op.LineFunc != nil {
		value := src.value
		if op.ValueTransformFunc != nil {
			value = op.ValueTransformFunc(value)
		}
		return op.LineFunc(src.name, value)
	}
	return interpolateFormatted(op.Value, src, op.ValueFormat, op.ValueTransformFunc)
}

// formatValue applies ValueFormat to a value.
func formatValue(value string, format domain.ValueFormat) string {
	switch format {
	case domain.ValueFormatQuote:
		return "'" + value + "'"
	case domain.ValueFormatAuto:
		if autoFormatUnquoted(value) {
			return value
		}
		return "'" + value + "'"
	default:
		return value
	}
}

// autoFormatUnquoted reports whether a value should stay unquoted under ValueFormatAuto.
var autoFormatUnquotedPattern = regexp.MustCompile(`^(?:[0-9]+|[0-9]+(?:kB|MB|GB|TB|ms|s|min|h|d)|on|off|true|false)$`)

func autoFormatUnquoted(value string) bool {
	return autoFormatUnquotedPattern.MatchString(strings.TrimSpace(value))
}

// applyNameTransform applies the name transform to a captured name.
func applyNameTransform(name string, t domain.NameTransform) string {
	switch t {
	case domain.NameTransformLower:
		return strings.ToLower(name)
	case domain.NameTransformUpper:
		return strings.ToUpper(name)
	case domain.NameTransformSnakeToDot:
		return strings.ReplaceAll(strings.ToLower(name), "_", ".")
	case domain.NameTransformSnakeToCamel:
		return snakeToCamel(name)
	case domain.NameTransformSnakeToKebab:
		return strings.ReplaceAll(strings.ToLower(name), "_", "-")
	default:
		return name
	}
}

// snakeToCamel converts UPPER_SNAKE (or lower_snake) to camelCase:
// SHARED_BUFFERS → sharedBuffers, already_camel → alreadyCamel.
func snakeToCamel(name string) string {
	lower := strings.ToLower(name)
	parts := strings.Split(lower, "_")
	for i := 1; i < len(parts); i++ {
		if len(parts[i]) > 0 {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

// envConditionMet reports whether an env condition is satisfied.
func envConditionMet(c domain.EnvCondition, environ []string) bool {
	if c.Name == "" {
		return true
	}
	if c.Value == "" {
		return env.IsSet(environ, c.Name)
	}
	return env.HasValue(environ, c.Name, c.Value)
}
