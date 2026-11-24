package domain

// LogDest enumerates log destinations for a process.
type LogDest string

// LogConfig controls how a spawned process's output is routed.
type LogConfig struct {
	// Stdout is the destination for the process's standard output.
	Stdout LogDest
	// Stderr is the destination for the process's standard error.
	Stderr LogDest
	// FilePath is the target file path when Stdout or Stderr is LogDestFile.
	// Required for file destinations; parent directories are created on open.
	FilePath string
	// MaxBytes is the max size in bytes of the active log file before rotation
	// (0 = default 10 MiB). Applies to file destinations only.
	MaxBytes int64
	// MaxBackups is how many rotated files (path.1 … path.N) to keep;
	// <0 = unlimited, 0 = default 3. Applies to file destinations only.
	MaxBackups int
	// Compress gzips each rotated file (path.1 → path.1.gz). Applies to file
	// destinations only.
	Compress bool
}

const (
	// LogDestStdout writes process output to the parent's stdout.
	LogDestStdout LogDest = "stdout"
	// LogDestStderr writes process output to the parent's stderr.
	LogDestStderr LogDest = "stderr"
	// LogDestDiscard discards process output.
	LogDestDiscard LogDest = "discard"
	// LogDestCapture buffers process output for later retrieval via
	// ProcessRepository.Output. Used by one-shot capture (process.capture).
	LogDestCapture LogDest = "capture"
	// LogDestFile writes process output to LogConfig.FilePath with
	// size-based rotation (MaxBytes/MaxBackups).
	LogDestFile LogDest = "file"
)
