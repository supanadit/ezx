package domain

// ReopenMode enumerates how a rotated file is handed back to the writing
// process. The process holds the file descriptor, so renaming the file is not
// enough: the process must be told to reopen, or the file must be copied and
// truncated in place.
type ReopenMode string

// OnMissingPidMode enumerates what to do when a rotation pass cannot resolve a
// reopen target (the supervised process is not running). The safe default is
// Skip: renaming or deleting a file without a reopen target leaves the writer
// pointing at an unlinked inode, so space is not reclaimed and the file
// disappears from the directory.
type OnMissingPidMode string

const (
	// ReopenSignal renames the active file and then sends Signal to the
	// supervised process, which closes and reopens its descriptor (Traefik,
	// Apache, Nginx all document this). This is the default and the only
	// lossless mode.
	ReopenSignal ReopenMode = "signal"
	// ReopenCopyTruncate copies the active file to its archive and then
	// truncates it to zero, without signaling. It is the documented-lossy
	// fallback for processes that cannot reopen: lines written between the copy
	// and the truncate are lost, and a process that keeps its file offset
	// (rather than seeking) leaves a sparse hole after the truncate. Prefer
	// ReopenSignal whenever the process supports it.
	ReopenCopyTruncate ReopenMode = "copytruncate"
)

const (
	// OnMissingPidSkip leaves every file untouched for this pass and logs a
	// warning. This is the default.
	OnMissingPidSkip OnMissingPidMode = "skip"
	// OnMissingPidFail reports the missing target as a rotation error. The
	// error is logged (rotation never aborts the supervised process).
	OnMissingPidFail OnMissingPidMode = "fail"
)
