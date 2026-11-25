package script

import edit "github.com/supanadit/ezx/pkg/editor"

// EditorOptions is the per-file profile passed to editor.open(path, opts): the
// key/value separator and the comment prefix for section markers.
type EditorOptions = edit.Options

// EditorService is the consumer-owned port for opening editors (R10): the
// delivery layer never imports the concrete editor module.
type EditorService interface {
	Open(path string, opts ...edit.Options) *edit.Editor
}

// EditorModule exposes ezx.editor: open(path) returns a file-editor object
// whose methods edit the target file.
type EditorModule struct{ svc EditorService }

// NewEditorModule returns an EditorModule backed by the given port.
func NewEditorModule(svc EditorService) *EditorModule { return &EditorModule{svc: svc} }

// Open returns a script-visible editor bound to the given path, using default
// per-file options (space separator, "#" comment) unless an options object is
// passed.
//
//	conf := editor.open(path)                       // defaults
//	conf := editor.open(path, { comment: "//" })    // PHP comment style
//	conf := editor.open(path, { separator: " = " }) // postgresql.conf style
func (m *EditorModule) Open(path string, opts ...EditorOptions) *FileEditor {
	return &FileEditor{m.svc.Open(path, opts...)}
}

// FileEditor is the script-visible handle over the shared editor. It adds the
// JS-friendly Read/ReadLines (string, no error); every other verb is promoted
// from pkg/editor.
type FileEditor struct{ *edit.Editor }

// Read returns the entire file content ("" if missing).
func (e *FileEditor) Read() string {
	s, _ := e.Editor.Read()
	return s
}

// ReadLines returns the file as an array of lines.
func (e *FileEditor) ReadLines() []string {
	lines, _ := e.Editor.ReadLines()
	return lines
}
