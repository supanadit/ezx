// Package editor edits line-oriented text files in place: either the whole
// file or a nested scope inside it (a structural block or a comment-delimited
// section). Every verb is idempotent, so re-running a bootstrap converges.
package editor

// File is the low-level file the editor mutates. Implementations wrap a path.
type File interface {
	Path() string
	Read() (string, error)
	ReadLines() ([]string, error)
	WriteLines(lines []string) error
	Replace(content string) error
	Append(content string) error
	Remove(pattern string) error
	Ensure(line string) error
	Upsert(pattern, value string) error
	InsertBefore(pattern, content string) error
	InsertAfter(pattern, content string) error
	ReplaceBlock(startPattern, endPattern, value string) error
	SetBlock(startPattern, endPattern, marker, value string) error
}

// Options is the per-file profile: the key/value separator used by Property and
// Add, and the comment prefix used for section markers.
type Options struct {
	// Separator sits between key and value in property()/add(). Defaults to a
	// single space ("User www-data"). Use " = " for postgresql.conf, ":" for YAML.
	Separator string
	// Comment is the comment prefix for section() markers. Defaults to "#".
	Comment string
}

func (o Options) withDefaults() Options {
	if o.Separator == "" {
		o.Separator = " "
	}
	if o.Comment == "" {
		o.Comment = "#"
	}
	return o
}

// Editor wraps a File with per-file options and the current scope (nil = whole
// file). The low-level methods forward to the File; the fluent verbs (Line,
// Property, Add, Wrap, Section, Fragment, Define, ...) preserve position and are
// idempotent.
type Editor struct {
	file File
	opts Options
	view *view
}

// New returns an Editor over file, applying default options to opts.
func New(file File, opts ...Options) *Editor {
	o := Options{}
	if len(opts) > 0 {
		o = opts[0]
	}
	return &Editor{file: file, opts: o.withDefaults()}
}
