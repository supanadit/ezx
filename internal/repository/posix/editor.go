package posix

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/supanadit/ezx/domain"
	edit "github.com/supanadit/ezx/pkg/editor"
)

// Filesystem applies file reads/writes and block edits on the local filesystem.
type Filesystem struct{}

// ensureParentDir creates the parent directory of path if it does not exist.
func ensureParentDir(path string) error {
	dir := filepath.Dir(path)
	if dir == "" || dir == "." {
		return nil
	}
	return os.MkdirAll(dir, 0o755)
}

// readLines reads a file into lines (stripping trailing newline). Missing file returns nil.
func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	content := string(data)
	if content == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimRight(content, "\n"), "\n"), nil
}

// writeLines writes lines to a file joined with newlines.
func writeLines(path string, lines []string) error {
	data := []byte(strings.Join(lines, "\n"))
	if len(data) > 0 {
		data = append(data, '\n')
	}
	return os.WriteFile(path, data, 0o644)
}

// readContent reads the entire file content; missing file returns empty string.
func readContent(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}

// opReplaceBlock replaces the block from Pattern (start) to BlockEnd with Value.
// BlockEnd empty means single-line (start line replaced by Value).
func opReplaceBlock(doc *fileDoc, op domain.FileOperation, src envSource) error {
	content, err := doc.contentString()
	if err != nil {
		return err
	}
	startPattern := interpolate(op.Pattern, src)
	startRe, err := regexp.Compile(startPattern)
	if err != nil {
		return fmt.Errorf("invalid Pattern %q: %w", startPattern, err)
	}
	value := resolveContent(op, src)

	loc := startRe.FindStringIndex(content)
	if loc == nil {
		return nil
	}

	var endIdx int
	if op.BlockEnd == "" {
		endIdx = loc[1]
	} else {
		endPattern := interpolate(op.BlockEnd, src)
		endRe, err := regexp.Compile(endPattern)
		if err != nil {
			return fmt.Errorf("invalid BlockEnd %q: %w", endPattern, err)
		}
		endLoc := endRe.FindStringIndex(content[loc[1]:])
		if endLoc == nil {
			return fmt.Errorf("block start %q found but BlockEnd %q not found", startPattern, endPattern)
		}
		endIdx = loc[1] + endLoc[1]
	}
	endIdx = consumeTrailingNewline(content, endIdx)

	var out strings.Builder
	out.WriteString(content[:loc[0]])
	out.WriteString(value)
	out.WriteString(content[endIdx:])
	doc.setContent(out.String())
	return nil
}

// consumeTrailingNewline advances idx past a single trailing newline (CRLF-aware).
func consumeTrailingNewline(content string, idx int) int {
	if idx < len(content) && content[idx] == '\r' && idx+1 < len(content) && content[idx+1] == '\n' {
		return idx + 2
	}
	if idx < len(content) && content[idx] == '\n' {
		return idx + 1
	}
	return idx
}

// opSetBlock removes the block from Pattern to BlockEnd if it exists, then inserts Value
// before Marker (or appends if Marker not found). Idempotent.
func opSetBlock(doc *fileDoc, op domain.FileOperation, src envSource) error {
	content, err := doc.contentString()
	if err != nil {
		return err
	}
	startPattern := interpolate(op.Pattern, src)
	startRe, err := regexp.Compile(startPattern)
	if err != nil {
		return fmt.Errorf("invalid Pattern %q: %w", startPattern, err)
	}
	value := resolveContent(op, src)
	if value == "" {
		return nil
	}

	// Remove existing block if present.
	loc := startRe.FindStringIndex(content)
	if loc != nil {
		var endIdx int
		if op.BlockEnd == "" {
			endIdx = loc[1]
		} else {
			endPattern := interpolate(op.BlockEnd, src)
			endRe, err := regexp.Compile(endPattern)
			if err != nil {
				return fmt.Errorf("invalid BlockEnd %q: %w", endPattern, err)
			}
			endLoc := endRe.FindStringIndex(content[loc[1]:])
			if endLoc == nil {
				return fmt.Errorf("block start %q found but BlockEnd %q not found", startPattern, endPattern)
			}
			endIdx = loc[1] + endLoc[1]
		}
		endIdx = consumeTrailingNewline(content, endIdx)
		content = content[:loc[0]] + content[endIdx:]
	}

	// Insert before Marker or append.
	if op.Marker == "" {
		return doc.append(value)
	}
	markerPattern := interpolate(op.Marker, src)
	markerRe, err := regexp.Compile(markerPattern)
	if err != nil {
		return fmt.Errorf("invalid Marker %q: %w", markerPattern, err)
	}
	if mLoc := markerRe.FindStringIndex(content); mLoc != nil {
		var out strings.Builder
		out.WriteString(content[:mLoc[0]])
		out.WriteString(value)
		if !strings.HasSuffix(value, "\n") {
			out.WriteString("\n")
		}
		out.WriteString(content[mLoc[0]:])
		doc.setContent(out.String())
		return nil
	}
	return doc.append(value)
}

// fileEditor implements the callback editor port by delegating to the same operations
// used by the declarative Operations path. It wraps a target file path.
type fileEditor struct {
	target string
}

// OpenFileEditor returns a FileEditor bound to the given target path. It lets
// host modules (e.g. the ezx.editor script module) expose the file-editing
// surface to scripts.
func OpenFileEditor(target string) edit.File { return newFileEditor(target) }

// newFileEditor returns a FileEditor bound to the given target path.
func newFileEditor(target string) edit.File { return &fileEditor{target: target} }

func (e *fileEditor) Path() string {
	return e.target
}

func (e *fileEditor) Read() (string, error) {
	return readContent(e.target)
}

func (e *fileEditor) ReadLines() ([]string, error) {
	return readLines(e.target)
}

func (e *fileEditor) WriteLines(lines []string) error {
	return writeLines(e.target, lines)
}

func (e *fileEditor) Replace(content string) error {
	if err := ensureParentDir(e.target); err != nil {
		return err
	}
	return os.WriteFile(e.target, []byte(content), 0o644)
}

func (e *fileEditor) Append(content string) error {
	doc := &fileDoc{path: e.target}
	if err := doc.append(content); err != nil {
		return err
	}
	return doc.write()
}

// applyEditorOperation loads target, applies fn to its doc, and writes it back.
func applyEditorOperation(target string, fn func(doc *fileDoc) error) error {
	doc := &fileDoc{path: target}
	if err := fn(doc); err != nil {
		return err
	}
	return doc.write()
}

func (e *fileEditor) Remove(pattern string) error {
	return applyEditorOperation(e.target, func(d *fileDoc) error {
		return opRemove(d, domain.FileOperation{Pattern: pattern}, envSource{})
	})
}

func (e *fileEditor) Ensure(line string) error {
	return applyEditorOperation(e.target, func(d *fileDoc) error {
		return opEnsure(d, domain.FileOperation{Value: line}, envSource{})
	})
}

func (e *fileEditor) Upsert(pattern, value string) error {
	return applyEditorOperation(e.target, func(d *fileDoc) error {
		return opSetProperty(d, domain.FileOperation{Pattern: pattern, Value: value}, envSource{})
	})
}

func (e *fileEditor) InsertBefore(pattern, content string) error {
	return applyEditorOperation(e.target, func(d *fileDoc) error {
		return opInsert(d, domain.FileOperation{Pattern: pattern, Value: content}, envSource{}, false)
	})
}

func (e *fileEditor) InsertAfter(pattern, content string) error {
	return applyEditorOperation(e.target, func(d *fileDoc) error {
		return opInsert(d, domain.FileOperation{Pattern: pattern, Value: content}, envSource{}, true)
	})
}

func (e *fileEditor) ReplaceBlock(startPattern, endPattern, value string) error {
	return applyEditorOperation(e.target, func(d *fileDoc) error {
		return opReplaceBlock(d, domain.FileOperation{Pattern: startPattern, BlockEnd: endPattern, Value: value}, envSource{})
	})
}

func (e *fileEditor) SetBlock(startPattern, endPattern, marker, value string) error {
	return applyEditorOperation(e.target, func(d *fileDoc) error {
		return opSetBlock(d, domain.FileOperation{Pattern: startPattern, BlockEnd: endPattern, Marker: marker, Value: value}, envSource{})
	})
}
