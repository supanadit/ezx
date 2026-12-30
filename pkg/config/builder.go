// Package config builds declarative configuration text (key-value, INI, table)
// and YAML, with no knowledge of the application.
package config

import (
	"os"
	"regexp"
	"strings"

	"github.com/supanadit/ezx/pkg/env"
)

// Options configures rendering for a Builder.
type Options struct {
	Separator   string // key-value separator (default " = ")
	ValueFormat string // "none", "quote", or "auto"
}

// Builder is a fluent, ordered config builder. Root-level key-value
// lines live in the implicit global scope; Section(name) opens an INI section
// and returns a sub-builder scoped to it. All lines are rendered in insertion
// order, so the builder is ideal for conditional configs.
type Builder struct {
	opts        Options
	current     string        // active section name for root adds ("" = global)
	entries     []configEntry // ordered output lines
	renderTable bool
}

type configEntry struct {
	kind    configKind
	section string     // section this entry belongs to ("" = global)
	key     string     // key-value key
	value   string     // key-value value (already serialized)
	text    string     // comment text or raw line
	rows    [][]string // table rows
	hasSect bool       // whether this entry carries an explicit section tag
}

type configKind int

const (
	kindComment configKind = iota
	kindBlank
	kindKeyval
	kindSectionHeader
	kindTable
)

// Section is a builder scoped to an INI section. Its Set/SetIf/SetFlag
// methods append to the parent builder under the section name.
type Section struct {
	parent  *Builder
	section string
}

// NewBuilder returns a builder with default options.
func NewBuilder() *Builder {
	return &Builder{opts: Options{Separator: " = ", ValueFormat: "none"}}
}

// WithSeparator sets the key-value separator.
func (b *Builder) WithSeparator(sep string) *Builder {
	if sep != "" {
		b.opts.Separator = sep
	}
	return b
}

// WithValueFormat sets the value format ("none", "quote", "auto").
func (b *Builder) WithValueFormat(vf string) *Builder {
	b.opts.ValueFormat = vf
	return b
}

// WithOptions merges options onto the builder.
func (b *Builder) WithOptions(o Options) *Builder {
	if o.Separator != "" {
		b.opts.Separator = o.Separator
	}
	if o.ValueFormat != "" {
		b.opts.ValueFormat = o.ValueFormat
	}
	return b
}

// Comment adds a "# text" comment line.
func (b *Builder) Comment(text string) *Builder {
	b.entries = append(b.entries, configEntry{kind: kindComment, section: b.current, text: text})
	return b
}

// Blank adds an empty separator line.
func (b *Builder) Blank() *Builder {
	b.entries = append(b.entries, configEntry{kind: kindBlank, section: b.current})
	return b
}

// Set adds a key=value line. An array value emits one line per element
// (repeating keys). Returns the builder for chaining.
func (b *Builder) Set(key string, value any) *Builder {
	for _, v := range splitRepeat(value) {
		b.entries = append(b.entries, configEntry{
			kind: kindKeyval, section: b.current, key: key,
			value: b.format(key, v),
		})
	}
	return b
}

// SetIf adds a key=value line only when value is non-empty.
func (b *Builder) SetIf(key string, value string) *Builder {
	if value != "" {
		b.Set(key, value)
	}
	return b
}

// SetFlag adds "key=y" when truthy is true, otherwise skips.
func (b *Builder) SetFlag(key string, truthy bool) *Builder {
	if truthy {
		b.entries = append(b.entries, configEntry{
			kind: kindKeyval, section: b.current, key: key, value: "y",
		})
	}
	return b
}

// SetFromEnv adds "key=<env value>" only when the env value is non-empty.
func (b *Builder) SetFromEnv(envName, key string) *Builder {
	return b.SetIf(key, EnvGet(envName))
}

// Section opens an INI [name] section and returns a sub-builder scoped to it.
func (b *Builder) Section(name string) *Section {
	b.entries = append(b.entries, configEntry{kind: kindSectionHeader, section: name, text: name})
	return &Section{parent: b, section: name}
}

// Rows sets table rows (2D matrix). Overrides any key-value/INI content.
func (b *Builder) Rows(rows [][]string) *Builder {
	b.renderTable = true
	b.entries = append(b.entries, configEntry{kind: kindTable, rows: rows})
	return b
}

// Build serializes the collected lines to a config string.
func (b *Builder) Build() string {
	if b.renderTable {
		var sb strings.Builder
		for _, e := range b.entries {
			switch e.kind {
			case kindComment:
				sb.WriteString("# " + e.text + "\n")
			case kindBlank:
				sb.WriteString("\n")
			}
		}
		sb.WriteString(renderTable(b.entries))
		return sb.String()
	}
	var sb strings.Builder
	for _, e := range b.entries {
		switch e.kind {
		case kindComment:
			sb.WriteString("# " + e.text + "\n")
		case kindBlank:
			sb.WriteString("\n")
		case kindSectionHeader:
			sb.WriteString("[" + e.text + "]\n")
		case kindKeyval:
			sb.WriteString(e.key + b.opts.Separator + e.value + "\n")
		}
	}
	return sb.String()
}

// Section methods.

// Set adds a key=value line in the section.
func (s *Section) Set(key string, value any) *Section {
	s.parent.entries = append(s.parent.entries, configEntry{
		kind: kindKeyval, section: s.section, key: key,
		value: s.parent.format(key, scalar(value)),
	})
	return s
}

// SetIf adds a key=value line in the section only when value is non-empty.
func (s *Section) SetIf(key string, value string) *Section {
	if value != "" {
		s.Set(key, value)
	}
	return s
}

// SetFlag adds "key=y" in the section when truthy is true.
func (s *Section) SetFlag(key string, truthy bool) *Section {
	if truthy {
		s.parent.entries = append(s.parent.entries, configEntry{
			kind: kindKeyval, section: s.section, key: key, value: "y",
		})
	}
	return s
}

// SetFromEnv adds "key=<env value>" in the section only when set.
func (s *Section) SetFromEnv(envName, key string) *Section {
	return s.SetIf(key, EnvGet(envName))
}

// format serializes a key and scalar value, applying the value format.
func (b *Builder) format(key, value string) string {
	switch b.opts.ValueFormat {
	case "quote":
		return "'" + value + "'"
	case "auto":
		if AutoQuote(value, true) {
			return "'" + value + "'"
		}
		return value
	default:
		return value
	}
}

// autoFormatUnquotedPattern is the config-builder "auto" grammar: integers and
// decimals with optional size/time units, and boolean words, stay bare.
var autoFormatUnquotedPattern = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)?(?:kB|MB|GB|TB|ms|s|min|h|d)?|on|off|true|false)$`)

// autoFormatUnquotedStrictPattern is the file-provisioning "auto" grammar: it
// keeps decimal numbers quoted.
var autoFormatUnquotedStrictPattern = regexp.MustCompile(`^(?:[0-9]+|[0-9]+(?:kB|MB|GB|TB|ms|s|min|h|d)|on|off|true|false)$`)

// AutoQuote reports whether value must be single-quoted under the "auto" value
// format. allowDecimals selects the config-builder rule; file provisioning
// passes false to keep its historical strict rule.
func AutoQuote(value string, allowDecimals bool) bool {
	v := strings.TrimSpace(value)
	if allowDecimals {
		return !autoFormatUnquotedPattern.MatchString(v)
	}
	return !autoFormatUnquotedStrictPattern.MatchString(v)
}

// renderTable writes 2D rows as space-separated columns, aligned for legibility.
func renderTable(entries []configEntry) string {
	var rows [][]string
	for _, e := range entries {
		if e.kind == kindTable {
			rows = append(rows, e.rows...)
		}
	}
	if len(rows) == 0 {
		return ""
	}
	cols := 0
	for _, r := range rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	widths := make([]int, cols)
	for _, r := range rows {
		for i, cell := range r {
			if len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}
	var sb strings.Builder
	for _, r := range rows {
		parts := make([]string, len(r))
		for i, cell := range r {
			if i == len(r)-1 {
				parts[i] = cell
			} else {
				parts[i] = padRight(cell, widths[i])
			}
		}
		sb.WriteString(strings.Join(parts, "  ") + "\n")
	}
	return sb.String()
}

func padRight(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

// EnvGet reads an environment variable, returning "" when unset/empty.
func EnvGet(name string) string {
	return env.Get(os.Environ(), name, "")
}
