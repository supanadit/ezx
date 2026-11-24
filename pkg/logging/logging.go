// Package logging holds the leveled-logging contract implemented by logging
// adapters and consumed by the application's layers.
package logging

// Level enumerates log severity.
type Level string

const (
	// LevelDebug is the most verbose level.
	LevelDebug Level = "DEBUG"
	// LevelInfo is the default informational level.
	LevelInfo Level = "INFO"
	// LevelWarn reports recoverable issues.
	LevelWarn Level = "WARN"
	// LevelError reports failures.
	LevelError Level = "ERROR"
)

// Logger is the contract a logging adapter implements.
type Logger interface {
	Debug(format string, args ...any)
	Info(format string, args ...any)
	Warn(format string, args ...any)
	Error(format string, args ...any)
	// Enabled reports whether the given level would be emitted.
	Enabled(level Level) bool
}
