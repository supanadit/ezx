package config

import (
	"fmt"
	"sort"
)

// Build serializes a declarative config spec to a string. The format is
// auto-detected from the spec: Rows -> table, Sections -> ini, Properties ->
// key-value. A header Comment is emitted first. Order of map-backed Properties
// and Sections is sorted for determinism; pass them as an array of [key, value]
// pairs to preserve insertion order. A property whose value is an array emits
// one line per element (for repeating keys like sshd's ListenAddress).
func Build(spec map[string]any) (string, error) {
	sep := asString(spec["separator"])
	if sep == "" {
		sep = " = "
	}
	vf := asString(spec["valueFormat"])

	b := NewBuilder().WithSeparator(sep).WithValueFormat(vf)

	for _, c := range commentLines(spec["comment"]) {
		b.Comment(c)
	}

	// Table format: a 2D matrix of rows, columns joined by spaces.
	if rows, ok := tableRows(spec["rows"]); ok {
		b.Rows(rows)
		return b.Build(), nil
	}

	// INI format: named sections, each a set of key-value pairs.
	if sections, ok := orderedSections(spec["sections"]); ok {
		for _, sec := range sections {
			s := b.Section(sec.name)
			for _, kv := range sec.pairs {
				for _, line := range splitRepeat(kv.value) {
					s.Set(kv.name, line)
				}
			}
		}
		return b.Build(), nil
	}

	// Key-value format.
	if props, ok := orderedPairs(spec["properties"]); ok {
		for _, kv := range props {
			for _, line := range splitRepeat(kv.value) {
				b.Set(kv.name, line)
			}
		}
	}
	return b.Build(), nil
}

// splitRepeat normalizes a value; array values expand to multiple lines.
func splitRepeat(value any) []string {
	switch v := value.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			out = append(out, scalar(e))
		}
		return out
	default:
		return []string{scalar(value)}
	}
}

// scalar converts a script-provided scalar value to a string.
func scalar(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case int:
		return fmt.Sprintf("%d", t)
	case int64:
		return fmt.Sprintf("%d", t)
	case float64:
		return fmt.Sprintf("%v", t)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// commentLines flattens a comment spec (string or []string) into lines.
func commentLines(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		return []string{t}
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			out = append(out, scalar(e))
		}
		return out
	default:
		return []string{scalar(v)}
	}
}

// tableRows extracts the rows 2D matrix from a spec.
func tableRows(v any) ([][]string, bool) {
	rows, ok := v.([][]string)
	if ok && len(rows) > 0 {
		return rows, true
	}
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil, false
	}
	out := make([][]string, 0, len(arr))
	for _, r := range arr {
		if ra, ok := r.([]any); ok {
			row := make([]string, len(ra))
			for i, c := range ra {
				row[i] = scalar(c)
			}
			out = append(out, row)
		} else if rs, ok := r.([]string); ok {
			out = append(out, rs)
		}
	}
	return out, len(out) > 0
}

type pair struct {
	name  string
	value any
}

// orderedPairs flattens a properties spec. A Go map yields sorted pairs; an
// array of [key, value] pairs preserves insertion order.
func orderedPairs(v any) ([]pair, bool) {
	if m, ok := v.(map[string]any); ok {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]pair, 0, len(keys))
		for _, k := range keys {
			out = append(out, pair{name: k, value: m[k]})
		}
		return out, true
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]pair, 0, len(arr))
	for _, e := range arr {
		if p, ok := e.([]any); ok && len(p) >= 2 {
			out = append(out, pair{name: scalar(p[0]), value: p[1]})
		} else if p, ok := e.([]string); ok && len(p) >= 2 {
			out = append(out, pair{name: p[0], value: p[1]})
		}
	}
	return out, true
}

type sectionSpec struct {
	name  string
	pairs []pair
}

// orderedSections flattens a sections spec. A map of name->props yields sorted
// sections; an array of [name, props] pairs preserves order.
func orderedSections(v any) ([]sectionSpec, bool) {
	if m, ok := v.(map[string]any); ok {
		names := make([]string, 0, len(m))
		for n := range m {
			names = append(names, n)
		}
		sort.Strings(names)
		out := make([]sectionSpec, 0, len(names))
		for _, n := range names {
			pairs, _ := orderedPairs(m[n])
			out = append(out, sectionSpec{name: n, pairs: pairs})
		}
		return out, true
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]sectionSpec, 0, len(arr))
	for _, e := range arr {
		if p, ok := e.([]any); ok && len(p) == 2 {
			pairs, _ := orderedPairs(p[1])
			out = append(out, sectionSpec{name: scalar(p[0]), pairs: pairs})
		}
	}
	return out, len(out) > 0
}
