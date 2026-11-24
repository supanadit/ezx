package domain

// LogRotateFile is one include pattern with optional per-file overrides of the
// group defaults. A zero MaxBytes/MaxBackups (or an empty Signal) inherits the
// group value, so only the fields that differ need to be spelled out.
type LogRotateFile struct {
	// Include is a glob pattern (filepath.Match syntax) selecting log files,
	// e.g. "/var/log/apache2/*.log". A pattern without a path separator matches
	// the base name of files in the working directory. There is no recursive
	// "**"; each pattern covers one directory level.
	Include string
	// MaxBytes overrides the group threshold for files matched by this entry.
	MaxBytes int64
	// MaxBackups overrides the group backup count for this entry.
	MaxBackups int
	// Signal overrides the group reopen signal for this entry. A pass dedupes
	// signals, so the same signal is sent once even when several files use it.
	Signal string
}

// OversizedConfig handles a legacy file that is already far past any sane
// threshold when the process starts (e.g. a multi-gigabyte sparse file left by
// an old truncate). Renaming it is cheap (metadata only), but compressing it
// means reading everything, including holes. Setting this makes the rotator
// keep only the tail of such a file instead of reading the head.
type OversizedConfig struct {
	// MaxBytes is the size at or above which the tail-only path applies. It
	// also becomes a rotation trigger, so an already-oversized file is rotated
	// on the first pass.
	MaxBytes int64
	// KeepTailBytes is how many trailing bytes to preserve. The head is
	// discarded (with a warning); it is never read.
	KeepTailBytes int64
	// Compress gzips the preserved tail (producing the usual .1.gz archive).
	Compress bool
}
