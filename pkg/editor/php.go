package editor

import (
	"regexp"
	"strings"
)

// Define sets a PHP "define('NAME', value);" statement, in place. The value is
// typed like the original container: booleans and integers are written unquoted,
// array(...) / [...] literals are written verbatim, and everything else is
// single-quoted with the value escaped.
//
// It is a convenience over Line for the common PHP constant idiom, so scripts
// never build "define('...', '...');" strings by hand.
func (e *Editor) Define(name, value string) error {
	stmt := phpDefine(name, value)
	pattern := `^\s*define\s*\(\s*['"]` + regexp.QuoteMeta(name) + `['"]`
	return e.Line(pattern, stmt)
}

// phpDefine renders a single-line PHP define statement with type-aware quoting.
func phpDefine(name, value string) string {
	trimmed := strings.TrimSpace(value)
	if isPHPArrayLiteral(trimmed) || isPHPBoolOrInt(trimmed) {
		return "define('" + name + "', " + trimmed + ");"
	}
	return "define('" + name + "', '" + strings.ReplaceAll(value, "'", "\\'") + "');"
}

func isPHPArrayLiteral(v string) bool {
	return strings.HasPrefix(v, "[") || strings.HasPrefix(v, "array(")
}

func isPHPBoolOrInt(v string) bool {
	if v == "true" || v == "false" {
		return true
	}
	if v == "" {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
