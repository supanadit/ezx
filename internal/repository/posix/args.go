package posix

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/env"
)

// BuildArgs assembles the CLI arguments for a spawned process from the environment:
// the static Arguments (with ${VAR} and ${VAR:-default} interpolation), then the
// declarative ArgOperations. If ArgsFunc is set it overrides ArgOperations and its
// result is appended after Arguments. Runs after file provisioning so arg-building
// callbacks see the full environment.
func BuildArgs(p domain.Process, environ []string) ([]string, error) {
	var args []string
	ec := newEnvContext(environ)
	for _, a := range p.Arguments {
		args = append(args, expandEnvVarsFrom(a, nil, ec.lookup))
	}
	if p.ArgsFunc != nil {
		extra, err := p.ArgsFunc(environ)
		if err != nil {
			return nil, fmt.Errorf("ArgsFunc: %w", err)
		}
		return append(args, extra...), nil
	}
	for _, op := range p.ArgOperations {
		produced, err := executeArgOperation(op, ec)
		if err != nil {
			return nil, err
		}
		args = append(args, produced...)
	}
	return args, nil
}

// argConditionMet reports whether an ArgOperation should produce arguments.
// ConditionFunc overrides When when set; otherwise the When EnvCondition gates.
func argConditionMet(op domain.ArgOperation, ec envContext) bool {
	if op.ConditionFunc != nil {
		return op.ConditionFunc(ec.environ)
	}
	return envConditionMet(op.When, ec.index)
}

// executeArgOperation runs a single ArgOperation, returning zero or more arguments.
func executeArgOperation(op domain.ArgOperation, ec envContext) ([]string, error) {
	if !argConditionMet(op, ec) {
		return nil, nil
	}

	// Pattern-enum: repeat once per env var match, transforming the captured name.
	if op.FromEnvPattern != "" {
		sources, err := resolveEnvSources(ec, "", op.FromEnvPattern, "", false, op.NameTransform, op.NameTransformFunc)
		if err != nil {
			return nil, err
		}
		var args []string
		for _, src := range sources {
			args = append(args, formatArg(op, src)...)
		}
		return args, nil
	}

	// FromEnv: a single env var drives the value (and may gate a bare-flag toggle).
	if op.FromEnv != "" {
		value, ok := ec.index.Lookup(op.FromEnv)
		if op.Format == domain.ArgFormatBareFlag {
			if ok && env.IsTruthyValue(value) {
				return []string{op.Flag}, nil
			}
			return nil, nil
		}
		if !ok || value == "" {
			return nil, nil
		}
		if op.Split != "" {
			var args []string
			for _, part := range strings.Split(value, op.Split) {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				args = append(args, formatArg(op, envSource{value: part, lookup: ec.lookup})...)
			}
			return args, nil
		}
		return formatArg(op, envSource{value: value, lookup: ec.lookup}), nil
	}

	// Literal: no env source. Gating was handled by argConditionMet (When/ConditionFunc).
	return formatArg(op, envSource{lookup: ec.lookup}), nil
}

// formatArg assembles a single argument from an ArgOperation and a resolved source,
// according to the operation's Format.
func formatArg(op domain.ArgOperation, src envSource) []string {
	value := interpolateArgValue(op, src)
	switch op.Format {
	case domain.ArgFormatBareFlag:
		return []string{op.Flag}
	case domain.ArgFormatRaw:
		return []string{value}
	case domain.ArgFormatFlagSpace:
		return []string{op.Flag, value}
	default: // ArgFormatFlagValue
		return []string{op.Flag + "=" + value}
	}
}

// interpolateArgValue resolves an operation's Value template against a source,
// applying ValueTransformFunc to ${value}, then expanding ${VAR} and ${VAR:-default}
// references from the source's environment snapshot. An empty template defaults to "${value}".
func interpolateArgValue(op domain.ArgOperation, src envSource) string {
	tpl := op.Value
	if tpl == "" {
		tpl = "${value}"
	}
	s := interpolationPattern.ReplaceAllStringFunc(tpl, func(m string) string {
		switch m {
		case "${value}":
			v := src.value
			if op.ValueTransformFunc != nil {
				v = op.ValueTransformFunc(v)
			}
			return v
		case "${name}":
			return src.name
		}
		idx, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(m, "${"), "}"))
		if err != nil || idx < 1 || idx > len(src.captures) {
			return m
		}
		return src.captures[idx-1]
	})
	lookup := src.lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	return expandEnvVarsFrom(s, &src, lookup)
}
