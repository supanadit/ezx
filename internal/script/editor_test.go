package script

import (
	"os"
	"path/filepath"
	"testing"

	edit "github.com/supanadit/ezx/pkg/editor"
)

// testEditorService is a fake EditorService over a real file. The low-level
// File methods are the posix adapter's concern and are tested there; this file
// locks the channel wrapper's forwarding.
type testEditorService struct{}

func (testEditorService) Open(path string, opts ...edit.Options) *edit.Editor {
	return edit.New(scriptTestFile{path: path}, opts...)
}

type scriptTestFile struct{ path string }

func (f scriptTestFile) Path() string { return f.path }

func (f scriptTestFile) Read() (string, error) {
	b, err := os.ReadFile(f.path)
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(b), err
}

func (f scriptTestFile) ReadLines() ([]string, error)                  { return nil, nil }
func (f scriptTestFile) WriteLines([]string) error                     { return nil }
func (f scriptTestFile) Replace(string) error                          { return nil }
func (f scriptTestFile) Append(string) error                           { return nil }
func (f scriptTestFile) Remove(string) error                           { return nil }
func (f scriptTestFile) Ensure(string) error                           { return nil }
func (f scriptTestFile) Upsert(string, string) error                   { return nil }
func (f scriptTestFile) InsertBefore(string, string) error             { return nil }
func (f scriptTestFile) InsertAfter(string, string) error              { return nil }
func (f scriptTestFile) ReplaceBlock(string, string, string) error     { return nil }
func (f scriptTestFile) SetBlock(string, string, string, string) error { return nil }

// TestEditorModuleOpenForwards verifies the script-facing editor wrapper
// exposes the file path and content to scripts (the ezx.editor module).
func TestEditorModuleOpenForwards(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "conf")
	if err := os.WriteFile(target, []byte("a=1\nb=2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ed := NewEditorModule(testEditorService{}).Open(target)
	if ed.Path() != target {
		t.Fatalf("Path() = %q, want %q", ed.Path(), target)
	}
	if got := ed.Read(); got != "a=1\nb=2\n" {
		t.Fatalf("Read() = %q, want %q", got, "a=1\nb=2\n")
	}
}
