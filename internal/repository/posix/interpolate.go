package posix

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/config"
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
	// lookup resolves ${VAR} references from the run's env snapshot. Nil falls
	// back to the process environment.
	lookup func(string) (string, bool)
}

// envContext is one environment snapshot shared by every operation in a
// provisioning rule or argument build: the ordered entries (for pattern
// enumeration) plus an O(1) lookup index.
type envContext struct {
	environ []string
	index   env.Index
}

func newEnvContext(environ []string) envContext {
	return envContext{environ: environ, index: env.NewIndex(environ)}
}

func (c envContext) lookup(name string) (string, bool) { return c.index.Lookup(name) }

// resolveEnvSources turns an operation's env selectors into concrete value
// sources. literalUseValue controls whether a literal fallback carries literal
// as the source value (file ops) or leaves it empty for the caller's template
// (arg ops, where Value is the template itself).
func resolveEnvSources(ec envContext, fromEnv, fromEnvPattern, literal string, literalUseValue bool,
	nt domain.NameTransform, ntFn func(string) string) ([]envSource, error) {
	switch {
	case fromEnvPattern != "":
		re, err := regexp.Compile(fromEnvPattern)
		if err != nil {
			return nil, fmt.Errorf("invalid FromEnvPattern %q: %w", fromEnvPattern, err)
		}
		matches := env.EnumerateRE(re, ec.environ)
		var sources []envSource
		for _, m := range matches {
			captured := m.Captures[1]
			name := captured
			if ntFn != nil {
				name = ntFn(captured)
			} else {
				name = applyNameTransform(captured, nt)
			}
			sources = append(sources, envSource{
				value:    m.Value,
				captures: m.Captures[1:],
				name:     name,
				lookup:   ec.lookup,
			})
		}
		return sources, nil
	case fromEnv != "":
		value, ok := ec.index.Lookup(fromEnv)
		if !ok {
			return nil, nil
		}
		return []envSource{{value: value, lookup: ec.lookup}}, nil
	default:
		if literalUseValue {
			return []envSource{{value: literal, lookup: ec.lookup}}, nil
		}
		return []envSource{{lookup: ec.lookup}}, nil
	}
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
	if src != nil && src.lookup != nil {
		return expandEnvVarsFrom(s, src, src.lookup)
	}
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
		if config.AutoQuote(value, false) {
			return "'" + value + "'"
		}
		return value
	default:
		return value
	}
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
func envConditionMet(c domain.EnvCondition, ix env.Index) bool {
	if c.Name == "" {
		return true
	}
	if c.Value == "" {
		return ix.IsSet(c.Name)
	}
	return ix.HasValue(c.Name, c.Value)
}
