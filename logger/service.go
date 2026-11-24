// Package logger implements leveled logging to an io.Writer, mirroring the
// container logging.sh output format.
package logger

import (
	"fmt"
	"io"
	"os"
	"strings"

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
	out   io.Writer
	level logging.Level
}

// NewService returns a Service writing to stderr at INFO level.
func NewService() *Service {
	return &Service{out: os.Stderr, level: logging.LevelInfo}
}

// SetLevel configures the minimum emitted level.
func (s *Service) SetLevel(level logging.Level) { s.level = level }

// SetOutput overrides the destination writer.
func (s *Service) SetOutput(w io.Writer) { s.out = w }

func (s *Service) logf(level logging.Level, format string, args ...any) {
	if !s.Enabled(level) {
		return
	}
	// When no args are supplied, treat the message as a literal string rather
	// than a Sprintf format — otherwise configs containing "%" (e.g. a postgres
	// archive_command with "%p") render as "%!p(MISSING)" in logs.
	var line string
	if len(args) == 0 {
		line = format
	} else {
		line = fmt.Sprintf(format, args...)
	}
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	fmt.Fprintf(s.out, "[%s] %s", level, line)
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
	order := map[logging.Level]int{
		logging.LevelDebug: 0,
		logging.LevelInfo:  1,
		logging.LevelWarn:  2,
		logging.LevelError: 3,
	}
	cur, ok := order[s.level]
	if !ok {
		cur = order[logging.LevelInfo]
	}
	return order[level] >= cur
}
