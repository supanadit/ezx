// Package editor edits line-oriented config and source files in place. Its
// fluent verbs (property, add, wrap, section, fragment, define) preserve
// position and converge on re-run, so bootstrap scripts never hand-assemble
// text.
package editor

import edit "github.com/supanadit/ezx/pkg/editor"

// Opener supplies a writable file handle for a path (the local OS adapter).
type Opener interface {
	OpenFileEditor(path string) edit.File
}

// Service opens files for editing.
type Service struct{ opener Opener }

// NewService returns a Service backed by the given opener.
func NewService(opener Opener) *Service { return &Service{opener: opener} }

// Open returns an editor bound to path, applying per-file options.
func (s *Service) Open(path string, opts ...edit.Options) *edit.Editor {
	o := edit.Options{}
	if len(opts) > 0 {
		o = opts[0]
	}
	return edit.New(s.opener.OpenFileEditor(path), o)
}
