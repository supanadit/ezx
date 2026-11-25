package posix

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/internal/repository"
	"github.com/supanadit/ezx/pkg/env"
)

// Defaults for file-backed log destinations (LogDestFile). A zero MaxBytes
// means defaultMaxBytes; a zero MaxBackups means defaultMaxBackups.
const (
	defaultMaxBytes   = 10 << 20 // 10 MiB
	defaultMaxBackups = 3
)

// rotatingFileWriter is an io.WriteCloser that writes to path and rotates:
// when a write would push the active file past maxBytes, it closes the file,
// shifts path.N → path.N+1 (path → path.1 …), drops backups beyond maxBackups,
// and opens a fresh path (append). Safe for concurrent use (single writer
// goroutine in practice; mutex guards Close vs Write).
type rotatingFileWriter struct {
	path       string
	maxBytes   int64
	maxBackups int
	compress   bool
	f          *os.File
	size       int64
	mu         sync.Mutex
}

// newRotatingFileWriter opens path in append mode (creating parent dirs),
// applying the default MaxBytes/MaxBackups when zero. The active file's current
// size is seeded so the first rotation triggers at the right boundary. When
// compress is true, each rotated file is gzipped (path.1 → path.1.gz).
func newRotatingFileWriter(path string, maxBytes int64, maxBackups int, compress bool) (*rotatingFileWriter, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	if maxBackups == 0 {
		maxBackups = defaultMaxBackups
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create log dir for %q: %w", path, err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open log file %q: %w", path, err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("stat log file %q: %w", path, err)
	}
	return &rotatingFileWriter{
		path:       path,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
		compress:   compress,
		f:          f,
		size:       st.Size(),
	}, nil
}

// Write appends p to the active file, rotating first when the write would push
// it past maxBytes. A single write larger than maxBytes is written whole to a
// fresh file (no split marker, no infinite loop); the next write rotates again.
func (w *rotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return 0, os.ErrClosed
	}
	if w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

// Close closes the active file. Idempotent; safe to call concurrently with
// Write (the mutex serializes them).
func (w *rotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}

// rotate closes the active file, shifts backups down (path.1 → path.2 → …),
// renames the active file to path.1, gzips it when compression is enabled,
// drops backups beyond maxBackups, and reopens a fresh path in append mode.
// Caller must hold w.mu.
func (w *rotatingFileWriter) rotate() error {
	if err := w.f.Close(); err != nil {
		return err
	}
	w.f = nil

	archive, err := repository.ShiftAndRename(w.path)
	if err != nil {
		return err
	}
	if w.compress {
		if _, err := repository.CompressArchive(archive); err != nil {
			return err
		}
	}
	if err := repository.PruneBackups(w.path, w.maxBackups); err != nil {
		return err
	}

	// Reopen a fresh path (append).
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	w.f = f
	w.size = 0
	return nil
}

// BuildArgs assembles the CLI arguments for a spawned process from the environment:
// the static Arguments (with ${VAR} and ${VAR:-default} interpolation), then the
// declarative ArgOperations. If ArgsFunc is set it overrides ArgOperations and its
// result is appended after Arguments. Runs after file provisioning so arg-building
// callbacks see the full environment.
func BuildArgs(p domain.Process, environ []string) ([]string, error) {
	var args []string
	lookup := lookupFrom(environ)
	for _, a := range p.Arguments {
		args = append(args, expandEnvVarsFrom(a, nil, lookup))
	}
	if p.ArgsFunc != nil {
		extra, err := p.ArgsFunc(environ)
		if err != nil {
			return nil, fmt.Errorf("ArgsFunc: %w", err)
		}
		return append(args, extra...), nil
	}
	for _, op := range p.ArgOperations {
		produced, err := executeArgOperation(op, environ)
		if err != nil {
			return nil, err
		}
		args = append(args, produced...)
	}
	return args, nil
}

// lookupFrom adapts an environ slice into an os.LookupEnv-compatible function for
// interpolation.
func lookupFrom(environ []string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		return env.Lookup(environ, name)
	}
}

// argConditionMet reports whether an ArgOperation should produce arguments.
// ConditionFunc overrides When when set; otherwise the When EnvCondition gates.
func argConditionMet(op domain.ArgOperation, environ []string) bool {
	if op.ConditionFunc != nil {
		return op.ConditionFunc(environ)
	}
	return envConditionMet(op.When, environ)
}

// executeArgOperation runs a single ArgOperation, returning zero or more arguments.
func executeArgOperation(op domain.ArgOperation, environ []string) ([]string, error) {
	if !argConditionMet(op, environ) {
		return nil, nil
	}

	// Pattern-enum: repeat once per env var match, transforming the captured name.
	if op.FromEnvPattern != "" {
		matches, err := env.Enumerate(environ, op.FromEnvPattern)
		if err != nil {
			return nil, fmt.Errorf("invalid FromEnvPattern %q: %w", op.FromEnvPattern, err)
		}
		var args []string
		for _, m := range matches {
			captured := m.Captures[1]
			name := captured
			if op.NameTransformFunc != nil {
				name = op.NameTransformFunc(captured)
			} else {
				name = applyNameTransform(captured, op.NameTransform)
			}
			src := envSource{value: m.Value, captures: m.Captures[1:], name: name}
			args = append(args, formatArg(op, src, environ)...)
		}
		return args, nil
	}

	// FromEnv: a single env var drives the value (and may gate a bare-flag toggle).
	if op.FromEnv != "" {
		value, ok := env.Lookup(environ, op.FromEnv)
		if op.Format == domain.ArgFormatBareFlag {
			if ok && env.IsTruthyValue(value) {
				return []string{op.Flag}, nil
			}
			return nil, nil
		}
		if !ok || value == "" {
			return nil, nil
		}
		if op.Split != "" {
			var args []string
			for _, part := range strings.Split(value, op.Split) {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				args = append(args, formatArg(op, envSource{value: part}, environ)...)
			}
			return args, nil
		}
		return formatArg(op, envSource{value: value}, environ), nil
	}

	// Literal: no env source. Gating was handled by argConditionMet (When/ConditionFunc).
	return formatArg(op, envSource{}, environ), nil
}

// formatArg assembles a single argument from an ArgOperation and a resolved source,
// according to the operation's Format.
func formatArg(op domain.ArgOperation, src envSource, environ []string) []string {
	value := interpolateArgValue(op, src, environ)
	switch op.Format {
	case domain.ArgFormatBareFlag:
		return []string{op.Flag}
	case domain.ArgFormatRaw:
		return []string{value}
	case domain.ArgFormatFlagSpace:
		return []string{op.Flag, value}
	default: // ArgFormatFlagValue
		return []string{op.Flag + "=" + value}
	}
}

// interpolateArgValue resolves an operation's Value template against a source,
// applying ValueTransformFunc to ${value}, then expanding ${VAR} and ${VAR:-default}
// references from the environment. An empty template defaults to "${value}".
func interpolateArgValue(op domain.ArgOperation, src envSource, environ []string) string {
	tpl := op.Value
	if tpl == "" {
		tpl = "${value}"
	}
	s := interpolationPattern.ReplaceAllStringFunc(tpl, func(m string) string {
		switch m {
		case "${value}":
			v := src.value
			if op.ValueTransformFunc != nil {
				v = op.ValueTransformFunc(v)
			}
			return v
		case "${name}":
			return src.name
		}
		idx, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(m, "${"), "}"))
		if err != nil || idx < 1 || idx > len(src.captures) {
			return m
		}
		return src.captures[idx-1]
	})
	return expandEnvVarsFrom(s, &src, lookupFrom(environ))
}
