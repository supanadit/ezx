package domain

import "time"

// another host).
type LogRotateConfig struct {
	// FilePath is the single-file shorthand: rotate this one file. Mutually
	// exclusive with Files.
	FilePath string
	// Files lists include patterns with optional per-file overrides. New files
	// created at runtime (per-vhost logs) are picked up without a restart
	// because the containing directories are watched.
	Files []LogRotateFile
	// Exclude lists glob patterns that must never be rotated, matched against
	// both the base name and the full path. Use it to exclude the rotator's own
	// archives (e.g. "*.gz", "*.1") when an include pattern is broad enough to
	// match them.
	Exclude []string
	// MaxBytes is the group threshold in bytes: a file at or above it is
	// rotated. Overridable per file. Zero means the default (10 MiB).
	MaxBytes int64
	// MaxBackups is how many rotated files (file.1 … file.N) to keep;
	// <0 = unlimited, 0 = default 3. Overridable per file.
	MaxBackups int
	// Compress gzips each new archive (file.1 → file.1.gz) group-wide.
	Compress bool
	// Signal is the reopen signal sent to the supervised process after the
	// rename (e.g. "USR1"). Required for the signal reopen mode unless every
	// file entry supplies its own.
	Signal string
	// Reopen selects the reopen mechanism. Empty defaults to "signal".
	Reopen ReopenMode
	// Interval, when > 0, enables a safety-net poll at this frequency in
	// addition to the change-event watcher. Zero (the default) means
	// event-driven only.
	Interval time.Duration
	// OnMissingPid decides what happens when the reopen target cannot be
	// resolved. Empty defaults to "skip".
	OnMissingPid OnMissingPidMode
	// Oversized handles a legacy file that is already far past the threshold.
	Oversized *OversizedConfig
}
