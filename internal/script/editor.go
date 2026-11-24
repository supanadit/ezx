package script

type FileEditorPort interface {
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

// EditorOpener is the local driven-side Port for the editor module (R10): the
// delivery layer declares what it needs and never imports the concrete editor
// adapter.
type EditorOpener interface {
	OpenFileEditor(path string) interface {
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
}

// EditorModule exposes ezx.editor: open(path) returns a file-editor object
// whose methods edit the target file. It wraps FileEditor.
type EditorModule struct {
	opener EditorOpener
}

// NewEditorModule returns an EditorModule backed by the given opener.
func NewEditorModule(opener EditorOpener) *EditorModule {
	return &EditorModule{opener: opener}
}

// Open returns a script-visible editor bound to the given path, using default
// per-file options (space separator, "#" comment) unless an options object is
// passed. The returned Editor exposes read/write/upsert/insert/block methods
// plus the fluent verbs (property/add/wrap/section/raw/fragment/define).
//
//	conf := editor.open(path)                       // defaults
//	conf := editor.open(path, { comment: "//" })    // PHP comment style
//	conf := editor.open(path, { separator: " = " }) // postgresql.conf style
func (m *EditorModule) Open(path string, opts ...EditorOptions) *FileEditor {
	o := EditorOptions{}.withDefaults()
	if len(opts) > 0 {
		o = opts[0].withDefaults()
	}
	return &FileEditor{inner: m.opener.OpenFileEditor(path), opts: o}
}

// FileEditor wraps FileEditor so its methods are reflected onto the
// script-visible object with friendly names. It also carries the per-file
// options and the current scope view used by the fluent verbs (see
// editor_scope.go).
type FileEditor struct {
	inner FileEditorPort
	// opts is the per-file profile (separator/comment) resolved at open time.
	opts EditorOptions
	// view is the current scope (nil = whole file).
	view *scopedView
}

// Path returns the target file path.
func (e *FileEditor) Path() string { return e.inner.Path() }

// Read returns the entire file content ("" if missing).
func (e *FileEditor) Read() string {
	s, _ := e.inner.Read()
	return s
}

// ReadLines returns the file as an array of lines.
func (e *FileEditor) ReadLines() []string {
	lines, _ := e.inner.ReadLines()
	return lines
}

// WriteLines replaces the file content with the given lines.
func (e *FileEditor) WriteLines(lines []string) error { return e.inner.WriteLines(lines) }

// Replace overwrites the entire file content.
func (e *FileEditor) Replace(content string) error { return e.inner.Replace(content) }

// Append adds content at the end of the file.
func (e *FileEditor) Append(content string) error { return e.inner.Append(content) }

// Remove removes all lines matching the regex pattern.
func (e *FileEditor) Remove(pattern string) error { return e.inner.Remove(pattern) }

// Ensure ensures a line exists; appends if not found.
func (e *FileEditor) Ensure(line string) error { return e.inner.Ensure(line) }

// Upsert removes lines matching pattern, then appends value.
func (e *FileEditor) Upsert(pattern, value string) error { return e.inner.Upsert(pattern, value) }

// InsertBefore inserts content before the first line matching pattern.
func (e *FileEditor) InsertBefore(pattern, content string) error {
	return e.inner.InsertBefore(pattern, content)
}

// InsertAfter inserts content after the first line matching pattern.
func (e *FileEditor) InsertAfter(pattern, content string) error {
	return e.inner.InsertAfter(pattern, content)
}

// ReplaceBlock replaces the block from startPattern to endPattern with value.
func (e *FileEditor) ReplaceBlock(startPattern, endPattern, value string) error {
	return e.inner.ReplaceBlock(startPattern, endPattern, value)
}

// SetBlock removes the block (start→end) if present, then inserts value before
// marker (or appends if marker not found).
func (e *FileEditor) SetBlock(startPattern, endPattern, marker, value string) error {
	return e.inner.SetBlock(startPattern, endPattern, marker, value)
}
