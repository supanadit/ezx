package posix

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/supanadit/ezx/domain"
)

// fileDoc is an in-memory view of one target file, loaded on first read. A
// provisioning rule applies every operation to the same doc and writes it back
// once instead of rewriting the file per operation.
type fileDoc struct {
	path    string
	content string
	loaded  bool
	dirty   bool
	// mkdirs ensures the parent directory exists before writing (replace/copy).
	mkdirs bool
}

func (d *fileDoc) load() error {
	if d.loaded {
		return nil
	}
	data, err := os.ReadFile(d.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		d.content = ""
	} else {
		d.content = string(data)
	}
	d.loaded = true
	return nil
}

func (d *fileDoc) contentString() (string, error) {
	if err := d.load(); err != nil {
		return "", err
	}
	return d.content, nil
}

// lines returns the doc's lines with the readLines semantics (trailing newline
// stripped, empty file yields no lines).
func (d *fileDoc) lines() ([]string, error) {
	if err := d.load(); err != nil {
		return nil, err
	}
	if d.content == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimRight(d.content, "\n"), "\n"), nil
}

func (d *fileDoc) setContent(content string) {
	d.content = content
	d.loaded = true
	d.dirty = true
}

// setLines replaces the content with lines, writeLines semantics (single
// trailing newline, empty stays empty).
func (d *fileDoc) setLines(lines []string) {
	out := strings.Join(lines, "\n")
	if out != "" {
		out += "\n"
	}
	d.setContent(out)
}

// append appends content, ensuring a leading newline when the existing file
// does not end with one.
func (d *fileDoc) append(content string) error {
	if err := d.load(); err != nil {
		return err
	}
	out := d.content
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	if content != "" {
		out += content
		if !strings.HasSuffix(content, "\n") {
			out += "\n"
		}
	}
	d.setContent(out)
	return nil
}

func (d *fileDoc) write() error {
	if !d.dirty {
		return nil
	}
	if d.mkdirs {
		if err := ensureParentDir(d.path); err != nil {
			return err
		}
	}
	return os.WriteFile(d.path, []byte(d.content), 0o644)
}

// FileOperationApplier applies one declarative FileOperation to a target path.
type FileOperationApplier struct{}

// Apply dispatches a single operation, expanding FromEnv/FromEnvPattern into one or more executions.
func (FileOperationApplier) Apply(op domain.FileOperation, target string, permission os.FileMode, owner string) error {
	doc := &fileDoc{path: target}
	perm := &filePerm{perm: permission, owner: owner}
	if err := applyOp(doc, op, perm, newEnvContext(os.Environ())); err != nil {
		return err
	}
	return doc.write()
}

// applyOp runs one operation against doc without flushing it. Copy operations
// resolve their destination per source and are written immediately, since the
// destination path itself may be interpolated from the env var.
func applyOp(doc *fileDoc, op domain.FileOperation, perm *filePerm, ec envContext) error {
	sources, err := resolveSources(op, ec)
	if err != nil {
		return err
	}
	for _, src := range sources {
		if op.Type == domain.FileOpCopy {
			opTarget := interpolate(doc.path, src)
			if err := ensureParentDir(opTarget); err != nil {
				return err
			}
			dst := &fileDoc{path: opTarget}
			if err := opCopy(dst, op, src); err != nil {
				return err
			}
			if err := dst.write(); err != nil {
				return err
			}
			if err := perm.apply(opTarget); err != nil {
				return err
			}
			continue
		}
		if err := executeOperation(doc, op, src); err != nil {
			return err
		}
	}
	return nil
}

// resolveSources returns the list of value sources for a file operation.
func resolveSources(op domain.FileOperation, ec envContext) ([]envSource, error) {
	return resolveEnvSources(ec, op.FromEnv, op.FromEnvPattern, op.Value, true, op.NameTransform, op.NameTransformFunc)
}

// executeOperation runs one operation with a resolved source.
func executeOperation(doc *fileDoc, op domain.FileOperation, src envSource) error {
	switch op.Type {
	case domain.FileOpReplace:
		return opReplace(doc, op, src)
	case domain.FileOpAppend:
		return opAppend(doc, op, src)
	case domain.FileOpRemove:
		return opRemove(doc, op, src)
	case domain.FileOpEnsure:
		return opEnsure(doc, op, src)
	case domain.FileOpSetProperty:
		return opSetProperty(doc, op, src)
	case domain.FileOpInsertBefore:
		return opInsert(doc, op, src, false)
	case domain.FileOpInsertAfter:
		return opInsert(doc, op, src, true)
	case domain.FileOpReplaceBlock:
		return opReplaceBlock(doc, op, src)
	case domain.FileOpSetBlock:
		return opSetBlock(doc, op, src)
	default:
		return fmt.Errorf("unsupported operation type %q", op.Type)
	}
}

// opReplace overwrites the entire doc content.
func opReplace(doc *fileDoc, op domain.FileOperation, src envSource) error {
	content := interpolateFormatted(src.value, src, domain.ValueFormatRaw, op.ValueTransformFunc)
	doc.mkdirs = true
	doc.setContent(content)
	return nil
}

// opAppend appends interpolated value(s) to the doc.
func opAppend(doc *fileDoc, op domain.FileOperation, src envSource) error {
	value := resolveContent(op, src)
	if value == "" && op.FromEnv == "" && op.FromEnvPattern == "" {
		value = src.value
	}
	return doc.append(value)
}

// opRemove removes all lines matching the interpolated Pattern.
func opRemove(doc *fileDoc, op domain.FileOperation, src envSource) error {
	pattern := interpolate(op.Pattern, src)
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("invalid Pattern %q: %w", pattern, err)
	}
	lines, err := doc.lines()
	if err != nil {
		return err
	}
	var kept []string
	for _, line := range lines {
		if !re.MatchString(line) {
			kept = append(kept, line)
		}
	}
	doc.setLines(kept)
	return nil
}

// opEnsure ensures an interpolated line exists; appends if not found.
func opEnsure(doc *fileDoc, op domain.FileOperation, src envSource) error {
	value := resolveContent(op, src)
	if value == "" {
		return nil
	}
	lines, err := doc.lines()
	if err != nil {
		return err
	}
	for _, line := range lines {
		if line == value {
			return nil
		}
	}
	return doc.append(value)
}

// opSetProperty removes lines matching Pattern, then appends Value.
func opSetProperty(doc *fileDoc, op domain.FileOperation, src envSource) error {
	pattern := interpolate(op.Pattern, src)
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("invalid Pattern %q: %w", pattern, err)
	}
	value := resolveContent(op, src)
	if value == "" {
		return nil
	}

	lines, err := doc.lines()
	if err != nil {
		return err
	}
	var kept []string
	for _, line := range lines {
		if !re.MatchString(line) {
			kept = append(kept, line)
		}
	}
	doc.setLines(kept)
	return doc.append(value)
}

// opInsert inserts Value before (or after) the first line matching Pattern.
// Not idempotent — designed for run-once container-start scripts.
func opInsert(doc *fileDoc, op domain.FileOperation, src envSource, after bool) error {
	pattern := interpolate(op.Pattern, src)
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("invalid Pattern %q: %w", pattern, err)
	}
	value := resolveContent(op, src)
	if value == "" {
		return nil
	}
	insertLines := splitValueLines(value)

	lines, err := doc.lines()
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		return nil
	}
	for i, line := range lines {
		if re.MatchString(line) {
			var out []string
			if after {
				out = append(out, lines[:i+1]...)
				out = append(out, insertLines...)
				out = append(out, lines[i+1:]...)
			} else {
				out = append(out, lines[:i]...)
				out = append(out, insertLines...)
				out = append(out, lines[i:]...)
			}
			doc.setLines(out)
			return nil
		}
	}
	return nil
}

// splitValueLines splits a possibly multi-line value into lines, dropping the empty
// trailing element produced by a final newline.
func splitValueLines(value string) []string {
	lines := strings.Split(strings.TrimSuffix(value, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	return lines
}

// opCopy copies a file from the interpolated Source to the doc's target.
func opCopy(doc *fileDoc, op domain.FileOperation, src envSource) error {
	source := interpolate(op.Source, src)
	if source == "" {
		return errors.New("FileOpCopy requires Source")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return fmt.Errorf("open source %q: %w", source, err)
	}
	doc.setContent(string(data))
	return nil
}
