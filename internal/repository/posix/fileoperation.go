package posix

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/env"
	"github.com/supanadit/ezx/pkg/fsx"
)

// FileOperationApplier applies one declarative FileOperation to a target path.
type FileOperationApplier struct{}

// Apply dispatches a single operation, expanding FromEnv/FromEnvPattern into one or more executions.
func (FileOperationApplier) Apply(op domain.FileOperation, target string, permission os.FileMode, owner string) error {
	sources, err := resolveSources(op)
	if err != nil {
		return err
	}
	for _, src := range sources {
		// FileOpCopy resolves the destination Path per-source because it may reference
		// ${value} (e.g., copying to a filename derived from the env var value).
		opTarget := target
		if op.Type == domain.FileOpCopy {
			opTarget = interpolate(target, src)
			if err := ensureParentDir(opTarget); err != nil {
				return err
			}
			if err := executeOperation(op, opTarget, src); err != nil {
				return err
			}
			if permission != 0 {
				if err := os.Chmod(opTarget, permission); err != nil {
					return err
				}
			}
			if owner != "" {
				if err := fsx.Chown(opTarget, owner); err != nil {
					return err
				}
			}
			continue
		}
		if err := executeOperation(op, opTarget, src); err != nil {
			return err
		}
	}
	return nil
}

// resolveSources returns the list of value sources for an operation: one for FromEnv,
// one per match for FromEnvPattern, or a single literal source.
func resolveSources(op domain.FileOperation) ([]envSource, error) {
	switch {
	case op.FromEnvPattern != "":
		matches, err := env.Enumerate(os.Environ(), op.FromEnvPattern)
		if err != nil {
			return nil, fmt.Errorf("invalid FromEnvPattern %q: %w", op.FromEnvPattern, err)
		}
		var sources []envSource
		for _, m := range matches {
			captured := m.Captures[1]
			var nameTransform string
			if op.NameTransformFunc != nil {
				nameTransform = op.NameTransformFunc(captured)
			} else {
				nameTransform = applyNameTransform(captured, op.NameTransform)
			}
			sources = append(sources, envSource{
				value:    m.Value,
				captures: m.Captures[1:],
				name:     nameTransform,
			})
		}
		return sources, nil
	case op.FromEnv != "":
		value, ok := os.LookupEnv(op.FromEnv)
		if !ok {
			return nil, nil
		}
		return []envSource{{value: value}}, nil
	default:
		return []envSource{{value: op.Value}}, nil
	}
}

// executeOperation runs one operation with a resolved source.
func executeOperation(op domain.FileOperation, target string, src envSource) error {
	switch op.Type {
	case domain.FileOpCopy:
		return opCopy(op, target, src)
	case domain.FileOpReplace:
		return opReplace(target, op, src)
	case domain.FileOpAppend:
		return opAppend(target, op, src)
	case domain.FileOpRemove:
		return opRemove(target, op, src)
	case domain.FileOpEnsure:
		return opEnsure(target, op, src)
	case domain.FileOpSetProperty:
		return opSetProperty(target, op, src)
	case domain.FileOpInsertBefore:
		return opInsert(target, op, src, false)
	case domain.FileOpInsertAfter:
		return opInsert(target, op, src, true)
	case domain.FileOpReplaceBlock:
		return opReplaceBlock(target, op, src)
	case domain.FileOpSetBlock:
		return opSetBlock(target, op, src)
	default:
		return fmt.Errorf("unsupported operation type %q", op.Type)
	}
}

// opReplace overwrites the entire file content.
func opReplace(target string, op domain.FileOperation, src envSource) error {
	content := interpolateFormatted(src.value, src, domain.ValueFormatRaw, op.ValueTransformFunc)
	if err := ensureParentDir(target); err != nil {
		return err
	}
	return os.WriteFile(target, []byte(content), 0o644)
}

// opAppend appends interpolated value(s) to the file.
func opAppend(target string, op domain.FileOperation, src envSource) error {
	value := resolveContent(op, src)
	if value == "" && op.FromEnv == "" && op.FromEnvPattern == "" {
		value = src.value
	}
	return appendContent(target, value)
}

// appendContent appends content to a file, ensuring a leading newline when needed.
func appendContent(target, content string) error {
	existing, err := readContent(target)
	if err != nil {
		return err
	}
	out := existing
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	if content != "" {
		out += content
		if !strings.HasSuffix(content, "\n") {
			out += "\n"
		}
	}
	return os.WriteFile(target, []byte(out), 0o644)
}

// opRemove removes all lines matching the interpolated Pattern.
func opRemove(target string, op domain.FileOperation, src envSource) error {
	pattern := interpolate(op.Pattern, src)
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("invalid Pattern %q: %w", pattern, err)
	}
	lines, err := readLines(target)
	if err != nil {
		return err
	}
	var kept []string
	for _, line := range lines {
		if !re.MatchString(line) {
			kept = append(kept, line)
		}
	}
	return writeLines(target, kept)
}

// opEnsure ensures an interpolated line exists; appends if not found.
func opEnsure(target string, op domain.FileOperation, src envSource) error {
	value := resolveContent(op, src)
	if value == "" {
		return nil
	}
	lines, err := readLines(target)
	if err != nil {
		return err
	}
	for _, line := range lines {
		if line == value {
			return nil
		}
	}
	return appendContent(target, value)
}

// opSetProperty removes lines matching Pattern, then appends Value.
func opSetProperty(target string, op domain.FileOperation, src envSource) error {
	pattern := interpolate(op.Pattern, src)
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("invalid Pattern %q: %w", pattern, err)
	}
	value := resolveContent(op, src)
	if value == "" {
		return nil
	}

	lines, err := readLines(target)
	if err != nil {
		return err
	}
	var kept []string
	for _, line := range lines {
		if !re.MatchString(line) {
			kept = append(kept, line)
		}
	}
	if err := writeLines(target, kept); err != nil {
		return err
	}
	return appendContent(target, value)
}

// opInsert inserts Value before (or after) the first line matching Pattern.
// Not idempotent — designed for run-once container-start scripts.
func opInsert(target string, op domain.FileOperation, src envSource, after bool) error {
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

	lines, err := readLines(target)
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
			return writeLines(target, out)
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

// opCopy copies a file from the interpolated Source to the target.
func opCopy(op domain.FileOperation, target string, src envSource) error {
	source := interpolate(op.Source, src)
	if source == "" {
		return errors.New("FileOpCopy requires Source")
	}
	in, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open source %q: %w", source, err)
	}
	defer in.Close()

	if err := ensureParentDir(target); err != nil {
		return err
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, in); err != nil {
		return err
	}
	return os.WriteFile(target, buf.Bytes(), 0o644)
}
