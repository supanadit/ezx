// Package logger implements leveled logging to an io.Writer, mirroring the
// container logging.sh output format.
package logger

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/supanadit/ezx/pkg/logging"
)

// Level is the log severity type shared with every logging consumer.
type Level = logging.Level

const (
	// LevelDebug is the most verbose level.
	LevelDebug = logging.LevelDebug
	// LevelInfo is the default informational level.
	LevelInfo = logging.LevelInfo
	// LevelWarn reports recoverable issues.
	LevelWarn = logging.LevelWarn
	// LevelError reports failures.
	LevelError = logging.LevelError
)

// Service writes leveled text to an io.Writer (defaults to stderr).
type Service struct {
	mu    sync.Mutex
	out   io.Writer
	level logging.Level
}

// NewService returns a Service writing to stderr at INFO level.
func NewService() *Service {
	return &Service{out: os.Stderr, level: logging.LevelInfo}
}

// SetLevel configures the minimum emitted level.
func (s *Service) SetLevel(level logging.Level) {
	s.mu.Lock()
	s.level = level
	s.mu.Unlock()
}

// SetOutput overrides the destination writer.
func (s *Service) SetOutput(w io.Writer) {
	s.mu.Lock()
	s.out = w
	s.mu.Unlock()
}

func (s *Service) logf(level logging.Level, format string, args ...any) {
	s.mu.Lock()
	if !enabledAt(s.level, level) {
		s.mu.Unlock()
		return
	}
	out := s.out
	// When no args are supplied, treat the message as a literal string rather
	// than a Sprintf format — otherwise configs containing "%" (e.g. a
	// command template with "%p") render as "%!p(MISSING)" in logs.
	var line string
	if len(args) == 0 {
		line = format
	} else {
		line = fmt.Sprintf(format, args...)
	}
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	fmt.Fprintf(out, "[%s] %s", level, line)
	s.mu.Unlock()
}

// Debug emits a debug-level message.
func (s *Service) Debug(format string, args ...any) { s.logf(logging.LevelDebug, format, args...) }

// Info emits an info-level message.
func (s *Service) Info(format string, args ...any) { s.logf(logging.LevelInfo, format, args...) }

// Warn emits a warn-level message.
func (s *Service) Warn(format string, args ...any) { s.logf(logging.LevelWarn, format, args...) }

// Error emits an error-level message.
func (s *Service) Error(format string, args ...any) { s.logf(logging.LevelError, format, args...) }

// Enabled reports whether the given level is emitted at the current threshold.
func (s *Service) Enabled(level logging.Level) bool {
	s.mu.Lock()
	cur := s.level
	s.mu.Unlock()
	return enabledAt(cur, level)
}

func enabledAt(current, target logging.Level) bool {
	curRank, ok := levelRank(current)
	if !ok {
		curRank = 1 // LevelInfo
	}
	targetRank, _ := levelRank(target)
	return targetRank >= curRank
}

func levelRank(level logging.Level) (int, bool) {
	switch level {
	case logging.LevelDebug:
		return 0, true
	case logging.LevelInfo:
		return 1, true
	case logging.LevelWarn:
		return 2, true
	case logging.LevelError:
		return 3, true
	default:
		return 0, false
	}
}
