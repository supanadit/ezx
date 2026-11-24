package script

import "github.com/supanadit/ezx/pkg/logging"

// LogModule exposes ezx.log: debug/info/warn/error logging to scripts.
type LogModule struct {
	log logging.Logger
}

// NewLogModule returns a LogModule backed by the given logger.
func NewLogModule(log logging.Logger) *LogModule {
	return &LogModule{log: log}
}

// Debug emits a debug-level message.
func (m *LogModule) Debug(format string, args ...any) { m.log.Debug(format, args...) }

// Info emits an info-level message.
func (m *LogModule) Info(format string, args ...any) { m.log.Info(format, args...) }

// Warn emits a warn-level message.
func (m *LogModule) Warn(format string, args ...any) { m.log.Warn(format, args...) }

// Error emits an error-level message.
func (m *LogModule) Error(format string, args ...any) { m.log.Error(format, args...) }

// Enabled reports whether the given level is emitted.
func (m *LogModule) Enabled(level logging.Level) bool { return m.log.Enabled(level) }
